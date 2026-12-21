package linters

import (
	"fmt"
	"go/build"
	"go/token"
	"go/types"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	hcversion "github.com/hashicorp/go-version"
	reviveConfig "github.com/mgechev/revive/config"
	"github.com/mgechev/revive/lint"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register(reviveLinter())
	lint.NewImporter = func() types.Importer { return reviveImporter{} }
}

// reviveStd holds the standard library packages golyze type-checked, by
// path, for revive's own type check of a package.
var reviveStd sync.Map

// reviveImporter answers revive's type check as importer.Default does,
// which finds only the standard library: it returns golyze's packages for
// those and fails for the rest, so the rules see the same partial types,
// without importer.Default's `go list -export` per import and package.
type reviveImporter struct{}

func (reviveImporter) Import(path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if p, ok := reviveStd.Load(path); ok {
		return p.(*types.Package), nil
	}
	return nil, fmt.Errorf("can't find import: %q", path)
}

var reviveGOROOT = sync.OnceValue(func() string {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return build.Default.GOROOT
	}
	return strings.TrimSpace(string(out))
})

var reviveIsStd sync.Map // path -> bool

func reviveStandard(path string) bool {
	if v, ok := reviveIsStd.Load(path); ok {
		return v.(bool)
	}
	first, _, _ := strings.Cut(path, "/")
	std := !strings.Contains(first, ".")
	if std {
		fi, err := os.Stat(filepath.Join(reviveGOROOT(), "src", filepath.FromSlash(path)))
		std = err == nil && fi.IsDir()
	}
	reviveIsStd.Store(path, std)
	return std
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

	l := &Linter{Name: "revive", Recommended: false, Reporter: true}
	for _, e := range entries {
		reviveOpts[e.name] = &reviveSettings{confidence: reviveConfig.DefaultConfidence}
		l.Checks = append(l.Checks, &Check{
			Name:     e.name,
			Analyzer: reviveAnalyzer(e.name),
			Default:  e.def,
			Doc:      "revive rule " + e.name,
		})
	}
	l.Configure = func(opts map[string]map[string]any) error {
		reviveConfigMu.Lock()
		clear(reviveConfigured)
		reviveConfigMu.Unlock()
		for name, o := range opts {
			s := reviveOpts[name]
			if s == nil {
				return fmt.Errorf("revive/%s: unknown rule", name)
			}
			dst := map[string]any{"severity": &s.severity}
			if !slices.Contains(reviveDirectives, name) {
				dst["arguments"] = &s.arguments
				dst["exclude"] = &s.exclude
				dst["confidence"] = &s.confidence
			}
			if err := setReviveOptions("revive/"+name, o, dst); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

// setReviveOptions is setOptions plus the list-of-anything option
// `arguments`, whose elements revive's rules type-assert as TOML decodes
// them (int64, float64, string, []any, map[string]any).
func setReviveOptions(id string, opts map[string]any, dst map[string]any) error {
	if v, ok := opts["arguments"]; ok {
		p, ok := dst["arguments"].(*[]any)
		if !ok {
			return unknownOption("arguments", "%s: unknown option %q", id, "arguments")
		}
		list, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: option %q: want a list", id, "arguments")
		}
		*p = make([]any, len(list))
		for i, e := range list {
			(*p)[i] = tomlValue(e)
		}
		rest := make(map[string]any, len(opts))
		for k, v := range opts {
			if k != "arguments" {
				rest[k] = v
			}
		}
		delete(dst, "arguments")
		opts = rest
	}
	return setOptions(id, opts, dst)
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
	err      error
}

var reviveRuns sync.Map // *types.Package -> *reviveRunner

func reviveAnalyzer(name string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: name,
		Doc:  "revive rule " + name,
		Run: func(pass *analysis.Pass) (any, error) {
			r, _ := reviveRuns.LoadOrStore(pass.Pkg, &reviveRunner{have: map[string]bool{}, failures: map[string][]lint.Failure{}})
			failures, err := r.(*reviveRunner).get(pass, name)
			if err != nil {
				return nil, err
			}
			min := reviveOpts[name].confidence
			loc := &reviveLocator{pass: pass}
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

func (r *reviveRunner) get(pass *analysis.Pass, name string) ([]lint.Failure, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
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
		if err := r.run(pass, batch); err != nil {
			r.err = err
			return nil, err
		}
	}
	return r.failures[name], nil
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
	}
	var ruleNames []string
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
		conf.Rules[n] = rc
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

	for _, imp := range pass.Pkg.Imports() {
		if reviveStandard(imp.Path()) {
			reviveStd.Store(imp.Path(), imp)
		}
	}
	var files []string
	for _, f := range pass.Files {
		if p, ok := goFilePosition(pass, f.Pos()); ok {
			files = append(files, p.Filename)
		}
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
				return nil, err
			}
			reviveConfigured[n] = rules
		}
		out = append(out, rules...)
	}
	return out, nil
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
// disk, into positions in the files golyze parsed. The two differ for cgo
// files, which golyze parses after cgo rewrote them: their lines map back
// to the original file through //line directives, and byte offsets do not
// match at all, so positions go by line.
type reviveLocator struct {
	pass  *analysis.Pass
	lines map[string]map[int]token.Pos // file name -> original line -> position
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

func (l *reviveLocator) at(p token.Position) token.Pos {
	if p.Filename == "" || p.Line <= 0 {
		return token.NoPos
	}
	start, ok := l.fileLines(p.Filename)[p.Line]
	if !ok {
		return token.NoPos
	}
	return start + token.Pos(max(p.Column-1, 0))
}

func (l *reviveLocator) locate(fp lint.FailurePosition) (pos, end token.Pos) {
	pos = l.at(fp.Start)
	if e := l.at(fp.End); e.IsValid() && e >= pos {
		end = e
	}
	return pos, end
}

// migrateRevive turns golangci-lint's revive settings into checks. As in
// golangci-lint, any setting at all makes the configured rules the only
// ones that run, besides the defaults or all rules when asked for.
func migrateRevive(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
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
		take(s, "rules", anyList, &rules),
		take(s, "directives", anyList, &directives),
		// Exit codes and file handles have no meaning for golyze.
		take(s, "error-code", intOpt, &ignored),
		take(s, "warning-code", intOpt, &ignored),
		take(s, "max-open-files", intOpt, &ignored),
	} {
		if err != nil {
			return nil, fmt.Errorf("revive: %w", err)
		}
	}
	if len(s) > 0 {
		return nil, fmt.Errorf("revive: unknown settings %v", slices.Sorted(maps.Keys(s)))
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
				return nil, fmt.Errorf("revive: rule %s: unknown setting %q", name, k)
			}
			if opts == nil {
				break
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

func anyList(v any) ([]any, error) {
	l, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("want a list")
	}
	return l, nil
}
