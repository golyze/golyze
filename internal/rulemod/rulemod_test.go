package rulemod

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	"one/one.go":       declare("one", "var Analyzer = ANALYZER"),
	"made/made.go":     declare("made", "func NewAnalyzer(only ...string) *analysis.Analyzer { return build() }\n\nfunc build() *analysis.Analyzer {\n\ta := ANALYZER\n\treturn a\n}"),
	"both/both.go":     declare("both", "var Analyzer = New(1)\n\nfunc New(n int) *analysis.Analyzer { return ANALYZER }"),
	"dir-name/x.go":    declare("other", "var Analyzer = ANALYZER"),
	"config/config.go": declare("config", "type Config struct{}\n\nfunc New(c Config, p *Config, n int, s string) *analysis.Analyzer { return ANALYZER }"),
	"many/many.go":     declare("many", "var A = ANALYZER\n\nvar B = ANALYZER"),
	"hidden/hidden.go": declare("hidden", "import \"strings\"\n\nvar Analyzer = &analysis.Analyzer{Name: strings.ToLower(\"X\"), Doc: \"d\", Run: func(*analysis.Pass) (any, error) { return nil, nil }}"),
	"none/none.go":     "package none\n\nfunc F() {}\n",
	"broken/broken.go": declare("broken", "var Analyzer = ANALYZER\n\nvar x int = \"\""),
	"internal/in/i.go": declare("in", "var Analyzer = ANALYZER"),
}

// proxy serves published in the versions v1.0.0 and v1.1.0 beside what the go
// command has.
func proxy(t *testing.T) {
	t.Helper()
	src, out := t.TempDir(), t.TempDir()
	write(t, src, published)
	at := filepath.Join(out, "example.com", "lints", "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v1.0.0", "v1.1.0"} {
		f, err := os.Create(filepath.Join(at, v+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(zip.CreateFromDir(f, module.Version{Path: "example.com/lints", Version: v}, src), f.Close()); err != nil {
			t.Fatal(err)
		}
		write(t, at, map[string]string{v + ".mod": published["go.mod"], v + ".info": `{"Version":"` + v + `","Time":"2026-01-01T00:00:00Z"}`})
	}
	write(t, at, map[string]string{"list": "v1.0.0\nv1.1.0\n"})
	before, err := exec.Command("go", "env", "GOPROXY", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	others, mods, _ := strings.Cut(strings.TrimSpace(string(before)), "\n")
	// A module cache of its own, filled from the one of the machine, so that the
	// modules of the test do not stay in that.
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(out)+",file://"+filepath.ToSlash(filepath.Join(mods, "cache", "download"))+","+others)
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOSUMDB", "off")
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
			want: Added{File: "rules.go", Expr: "one2.Analyzer", Version: "v1.1.0", Name: "one_rule"},
			in:   []string{"one2 \"example.com/lints/one\"\n", "{Own, one2.Analyzer}"},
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
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "rules")
			write(t, dir, tc.files)
			got, err := Add(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, tc.query)
			if err != nil {
				t.Fatal(err)
			}
			if got.File != tc.want.File || got.Expr != tc.want.Expr || got.Version != tc.want.Version || got.Name != tc.want.Name {
				t.Errorf("got %s %s %s %q", got.File, got.Expr, got.Version, got.Name)
			}
			for _, want := range tc.in {
				if !strings.Contains(string(got.Files[got.File]), want) {
					t.Errorf("no %q in\n%s", want, got.Files[got.File])
				}
			}
			unchanged(t, dir, tc.files)
			if err := Write(filepath.Dir(dir), dir, got.Files); err != nil {
				t.Fatal(err)
			}
			vet := exec.Command("go", "vet", ".")
			vet.Dir = dir
			if out, err := vet.CombinedOutput(); err != nil {
				t.Errorf("the module does not build: %v\n%s", err, out)
			}
			if _, err := Add(Module{Dir: dir}, tc.query); err == nil || !strings.Contains(err.Error(), "already has "+tc.want.Expr) {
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
			steps: []string{"import \"example.com/lints/config\""},
		},
		"several": {
			query: "example.com/lints/many",
			want:  []string{"more than one analyzer", "var A *analysis.Analyzer", "var B *analysis.Analyzer"},
			steps: []string{"many.A,", "many.B,"},
		},
		"a program": {
			query: "example.com/lints",
			want:  []string{"is a program", "example.com/lints/both\n", "example.com/lints/one"},
		},
		"no analyzer":  {query: "example.com/lints/none", want: []string{"no exported go/analysis analyzer", "example.com/lints/one"}},
		"no package":   {query: "example.com/lints/nothing", want: []string{"go get example.com/lints/nothing"}},
		"broken":       {query: "example.com/lints/broken", want: []string{"does not build", "broken.go"}},
		"no path":      {query: "errcheck", want: []string{"is not the import path"}},
		"a flag":       {query: "-u", want: []string{"is not the import path"}},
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
			_, err := Add(Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}, tc.query)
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
			if err := Write(dir, dir, got.Files, got.Rule, got.Test, got.Data); err != nil {
				t.Fatal(err)
			}
			test := exec.Command("go", "test", "-v", ".")
			test.Dir = dir
			if out, err := test.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: Test"+camel(name)) {
				t.Errorf("%v\n%s", err, out)
			}
			if names, err := Names([]string{dir}); err != nil || !slices.Equal(names, []string{name}) {
				t.Errorf("the names are %q, %v", names, err)
			}
			for _, again := range []string{name, "rules", "analyzers"} {
				var taken *ErrTaken
				if _, err := New(Module{Dir: dir}, again); !errors.As(err, &taken) {
					t.Errorf("%s: %v", again, err)
				}
			}
		})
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
}

func TestWrite(t *testing.T) {
	files := Files{"a.go": []byte("new"), "sub/b.go": []byte("new")}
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
			if err := Write(top, filepath.Join(top, ".golyze", "rules"), files, "a.go"); (err == nil) != tc.ok {
				t.Errorf("err = %v", err)
			}
			if entries, _ := os.ReadDir(filepath.Join(dir, "out")); len(entries) > 0 {
				t.Errorf("wrote outside the module: %v", entries)
			}
		})
	}
	t.Run("a file that is there", func(t *testing.T) {
		dir := t.TempDir()
		before := map[string]string{"a.go": "old"}
		write(t, dir, before)
		var taken *ErrTaken
		if err := Write(dir, dir, files, "a.go"); !errors.As(err, &taken) {
			t.Errorf("err = %v", err)
		}
		unchanged(t, dir, before)
	})
	t.Run("a failure half way", func(t *testing.T) {
		dir := t.TempDir()
		before := map[string]string{"a.go": "old", "sub": "a file where the directory goes"}
		write(t, dir, before)
		if err := Write(dir, dir, maps.Clone(files)); err == nil {
			t.Error("no error")
		}
		unchanged(t, dir, before)
	})
}
