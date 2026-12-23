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
				// Its own //permit comments suppress nothing, as in golangci-lint.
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
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			parsedOption("forbid", ListType, []any{}, &o.forbid, func(v any) ([]forbidigoPattern, error) {
				if v == nil {
					return nil, nil // `forbid:` without a value
				}
				list, err := listOpt(v)
				if err != nil {
					return nil, err
				}
				var out []forbidigoPattern
				for i, e := range list {
					p, err := forbidigoParsePattern(e)
					if err != nil {
						return nil, fmt.Errorf("entry %d: %w", i, err)
					}
					out = append(out, p)
				}
				return out, nil
			}),
			option("exclude-godoc-examples", &o.excludeGodocExamples),
			option("analyze-types", &o.analyzeTypes),
		}
	})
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
