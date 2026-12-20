package linters

import (
	"fmt"
	"go/types"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	_ "github.com/go-critic/go-critic/checkers"
	gocriticlinter "github.com/go-critic/go-critic/linter"
	"github.com/wadackel/golyze/internal/third_party/gocritic"
	"golang.org/x/tools/go/analysis"
)

func init() { register(gocriticLinter()) }

// embeddedGocritic lists the checkers go-critic builds from its embedded
// ruleguard rules. Loading those rules takes over 100 ms, so they are loaded
// on the first run of one of them, and the names, tags and summaries a
// registry needs are listed here; a test compares the list to the library.
var embeddedGocritic = []struct{ name, tags, summary string }{
	{"argOrder", "diagnostic", "Detects suspicious arguments order"},
	{"assignOp", "style", "Detects assignments that can be simplified by using assignment operators"},
	{"badCall", "diagnostic", "Detects suspicious function calls"},
	{"badLock", "diagnostic experimental", "Detects suspicious mutex lock/unlock operations"},
	{"badSorting", "diagnostic experimental", "Detects bad usage of sort package"},
	{"badSyncOnceFunc", "diagnostic experimental", "Detects bad usage of sync.OnceFunc"},
	{"deferUnlambda", "style experimental", "Detects deferred function literals that can be simplified"},
	{"dupArg", "diagnostic", "Detects suspicious duplicated arguments"},
	{"dynamicFmtString", "diagnostic experimental", "Detects suspicious formatting strings usage"},
	{"emptyDecl", "diagnostic experimental", "Detects suspicious empty declarations blocks"},
	{"emptyStringTest", "style experimental", "Detects empty string checks that can be written more idiomatically"},
	{"equalFold", "performance experimental", "Detects unoptimal strings/bytes case-insensitive comparison"},
	{"exposedSyncMutex", "style experimental", "Detects exposed methods from sync.Mutex and sync.RWMutex"},
	{"externalErrorReassign", "diagnostic experimental", "Detects suspicious reassignment of error from another package"},
	{"flagDeref", "diagnostic", "Detects immediate dereferencing of `flag` package pointers"},
	{"httpNoBody", "style experimental", "Detects nil usages in http.NewRequest calls, suggesting http.NoBody as an alternative"},
	{"indexAlloc", "performance", "Detects strings.Index calls that may cause unwanted allocs"},
	{"offBy1", "diagnostic", "Detects various off-by-one kind of errors"},
	{"preferDecodeRune", "performance experimental", "Detects expressions like []rune(s)[0] that may cause unwanted rune slice allocation"},
	{"preferFilepathJoin", "style experimental", "Detects concatenation with os.PathSeparator which can be replaced with filepath.Join"},
	{"preferFprint", "performance experimental", "Detects fmt.Sprint(f/ln) calls which can be replaced with fmt.Fprint(f/ln)"},
	{"preferStringWriter", "performance experimental", "Detects w.Write or io.WriteString calls which can be replaced with w.WriteString"},
	{"preferWriteByte", "performance experimental opinionated", "Detects WriteRune calls with rune literal argument that is single byte and reports to use WriteByte instead"},
	{"redundantSprint", "style experimental", "Detects redundant fmt.Sprint calls"},
	{"regexpMust", "style", "Detects `regexp.Compile*` that can be replaced with `regexp.MustCompile*`"},
	{"returnAfterHttpError", "diagnostic experimental", "Detects suspicious http.Error call without following return"},
	{"sliceClear", "performance experimental", "Detects slice clear loops, suggests an idiom that is recognized by the Go compiler"},
	{"sloppyLen", "diagnostic", "Detects usage of `len` when result is obvious or doesn't make sense"},
	{"sprintfQuotedString", "diagnostic experimental", "Detects manually quoted \"%s\" directives that can be replaced with %q or %#q"},
	{"stringConcatSimplify", "style experimental", "Detects string concat operations that can be simplified"},
	{"stringXbytes", "performance", "Detects redundant conversions between string and []byte"},
	{"stringsCompare", "style experimental", "Detects strings.Compare usage"},
	{"switchTrue", "style", "Detects switch-over-bool statements that use explicit `true` tag value"},
	{"syncMapLoadAndDelete", "diagnostic experimental", "Detects sync.Map load+delete operations that can be replaced with LoadAndDelete"},
	{"timeExprSimplify", "style experimental", "Detects manual conversion to milli- or microseconds"},
	{"uncheckedInlineErr", "diagnostic experimental", "Detects unchecked errors in if statements"},
	{"unslice", "style", "Detects slice expressions that can be simplified to sliced expression itself"},
	{"valSwap", "style", "Detects value swapping code that are not using parallel assignment"},
	{"wrapperFunc", "style", "Detects function calls that can be replaced with convenience wrappers"},
	{"yodaStyleExpr", "style experimental", "Detects Yoda style expressions and suggests to replace them"},
	{"zeroByteRepeat", "performance", "Detects bytes.Repeat with 0 value"},
}

var (
	gocriticInitOnce sync.Once
	gocriticInitErr  error
	gocriticSizes    = types.SizesFor("gc", runtime.GOARCH)
)

// SetStdExport gives gocritic's rules the export data of the standard
// library, so that loading them does not type-check it from source.
func SetStdExport(f func(path string) []byte) { gocritic.SetStdExport(f) }

func gocriticInit() error {
	gocriticInitOnce.Do(func() { gocriticInitErr = gocritic.InitEmbeddedRules() })
	return gocriticInitErr
}

// gocriticDefault is golangci-lint's choice of default checkers: those
// without the experimental, opinionated, performance and security tags.
func gocriticDefault(tags []string) bool {
	return !slices.ContainsFunc(tags, func(t string) bool {
		return t == gocriticlinter.ExperimentalTag || t == gocriticlinter.OpinionatedTag ||
			t == gocriticlinter.PerformanceTag || t == gocriticlinter.SecurityTag
	})
}

var goVersionTrim = regexp.MustCompile(`(\d\.\d+)(?:\.\d+|[a-z]+\d)`)

// trimGoVersion cuts a go.mod version such as 1.22.3 to 1.22, as
// golangci-lint hands it to gocritic and revive.
func trimGoVersion(v string) string {
	if m := goVersionTrim.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	return v
}

func passGoVersion(pass *analysis.Pass) string {
	if pass.Module == nil {
		return ""
	}
	return trimGoVersion(pass.Module.GoVersion)
}

func gocriticLinter() *Linter {
	type entry struct {
		name, summary string
		def           bool
	}
	var entries []entry
	for _, info := range gocriticlinter.GetCheckersInfo() {
		entries = append(entries, entry{info.Name, info.Summary, gocriticDefault(info.Tags)})
	}
	for _, e := range embeddedGocritic {
		entries = append(entries, entry{e.name, e.summary, gocriticDefault(strings.Fields(e.tags))})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	l := &Linter{Name: "gocritic", Recommended: false}
	for _, e := range entries {
		c := &Check{
			Name:     e.name,
			Analyzer: gocriticAnalyzer(e.name, e.summary),
			Default:  e.def,
			Doc:      e.summary,
		}
		if e.name == "ruleguard" {
			c.PathOptions = []string{"rules"}
		}
		l.Checks = append(l.Checks, c)
	}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if len(o) == 0 {
				continue
			}
			if err := gocriticInit(); err != nil {
				return err
			}
			if err := setGocriticParams(name, o); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

var gocriticInfos = sync.OnceValue(func() map[string]*gocriticlinter.CheckerInfo {
	m := map[string]*gocriticlinter.CheckerInfo{}
	for _, info := range gocriticlinter.GetCheckersInfo() {
		m[info.Name] = info
	}
	return m
})

// gocriticInfo looks a checker up after gocriticInit, so embedded checkers
// are registered.
func gocriticInfo(name string) *gocriticlinter.CheckerInfo { return gocriticInfos()[name] }

// setGocriticParams sets the parameters of one checker. Keys match the
// checker's parameter names without regard to case, as in golangci-lint.
func setGocriticParams(name string, opts map[string]any) error {
	info := gocriticInfo(name)
	if info == nil {
		return fmt.Errorf("gocritic/%s: unknown checker", name)
	}
	byLower := map[string]string{}
	for k := range info.Params {
		byLower[strings.ToLower(k)] = k
	}
	for k, v := range opts {
		param, ok := byLower[strings.ToLower(k)]
		if !ok {
			if len(info.Params) == 0 {
				return unknownOption(k, "gocritic/%s: unknown option %q: the checker has no options", name, k)
			}
			names := make([]string, 0, len(info.Params))
			for p := range info.Params {
				names = append(names, p)
			}
			sort.Strings(names)
			return unknownOption(k, "gocritic/%s: unknown option %q (have %s)", name, k, strings.Join(names, ", "))
		}
		p := info.Params[param]
		var dst any
		switch p.Value.(type) {
		case int:
			dst = new(int)
		case bool:
			dst = new(bool)
		case string:
			dst = new(string)
		default:
			return fmt.Errorf("gocritic/%s: option %q has unsupported type %T", name, k, p.Value)
		}
		if err := setOptions("gocritic/"+name, map[string]any{k: v}, map[string]any{k: dst}); err != nil {
			return err
		}
		switch d := dst.(type) {
		case *int:
			p.Value = *d
		case *bool:
			p.Value = *d
		case *string:
			p.Value = *d
		}
	}
	return nil
}

func gocriticAnalyzer(name, summary string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: name,
		Doc:  summary,
		Run: func(pass *analysis.Pass) (any, error) {
			if err := gocriticInit(); err != nil {
				return nil, fmt.Errorf("gocritic: %w", err)
			}
			info := gocriticInfo(name)
			if info == nil {
				return nil, fmt.Errorf("gocritic: checker %s is not registered", name)
			}
			ctx := gocriticlinter.NewContext(pass.Fset, gocriticSizes)
			ctx.SetGoVersion(passGoVersion(pass))
			c, err := gocriticlinter.NewChecker(ctx, info)
			if err != nil {
				return nil, err
			}
			ctx.SetPackageInfo(pass.TypesInfo, pass.Pkg)
			for _, f := range pass.Files {
				if name == "importShadow" {
					ctx.SetFileInfo(f.Name.Name, f)
				}
				for _, w := range c.Check(f) {
					pass.Report(analysis.Diagnostic{Pos: w.Pos, Message: w.Text})
				}
			}
			return nil, nil
		},
	}
}

func gocriticTags(name string) []string {
	if info := gocriticInfo(name); info != nil {
		return info.Tags
	}
	for _, e := range embeddedGocritic {
		if e.name == name {
			return strings.Fields(e.tags)
		}
	}
	return nil
}

// migrateGocritic turns golangci-lint's gocritic settings into checks: the
// default set (or all, or none), plus enabled tags and checks, minus
// disabled tags and checks, in that order.
func migrateGocritic(l *Linter, s map[string]any) (map[string]map[string]any, error) {
	s = maps.Clone(s)
	var all, none bool
	var enabledTags, disabledTags, enabledChecks, disabledChecks []string
	var perCheck map[string]any
	for _, err := range []error{
		take(s, "enable-all", boolOpt, &all),
		take(s, "disable-all", boolOpt, &none),
		take(s, "enabled-tags", stringList, &enabledTags),
		take(s, "disabled-tags", stringList, &disabledTags),
		take(s, "enabled-checks", stringList, &enabledChecks),
		take(s, "disabled-checks", stringList, &disabledChecks),
		take(s, "settings", mapOpt, &perCheck),
	} {
		if err != nil {
			return nil, fmt.Errorf("gocritic: %w", err)
		}
	}
	if len(s) > 0 {
		return nil, fmt.Errorf("gocritic: unknown settings %v", slices.Sorted(maps.Keys(s)))
	}
	if all && none {
		return nil, fmt.Errorf("gocritic: enable-all and disable-all must not be combined")
	}
	byName := map[string]*Check{}
	for _, c := range l.Checks {
		byName[c.Name] = c
	}
	on := map[string]bool{}
	for _, c := range l.Checks {
		on[c.Name] = (c.Default && !none) || all
	}
	withTags := func(tags []string, v bool) error {
		for _, t := range tags {
			found := false
			for _, c := range l.Checks {
				if slices.Contains(gocriticTags(c.Name), t) {
					on[c.Name], found = v, true
				}
			}
			if !found {
				return fmt.Errorf("gocritic: tag %q does not exist", t)
			}
		}
		return nil
	}
	withChecks := func(names []string, v bool) error {
		for _, n := range names {
			if byName[n] == nil {
				return fmt.Errorf("gocritic: check %q does not exist", n)
			}
			on[n] = v
		}
		return nil
	}
	for _, err := range []error{
		withTags(enabledTags, true), withChecks(enabledChecks, true),
		withTags(disabledTags, false), withChecks(disabledChecks, false),
	} {
		if err != nil {
			return nil, err
		}
	}
	out := map[string]map[string]any{}
	for name, v := range on {
		if v {
			out[name] = map[string]any{}
		}
	}
	for name, v := range perCheck {
		opts, err := mapOpt(v)
		if err != nil {
			return nil, fmt.Errorf("gocritic: settings.%s: %w", name, err)
		}
		var c *Check
		for _, cand := range l.Checks {
			if strings.EqualFold(cand.Name, name) {
				c = cand
			}
		}
		if c == nil {
			return nil, fmt.Errorf("gocritic: settings.%s: check does not exist", name)
		}
		if o, ok := out[c.Name]; ok {
			maps.Copy(o, opts)
		}
	}
	return out, nil
}
