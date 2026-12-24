package linters

import (
	"fmt"
	"go/token"
	"path/filepath"
	"strings"

	goheader "github.com/denis-tingaikin/go-header"
	"golang.org/x/tools/go/analysis"
)

func init() { register(goheaderLinter()) }

var goheaderConf goheader.Configuration

// OptionsDir is the directory that file names in options are relative to. It
// is empty for the working directory.
var OptionsDir string

// Place returns where a linted file is, for a run on copies of files, as the
// configuration sees it. engine.Run sets it.
var Place = func(name string) string { return name }

// Without a template there is nothing to compare against, and
// golangci-lint reports nothing.
var goheaderAnalyzer = &analysis.Analyzer{
	Name: "goheader",
	Doc:  "Check if file header matches to pattern",
	Run: func(pass *analysis.Pass) (any, error) {
		conf := &goheaderConf
		if conf.TemplatePath == "" && conf.Template == "" {
			return nil, nil
		}
		if p := conf.TemplatePath; p != "" {
			at := *conf
			at.TemplatePath = inOptionsDir(p)
			conf = &at
		}
		template, err := conf.GetTemplate()
		if err != nil {
			return nil, err
		}
		values, err := conf.GetValues()
		if err != nil {
			return nil, err
		}
		a := goheader.New(goheader.WithTemplate(template), goheader.WithValues(values))
		for _, file := range pass.Files {
			position, ok := goSourceFile(pass, file)
			if !ok {
				continue
			}
			issue := a.Analyze(&goheader.Target{File: file, Path: position.Filename})
			if issue == nil {
				continue
			}
			f := pass.Fset.File(file.Pos())
			offset := 0
			// A "//" header comment shifts the reported column by one.
			if len(file.Comments) > 0 && file.Comments[0].Pos() < file.Package &&
				!strings.HasPrefix(file.Comments[0].List[0].Text, "/*") {
				offset = 1
			}
			// Build directives before the header are not header mismatches.
			if issue.Location().Position-offset < 0 {
				continue
			}
			pass.Report(analysis.Diagnostic{
				Pos:     f.LineStart(issue.Location().Line+1) + token.Pos(issue.Location().Position-offset),
				Message: issue.Message(),
			})
		}
		return nil, nil
	},
}

func goheaderLinter() *Linter {
	l := &Linter{Name: "goheader"}
	l.Checks = []*Check{{Name: "header-mismatch", Analyzer: goheaderAnalyzer, Default: true, Doc: "Report files whose header does not match the configured template.", Reads: goheaderReads}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("template", &goheaderConf.Template),
			option("template-path", &goheaderConf.TemplatePath),
			parsedOption("values", MapType, map[string]any{}, &goheaderConf.Values, goheaderValues),
		}
	})
	return l
}

func inOptionsDir(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(OptionsDir, path)
}

func goheaderReads(_ string, options map[string]any) []Read {
	path, _ := options["template-path"].(string)
	if path == "" {
		return nil
	}
	return []Read{{Path: inOptionsDir(path)}}
}

// goheaderValues reads the `values` option: maps of named values, by kind.
func goheaderValues(v any) (map[string]map[string]string, error) {
	kinds, err := mapOpt(v)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for kind, v := range kinds {
		m, err := mapOpt(v)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", kind, err)
		}
		out[kind] = map[string]string{}
		for k, e := range m {
			if out[kind][k], err = stringOpt(e); err != nil {
				return nil, fmt.Errorf("%q.%q: %w", kind, k, err)
			}
		}
	}
	return out, nil
}
