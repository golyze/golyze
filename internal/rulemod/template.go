package rulemod

import (
	"bytes"
	_ "embed"
	"go/format"
	"path"
	"strings"
	"text/template"
)

var (
	//go:embed rule.go.tmpl
	ruleText string
	//go:embed rule_test.go.tmpl
	testText string
	//go:embed data.go.tmpl
	dataText string
)

// ruleTemplate is a rule to start from.
type ruleTemplate struct {
	Package string
	Name    string
	Var     string // the analyzer
	Func    string // its Run
	// File is the base name of its files. It has no underscore, since one
	// before linux, arm64 or test would make a file part of some builds only.
	File string
	// Data is the package of the examples. One named as a package of the standard
	// library would stand in for it in the test.
	Data string
}

func newTemplate(pkg, name string) ruleTemplate {
	v, file := camel(name), strings.ReplaceAll(name, "_", "")
	return ruleTemplate{Package: pkg, Name: name, Var: v, Func: "run" + v, File: file, Data: file + "test"}
}

func (t ruleTemplate) data() string { return path.Join("testdata", "src", t.Data, t.Data+".go") }

func (t ruleTemplate) files() (Files, error) {
	out := Files{}
	for name, text := range map[string]string{t.File + ".go": ruleText, t.File + "_test.go": testText, t.data(): dataText} {
		var b bytes.Buffer
		if err := template.Must(template.New(name).Parse(text)).Execute(&b, t); err != nil {
			return nil, err
		}
		formatted, err := format.Source(b.Bytes())
		if err != nil {
			return nil, err
		}
		out[name] = formatted
	}
	return out, nil
}
