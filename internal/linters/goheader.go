package linters

import (
	"fmt"
	"go/token"
	"strings"

	goheader "github.com/denis-tingaikin/go-header"
	"golang.org/x/tools/go/analysis"
)

func init() { register(goheaderLinter()) }

var goheaderConf goheader.Configuration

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
	l.Checks = []*Check{{Name: "header-mismatch", Analyzer: goheaderAnalyzer, Default: true, Doc: "Report files whose header does not match the configured template."}}
	l.Configure = func(opts map[string]map[string]any) error {
		var values map[string]any
		err := textCheckOptions(l, opts, map[string]map[string]any{"header-mismatch": {
			"template": &goheaderConf.Template, "template-path": &goheaderConf.TemplatePath, "values": &values,
		}})
		if err != nil {
			return err
		}
		if values != nil {
			goheaderConf.Values = map[string]map[string]string{}
			for kind, v := range values {
				m, err := mapOpt(v)
				if err != nil {
					return fmt.Errorf("goheader/header-mismatch: option \"values\": %q: %v", kind, err)
				}
				goheaderConf.Values[kind] = map[string]string{}
				for k, e := range m {
					s, err := stringOpt(e)
					if err != nil {
						return fmt.Errorf("goheader/header-mismatch: option \"values\": %q.%q: %v", kind, k, err)
					}
					goheaderConf.Values[kind][k] = s
				}
			}
		}
		return nil
	}
	return l
}
