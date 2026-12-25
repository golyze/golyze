package linters

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	hcversion "github.com/hashicorp/go-version"
	reviveConfig "github.com/mgechev/revive/config"
	"github.com/mgechev/revive/lint"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/together"
)

func init() { register(reviveLinter()) }

// reviveImporter answers revive's type check of a package with the packages
// that golyze type-checked it with. Revive itself would have go list compile
// them.
type reviveImporter map[string]*types.Package

func newReviveImporter(pass *analysis.Pass) reviveImporter {
	imports := reviveImporter{"unsafe": types.Unsafe}
	for _, f := range pass.Files {
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if name := pass.TypesInfo.PkgNameOf(spec); err == nil && name != nil {
				imports[path] = name.Imported()
			}
		}
	}
	return imports
}

func (r reviveImporter) Import(path string) (*types.Package, error) {
	if p := r[path]; p != nil {
		return p, nil
	}
	return nil, fmt.Errorf("can't find import: %q", path)
}

// Revive's directive checks have no rule behind them: the linter reports
// them itself, once golangci-lint's `directives` setting names them.
var reviveDirectives = []string{"specify-disable-reason", "specify-disable-rule"}

// reviveSettings are the options of one check. A rule's options become
// its entry in revive's rule config; confidence is revive's global setting
// of that name, kept per check so a check can be enabled alone.
type reviveSettings struct {
	arguments  []any
	exclude    []string
	severity   string
	confidence float64
}

var reviveOpts = map[string]*reviveSettings{}

func reviveLinter() *Linter {
	defaults := map[string]bool{}
	for _, r := range reviveConfig.DefaultRules() {
		defaults[r.Name()] = true
	}
	type entry struct {
		name string
		def  bool
	}
	var entries []entry
	for _, r := range reviveConfig.AllRules() {
		entries = append(entries, entry{r.Name(), defaults[r.Name()]})
	}
	for _, d := range reviveDirectives {
		entries = append(entries, entry{d, false})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	l := &Linter{Name: "revive", Reporter: true, Independent: true}
	for _, e := range entries {
		reviveOpts[e.name] = &reviveSettings{confidence: reviveConfig.DefaultConfidence}
		l.Checks = append(l.Checks, &Check{
			Name:     e.name,
			Analyzer: reviveAnalyzer(e.name),
			Default:  e.def,
			Doc:      reviveDocs[e.name],
		})
	}
	findCheck(l, revivePackageNaming).NamesPackage = true
	findCheck(l, "package-directory-mismatch").Reads = func(dir string, _ map[string]any) []Read {
		return []Read{{Path: filepath.Join(dir, ".git"), Presence: true}, {Path: filepath.Join(dir, "go.mod"), Presence: true}}
	}
	l.Declare = func() map[string][]Option {
		out := map[string][]Option{}
		for name, s := range reviveOpts {
			out[name] = []Option{option("severity", &s.severity)}
			if !slices.Contains(reviveDirectives, name) {
				out[name] = append(out[name],
					parsedOption("arguments", ListType, []any{}, &s.arguments, reviveArguments),
					option("exclude", &s.exclude),
					option("confidence", &s.confidence),
				)
			}
		}
		return out
	}
	l.Forget = func() {
		reviveRuns.Clear()
		reviveConfigMu.Lock()
		clear(reviveConfigured)
		reviveConfigMu.Unlock()
	}
	return l
}

// reviveArguments reads the `arguments` option, whose elements revive's rules
// type-assert as TOML decodes them (int64, float64, string, []any,
// map[string]any).
func reviveArguments(v any) ([]any, error) {
	list, err := listOpt(v)
	if err != nil {
		return nil, err
	}
	return tomlValue(list).([]any), nil
}

// tomlValue converts a YAML value to the Go type TOML decoding gives it,
// which is what revive's rules read their arguments as.
func tomlValue(v any) any {
	switch v := v.(type) {
	case int:
		return int64(v)
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = tomlValue(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			out[k] = tomlValue(e)
		}
		return out
	}
	return v
}

// reviveRunner runs revive on a package once for the default rules, which
// is what golangci-lint does for them, and on demand for other rules.
// Revive parses the package and type-checks it for its own use on each
// run, so running every enabled rule apart would repeat that.
type reviveRunner struct {
	mu       sync.Mutex
	have     map[string]bool
	failures map[string][]lint.Failure
	sources  map[string]*token.File // see cgoSources; not changed once set
	err      error
}

var reviveRuns sync.Map // *types.Package -> *reviveRunner

func reviveAnalyzer(name string) *analysis.Analyzer {
	url := ""
	// RULES_DESCRIPTIONS.md has no section for the directive checks.
	if !slices.Contains(reviveDirectives, name) {
		url = "https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#" + name
	}
	return &analysis.Analyzer{
		Name: name,
		Doc:  reviveDocs[name],
		URL:  url,
		Run: func(pass *analysis.Pass) (any, error) {
			r, _ := reviveRuns.LoadOrStore(pass.Pkg, &reviveRunner{have: map[string]bool{}, failures: map[string][]lint.Failure{}})
			failures, sources, err := r.(*reviveRunner).get(pass, name)
			if err != nil {
				return nil, err
			}
			min := reviveOpts[name].confidence
			loc := &reviveLocator{pass: pass, sources: sources}
			for _, f := range failures {
				if f.Confidence < min {
					continue
				}
				pos, end := loc.locate(f.Position)
				if !pos.IsValid() {
					continue
				}
				pass.Report(analysis.Diagnostic{Pos: pos, End: end, Message: f.Failure, Category: name})
			}
			return nil, nil
		},
	}
}

// reviveRuleAnalyzers are all of revive's but the directive checks: whichever
// comes first runs the default rules, also when it is none of them.
var reviveRuleAnalyzers = sync.OnceValue(func() []*analysis.Analyzer {
	var out []*analysis.Analyzer
	for _, l := range All() {
		if l.Name == "revive" {
			for _, c := range l.Checks {
				if !slices.Contains(reviveDirectives, c.Name) {
					out = append(out, c.Analyzer)
				}
			}
		}
	}
	return out
})

func (r *reviveRunner) get(pass *analysis.Pass, name string) ([]lint.Failure, map[string]*token.File, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sources == nil && r.err == nil {
		r.sources, r.err = cgoSources(pass)
	}
	if r.err != nil {
		return nil, nil, r.err
	}
	if !r.have[name] {
		batch := []string{name}
		if len(r.have) == 0 && !slices.Contains(reviveDirectives, name) {
			for _, rule := range reviveConfig.DefaultRules() {
				if rule.Name() != name {
					batch = append(batch, rule.Name())
				}
			}
		}
		var err error
		run := func() { err = r.run(pass, batch) }
		if len(batch) > 1 {
			together.Run(pass, "revive's default rules", reviveRuleAnalyzers(), run)
		} else {
			run()
		}
		if err != nil {
			r.err = err
			return nil, nil, err
		}
	}
	return r.failures[name], r.sources, nil
}

// cgoSources adds the files that cgo rewrote to the pass's positions as they
// were written, which is how revive reads them, and returns them by name. The
// output of cgo has no position for all of their code: a call of a C function
// can lose its line breaks there, and cgo does not say where the code after it
// is.
func cgoSources(pass *analysis.Pass) (map[string]*token.File, error) {
	sources := map[string]*token.File{}
	for _, f := range pass.Files {
		p, ok := goFilePosition(pass, f.Pos())
		output := pass.Fset.File(f.FileStart).Name()
		if !ok || p.Filename == output || !isCgoOutput(output) || sources[p.Filename] != nil {
			continue
		}
		src, err := pass.ReadFile(p.Filename)
		if err != nil {
			return nil, fmt.Errorf("revive: %w", err)
		}
		// Parsed for its //line directives. Revive reports a syntax error.
		written, _ := parser.ParseFile(pass.Fset, p.Filename, src, parser.SkipObjectResolution)
		sources[p.Filename] = pass.Fset.File(written.FileStart)
	}
	return sources, nil
}

// run lints the package with the named rules and files each failure under
// the rule that reports it.
func (r *reviveRunner) run(pass *analysis.Pass, names []string) error {
	conf := &lint.Config{
		// Confidence is applied per check; revive's own cut would apply
		// the lowest one to all.
		Confidence: 0,
		Severity:   lint.SeverityWarning,
		Rules:      lint.RulesConfig{},
		Directives: lint.DirectivesConfig{},

		DisregardComments: !honorsComments,
		Importer:          newReviveImporter(pass),
	}
	var ruleNames []string
	excluding := map[string]lint.RuleConfig{}
	for _, n := range names {
		s := reviveOpts[n]
		if slices.Contains(reviveDirectives, n) {
			conf.Directives[n] = lint.DirectiveConfig{Severity: lint.Severity(s.severity)}
			continue
		}
		rc := lint.RuleConfig{Arguments: s.arguments, Exclude: s.exclude, Severity: lint.Severity(s.severity)}
		if err := rc.Initialize(); err != nil {
			return fmt.Errorf("revive/%s: %w", n, err)
		}
		// reviveInOrder leaves the files out. If revive did, it would go ahead
		// to the next rule with them, while this one is at the others.
		excluding[n] = rc
		conf.Rules[n] = lint.RuleConfig{Arguments: rc.Arguments, Severity: rc.Severity}
		ruleNames = append(ruleNames, n)
	}
	if v := passGoVersion(pass); v != "" {
		gv, err := hcversion.NewVersion(v)
		if err != nil {
			return fmt.Errorf("revive: go version %q: %w", v, err)
		}
		conf.GoVersion = gv
	}
	reviveConfig.Normalize(conf)
	rules, err := reviveRules(conf, ruleNames)
	if err != nil {
		return err
	}
	var files []string
	for _, f := range pass.Files {
		// A //line directive can give several files one name.
		if p, ok := goFilePosition(pass, f.Pos()); ok && !slices.Contains(files, p.Filename) {
			files = append(files, p.Filename)
		}
	}
	for i, r := range rules {
		rules[i] = &reviveInOrder{Rule: r, files: files, config: excluding[r.Name()], failures: map[*lint.Package]map[string][]lint.Failure{}}
	}

	read := pass.ReadFile
	linter := lint.New(read, 0)
	ch, err := linter.Lint([][]string{files}, rules, *conf)
	if err != nil {
		return err
	}
	for f := range ch {
		if f.IsInternal() {
			err = fmt.Errorf("revive: %s", f.Failure)
			continue
		}
		r.failures[f.RuleName] = append(r.failures[f.RuleName], f)
	}
	if err != nil {
		return err
	}
	for _, n := range names {
		r.have[n] = true
	}
	return nil
}

// Revive's rules print Go types for a wrong argument. The types are replaced
// only after the words that lead to them there, because the messages also quote
// what golyze.yaml says.
var reviveGoType = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`([Gg]ot |of type |but \[|but |\(|expected |need (?:positive )?|Expecting |string or |rule, )` +
		`(map\[(?:string|interface \{\})\](?:interface \{\}|any|string)|\[\]interface \{\}|\[\]string|u?int(?:64)?\b|float64|time\.Time|<nil>)`)
})

func reviveWords(msg string) string {
	return reviveGoType().ReplaceAllStringFunc(msg, func(found string) string {
		m := reviveGoType().FindStringSubmatch(found)
		word := "mapping"
		switch t := m[2]; {
		case t == "[]string":
			word = "list of strings"
		case strings.HasPrefix(t, "[]"):
			word = "list"
		case t == "float64":
			word = "number"
		case t == "<nil>":
			word = "null"
		case t == "time.Time":
			word = "date"
		case t == "map[string]string":
			word = "mapping of strings"
		case !strings.HasPrefix(t, "map"):
			word = "integer"
		}
		return m[1] + word
	})
}

// reviveRules returns the named rules, configuring each once a run.
// Revive keeps a rule's arguments in the rule value, which every package
// shares, and Configure first resets them to the defaults: configuring a
// rule again while another package's lint applies it let that lint see the
// defaults (unused-parameter's allowRegex, now and then).
var (
	reviveConfigMu   sync.Mutex
	reviveConfigured = map[string][]lint.Rule{} // by name; empty when disabled
)

func reviveRules(conf *lint.Config, names []string) ([]lint.Rule, error) {
	reviveConfigMu.Lock()
	defer reviveConfigMu.Unlock()
	var out []lint.Rule
	for _, n := range names {
		rules, ok := reviveConfigured[n]
		if !ok {
			var err error
			rules, err = reviveConfig.GetLintingRules(&lint.Config{Rules: lint.RulesConfig{n: conf.Rules[n]}}, nil)
			if err != nil {
				return nil, errors.New(reviveWords(err.Error()))
			}
			reviveConfigured[n] = rules
		}
		out = append(out, rules...)
	}
	return out, nil
}

// revivePackageNaming is the rule that reports once for each directory. It
// remembers the directories in the rule value, until Configure is called.
const revivePackageNaming = "package-naming"

// reviveInOrder applies a rule to the files of one package in the order go
// list gives, when revive asks for the first of them. Revive goes through
// the files concurrently and in the order of a map, and what some rules
// report in a file depends on the files before it.
type reviveInOrder struct {
	lint.Rule
	files  []string
	config lint.RuleConfig
	mu     sync.Mutex
	// A //line directive can name a file of another package, such as the
	// external test, which makes two packages of the files.
	failures map[*lint.Package]map[string][]lint.Failure
}

func (r *reviveInOrder) Apply(file *lint.File, arguments lint.Arguments) []lint.Failure {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.failures[file.Pkg]; !ok {
		r.failures[file.Pkg] = r.applyAll(file.Pkg, arguments)
	}
	return r.failures[file.Pkg][file.Name]
}

func (r *reviveInOrder) applyAll(pkg *lint.Package, arguments lint.Arguments) map[string][]lint.Failure {
	var named lint.ConfigurableRule
	if c, ok := r.Rule.(lint.ConfigurableRule); ok && r.Name() == revivePackageNaming {
		named = c
		reviveConfigMu.Lock()
		defer reviveConfigMu.Unlock()
	}
	out := map[string][]lint.Failure{}
	files := pkg.Files()
	for _, name := range r.files {
		f := files[name]
		if f == nil || r.config.MustExclude(name) {
			continue
		}
		if named != nil {
			// See Check.NamesPackage.
			if err := named.Configure(arguments); err != nil {
				out[name] = []lint.Failure{lint.NewInternalFailure(err.Error())}
				return out
			}
		}
		typed := pkg.TypesInfo() != nil
		out[name] = r.Rule.Apply(f, arguments)
		if !typed && pkg.TypesInfo() != nil {
			// The rule had the package type-checked. Some rules skip the file
			// when that fails, as it does for a package that needs cgo or its
			// generated files, which revive leaves out, but not the files after it.
			out[name] = r.Rule.Apply(f, arguments)
		}
		completePositions(f, r.Name(), out[name])
	}
	return out
}

// completePositions gives the file and an offset to the positions that a rule
// wrote itself with only a line, for reviveLocator. It leaves alone one whose
// line the file does not have.
func completePositions(f *lint.File, rule string, failures []lint.Failure) {
	// These two count the lines of the file, whatever its directives say.
	counted := rule == "line-length-limit" || rule == "file-length-limit"
	var lines *token.File
	complete := func(p *token.Position) bool {
		if p.Line <= 0 {
			return false
		}
		if lines == nil {
			lines = token.NewFileSet().AddFile(f.Name, -1, len(f.Content()))
			lines.SetLinesForContent(f.Content())
		}
		at := func(line, column int) token.Position {
			return f.ToPosition(f.AST.FileStart + token.Pos(lines.Offset(lines.LineStart(line))+max(column-1, 0)))
		}
		if counted {
			*p = at(min(p.Line, lines.LineCount()), p.Column)
			return true
		}
		for line := 1; line <= lines.LineCount(); line++ {
			if start := at(line, 1); start.Filename == p.Filename && start.Line == p.Line {
				*p = at(line, p.Column)
				return true
			}
		}
		return false
	}
	for i := range failures {
		at := &failures[i].Position
		if failures[i].Node == nil && at.File == "" && complete(&at.Start) {
			at.File = f.Name
			complete(&at.End)
		}
	}
}

// goFilePosition mirrors golangci-lint's choice of file name: the position
// adjusted by //line directives, unless that is no Go file.
func goFilePosition(pass *analysis.Pass, p token.Pos) (token.Position, bool) {
	pos := pass.Fset.PositionFor(p, true)
	if filepath.Ext(pos.Filename) != ".go" {
		pos = pass.Fset.PositionFor(p, false)
	}
	return pos, filepath.Ext(pos.Filename) == ".go"
}

// reviveLocator turns failure positions, in the files revive parsed from
// disk, into positions of the pass. The files are the same, except when a
// //line directive above the package clause names another Go file: revive read
// that one, so positions go by line there.
type reviveLocator struct {
	pass    *analysis.Pass
	sources map[string]*token.File       // see cgoSources
	files   map[string]*token.File       // by the name of the file parsed
	lines   map[string]map[int]token.Pos // file name -> original line -> position
}

// parsed finds the file of a name that has the text revive read.
func (l *reviveLocator) parsed(name string) *token.File {
	if l.files == nil {
		l.files = map[string]*token.File{}
		maps.Copy(l.files, l.sources)
		for _, f := range l.pass.Files {
			if tf := l.pass.Fset.File(f.Pos()); tf != nil {
				l.files[tf.Name()] = tf
			}
		}
	}
	return l.files[name]
}

func (l *reviveLocator) fileLines(name string) map[int]token.Pos {
	if m, ok := l.lines[name]; ok {
		return m
	}
	m := map[int]token.Pos{}
	for _, f := range l.pass.Files {
		tf := l.pass.Fset.File(f.Pos())
		if tf == nil {
			continue
		}
		if p, ok := goFilePosition(l.pass, f.Pos()); !ok || p.Filename != name {
			continue
		}
		for i := 1; i <= tf.LineCount(); i++ {
			start := tf.LineStart(i)
			adj := l.pass.Fset.PositionFor(start, true)
			if adj.Filename != name {
				continue
			}
			if _, dup := m[adj.Line]; !dup {
				// A column directive shifts the start of the line.
				m[adj.Line] = start - token.Pos(adj.Column-1)
			}
		}
		break
	}
	if l.lines == nil {
		l.lines = map[string]map[int]token.Pos{}
	}
	l.lines[name] = m
	return m
}

func (l *reviveLocator) at(file string, p token.Position) token.Pos {
	if p.Filename == "" || p.Line <= 0 {
		return token.NoPos
	}
	// A //line directive can give the position the name of any file.
	if f := l.parsed(file); f != nil {
		return f.Pos(p.Offset)
	}
	start, ok := l.fileLines(p.Filename)[p.Line]
	if !ok {
		return token.NoPos
	}
	return start + token.Pos(max(p.Column-1, 0))
}

func (l *reviveLocator) locate(fp lint.FailurePosition) (pos, end token.Pos) {
	pos = l.at(fp.File, fp.Start)
	if e := l.at(fp.File, fp.End); e.IsValid() && e >= pos {
		end = e
	}
	return pos, end
}

// migrateRevive turns golangci-lint's revive settings into checks. As in
// golangci-lint, any setting at all makes the configured rules the only
// ones that run, besides the defaults or all rules when asked for.
func migrateRevive(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	var all, defaults bool
	var confidence float64
	var severity string
	var rules, directives []any
	var ignored int
	for _, err := range []error{
		take(s, "enable-all-rules", boolOpt, &all),
		take(s, "enable-default-rules", boolOpt, &defaults),
		take(s, "confidence", floatOpt, &confidence),
		take(s, "severity", stringOpt, &severity),
		take(s, "rules", listOpt, &rules),
		take(s, "directives", listOpt, &directives),
		// Exit codes and file handles have no meaning for golyze.
		take(s, "error-code", intOpt, &ignored),
		take(s, "warning-code", intOpt, &ignored),
		take(s, "max-open-files", intOpt, &ignored),
	} {
		if err != nil {
			return nil, fmt.Errorf("revive: %w", err)
		}
	}
	if err := ignoreRest(l, s); err != nil {
		return nil, err
	}
	if all && defaults {
		return nil, fmt.Errorf("revive: enable-all-rules and enable-default-rules must not be combined")
	}
	out := map[string]map[string]any{}
	for _, c := range l.Checks {
		if slices.Contains(reviveDirectives, c.Name) {
			continue
		}
		if all || (defaults || (len(rules) == 0 && confidence == 0 && severity == "" && len(directives) == 0)) && c.Default {
			out[c.Name] = map[string]any{}
		}
	}
	for i, r := range rules {
		m, err := mapOpt(r)
		if err != nil {
			return nil, fmt.Errorf("revive: rules[%d]: %w", i, err)
		}
		name, err := stringOpt(m["name"])
		if err != nil {
			return nil, fmt.Errorf("revive: rules[%d]: name: %w", i, err)
		}
		if name == "imports-blacklist" {
			name = "imports-blocklist"
		}
		c := findCheck(l, name)
		if c == nil || slices.Contains(reviveDirectives, name) {
			return nil, fmt.Errorf("revive: rules[%d]: unknown rule %q", i, name)
		}
		opts := map[string]any{}
		for k, v := range m {
			switch k {
			case "name":
			case "disabled":
				off, err := boolOpt(v)
				if err != nil {
					return nil, fmt.Errorf("revive: rule %s: disabled: %w", name, err)
				}
				if off {
					delete(out, name)
					opts = nil
				}
			case "arguments", "severity", "exclude":
				if opts != nil {
					opts[k] = v
				}
			default:
				if err := ignore(l, s, "rules."+name+".", k); err != nil {
					return nil, err
				}
			}
		}
		if opts != nil {
			out[name] = opts
		}
	}
	for _, o := range out {
		if confidence != 0 {
			o["confidence"] = confidence
		}
		if _, ok := o["severity"]; !ok && severity != "" {
			o["severity"] = severity
		}
	}
	for i, d := range directives {
		m, err := mapOpt(d)
		if err != nil {
			return nil, fmt.Errorf("revive: directives[%d]: %w", i, err)
		}
		name, err := stringOpt(m["name"])
		if err != nil || !slices.Contains(reviveDirectives, name) {
			return nil, fmt.Errorf("revive: directives[%d]: unknown directive %v", i, m["name"])
		}
		for k := range m {
			// Not ignore: a key in another case passed here before.
			if k != "name" && k != "severity" && k == strings.ToLower(k) {
				s["directives."+name+"."+k] = unread{}
			}
		}
		opts := map[string]any{}
		if v, ok := m["severity"]; ok {
			opts["severity"] = v
		} else if severity != "" {
			opts["severity"] = severity
		}
		out[name] = opts
	}
	return out, nil
}
