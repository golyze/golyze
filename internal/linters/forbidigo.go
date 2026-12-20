package linters

import (
	"fmt"

	"github.com/ashanbrown/forbidigo/v2/forbidigo"
	"go.yaml.in/yaml/v3"
	"golang.org/x/tools/go/analysis"
)

func init() { register(forbidigoLinter()) }

// forbidigoPattern is a `forbid` entry; the yaml tags are the ones
// forbidigo parses its patterns with.
type forbidigoPattern struct {
	Pattern string `yaml:"p"`
	Package string `yaml:"pkg,omitempty"`
	Msg     string `yaml:"msg,omitempty"`
}

type forbidigoSettings struct {
	forbid               []forbidigoPattern
	excludeGodocExamples bool
	analyzeTypes         bool
}

func forbidigoLinter() *Linter {
	o := forbidigoSettings{excludeGodocExamples: true}
	a := &analysis.Analyzer{
		Name: "forbidigo",
		Doc:  "Forbids identifiers",
		Run: func(pass *analysis.Pass) (any, error) {
			var patterns []string
			for _, p := range o.forbid {
				buf, err := yaml.Marshal(p)
				if err != nil {
					return nil, err
				}
				patterns = append(patterns, string(buf))
			}
			linter, err := forbidigo.NewLinter(patterns,
				forbidigo.OptionExcludeGodocExamples(o.excludeGodocExamples),
				// Only //nolint suppresses, as in golangci-lint.
				forbidigo.OptionIgnorePermitDirectives(true),
				forbidigo.OptionAnalyzeTypes(o.analyzeTypes),
			)
			if err != nil {
				return nil, fmt.Errorf("failed to create linter forbidigo: %w", err)
			}
			cfg := forbidigo.RunConfig{Fset: pass.Fset}
			if o.analyzeTypes {
				cfg.TypesInfo = pass.TypesInfo
			}
			for _, file := range pass.Files {
				hints, err := linter.RunWithConfig(cfg, file)
				if err != nil {
					return nil, fmt.Errorf("forbidigo failed on file %q: %w", file.Name.String(), err)
				}
				for _, h := range hints {
					pass.Report(analysis.Diagnostic{Pos: h.Pos(), Message: h.Details()})
				}
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "forbidigo"}
	l.Checks = []*Check{{Name: "forbidden-identifier", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, c := range opts {
			id := "forbidigo/" + name
			var forbid any
			rest := map[string]any{}
			for k, v := range c {
				if k == "forbid" {
					forbid = v
				} else {
					rest[k] = v
				}
			}
			err := setOptions(id, rest, map[string]any{
				"exclude-godoc-examples": &o.excludeGodocExamples, "analyze-types": &o.analyzeTypes,
			})
			if err != nil {
				return err
			}
			if forbid == nil {
				continue
			}
			list, ok := forbid.([]any)
			if !ok {
				return fmt.Errorf("%s: option %q: want a list", id, "forbid")
			}
			o.forbid = nil
			for i, e := range list {
				p, err := forbidigoParsePattern(e)
				if err != nil {
					return fmt.Errorf("%s: option %q: entry %d: %w", id, "forbid", i, err)
				}
				o.forbid = append(o.forbid, p)
			}
		}
		return nil
	}
	return l
}

// forbidigoParsePattern reads a `forbid` entry: a pattern string, or a map
// with pattern, pkg and msg.
func forbidigoParsePattern(v any) (forbidigoPattern, error) {
	if s, ok := v.(string); ok {
		return forbidigoPattern{Pattern: s}, nil
	}
	m, err := mapOpt(v)
	if err != nil {
		return forbidigoPattern{}, fmt.Errorf("want a pattern string or a map")
	}
	var p forbidigoPattern
	err = setOptions("forbid", m, map[string]any{"pattern": &p.Pattern, "pkg": &p.Package, "msg": &p.Msg})
	return p, err
}
