package linters

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Masterminds/semver/v3"
	"github.com/ryancurrah/gomodguard/v2"
	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
)

func init() { register(gomodguardv2Linter()) }

var gomodguardv2Config gomodguard.Configuration

// gomodguardv2Processors holds the processors of each go.mod, built on first
// use.
var gomodguardv2Processors sync.Map // go.mod path -> func() []*gomodguard.Processor

var gomodguardv2Analyzer = &analysis.Analyzer{
	Name: "gomodguard_v2",
	Doc: "Allow and blocklist linter for direct Go module dependencies. " +
		"This is different from depguard where there are different block " +
		"types for example version constraints and module recommendations.",
	Run: func(pass *analysis.Pass) (any, error) {
		c := &gomodguardv2Config
		if len(c.Allowed) == 0 && len(c.Blocked) == 0 && !c.LocalReplaceDirectives {
			return nil, nil
		}
		goMod := goModOf(pass)
		if goMod == "" {
			return nil, nil
		}
		load, _ := gomodguardv2Processors.LoadOrStore(goMod, sync.OnceValue(func() []*gomodguard.Processor {
			data, err := readGoModFile(goMod)
			if err != nil {
				return nil
			}
			file, err := parseGoModForGuard(goMod, data)
			if err != nil || file.Module == nil {
				return nil
			}
			blockReplacementsWithoutModule(file)
			var out []*gomodguard.Processor
			for _, layer := range gomodguardv2Layers(file) {
				p := &gomodguard.Processor{Config: c, Modfile: layer}
				p.SetBlockedModules()
				out = append(out, p)
			}
			return out
		}))
		processors := load.(func() []*gomodguard.Processor)()
		if len(processors) == 0 {
			return nil, nil
		}
		pass = onDisk(pass)
		names := gomodguardFiles(pass)
		type at struct {
			file   string
			offset int
		}
		reported := map[at]bool{}
		for _, p := range processors {
			var found []at
			for _, i := range p.ProcessFiles(names) {
				where := at{i.Position.Filename, i.Position.Offset}
				if where.file == "" || reported[where] {
					continue
				}
				found = append(found, where)
				pass.Report(analysis.Diagnostic{Pos: position(pass, where.file, where.offset), Message: i.Reason})
			}
			for _, where := range found {
				reported[where] = true
			}
		}
		return nil, nil
	},
}

// parseGoModForGuard parses a go.mod and makes its local replacements
// absolute: gomodguard looks for a relative one from the working directory, not
// from the go.mod.
func parseGoModForGuard(goMod string, data []byte) (*modfile.File, error) {
	file, err := modfile.Parse(goMod, data, nil)
	if err != nil {
		return nil, err
	}
	for _, r := range file.Replace {
		if r.New.Version == "" && !filepath.IsAbs(r.New.Path) {
			r.New.Path = filepath.Join(filepath.Dir(goMod), r.New.Path)
		}
	}
	return file, nil
}

// blockReplacementsWithoutModule points a replacement by a directory whose
// go.mod has no module line at a path without a go.mod, which gomodguard
// blocks as any override: it panics on reading such a go.mod.
func blockReplacementsWithoutModule(file *modfile.File) {
	for _, r := range file.Replace {
		if r.New.Version != "" {
			continue
		}
		goMod := filepath.Join(r.New.Path, "go.mod")
		data, err := readGoModFile(goMod)
		if err != nil {
			continue
		}
		// Parse, as gomodguard does: modfile.ModulePath disagrees with it on
		// some files.
		if f, err := modfile.Parse(goMod, data, nil); err == nil && f.Module == nil {
			r.New.Path = goMod
		}
	}
}

// gomodguardv2Layers splits a go.mod so that no module of a part is below
// another, the deepest part first. An import can be in two blocked modules,
// such as a module and one nested in it, and gomodguard picks one of them at
// random; asked in this order, the nearest one always reports.
func gomodguardv2Layers(file *modfile.File) []*modfile.File {
	var paths []string
	for _, r := range file.Require {
		paths = append(paths, r.Mod.Path)
	}
	for _, r := range file.Replace {
		paths = append(paths, r.Old.Path)
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	depth := func(path string) int {
		n := 0
		for _, p := range paths {
			if strings.HasPrefix(path, p+"/") {
				n++
			}
		}
		return n
	}
	parts := map[int]*modfile.File{}
	part := func(path string) *modfile.File {
		d := depth(path)
		if parts[d] == nil {
			parts[d] = &modfile.File{Module: file.Module}
		}
		return parts[d]
	}
	for _, r := range file.Require {
		p := part(r.Mod.Path)
		p.Require = append(p.Require, r)
	}
	for _, r := range file.Replace {
		p := part(r.Old.Path)
		p.Replace = append(p.Replace, r)
	}
	var out []*modfile.File
	for _, d := range slices.SortedFunc(maps.Keys(parts), func(a, b int) int { return cmp.Compare(b, a) }) {
		out = append(out, parts[d])
	}
	return out
}

// gomodguardv2Reads lists the go.mod files of the directories that go.mod
// replaces modules with: gomodguard allows a replacement by a directory whose
// go.mod declares the replaced module.
func gomodguardv2Reads(dir string, options map[string]any) []Read {
	if on, _ := options["local-replace-directives"].(bool); !on {
		return nil
	}
	root := load.ModuleRoot(dir)
	if root == "" {
		return nil
	}
	goMod := filepath.Join(root, "go.mod")
	data, err := readGoModFile(goMod)
	if err != nil {
		return nil
	}
	file, err := parseGoModForGuard(goMod, data)
	if err != nil {
		return nil
	}
	var out []Read
	for _, r := range file.Replace {
		if r.New.Version == "" {
			out = append(out, Read{Path: filepath.Join(r.New.Path, "go.mod")})
		}
	}
	return out
}

func gomodguardv2Linter() *Linter {
	l := &Linter{Name: "gomodguard_v2", Reporter: true}
	l.Checks = []*Check{{
		Name: "blocked-import", Analyzer: gomodguardv2Analyzer, Default: true,
		Doc:   "Report imports of modules that are blocked or not allowed.",
		Reads: gomodguardv2Reads,
	}}
	l.Declare = sameOptions(l, func() []Option {
		c := &gomodguardv2Config
		return []Option{
			parsedOption("allowed", ListType, []any{}, &c.Allowed, gomodguardv2Allowed),
			parsedOption("blocked", ListType, []any{}, &c.Blocked, gomodguardv2Blocked),
			option("local-replace-directives", &c.LocalReplaceDirectives),
		}
	})
	l.Forget = gomodguardv2Processors.Clear
	return l
}

// gomodguardv2Entry is what an item of `allowed` and of `blocked` has in
// common.
type gomodguardv2Entry struct {
	module, matchType string
	version           *semver.Constraints
}

// gomodguardv2Item reads an item of a list; rest takes the keys of its own.
func gomodguardv2Item(v any, rest map[string]any) (e gomodguardv2Entry, err error) {
	m, err := mapOpt(v)
	if err != nil {
		return e, err
	}
	var version string
	keys := map[string]any{"module": &e.module, "match-type": &e.matchType, "version": &version}
	maps.Copy(keys, rest)
	if err := setOptions("module "+fmt.Sprint(m["module"]), m, keys); err != nil {
		return e, err
	}
	if version != "" {
		if e.version, err = semver.NewConstraint(version); err != nil {
			return e, fmt.Errorf("module %s: invalid version constraint %q: %w", e.module, version, err)
		}
	}
	return e, nil
}

func gomodguardv2Allowed(v any) (gomodguard.Allowed, error) {
	list, err := listOpt(v)
	if err != nil {
		return nil, err
	}
	var out gomodguard.Allowed
	for _, item := range list {
		e, err := gomodguardv2Item(item, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, gomodguard.AllowedModule{Module: e.module, MatchType: gomodguard.MatchType(e.matchType), Version: e.version})
	}
	// Compiles the patterns, and refuses an unknown match-type.
	return out, (&gomodguard.Configuration{Allowed: out}).InitMatchers()
}

func gomodguardv2Blocked(v any) (gomodguard.Blocked, error) {
	list, err := listOpt(v)
	if err != nil {
		return nil, err
	}
	var out gomodguard.Blocked
	for _, item := range list {
		var b gomodguard.BlockedModule
		e, err := gomodguardv2Item(item, map[string]any{"recommendations": &b.Recommendations, "reason": &b.Reason})
		if err != nil {
			return nil, err
		}
		b.Module, b.MatchType, b.Version = e.module, gomodguard.MatchType(e.matchType), e.version
		out = append(out, b)
	}
	return out, (&gomodguard.Configuration{Blocked: out}).InitMatchers()
}
