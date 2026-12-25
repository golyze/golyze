package linters

import (
	"fmt"
	"maps"
	"path/filepath"
	"sync"

	"github.com/ryancurrah/gomodguard"
	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/analysis"
)

func init() { register(gomodguardLinter()) }

var gomodguardConfig gomodguard.Configuration

// gomodguardProcessors holds one processor per go.mod, built on first use.
var gomodguardProcessors sync.Map // go.mod path -> func() *gomodguard.Processor

var gomodguardAnalyzer = &analysis.Analyzer{
	Name: "gomodguard",
	Doc: "Allow and blocklist linter for direct Go module dependencies. " +
		"This is different from depguard where there are different block " +
		"types for example version constraints and module recommendations.",
	Run: func(pass *analysis.Pass) (any, error) {
		c := &gomodguardConfig
		// Nothing is blocked without an allowed list, a blocked list or the
		// local replace check.
		if len(c.Allowed.Modules) == 0 && len(c.Allowed.Domains) == 0 && len(c.Blocked.Modules) == 0 &&
			len(c.Blocked.Versions) == 0 && !c.Blocked.LocalReplaceDirectives {
			return nil, nil
		}
		goMod := goModOf(pass)
		if goMod == "" {
			return nil, nil
		}
		load, _ := gomodguardProcessors.LoadOrStore(goMod, sync.OnceValue(func() *gomodguard.Processor {
			data, err := readGoModFile(goMod)
			if err != nil {
				return nil
			}
			file, err := modfile.Parse(filepath.Base(goMod), data, nil)
			if err != nil || file.Module == nil {
				return nil
			}
			p := &gomodguard.Processor{Config: c, Modfile: file}
			p.SetBlockedModules()
			return p
		}))
		processor := load.(func() *gomodguard.Processor)()
		if processor == nil {
			return nil, nil
		}
		pass = onDisk(pass)
		for _, i := range processor.ProcessFiles(gomodguardFiles(pass)) {
			if i.Position.Filename == "" {
				continue
			}
			pass.Report(analysis.Diagnostic{Pos: position(pass, i.Position.Filename, i.Position.Offset), Message: i.Reason})
		}
		return nil, nil
	},
}

// gomodguardFiles names the Go files of the package for a gomodguard processor,
// which reads them itself.
func gomodguardFiles(pass *analysis.Pass) []string {
	var names []string
	for _, f := range pass.Files {
		pos := pass.Fset.PositionFor(f.Pos(), true)
		if filepath.Ext(pos.Filename) != ".go" {
			pos = pass.Fset.PositionFor(f.Pos(), false)
		}
		if filepath.Ext(pos.Filename) == ".go" {
			names = append(names, pos.Filename)
		}
	}
	return names
}

func gomodguardLinter() *Linter {
	l := &Linter{Name: "gomodguard", Reporter: true}
	l.Checks = []*Check{{
		Name: "blocked-import", Analyzer: gomodguardAnalyzer, Default: true,
		Doc: "Deprecated upstream in favor of gomodguard_v2/blocked-import. Report imports of modules that are blocked or not allowed.",
	}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			parsedOption("allowed", MapType, map[string]any{}, &gomodguardConfig.Allowed, gomodguardAllowed),
			parsedOption("blocked", MapType, map[string]any{}, &gomodguardConfig.Blocked, gomodguardBlocked),
		}
	})
	l.Forget = gomodguardProcessors.Clear
	return l
}

// gomodguardEntry reads one item of a blocked list: a map with one module
// name as key.
func gomodguardEntry(id string, v any) (map[string]map[string]any, error) {
	m, err := mapOpt(v)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", id, err)
	}
	out := map[string]map[string]any{}
	for module, fields := range m {
		f, err := mapOpt(fields)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", id, module, err)
		}
		out[module] = f
	}
	return out, nil
}

func gomodguardAllowed(v any) (gomodguard.Allowed, error) {
	var out gomodguard.Allowed
	m, err := mapOpt(v)
	if err != nil {
		return out, err
	}
	err = setOptions("allowed", m, map[string]any{"modules": &out.Modules, "domains": &out.Domains})
	return out, err
}

func gomodguardBlocked(v any) (gomodguard.Blocked, error) {
	var out gomodguard.Blocked
	m, err := mapOpt(v)
	if err != nil {
		return out, err
	}
	rest := maps.Clone(m)
	var modules, versions []any
	if err := take(rest, "modules", listOpt, &modules); err != nil {
		return out, err
	}
	if err := take(rest, "versions", listOpt, &versions); err != nil {
		return out, err
	}
	if err := setOptions("blocked", rest, map[string]any{"local-replace-directives": &out.LocalReplaceDirectives}); err != nil {
		return out, err
	}
	for _, e := range modules {
		entry, err := gomodguardEntry("blocked modules", e)
		if err != nil {
			return out, err
		}
		for module, fields := range entry {
			var b gomodguard.BlockedModule
			if err := setOptions("blocked module "+module, fields, map[string]any{"recommendations": &b.Recommendations, "reason": &b.Reason}); err != nil {
				return out, err
			}
			out.Modules = append(out.Modules, map[string]gomodguard.BlockedModule{module: b})
		}
	}
	for _, e := range versions {
		entry, err := gomodguardEntry("blocked versions", e)
		if err != nil {
			return out, err
		}
		for module, fields := range entry {
			var b gomodguard.BlockedVersion
			if err := setOptions("blocked version "+module, fields, map[string]any{"version": &b.Version, "reason": &b.Reason}); err != nil {
				return out, err
			}
			out.Versions = append(out.Versions, map[string]gomodguard.BlockedVersion{module: b})
		}
	}
	return out, nil
}

// take removes key from s and decodes it with dec.
func take[T any](s map[string]any, key string, dec func(any) (T, error), dst *T) error {
	v, ok := s[key]
	if !ok {
		return nil
	}
	delete(s, key)
	t, err := dec(v)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	*dst = t
	return nil
}
