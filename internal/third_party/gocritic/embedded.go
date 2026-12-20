// Package gocritic is a copy of go-critic's embedded ruleguard checkers
// (github.com/go-critic/go-critic/checkers, v0.15.0, MIT, see LICENSE);
// see README.md for the changes, marked golyze:.
package gocritic

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"go/token"
	"go/types"
	"maps"
	"os"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/go-critic/go-critic/checkers/rulesdata"
	"github.com/go-critic/go-critic/linter"

	"github.com/quasilyte/go-ruleguard/ruleguard"
	"golang.org/x/tools/go/gcexportdata"
)

// cachedEngine holds a pre-initialized ruleguard engine for a specific rule group.
// The engine is created once and reused for all checker instances.
type cachedEngine struct {
	engine *ruleguard.Engine
	once   sync.Once
	err    error

	// Configuration needed to create the engine
	fset      *token.FileSet
	groupName string

	// golyze: the runners' states, for the engine.
	states sync.Pool
	debug  bool
}

func (ce *cachedEngine) get() (*ruleguard.Engine, error) {
	ce.once.Do(func() {
		parseContext := &ruleguard.LoadContext{
			Fset: ce.fset,
			GroupFilter: func(gr *ruleguard.GoRuleGroup) bool {
				return gr.Name == ce.groupName
			},
			DebugImports: ce.debug,
			DebugPrint: func(s string) {
				fmt.Println("debug:", s)
			},
		}
		// golyze: the build context and the imported packages are shared by
		// all groups, so that each does not type-check them from source.
		var sh sharedState
		if sh, ce.err = shared(); ce.err != nil {
			return
		}
		engine := ruleguard.NewEngine()
		engine.BuildContext = sh.buildContext
		maps.Copy(pkgCache(engine), sh.imported)
		ce.err = engine.LoadFromIR(parseContext, "rules/rules.go", rulesdata.PrecompiledRules)
		if ce.err == nil {
			ce.engine = engine
			ce.states.New = func() any { return ruleguard.NewRunnerState(engine) } // golyze:
		}
	})
	return ce.engine, ce.err
}

func InitEmbeddedRules() error {
	fset := token.NewFileSet()

	ruleguardDebug := os.Getenv("GOCRITIC_RULEGUARD_DEBUG") != ""

	// golyze: the groups come from the precompiled rules themselves, as the
	// engine of all rules would give them, so that registering the
	// checkers loads no rules and imports no package.
	var groups []ruleguard.GoRuleGroup
	for _, g := range rulesdata.PrecompiledRules.RuleGroups {
		groups = append(groups, ruleguard.GoRuleGroup{
			Line:       g.Line,
			Filename:   "rules/rules.go",
			Name:       g.Name,
			DocSummary: g.DocSummary,
			DocBefore:  g.DocBefore,
			DocAfter:   g.DocAfter,
			DocNote:    g.DocNote,
			DocTags:    g.DocTags,
		})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })

	// For every rules group we create a cached engine holder.
	// The engine will be created lazily on first use and then reused.
	for i := range groups {
		g := groups[i]
		info := &linter.CheckerInfo{
			Name:    g.Name,
			Summary: g.DocSummary,
			Before:  g.DocBefore,
			After:   g.DocAfter,
			Note:    g.DocNote,
			Tags:    g.DocTags,

			EmbeddedRuleguard: true,
		}

		// Create a cached engine for this rule group
		cache := &cachedEngine{
			fset:      fset,
			groupName: g.Name,
			debug:     ruleguardDebug,
		}
		cached = append(cached, cache) // golyze:

		collection.AddChecker(info, func(ctx *linter.CheckerContext) (linter.FileWalker, error) {
			engine, err := cache.get()
			if err != nil {
				return nil, err
			}
			c := &embeddedRuleguardChecker{
				ctx:    ctx,
				engine: engine,
				states: &cache.states,
			}
			return c, nil
		})
	}

	return nil
}

type embeddedRuleguardChecker struct {
	ctx    *linter.CheckerContext
	engine *ruleguard.Engine
	states *sync.Pool // golyze:
}

func (c *embeddedRuleguardChecker) WalkFile(f *ast.File) {
	// golyze: the runner's state is reused, as ruleguard documents, where
	// upstream allocated one for every file (several MB of matcher state).
	state := c.states.Get().(*ruleguard.RunnerState)
	defer c.states.Put(state)
	runRuleguardEngine(c.ctx, f, c.engine, &ruleguard.RunContext{
		Pkg:         c.ctx.Pkg,
		Types:       c.ctx.TypesInfo,
		Sizes:       c.ctx.SizesInfo,
		GoVersion:   ruleguard.GoVersion(c.ctx.GoVersion),
		Fset:        c.ctx.FileSet,
		TruncateLen: 100,
		State:       state,
	})
}

func runRuleguardEngine(ctx *linter.CheckerContext, f *ast.File, e *ruleguard.Engine, runCtx *ruleguard.RunContext) {
	type ruleguardReport struct {
		pos     token.Pos
		message string
		fix     linter.QuickFix
	}
	var reports []ruleguardReport

	runCtx.Report = func(data *ruleguard.ReportData) {
		// TODO(quasilyte): investigate whether we should add a rule name as
		// a message prefix here.
		r := ruleguardReport{
			pos:     data.Node.Pos(),
			message: data.Message,
		}
		fix := data.Suggestion
		if fix != nil {
			r.fix = linter.QuickFix{
				From:        fix.From,
				To:          fix.To,
				Replacement: fix.Replacement,
			}
		}
		reports = append(reports, r)
	}

	if err := e.Run(runCtx, f); err != nil {
		// Normally this should never happen, but since
		// we don't have a better mechanism to report errors,
		// emit a warning.
		ctx.Warn(f, "execution error: %v", err)
	}

	sort.Slice(reports, func(i, j int) bool {
		return reports[i].message < reports[j].message
	})
	for _, report := range reports {
		if report.fix.Replacement != nil {
			ctx.WarnFixableWithPos(report.pos, report.fix, "%s", report.message)
		} else {
			ctx.WarnWithPos(report.pos, "%s", report.message)
		}
	}
}

// stdExport returns the export data of a standard library package for
// the toolchain of the run, or nil; see SetStdExport. golyze: new.
var stdExport atomic.Pointer[func(path string) []byte]

// SetStdExport gives the engines the export data of the standard library,
// read once, when the first checker runs. golyze: new.
func SetStdExport(f func(path string) []byte) { stdExport.Store(&f) }

// stdPreload names the packages the rules import while they load: with
// their export data the engines need not type-check them, and their
// dependencies, from GOROOT's source (150ms for fmt). Their types serve
// only interface lookups whose methods use predeclared types, which are
// the same whichever way the package was read. golyze: new.
var stdPreload = []string{"io", "fmt"}

// shared is the build context of every group's engine and the packages
// it starts from: those of stdPreload read from SetStdExport's data, or, without
// their export data, those that loading all rules imports from source,
// as upstream's engine of all rules did. golyze: new.
var shared = sync.OnceValues(func() (sharedState, error) {
	e := ruleguard.NewEngine()
	e.InferBuildContext()
	if imported := readStd(); imported != nil {
		return sharedState{e.BuildContext, imported}, nil
	}
	ctx := &ruleguard.LoadContext{Fset: token.NewFileSet()}
	if err := e.LoadFromIR(ctx, "rules/rules.go", rulesdata.PrecompiledRules); err != nil {
		return sharedState{}, fmt.Errorf("load embedded ruleguard rules: %w", err)
	}
	return sharedState{e.BuildContext, pkgCache(e)}, nil
})

type sharedState struct {
	buildContext *build.Context
	imported     map[string]*types.Package
}

// readStd reads the packages of stdPreload from their export data, in order, so a
// later one shares the earlier ones it imports; nil when one is missing.
func readStd() map[string]*types.Package {
	get := stdExport.Load()
	if get == nil {
		return nil
	}
	fset := token.NewFileSet()
	imports := map[string]*types.Package{}
	out := map[string]*types.Package{}
	for _, path := range stdPreload {
		data := (*get)(path)
		if data == nil {
			return nil
		}
		pkg, err := gcexportdata.Read(bytes.NewReader(data), fset, imports, path)
		if err != nil {
			return nil
		}
		out[path] = pkg
	}
	return out
}

// cached holds the engine of every group, for the tests. golyze: new.
var cached []*cachedEngine

// collection is go-critic's: the checkers' documentation links point to it.
var collection = &linter.CheckerCollection{
	URL: "https://github.com/go-critic/go-critic/checkers",
}

// pkgCacheField is the path to ruleguard's cache of imported packages,
// which an engine's importer reads before importing from source.
var pkgCacheField = func() []int {
	e := reflect.TypeFor[ruleguard.Engine]()
	impl, ok := e.FieldByName("impl")
	if ok {
		if state, ok := impl.Type.Elem().FieldByName("state"); ok {
			if cache, ok := state.Type.Elem().FieldByName("pkgCache"); ok && cache.Type == reflect.TypeFor[map[string]*types.Package]() {
				return []int{impl.Index[0], state.Index[0], cache.Index[0]}
			}
		}
	}
	panic("gocritic: ruleguard.Engine has no impl.state.pkgCache map; update pkgCache for this version of go-ruleguard")
}()

// pkgCache returns the map of e's cache of imported packages. golyze: new.
func pkgCache(e *ruleguard.Engine) map[string]*types.Package {
	v := reflect.ValueOf(e).Elem().Field(pkgCacheField[0]).Elem().Field(pkgCacheField[1]).Elem().Field(pkgCacheField[2])
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem().Interface().(map[string]*types.Package)
}
