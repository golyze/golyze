package rulemod

import (
	"bytes"
	"errors"
	"go/token"
	"go/types"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

const analyzer = `&analysis.Analyzer{Name: "%", Doc: "d", Run: func(*analysis.Pass) (any, error) { return nil, nil }}`

func declare(pkg, decls string) string {
	return "package " + pkg + "\n\nimport \"golang.org/x/tools/go/analysis\"\n\n" + strings.ReplaceAll(decls, "ANALYZER", strings.Replace(analyzer, "%", pkg+"_rule", 1)) + "\n"
}

// published has a package for each way to offer an analyzer.
var published = map[string]string{
	"go.mod":           "module example.com/lints\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n",
	"main.go":          "package main\n\nfunc main() {}\n",
	"analyzer/a.go":    declare("analyzer", "var Analyzer = &analysis.Analyzer{Name: \"second_rule\", Doc: \"d\", Run: func(*analysis.Pass) (any, error) { return nil, nil }}"),
	"one/one.go":       declare("one", "var Analyzer = ANALYZER"),
	"made/made.go":     declare("made", "func NewAnalyzer(only ...string) *analysis.Analyzer { return build() }\n\nfunc build() *analysis.Analyzer {\n\ta := ANALYZER\n\treturn a\n}"),
	"both/both.go":     declare("both", "var Analyzer = New(1)\n\nfunc New(n int) *analysis.Analyzer { return ANALYZER }"),
	"dir-name/x.go":    declare("other", "var Analyzer = ANALYZER"),
	"config/config.go": declare("config", "type Config struct{}\n\nfunc New(c Config, p *Config, n int, s string) *analysis.Analyzer { return ANALYZER }"),
	"fails/fails.go":   declare("fails", "import \"net/http\"\n\nfunc New(c http.Client, s *Settings, l *List) (*analysis.Analyzer, error) { return ANALYZER, nil }\n\ntype Settings struct{}\n\ntype List map[string]bool"),
	"three/three.go":   declare("three", "func New() (*analysis.Analyzer, int, error) { return ANALYZER, 0, nil }"),
	"copy/copy.go":     declare("copy", "var Analyzer = renamed()\n\nfunc renamed() *analysis.Analyzer {\n\ta := *base\n\ta.Name = \"real\"\n\treturn &a\n}\n\nvar base = ANALYZER"),
	"many/many.go":     declare("many", "var A = ANALYZER\n\nvar B = ANALYZER"),
	"hidden/hidden.go": declare("hidden", "import \"strings\"\n\nvar Analyzer = &analysis.Analyzer{Name: strings.ToLower(\"X\"), Doc: \"d\", Run: func(*analysis.Pass) (any, error) { return nil, nil }}"),
	"moved/moved.go":   "package moved\n\nimport \"example.com/lints/internal/in\"\n\nvar Analyzer = in.Analyzer\n",
	"calls/calls.go":   declare("calls", "import \"example.com/lints/internal/in\"\n\nfunc New() *analysis.Analyzer { return in.New() }"),
	"needs/needs.go":   declare("needs", "import \"example.com/lints/one\"\n\nvar Analyzer = build()\n\nfunc build() *analysis.Analyzer {\n\ta := ANALYZER\n\ta.Requires = append(a.Requires, one.Analyzer)\n\treturn a\n}"),
	"named/named.go":   "package named\n\nimport (\n\t\"example.com/lints/internal/in\"\n\t\"example.com/lints/one\"\n)\n\nvar Analyzer = in.Named(\"x\", one.Analyzer)\n",
	"none/none.go":     "package none\n\nfunc F() {}\n",
	"broken/broken.go": declare("broken", "var Analyzer = ANALYZER\n\nvar x int = \"\""),
	"internal/in/i.go": declare("in", "var Analyzer = ANALYZER\n\nfunc New() *analysis.Analyzer { return Analyzer }\n\nfunc Named(name string, needs *analysis.Analyzer) *analysis.Analyzer {\n\treturn &analysis.Analyzer{Name: name, Doc: \"d\", Requires: []*analysis.Analyzer{needs}, Run: func(*analysis.Pass) (any, error) { return nil, nil }}\n}"),
}

// rootless has no package at its root, and its analyzer is what an unexported
// function of another file returns.
var rootless = map[string]string{
	"go.mod":      "module example.com/rootless\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n",
	"made/var.go": "package made\n\nvar Analyzer = newAnalyzer()\n",
	"made/new.go": declare("made", "func newAnalyzer() *analysis.Analyzer { return ANALYZER }"),
	"other/x.go":  "package other\n\nvar Analyzer = newThing()\n\nfunc newThing() int { return 0 }\n",
}

// shared has the module proxy and the module cache of all tests. What go compiles
// depends on the directory of the module cache, so with one for each test, each
// would compile golang.org/x/tools again.
var shared string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "golyze-rulemod-")
	if err != nil {
		panic(err)
	}
	shared = dir
	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		panic(err)
	}
	os.Exit(code)
}

// proxy serves published and rootless in the versions v1.0.0 and v1.1.0 beside
// what the go command has.
func proxy(t *testing.T) string {
	t.Helper()
	out := filepath.Join(shared, "proxy")
	if _, err := os.Stat(out); err != nil {
		for name, files := range map[string]map[string]string{"lints": published, "rootless": rootless} {
			publish(t, out, name, map[string]map[string]string{"v1.0.0": files, "v1.1.0": files})
		}
	}
	before, err := exec.Command("go", "env", "GOPROXY", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	others, mods, _ := strings.Cut(strings.TrimSpace(string(before)), "\n")
	// A module cache apart from the one of the machine, and filled from it, so that the
	// modules of the test do not stay in that.
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(out)+",file://"+filepath.ToSlash(filepath.Join(mods, "cache", "download"))+","+others)
	t.Setenv("GOMODCACHE", filepath.Join(shared, "mod"))
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOSUMDB", "off")
	return out
}

// publish puts the versions v1.0.0 and v1.1.0 of example.com/name, with the
// files of each, into the proxy at out.
func publish(t *testing.T, out, name string, versions map[string]map[string]string) {
	t.Helper()
	path := "example.com/" + name
	at := filepath.Join(out, "example.com", name, "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	for v, files := range versions {
		src := t.TempDir()
		write(t, src, files)
		f, err := os.Create(filepath.Join(at, v+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(zip.CreateFromDir(f, module.Version{Path: path, Version: v}, src), f.Close()); err != nil {
			t.Fatal(err)
		}
		write(t, at, map[string]string{v + ".mod": files["go.mod"], v + ".info": `{"Version":"` + v + `","Time":"2026-01-01T00:00:00Z"}`})
	}
	write(t, at, map[string]string{"list": "v1.0.0\nv1.1.0\n"})
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
}

// addOne adds one package, and returns why not as the error.
func addOne(m Module, query string) (*Change, Added, error) {
	change, added, refused, err := Add(m, []string{query}, nil)
	switch {
	case err != nil:
		return nil, Added{}, err
	case len(refused) > 0:
		return nil, Added{}, refused[0].Err
	}
	return change, added[0], nil
}

// What can be added is, whatever else was asked for.
func TestAddSeveral(t *testing.T) {
	proxy(t)
	dir := filepath.Join(t.TempDir(), "rules")
	write(t, dir, map[string]string{"go.mod": "module example.com/m/rules\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n"})
	change, added, refused, err := Add(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"},
		[]string{"example.com/lints/one@v1.0.0", "example.com/lints/many", "example.com/lints/analyzer", "example.com/lints/one", "example.com/lints/made", "example.com/lints/both"},
		func(name string) error {
			if name == "made_rule" {
				return errors.New("the name is taken")
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	var got, not []string
	for _, a := range added {
		got = append(got, a.Expr)
	}
	for _, r := range refused {
		not = append(not, r.Query)
	}
	if want := "one.Analyzer lints.Analyzer both.Analyzer"; strings.Join(got, " ") != want {
		t.Errorf("added %q, want %s", got, want)
	}
	if want := "example.com/lints/many example.com/lints/one example.com/lints/made"; strings.Join(not, " ") != want {
		t.Errorf("refused %q, want %s: %v", not, want, refused)
	}
	if err := Write(filepath.Dir(dir), dir, change); err != nil {
		t.Fatal(err)
	}
	vet := exec.Command("go", "vet", ".")
	vet.Dir = dir
	if out, err := vet.CombinedOutput(); err != nil {
		t.Errorf("the module does not build: %v\n%s", err, out)
	}
}

// One that does not build with the module keeps no other out.
func TestAddSeveralWithABrokenOne(t *testing.T) {
	proxy(t)
	dir := filepath.Join(t.TempDir(), "rules")
	files := map[string]string{
		"go.mod":   "module example.com/m/rules\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n",
		"rules.go": declare("rules", "var Analyzers = []*analysis.Analyzer{Own}\n\nvar Own = ANALYZER"),
	}
	write(t, dir, files)
	src, err := readSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := open(dir, "example.com/m/rules", "v0.54.0")
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	a := &adder{m: Module{Dir: dir}, d: d, src: src}
	if err := a.add("example.com/lints/one", nil); err != nil {
		t.Fatal(err)
	}
	before, err := d.save()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.add("example.com/lints/made", func() error { return errors.New("no") }); err != nil {
		t.Fatal(err)
	}
	after, err := d.save()
	if err != nil {
		t.Fatal(err)
	}
	if !maps.EqualFunc(before, after, bytes.Equal) || len(a.added) != 1 || len(a.refused) != 1 {
		t.Errorf("the draft is not as it was: %d added, %v refused\n%s", len(a.added), a.refused, after["rules.go"])
	}
}

func TestModuleName(t *testing.T) {
	for mod, want := range map[string]string{
		"github.com/bkielbasa/cyclop":       "cyclop",
		"github.com/AdminBenni/iota-mixing": "iotamixing",
		"github.com/x/Lint/v3":              "lint",
		"gopkg.in/check.v1":                 "check",
		"example.com/9":                     "",
		"example.com/go":                    "",
		"example.com/string":                "",
		"":                                  "",
	} {
		if got := moduleName(mod); got != want {
			t.Errorf("moduleName(%q) = %q, want %q", mod, got, want)
		}
	}
}

func TestAdd(t *testing.T) {
	proxy(t)
	existing := map[string]string{
		"go.mod":   "module example.com/m/rules\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n",
		"rules.go": declare("rules", "var one = 1\n\nvar Analyzers = []*analysis.Analyzer{Own}\n\nvar Own = ANALYZER"),
	}
	for name, tc := range map[string]struct {
		files map[string]string
		query string
		want  Added
		in    []string // what the file with the list has
	}{
		"a variable, without a module": {
			query: "example.com/lints/one",
			want:  Added{File: "rules.go", Expr: "one.Analyzer", Version: "v1.1.0", Name: "one_rule"},
			in:    []string{"\t\"example.com/lints/one\"\n", "\tone.Analyzer,\n"},
		},
		"a version": {
			query: "example.com/lints/one@v1.0.0",
			want:  Added{File: "rules.go", Expr: "one.Analyzer", Version: "v1.0.0", Name: "one_rule"},
		},
		"beside another rule, with its name taken": {
			files: existing, query: "example.com/lints/one",
			want: Added{File: "rules.go", Expr: "lints.Analyzer", Version: "v1.1.0", Name: "one_rule"},
			in:   []string{"lints \"example.com/lints/one\"\n", "{Own, lints.Analyzer}"},
		},
		"a function that needs no argument": {
			query: "example.com/lints/made",
			want:  Added{File: "rules.go", Expr: "made.NewAnalyzer()", Version: "v1.1.0", Name: "made_rule"},
		},
		"a variable beside a function with arguments": {
			query: "example.com/lints/both",
			want:  Added{File: "rules.go", Expr: "both.Analyzer", Version: "v1.1.0", Name: "both_rule"},
		},
		"a package that is not named as its directory": {
			query: "example.com/lints/dir-name",
			want:  Added{File: "rules.go", Expr: "other.Analyzer", Version: "v1.1.0", Name: "other_rule"},
			in:    []string{"other \"example.com/lints/dir-name\"\n"},
		},
		"a name that the source does not show": {
			query: "example.com/lints/hidden",
			want:  Added{File: "rules.go", Expr: "hidden.Analyzer", Version: "v1.1.0"},
		},
		"an analyzer of another package": {
			query: "example.com/lints/moved",
			want:  Added{File: "rules.go", Expr: "moved.Analyzer", Version: "v1.1.0", Name: "in_rule"},
		},
		"a function that calls one of another package": {
			query: "example.com/lints/calls",
			want:  Added{File: "rules.go", Expr: "calls.New()", Version: "v1.1.0", Name: "in_rule"},
		},
		"an analyzer that requires one of another package": {
			query: "example.com/lints/needs",
			want:  Added{File: "rules.go", Expr: "needs.Analyzer", Version: "v1.1.0", Name: "needs_rule"},
		},
		"a name that is an argument, beside an analyzer": {
			query: "example.com/lints/named",
			want:  Added{File: "rules.go", Expr: "named.Analyzer", Version: "v1.1.0"},
		},
		"a name that a copy gets": {
			query: "example.com/lints/copy",
			want:  Added{File: "rules.go", Expr: "copy.Analyzer", Version: "v1.1.0"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "rules")
			write(t, dir, tc.files)
			change, got, err := addOne(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, tc.query)
			if err != nil {
				t.Fatal(err)
			}
			if got.File != tc.want.File || got.Expr != tc.want.Expr || got.Version != tc.want.Version || got.Name != tc.want.Name {
				t.Errorf("got %s %s %s %q", got.File, got.Expr, got.Version, got.Name)
			}
			for _, want := range tc.in {
				if !strings.Contains(string(change.Files[got.File]), want) {
					t.Errorf("no %q in\n%s", want, change.Files[got.File])
				}
			}
			unchanged(t, dir, tc.files)
			if err := Write(filepath.Dir(dir), dir, change); err != nil {
				t.Fatal(err)
			}
			vet := exec.Command("go", "vet", ".")
			vet.Dir = dir
			if out, err := vet.CombinedOutput(); err != nil {
				t.Errorf("the module does not build: %v\n%s", err, out)
			}
			if _, _, err := addOne(Module{Dir: dir}, tc.query); err == nil || !strings.Contains(err.Error(), "already has "+tc.want.Expr) {
				t.Errorf("a second time: %v", err)
			}
		})
	}
}

// What cannot be added changes nothing and says what to do.
func TestAddRefused(t *testing.T) {
	proxy(t)
	module := func(rules string) map[string]string {
		return map[string]string{"go.mod": "module example.com/m/rules\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n", "rules.go": rules}
	}
	for name, tc := range map[string]struct {
		files map[string]string
		query string
		want  []string
		steps []string
	}{
		"arguments": {
			query: "example.com/lints/config",
			want:  []string{"no analyzer that works without arguments", "func New(c Config, p *Config, n int, s string) *analysis.Analyzer"},
			steps: []string{"config.New(config.Config{}, &config.Config{}, 0, \"\"),", "package rules", "`go mod init example.com/m/rules`", "go get example.com/lints/config@v1.1.0"},
		},
		"arguments, with a module": {
			files: module(declare("rules", "var Analyzers = []*analysis.Analyzer{}")),
			query: "example.com/lints/config",
			want:  []string{"no analyzer that works without arguments"},
			steps: []string{"in the package in there/rules, import \"example.com/lints/config\", and add", "`go mod tidy` in there/rules."},
		},
		"an error beside the analyzer": {
			query: "example.com/lints/fails",
			want:  []string{"no analyzer that works without arguments"},
			steps: []string{"\"net/http\"", "must(fails.New(http.Client{}, &fails.Settings{}, new(fails.List))),", "func must("},
		},
		"more results": {query: "example.com/lints/three", want: []string{"no analyzer that works without arguments", "func New() (*analysis.Analyzer, int, error)"}},
		"several": {
			query: "example.com/lints/many",
			want:  []string{"more than one analyzer", "var A *analysis.Analyzer", "var B *analysis.Analyzer"},
			steps: []string{"many.A,", "many.B,"},
		},
		"a program": {
			query: "example.com/lints",
			want:  []string{"is a program", "example.com/lints/both\n", "example.com/lints/copy\n"},
		},
		"no analyzer": {query: "example.com/lints/none", want: []string{"no exported go/analysis analyzer", "example.com/lints/made\n"}},
		"no package at the root": {
			query: "example.com/rootless",
			want:  []string{"example.com/rootless has no exported go/analysis analyzer. These of the module example.com/rootless have:\n  example.com/rootless/made"},
		},
		"no package at the root, with a module": {
			files: module(declare("rules", "var Analyzers = []*analysis.Analyzer{}")),
			query: "example.com/rootless@v1.0.0",
			want:  []string{"example.com/rootless has no exported go/analysis analyzer. These of the module example.com/rootless have:\n  example.com/rootless/made"},
		},
		"no package":   {query: "example.com/lints/nothing", want: []string{"go get example.com/lints/nothing"}},
		"broken":       {query: "example.com/lints/broken", want: []string{"does not build", "broken.go"}},
		"no path":      {query: "errcheck", want: []string{"is not the import path"}},
		"a flag":       {query: "-u", want: []string{"is not the import path"}},
		"gocritic":     {query: "github.com/go-critic/go-critic/checkers/analyzer@v0.15.0", want: []string{"lacks about 40 checks", "#gocritic-as-a-rule"}},
		"a removal":    {query: "example.com/lints/one@none", want: []string{"removes a module"}},
		"a built list": {files: module(declare("rules", "var Analyzers = all()\n\nfunc all() []*analysis.Analyzer { return nil }")), query: "example.com/lints/one", want: []string{"not written as a list"}, steps: []string{"one.Analyzer,"}},
		"a broken module": {
			files: module(declare("rules", "var Analyzers = []*analysis.Analyzer{Missing}")),
			query: "example.com/lints/one",
			want:  []string{"does not build with it", "Missing"},
		},
		"Go files without a go.mod": {
			files: map[string]string{"rules.go": declare("rules", "var Analyzers = []*analysis.Analyzer{}")},
			query: "example.com/lints/one",
			want:  []string{"no go.mod"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "rules")
			write(t, dir, tc.files)
			_, _, err := addOne(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0", Shown: "there/rules"}, tc.query)
			if err == nil {
				t.Fatal("no error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("no %q in: %v", want, err)
				}
			}
			var byHand *ByHandError
			if errors.As(err, &byHand) != (tc.steps != nil) {
				t.Fatalf("steps by hand: %+v", byHand)
			}
			for _, want := range tc.steps {
				if !strings.Contains(byHand.Steps, want) {
					t.Errorf("no %q in: %s", want, byHand.Steps)
				}
			}
			unchanged(t, dir, tc.files)
		})
	}
}

// The printed steps work when followed to the letter.
func TestStepsByHand(t *testing.T) {
	proxy(t)
	for _, query := range []string{"example.com/lints/config", "example.com/lints/fails", "example.com/lints/many"} {
		dir := t.TempDir()
		_, _, err := addOne(Module{Dir: filepath.Join(dir, "no"), Path: "example.com/m/rules", Tools: "v0.54.0", Shown: "rules"}, query)
		byHand, ok := errors.AsType[*ByHandError](err)
		if !ok {
			t.Fatalf("%s: %v", query, err)
		}
		_, rest, _ := strings.Cut(byHand.Steps, ":\n\n")
		file, then, _ := strings.Cut(rest, "\nThen run ")
		write(t, dir, map[string]string{"rules.go": file})
		for i, span := range strings.Split(then, "`") {
			if i%2 == 1 {
				goIn(t, dir, strings.Fields(span)[1:]...)
			}
		}
		goIn(t, dir, "vet", ".")
	}
}

func goIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// The steps for a package whose name is taken use another, and a function that
// is there is not declared again.
func TestStepsBesideOthers(t *testing.T) {
	proxy(t)
	const must = "\nfunc must(a *analysis.Analyzer, err error) *analysis.Analyzer { return a }\n"
	for _, tc := range []struct{ more, query, want, not string }{
		{"var many = 1", "example.com/lints/many", "import lints \"example.com/lints/many\", and", "\tmany."},
		{"var fails = 1", "example.com/lints/fails", "must(lints.New(http.Client{}, &lints.Settings{}, new(lints.List)))", ""},
		{must, "example.com/lints/fails", "must(fails.New(", "func must"},
		{"func must(err error) {}", "example.com/lints/fails", "func must2(", "must("},
	} {
		dir := t.TempDir()
		write(t, dir, map[string]string{
			"go.mod":   "module example.com/m/rules\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n",
			"rules.go": "package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{}\n\n" + tc.more + "\n",
		})
		_, _, err := addOne(Module{Dir: dir, Shown: "rules"}, tc.query)
		byHand, ok := errors.AsType[*ByHandError](err)
		if !ok {
			t.Fatalf("%s: %v", tc.query, err)
		}
		if !strings.Contains(byHand.Steps, tc.want) || tc.not != "" && strings.Contains(byHand.Steps, tc.not) {
			t.Errorf("beside %q:\n%s", tc.more, byHand.Steps)
		}
	}
}

// The module that the same change makes is added to, not written again, whether
// the package was refused before or after the one that was added.
func TestStepsBesideAdded(t *testing.T) {
	proxy(t)
	for _, queries := range [][]string{
		{"example.com/lints/one", "example.com/lints/config"},
		{"example.com/lints/config", "example.com/lints/one"},
	} {
		dir := filepath.Join(t.TempDir(), "rules")
		change, _, refused, err := Add(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0", Shown: "there/rules"}, queries, nil)
		if err != nil || change == nil || len(refused) != 1 {
			t.Fatalf("%v: %v, refused %v", queries, err, refused)
		}
		byHand, ok := errors.AsType[*ByHandError](refused[0].Err)
		if !ok {
			t.Fatalf("%v: %v", queries, refused[0].Err)
		}
		const want = "in the package in there/rules, import \"example.com/lints/config\", and add to Analyzers"
		if !strings.HasPrefix(byHand.Steps, want) || strings.Contains(byHand.Steps, "go mod init") {
			t.Errorf("%v:\n%s", queries, byHand.Steps)
		}
	}
}

// Without an analyzer to add, only the first steps write the file.
func TestStepsForSeveral(t *testing.T) {
	proxy(t)
	dir := t.TempDir()
	queries := []string{"example.com/lints/config", "example.com/lints/fails", "example.com/lints/many"}
	change, _, refused, err := Add(Module{Dir: filepath.Join(dir, "no"), Path: "example.com/m/rules", Tools: "v0.54.0", Shown: "rules"}, queries, nil)
	if err != nil || change != nil || len(refused) != len(queries) {
		t.Fatalf("%v, refused %v", err, refused)
	}
	for i, r := range refused {
		byHand, ok := errors.AsType[*ByHandError](r.Err)
		if !ok {
			t.Fatalf("%s: %v", r.Query, r.Err)
		}
		writes := strings.HasPrefix(byHand.Steps, "write ")
		if writes != (i == 0) || strings.Contains(byHand.Steps, "go mod init") != (i == 0) {
			t.Errorf("%s:\n%s", r.Query, byHand.Steps)
		}
	}
}

// A module that only has a go.mod is not initialized again.
func TestStepsWithGoModOnly(t *testing.T) {
	proxy(t)
	dir := t.TempDir()
	write(t, dir, map[string]string{"go.mod": "module example.com/m/rules\n\ngo 1.26\n"})
	_, _, err := addOne(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0", Shown: "rules"}, "example.com/lints/config")
	byHand, ok := errors.AsType[*ByHandError](err)
	if !ok {
		t.Fatal(err)
	}
	if !strings.HasPrefix(byHand.Steps, "write ") || strings.Contains(byHand.Steps, "go mod init") {
		t.Errorf("%s", byHand.Steps)
	}
}

// Flags of the user do not send what the go command writes to another file.
func TestGoFlags(t *testing.T) {
	proxy(t)
	other := filepath.Join(t.TempDir(), "other.mod")
	saved := filepath.Join(t.TempDir(), "env")
	for _, flags := range []string{"-modcacherw -modfile=" + other, "-modcacherw -mod=mod", "-modcacherw -mod=vendor", "-modfile=" + other} {
		// As go env -w stores them.
		if err := os.WriteFile(saved, []byte("GOFLAGS="+flags+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOENV", saved)
		t.Setenv("GOFLAGS", "")
		dir := t.TempDir()
		change, _, err := addOne(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, "example.com/lints/one")
		if err != nil {
			t.Fatalf("%s: %v", flags, err)
		}
		// Without go.sum, -mod=mod would complete the module.
		delete(change.Files, "go.sum")
		if err := Write(dir, dir, change); err != nil {
			t.Fatal(err)
		}
		if names, err := Names([]string{dir}); err == nil {
			t.Errorf("%s: the module is not complete, and has %q", flags, names)
		}
		if _, err := os.Stat(filepath.Join(dir, "go.sum")); err == nil {
			t.Errorf("%s: go.sum was written", flags)
		}
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("the file of -modfile was written")
	}
}

func unchanged(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	if len(entries) != len(files) {
		t.Errorf("the module has %v", entries)
	}
	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s changed: %v\n%s", name, err, got)
		}
	}
}

func TestNew(t *testing.T) {
	// The names would make a file part of some builds only, or stand in for a
	// package of the standard library.
	for _, name := range []string{"no_linux", "time", "func", "a_test"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			got, err := New(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, name)
			if err != nil {
				t.Fatal(err)
			}
			if err := Write(dir, dir, got.Change); err != nil {
				t.Fatal(err)
			}
			test := exec.Command("go", "test", "-v", ".")
			test.Dir = dir
			if out, err := test.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: Test"+camel(name)) {
				t.Errorf("%v\n%s", err, out)
			}
			// A rename replaces the Name. Another mention of it would be left behind,
			// and changing it would end the judgments of the rule.
			src, err := os.ReadFile(filepath.Join(dir, strings.ReplaceAll(name, "_", "")+".go"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(src), "local/") != 0 || strings.Count(string(src), strconv.Quote(name)) != 1 {
				t.Errorf("the rule repeats its ID:\n%s", src)
			}
			if names, err := Names([]string{dir}); err != nil || !slices.Equal(names, []string{name}) {
				t.Errorf("the names are %q, %v", names, err)
			}
			if _, err := New(Module{Dir: dir}, "rules"); err == nil || !strings.Contains(err.Error(), "cannot name a rule") {
				t.Errorf("rules: %v", err)
			}
			for _, again := range []string{name, "analyzers"} {
				var taken *ErrTaken
				if _, err := New(Module{Dir: dir}, again); !errors.As(err, &taken) {
					t.Errorf("%s: %v", again, err)
				}
			}
		})
	}
}

// The go command can be newer than golyze, which then cannot read a module for it.
func TestNewWithANewerGo(t *testing.T) {
	was := golyzeGo
	t.Cleanup(func() { golyzeGo = was })
	golyzeGo = "go1.26.3"
	dir := t.TempDir()
	got, err := New(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, "mine")
	if err != nil {
		t.Fatal(err)
	}
	if mod := string(got.Change.Files["go.mod"]); !strings.Contains(mod, "\ngo 1.26") {
		t.Errorf("go.mod:\n%s", mod)
	}
}

// Since Go 1.28 the analyzers of golang.org/x/tools have a type of the standard library.
func TestAnalyzerOfTheStandardLibrary(t *testing.T) {
	for path, want := range map[string]bool{"golang.org/x/tools/go/analysis": true, "go/analysis": true, "example.com/analysis": false} {
		pkg := types.NewPackage(path, "analysis")
		named := types.NewNamed(types.NewTypeName(token.NoPos, pkg, "Analyzer", nil), types.NewStruct(nil, nil), nil)
		alias := types.NewAlias(types.NewTypeName(token.NoPos, types.NewPackage("golang.org/x/tools/go/analysis", "analysis"), "Analyzer", nil), named)
		if got := isAnalyzer(types.NewPointer(alias)); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

// A rule goes into the package that has the list, in a workspace too.
func TestNewBesideOthers(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "rules")
	write(t, top, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26\n", "go.work": "go 1.26\n\nuse .\n",
		"rules/zz_gen.go": "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
	})
	for _, name := range []string{"one", "two"} {
		if name == "one" {
			got, err := New(Module{Dir: filepath.Join(top, "new"), Path: "example.com/m/rules", Tools: "v0.54.0"}, name)
			if err != nil {
				t.Fatal(err)
			}
			if err := Write(top, dir, got.Change); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := New(Module{Dir: dir}, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := Write(top, dir, got.Change); err != nil {
			t.Fatal(err)
		}
	}
	if names, err := Names([]string{dir}); err != nil || !slices.Equal(names, []string{"one", "two"}) {
		t.Errorf("the names are %q, %v", names, err)
	}
}

// The list of a shared module gets others beside it, and a package that cannot be
// added says how to write that.
func TestBesideASharedList(t *testing.T) {
	proxy(t)
	dir := filepath.Join(t.TempDir(), "rules")
	write(t, dir, map[string]string{
		"go.mod":           "module example.com/m/rules\n\ngo 1.26\n\nrequire golang.org/x/tools v0.54.0\n",
		"shared/shared.go": declare("shared", "var Analyzers = []*analysis.Analyzer{Shared}\n\nvar Shared = &analysis.Analyzer{Name: \"shared\", Doc: \"d\", Run: func(*analysis.Pass) (any, error) { return nil, nil }}"),
		"rules.go":         "package rules\n\nimport \"example.com/m/rules/shared\"\n\nvar Analyzers = shared.Analyzers\n",
		// Its import of the package does not take the name in rules.go.
		"other.go": declare("rules", "var _ *analysis.Analyzer"),
	})
	m := Module{Dir: dir, Shown: "rules"}
	_, _, err := addOne(m, "example.com/lints/many")
	byHand, ok := errors.AsType[*ByHandError](err)
	if !ok {
		t.Fatal(err)
	}
	const want = "import \"example.com/lints/many\" and \"golang.org/x/tools/go/analysis\", and write Analyzers as append([]*analysis.Analyzer{...}, shared.Analyzers...) with what you want of these in the braces:\n\tmany.A,"
	if !strings.Contains(byHand.Steps, want) {
		t.Errorf("no %q in:\n%s", want, byHand.Steps)
	}
	made, err := New(m, "mine")
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, dir, made.Change); err != nil {
		t.Fatal(err)
	}
	change, _, err := addOne(m, "example.com/lints/one")
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, dir, change); err != nil {
		t.Fatal(err)
	}
	goIn(t, dir, "test", "./...")
	got, err := Names([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "mine", "one_rule"} {
		if !slices.Contains(got, name) {
			t.Errorf("no %s in %q", name, got)
		}
	}
}

// The names that are taken include those that a package takes from another.
func TestNamesOfAnotherPackage(t *testing.T) {
	proxy(t)
	dir := filepath.Join(t.TempDir(), "rules")
	change, added, refused, err := Add(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"},
		[]string{"example.com/lints/one", "example.com/lints/moved", "example.com/lints/calls"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 || len(refused) != 1 || refused[0].Query != "example.com/lints/calls" {
		t.Errorf("added %v, refused %v", added, refused)
	}
	if err := Write(filepath.Dir(dir), dir, change); err != nil {
		t.Fatal(err)
	}
	if names, err := Names([]string{dir}); err != nil || !slices.Equal(names, []string{"in_rule", "one_rule"}) {
		t.Errorf("the names are %q, %v", names, err)
	}
}

// A [ in the path is not part of a pattern.
func TestNewWithoutGoMod(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "we[i]rd")
	write(t, dir, map[string]string{"rules.go": "package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{}\n"})
	if _, err := New(Module{Dir: dir, Path: "example.com/m/rules"}, "one"); err == nil || !strings.Contains(err.Error(), "has Go files but no go.mod") {
		t.Errorf("got %v", err)
	}
}

func TestNewPath(t *testing.T) {
	top := t.TempDir()
	write(t, top, map[string]string{"go.mod": "module example.com/shop\n"})
	for home, want := range map[string]string{
		".": "example.com/shop/rules", "a/b": "example.com/shop/a/b/rules", ".github/x": "example.com/shop/github/x/rules",
	} {
		if got := NewPath(top, filepath.Join(top, home)); got != want {
			t.Errorf("%s: %s, want %s", home, got, want)
		}
	}
	if got := NewPath("", top); got != "golyze.local/rules" {
		t.Errorf("without a module: %s", got)
	}

	// Packages of the repository at the paths a module would get.
	write(t, top, map[string]string{
		"rules/r.go":          "package rules\n",
		"a/rules/r_test.go":   "package rules\n",
		"a/golyzerules/r.go":  "package golyzerules\n",
		"b/rules/list.yaml":   "",
		"b/rules/sub/sub.go":  "package sub\n",
		"github/x/rules/r.go": "package rules\n",
	})
	for home, want := range map[string]string{
		".": "example.com/shop/golyzerules", "a": "example.com/shop/a/golyzerules2", "b": "example.com/shop/b/rules",
		".github/x": "example.com/shop/github/x/golyzerules",
	} {
		if got := NewPath(top, filepath.Join(top, home)); got != want {
			t.Errorf("%s: %s, want %s", home, got, want)
		}
	}
}

func TestWrite(t *testing.T) {
	files := Files{"a.go": []byte("new"), "sub/b.go": []byte("new")}
	fresh := &Change{Files: files}
	for name, tc := range map[string]struct {
		link, to string
		ok       bool
	}{
		"a directory outside the module": {link: ".golyze", to: "../out"},
		"rules outside the module":       {link: ".golyze/rules", to: "../../out"},
		"a link to nowhere outside":      {link: ".golyze/rules/a.go", to: "../../../out/a.go"},
		"a directory inside the module":  {link: ".golyze", to: "in", ok: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range []string{"m/in", "out"} {
				if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			top := filepath.Join(dir, "m")
			link := filepath.Join(top, filepath.FromSlash(tc.link))
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.FromSlash(tc.to), link); err != nil {
				t.Skip(err)
			}
			if err := Write(top, filepath.Join(top, ".golyze", "rules"), fresh); (err == nil) != tc.ok {
				t.Errorf("err = %v", err)
			}
			if entries, _ := os.ReadDir(filepath.Join(dir, "out")); len(entries) > 0 {
				t.Errorf("wrote outside the module: %v", entries)
			}
		})
	}
	t.Run("a file that is a link stays one", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, map[string]string{"real.go": "old"})
		if err := os.Symlink("real.go", filepath.Join(dir, "a.go")); err != nil {
			t.Skip(err)
		}
		if err := Write(dir, dir, &Change{Files: Files{"a.go": []byte("new")}, before: Files{"a.go": []byte("old")}}); err != nil {
			t.Fatal(err)
		}
		if to, err := os.Readlink(filepath.Join(dir, "a.go")); err != nil || to != "real.go" {
			t.Errorf("a.go leads to %q, %v", to, err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "real.go")); err != nil || string(got) != "new" {
			t.Errorf("real.go is %q, %v", got, err)
		}
	})
	t.Run("files that lead out of the rules", func(t *testing.T) {
		top := t.TempDir()
		rules := filepath.Join(top, "rules")
		before := map[string]string{"go.mod": "old", "go.sum": "old", "rules/a.go": "old"}
		write(t, top, before)
		for _, name := range []string{"go.mod", "go.sum"} {
			if err := os.Symlink(filepath.Join("..", name), filepath.Join(rules, name)); err != nil {
				t.Skip(err)
			}
		}
		old := Files{"go.mod": []byte("old"), "go.sum": []byte("old"), "a.go": []byte("old")}
		err := Write(top, rules, &Change{Files: Files{"go.mod": []byte("new"), "go.sum": []byte("new"), "a.go": []byte("new")}, before: old})
		linked, ok := errors.AsType[*LinkedError](err)
		if want := []string{filepath.Join(rules, "go.mod"), filepath.Join(rules, "go.sum")}; !ok || !slices.Equal(linked.Links, want) {
			t.Errorf("err = %v, want one for %q", err, want)
		}
		for name, want := range before {
			if got, err := os.ReadFile(filepath.Join(top, filepath.FromSlash(name))); err != nil || string(got) != want {
				t.Errorf("%s is %q, %v", name, got, err)
			}
		}
		// What the change leaves as it is keeps no rule out.
		if err := Write(top, rules, &Change{Files: Files{"go.mod": []byte("old"), "a.go": []byte("new")}, before: old}); err != nil {
			t.Error(err)
		}
	})
	t.Run("a file that is there", func(t *testing.T) {
		dir := t.TempDir()
		before := map[string]string{"a.go": "old"}
		write(t, dir, before)
		var taken *ErrTaken
		if err := Write(dir, dir, fresh); !errors.As(err, &taken) {
			t.Errorf("err = %v", err)
		}
		unchanged(t, dir, before)
	})
	t.Run("a file that changed meanwhile", func(t *testing.T) {
		for _, now := range []map[string]string{{"a.go": "edited"}, {}} {
			dir := t.TempDir()
			write(t, dir, now)
			err := Write(dir, dir, &Change{Files: files, before: Files{"a.go": []byte("old")}})
			if err == nil || !strings.Contains(err.Error(), "changed while golyze ran") {
				t.Errorf("err = %v", err)
			}
			unchanged(t, dir, now)
		}
	})
	t.Run("a failure half way", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can write everywhere")
		}
		dir := t.TempDir()
		before := map[string]string{"a.go": "old"}
		write(t, dir, before)
		sub := filepath.Join(dir, "sub")
		if err := os.Mkdir(sub, 0o555); err != nil {
			t.Fatal(err)
		}
		if err := Write(dir, dir, &Change{Files: files, before: Files{"a.go": []byte("old")}}); err == nil {
			t.Error("no error")
		}
		if err := os.Remove(sub); err != nil {
			t.Error(err)
		}
		unchanged(t, dir, before)
	})
}
