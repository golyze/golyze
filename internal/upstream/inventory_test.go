package upstream

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestItems(t *testing.T) {
	x, err := NewExtractor(root)
	if err != nil {
		t.Fatal(err)
	}
	items := func(t *testing.T, scope Scope, files map[string]string) []string {
		t.Helper()
		dir := t.TempDir()
		writeFiles(t, dir, files)
		got, err := x.Items(Source{Path: "example.com/up", Version: "v1.0.0", Dir: dir}, scope)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, item := range slices.Sorted(maps.Keys(got)) {
			out = append(out, string(item)+" "+got[item])
		}
		return out
	}
	const analyzer = `package up

import (
	"flag"

	"example.com/missing"
	"golang.org/x/tools/go/analysis"
)

const minName = "min"

var Analyzer = &analysis.Analyzer{Name: "up", Doc: missing.Doc}

func init() {
	Analyzer.Flags.Int(minName, 3, "the minimum")
	flag.Lookup("looked-up")
}
`
	for _, tt := range []struct {
		name  string
		scope Scope
		files map[string]string
		want  []string
	}{
		{
			name:  "analyzer that imports a module nobody downloaded",
			files: map[string]string{"up.go": analyzer},
			want:  []string{"flag min up.go", "rule up up.go"},
		},
		{
			name: "several analyzers with flags",
			files: map[string]string{
				"a/a.go": analyzer,
				"b/b.go": strings.ReplaceAll(analyzer, `"up"`, `"other"`),
				"cmd/up/main.go": `package main

import (
	"flag"

	up "example.com/up/a"
)

func main() {
	up.Analyzer.Flags.Bool("more", false, "of an analyzer")
	flag.Bool("version", false, "of the command")
}
`,
			},
			want: []string{
				"flag other.min b/b.go", "flag up.min a/a.go", "flag up.more cmd/up/main.go", "flag version cmd/up/main.go",
				"rule other b/b.go", "rule up a/a.go",
			},
		},
		{
			name: "flags of a package that is not read",
			files: map[string]string{
				"main.go":       "package main\n\nimport (\n\t\"example.com/up/cli\"\n\n\t\"github.com/spf13/pflag\"\n\t\"gopkg.in/alecthomas/kingpin.v2\"\n)\n\nvar _, _, _ = cli.X, pflag.X, kingpin.X\n",
				"cli/cli.go":    "package cli\n\nvar X int\n",
				"flags/flag.go": "package flags\n",
			},
			want: []string{"flag (github.com/spf13/pflag) main.go", "flag (gopkg.in/alecthomas/kingpin.v2) main.go"},
		},
		{
			name: "flags",
			files: map[string]string{"up.go": `package up

import "flag"

type list []string

func (*list) String() string   { return "" }
func (*list) Set(string) error { return nil }

func define(fs *flag.FlagSet, names []string) {
	var l list
	fs.Var(&l, "list", "a list")
	fs.Func("func", "a function", nil)
	flag.Bool("global", false, "of the command")
	for _, name := range names {
		fs.String(name, "", "computed")
	}
}
`},
			want: []string{"flag (name) up.go", "flag func up.go", "flag global up.go", "flag list up.go"},
		},
		{
			name: "settings",
			files: map[string]string{
				"config.go": `package up

import "flag"

type Config struct {
	Max    int
	Bound  bool
	Nested []Entry
	Second *Entry
	Tree   Tree
	hidden int
}

type Tree map[string]Tree

type Entry struct{ Path string }

type Unrelated struct{ Field int }

type Option func(*Config)

func WithMax(int) Option { return nil }

func bind(fs *flag.FlagSet, c *Config) { fs.BoolVar(&c.Bound, "bound", c.hidden > 0, "") }
`,
				"internal/x/x.go": "package x\n\ntype Config struct{ Internal int }\n",
				"cmd/up/main.go":  "package main\n\ntype Config struct{ Command int }\n",
			},
			want: []string{
				"flag bound config.go", "option Config.Max config.go", "option Config.Nested config.go", "option Config.Second config.go",
				"option Config.Tree config.go", "option Entry.Path config.go", "option WithMax config.go",
			},
		},
		{
			name: "rules",
			files: map[string]string{"up.go": `package up

type Rule struct{ ID, Text string }

type Checker struct{ Name string }

type Check string

const (
	First       Check = "first"
	checkSecond       = "second"
	checkText         = "a message, not a name"
	other             = "other"
)

var rules = map[string]Rule{"a": {ID: "A1", Text: other}, "b": {"B1", ""}}

func newRule(id string) { _ = Rule{ID: id} }

func assign() {
	c := &Checker{}
	c.Name = "assigned"
	newStaticRule("made")
}

func newStaticRule(string) {}

type method struct{}

func (method) Name() string { return "method" }
`},
			want: []string{
				"rule (id) up.go", "rule A1 up.go", "rule B1 up.go", "rule assigned up.go", "rule first up.go",
				"rule made up.go", "rule method up.go", "rule second up.go",
			},
		},
		{
			name: "keys",
			files: map[string]string{"up.go": `package up

type rule struct{}

func (*rule) Name() string { return "naming" }

func (*rule) configure(args map[string]any) {
	_ = args["max"]
	for k := range args {
		if isRuleOption(k, "skip") {
			return
		}
	}
}

func isRuleOption(a, b string) bool { return a == b }

type CheckerParam struct{ Value any }

var params = map[string]*CheckerParam{"size": {Value: 1}}

type GlobalOption string

const Audit GlobalOption = "audit"

var words = map[string]string{"word": ""}["word"]
`},
			want: []string{"key audit up.go", "key naming.max up.go", "key naming.skip up.go", "key size up.go", "rule naming up.go"},
		},
		{
			name:  "scope",
			scope: Scope{Within: []string{"passes"}, LeaveOut: []string{"passes/tool", "passes/b/gen.go"}},
			files: map[string]string{
				"root.go":             analyzer,
				"passes/a/a.go":       analyzer,
				"passes/tool/tool.go": strings.ReplaceAll(analyzer, `"min"`, `"tool"`),
				"passes/b/gen.go":     strings.ReplaceAll(analyzer, `"min"`, `"gen"`),
				"passesx/x.go":        strings.ReplaceAll(analyzer, `"min"`, `"x"`),
			},
			want: []string{"flag min passes/a/a.go", "rule up passes/a/a.go"},
		},
		{
			name: "files that no build of the linter has",
			files: map[string]string{
				"up.go":            analyzer,
				"up_test.go":       strings.ReplaceAll(analyzer, `"min"`, `"test"`),
				"testdata/a/a.go":  strings.ReplaceAll(analyzer, `"min"`, `"testdata"`),
				"other_windows.go": strings.ReplaceAll(analyzer, `"min"`, `"windows"`),
			},
			want: []string{"flag min up.go", "rule up up.go"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := items(t, tt.scope, tt.files); !slices.Equal(got, tt.want) {
				t.Errorf("got\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(tt.want, "\n\t"))
			}
		})
	}

	t.Run("nothing to read", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"up.go": analyzer})
		_, err := x.Items(Source{Path: "example.com/up", Version: "v1.0.0", Dir: dir}, Scope{Within: []string{"moved"}})
		if err == nil || !strings.Contains(err.Error(), "example.com/up v1.0.0 has no Go file in [moved]") {
			t.Errorf("got %v", err)
		}
	})
}
