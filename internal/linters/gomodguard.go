package linters

import (
	"fmt"
	"os"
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
			data, err := os.ReadFile(goMod)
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
		for _, i := range processor.ProcessFiles(names) {
			if i.Position.Filename == "" {
				continue
			}
			pass.Report(analysis.Diagnostic{Pos: position(pass, i.Position.Filename, i.Position.Offset), Message: i.Reason})
		}
		return nil, nil
	},
}

func gomodguardLinter() *Linter {
	l := &Linter{Name: "gomodguard", Reporter: true}
	l.Checks = []*Check{{
		Name: "blocked-import", Analyzer: gomodguardAnalyzer, Default: true,
		Doc: "Report imports of modules that are blocked or not allowed.",
	}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			id := "gomodguard/" + name
			var allowed, blocked map[string]any
			if err := setOptions(id, o, map[string]any{"allowed": &allowed, "blocked": &blocked}); err != nil {
				return err
			}
			var c gomodguard.Configuration
			if err := setOptions(id+" allowed", allowed, map[string]any{
				"modules": &c.Allowed.Modules, "domains": &c.Allowed.Domains,
			}); err != nil {
				return err
			}
			var modules, versions []any
			rest := map[string]any{}
			for k, v := range blocked {
				switch k {
				case "modules", "versions":
					list, ok := v.([]any)
					if !ok {
						return fmt.Errorf("%s blocked: option %q: want a list", id, k)
					}
					if k == "modules" {
						modules = list
					} else {
						versions = list
					}
				default:
					rest[k] = v
				}
			}
			if err := setOptions(id+" blocked", rest, map[string]any{"local-replace-directives": &c.Blocked.LocalReplaceDirectives}); err != nil {
				return err
			}
			for _, m := range modules {
				entry, err := gomodguardEntry(id+" blocked modules", m)
				if err != nil {
					return err
				}
				for module, v := range entry {
					var b gomodguard.BlockedModule
					if err := setOptions(id+" blocked module "+module, v, map[string]any{"recommendations": &b.Recommendations, "reason": &b.Reason}); err != nil {
						return err
					}
					c.Blocked.Modules = append(c.Blocked.Modules, map[string]gomodguard.BlockedModule{module: b})
				}
			}
			for _, m := range versions {
				entry, err := gomodguardEntry(id+" blocked versions", m)
				if err != nil {
					return err
				}
				for module, v := range entry {
					var b gomodguard.BlockedVersion
					if err := setOptions(id+" blocked version "+module, v, map[string]any{"version": &b.Version, "reason": &b.Reason}); err != nil {
						return err
					}
					c.Blocked.Versions = append(c.Blocked.Versions, map[string]gomodguard.BlockedVersion{module: b})
				}
			}
			gomodguardConfig = c
		}
		return nil
	}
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
