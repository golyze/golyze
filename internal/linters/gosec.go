package linters

import (
	"fmt"
	"go/ast"
	"go/token"
	"io"
	"log"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	gosecrules "github.com/golyze/golyze/internal/third_party/gosec"
	gosectaint "github.com/golyze/golyze/internal/third_party/gosec/taint"
	"github.com/securego/gosec/v2"
	"github.com/securego/gosec/v2/analyzers"
	"github.com/securego/gosec/v2/issue"
	"github.com/securego/gosec/v2/rules"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"
)

func init() { register(gosecLinter()) }

// gosecResult is what the shared pass finds in one package, by rule ID.
type gosecResult map[string][]*issue.Issue

// gosecSettings are the linter-wide settings of golangci-lint's gosec
// wrapper that are not about choosing rules: choosing rules is enabling
// checks.
var gosecSettings = struct {
	config      gosec.Config
	concurrency int
}{config: gosec.NewConfig()}

// gosecScores are the per-check severity and confidence thresholds.
var gosecScores = map[string]*gosecScore{}

type gosecScore struct{ severity, confidence issue.Score }

// gosecRun runs every gosec rule and analyzer once per package, as
// golangci-lint does; the checks only pick their rule's issues from the
// result. gosec decides `#nosec` suppression across rules, so one gosec
// run per check would not give the same issues.
var gosecRun = &analysis.Analyzer{
	Name:       "gosec",
	Doc:        "Inspects source code for security problems",
	ResultType: reflect.TypeFor[gosecResult](),
	Run: func(pass *analysis.Pass) (any, error) {
		a := gosec.NewAnalyzer(gosecRunConfig(), true, false, false, gosecSettings.concurrency, log.New(io.Discard, "", 0))
		builders, suppressed := rules.Generate(false).RulesInfo()
		builders["G116"] = gosecrules.NewTrojanSource
		a.LoadRules(builders, suppressed)
		defs, suppressedAnalyzers := analyzers.Generate(false).AnalyzersInfo()
		for id, create := range gosectaint.Analyzers() {
			def := defs[id]
			def.Create = create
			defs[id] = def
		}
		a.LoadAnalyzers(defs, suppressedAnalyzers)
		pkg := &packages.Package{Fset: withoutLineDirectives(pass).Fset, Syntax: pass.Files, Types: pass.Pkg, TypesInfo: pass.TypesInfo}
		a.CheckRules(pkg)
		a.CheckAnalyzers(pkg)
		found, _, _ := a.Report()
		res := gosecResult{}
		for _, i := range found {
			// gosec's rules on syntax skip the output of cgo, which has no name
			// in .go outside golyze. The files are not kept from CheckRules,
			// because it also reads #nosec for the analyzers.
			if _, onSyntax := builders[i.RuleID]; onSyntax && strings.HasSuffix(i.File, ".cgo1.go") {
				continue
			}
			res[i.RuleID] = append(res[i.RuleID], i)
		}
		return res, nil
	},
}

func gosecLinter() *Linter {
	descriptions := map[string]string{}
	for _, def := range rules.Generate(false).Rules {
		descriptions[def.ID] = def.Description
	}
	for _, def := range analyzers.Generate(false).Analyzers {
		descriptions[def.ID] = def.Description
	}
	l := &Linter{Name: "gosec", Reporter: true, NamesCheck: true}
	for _, id := range slices.Sorted(maps.Keys(descriptions)) {
		gosecScores[id] = &gosecScore{}
		l.Checks = append(l.Checks, &Check{
			Name:     id,
			Analyzer: gosecCheckAnalyzer(id, descriptions[id]),
			Default:  true,
			Doc:      descriptions[id],
		})
	}
	l.Message = func(_ *Check, msg string) string { return msg }
	l.Declare = func() map[string][]Option {
		config := parsedOption("config", MapType, map[string]any{}, &gosecSettings.config, gosecConfig)
		concurrency := option("concurrency", &gosecSettings.concurrency)
		out := map[string][]Option{}
		for name, s := range gosecScores {
			out[name] = []Option{
				parsedOption("severity", StringType, "low", &s.severity, gosecLevel),
				parsedOption("confidence", StringType, "low", &s.confidence, gosecLevel),
				config, concurrency,
			}
		}
		out["G115"] = append(out["G115"], parsedOption("ignore-conversions", StringsType, []string{}, &ignoredConversions, parseConversions))
		return out
	}
	return l
}

func gosecCheckAnalyzer(id, doc string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name:     "gosec_" + id,
		Doc:      doc,
		Requires: []*analysis.Analyzer{gosecRun},
		Run: func(pass *analysis.Pass) (any, error) {
			scores := gosecScores[id]
			for _, i := range pass.ResultOf[gosecRun].(gosecResult)[id] {
				if i.Severity < scores.severity || i.Confidence < scores.confidence || id == "G115" && ignoresConversion(i.What) {
					continue
				}
				// A range is reported at its first line.
				first, _, _ := strings.Cut(i.Line, "-")
				line, err := strconv.Atoi(first)
				if err != nil {
					continue
				}
				col, err := strconv.Atoi(i.Col)
				if err != nil {
					continue
				}
				pos := lineColumn(pass, i.File, line, col)
				if pos == token.NoPos {
					continue
				}
				pass.Report(analysis.Diagnostic{
					Pos:     pos,
					Message: fmt.Sprintf("%s: %s", i.RuleID, i.What),
				})
			}
			return nil, nil
		},
	}
}

func gosecLevel(v any) (issue.Score, error) {
	s, err := stringOpt(v)
	if err != nil {
		return issue.Low, err
	}
	switch strings.ToLower(s) {
	case "", "low":
		return issue.Low, nil
	case "medium":
		return issue.Medium, nil
	case "high":
		return issue.High, nil
	}
	return issue.Low, fmt.Errorf("%q is invalid, want low, medium or high", s)
}

// gosecConfig builds gosec's configuration from the `config` setting: its
// `global` section holds the global options and every other key a rule's
// section, named in upper case.
func gosecConfig(v any) (gosec.Config, error) {
	settings, err := mapOpt(v)
	if err != nil {
		return nil, err
	}
	conf := gosec.NewConfig()
	for _, k := range slices.Sorted(maps.Keys(settings)) {
		v := settings[k]
		if k != gosec.Globals {
			if err := checkGosecSection(strings.ToUpper(k), v); err != nil {
				return nil, err
			}
			conf.Set(strings.ToUpper(k), v)
			continue
		}
		globals, ok := v.(map[string]any)
		if !ok {
			continue
		}
		for name, val := range globals {
			option := gosec.GlobalOption(name)
			// A nosec option set to false must not be set at all: gosec
			// reads its presence.
			if option == gosec.Nosec && val == false {
				continue
			}
			conf.SetGlobal(option, fmt.Sprintf("%v", val))
		}
	}
	return conf, nil
}

// checkGosecSection refuses the parts of a rule's section that make gosec
// panic.
func checkGosecSection(id string, v any) error {
	section, ok := v.(map[string]any)
	// G101 and G111 assert that their section is a map.
	if !ok && (id == "G101" || id == "G111") {
		return fmt.Errorf("%s: want a map", id)
	}
	switch id {
	case "G101", "G111", "G117":
		if p, ok := section["pattern"].(string); ok {
			if _, err := regexp.Compile(p); err != nil {
				return fmt.Errorf("%s: pattern: %w", id, err)
			}
		}
	}
	if s, ok := section["truncate"].(string); ok && id == "G101" {
		if n, err := strconv.Atoi(s); err == nil && n < 0 {
			return fmt.Errorf("%s: truncate: must not be negative", id)
		}
	}
	return nil
}

// withoutLineDirectives is the pass with positions that do not follow //line
// directives. gosec gives an issue only by file, line and column, which do not
// lead back to a position in the output of cgo, and looks for #nosec under the
// name of the file it parsed. The engine follows the directives.
func withoutLineDirectives(pass *analysis.Pass) *analysis.Pass {
	plain := map[*token.File]*token.File{}
	for _, f := range pass.Files {
		if !hasLineDirective(f) {
			continue
		}
		tf := pass.Fset.File(f.FileStart)
		c := token.NewFileSet().AddFile(tf.Name(), tf.Base(), tf.Size())
		c.SetLines(tf.Lines())
		plain[tf] = c
	}
	return withFiles(pass, plain)
}

func hasLineDirective(f *ast.File) bool {
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//line ") || strings.HasPrefix(c.Text, "/*line ") {
				return true
			}
		}
	}
	return false
}

// lineColumn turns a file name, line and byte column into a position of
// the pass's files.
func lineColumn(pass *analysis.Pass, filename string, line, col int) token.Pos {
	for _, f := range pass.Files {
		tf := pass.Fset.File(f.Pos())
		if tf == nil || tf.Name() != filename || line < 1 || line > tf.LineCount() {
			continue
		}
		start := tf.LineStart(line)
		if pos := start + token.Pos(max(col-1, 0)); int(pos)-tf.Base() <= tf.Size() {
			return pos
		}
		return start
	}
	return token.NoPos
}
