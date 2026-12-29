package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

// writeFiles writes files, given by their paths in dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// realTemp is a temporary directory by the name that the go command prints.
func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestContent compares the rules of two checkouts, of which one has a change.
func TestContent(t *testing.T) {
	base := map[string]string{
		"rules/go.mod":              "module example.com/rules\n\ngo 1.26\n\nrequire (\n\texample.com/m v0.0.0\n\texample.com/unused v0.0.0\n)\n\nreplace (\n\texample.com/m => ..\n\texample.com/unused => ../unused\n)\n",
		"rules/rules.go":            "package rules\n\nimport (\n\t_ \"example.com/m/lib\"\n\t_ \"example.com/rules/words\"\n)\n",
		"rules/rules_test.go":       "package rules\n",
		"rules/words/words.go":      "package words\n\nimport _ \"embed\"\n\n//go:embed list.txt extra\nvar list string\n",
		"rules/words/list.txt":      "a\n",
		"rules/words/extra/one.txt": "a\n",
		"rules/words/notes.txt":     "a\n",
		"go.mod":                    "module example.com/m\n\ngo 1.26\n",
		"lib/lib.go":                "package lib\n",
		"lib/later.go":              "//go:build go1.999\n\npackage lib\n",
		"app/app.go":                "package app\n",
		"unused/go.mod":             "module example.com/unused\n\ngo 1.26\n",
	}
	of := func(t *testing.T, change map[string]string, env ...string) (content, string, error) {
		t.Helper()
		root, work := realTemp(t), realTemp(t)
		writeFiles(t, root, base)
		writeFiles(t, root, change)
		writeFiles(t, work, map[string]string{
			"go.mod":  "module golyze.local/worker\n\ngo 1.26\n",
			"main.go": "package main\n\nimport _ \"example.com/rules\"\n\nfunc main() {}\n",
			"go.work": "go 1.26\n\nuse (\n\t" + quote(work) + "\n\t" + quote(filepath.Join(root, "rules")) + "\n)\n",
		})
		env = append(append(os.Environ(), "GOWORK="+filepath.Join(work, "go.work"), "GOFLAGS=-mod=readonly", "GOTMPDIR="+t.TempDir()), env...)
		c, err := contentOf(Options{}, work, source{dir: "/golyze"}, []string{"example.com/rules"}, "go 1.26", &modfile.File{}, env)
		return c, root, err
	}
	first, root, err := of(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "rules"); len(first.dirs) != 2 || first.dirs["example.com/rules"] != want || first.dirs["example.com/m"] != root {
		t.Errorf("the modules are in %q", first.dirs)
	}
	for _, tc := range []struct {
		name string
		file string
		text string
		env  string
		same bool
	}{
		{name: "nothing", same: true},
		{name: "a test", file: "rules/rules_test.go", text: "package rules\n\nvar T int\n", same: true},
		{name: "a file that nothing embeds", file: "rules/words/notes.txt", text: "b\n", same: true},
		{name: "a package that no rule imports", file: "app/app.go", text: "package app\n\nvar X int\n", same: true},
		{name: "a variable of the go command about its own files", env: "GOBIN=/somewhere", same: true},
		{name: "a rule", file: "rules/rules.go", text: base["rules/rules.go"] + "\nvar X int\n"},
		{name: "a file more", file: "rules/more.go", text: "package rules\n"},
		{name: "the language version of the rules", file: "rules/go.mod", text: strings.Replace(base["rules/go.mod"], "go 1.26", "go 1.25", 1)},
		{name: "an embedded file", file: "rules/words/list.txt", text: "b\n"},
		{name: "a file more in an embedded directory", file: "rules/words/extra/two.txt", text: "a\n"},
		{name: "an imported package of a replaced module", file: "lib/lib.go", text: "package lib\n\nvar X int\n"},
		{name: "which files of it count", file: "lib/later.go", text: "//go:build go1.1\n\npackage lib\n"},
		{name: "the language version of a replaced module", file: "go.mod", text: "module example.com/m\n\ngo 1.25\n"},
		{name: "a setting of the compiler", env: "GOARM64=v8.1\x00GOAMD64=v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := map[string]string{}
			if tc.file != "" {
				change[tc.file] = tc.text
			}
			var env []string
			if tc.env != "" {
				env = strings.Split(tc.env, "\x00")
			}
			second, _, err := of(t, change, env...)
			if err != nil {
				t.Fatal(err)
			}
			if (second.sum == first.sum) != tc.same {
				t.Errorf("the content is the same: %v, want %v", second.sum == first.sum, tc.same)
			}
		})
	}
	for name, change := range map[string]map[string]string{
		"cgo":                      {"lib/lib.go": "package lib\n\n// #include \"../app/n.h\"\nimport \"C\"\n", "app/n.h": ""},
		"assembly":                 {"rules/words/a.s": ""},
		"a package that is broken": {"rules/rules.go": "package rules\n\nimport _ \"example.com/m/none\"\n"},
	} {
		if c, _, err := of(t, change, "CGO_ENABLED=1"); err == nil {
			t.Errorf("%s: the content is %s, want an error", name, c.sum)
		}
	}
}

func TestContentOfRelease(t *testing.T) {
	c := content{sum: "x", lang: "go1.27"}
	full, pre := c.same(false, Release{}), c.same(true, Release{Go: "go1.27.3", Sum: "s"})
	if full == "" || pre == "" || full == pre || pre == c.same(true, Release{Go: "go1.27.4", Sum: "s"}) {
		t.Errorf("a full build is %q, one from a release %q", full, pre)
	}
	if got := c.same(true, Release{Go: "go1.28.0", Sum: "s"}); got != "" {
		t.Errorf("a release of a later language version gives %q, want nothing", got)
	}
}

// TestSameRules has two checkouts with the same rules in one cache.
func TestSameRules(t *testing.T) {
	if testing.Short() {
		t.Skip("builds golyze")
	}
	src, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(src, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	mf, err := readMod(src)
	if err != nil {
		t.Fatal(err)
	}
	a, b, cacheDir := realTemp(t), realTemp(t), t.TempDir()
	for _, dir := range []string{a, b} {
		writeFiles(t, dir, map[string]string{
			"go.mod":               "module example.com/m\n\ngo 1.27\n\nrequire golang.org/x/mod " + required(t, mf, "golang.org/x/mod") + "\n",
			"go.sum":               string(sum),
			".golyze.yaml":         "rules:\n  local/r: error\n",
			"main.go":              "package main\n\nimport _ \"golang.org/x/mod/semver\"\n\nfunc main() {}\n",
			"boom/boom.go":         "package boom\n",
			".golyze/rules/go.mod": "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n",
			".golyze/rules/go.sum": string(sum),
			".golyze/rules/rules.go": `package rules

import (
	"os"

	"golang.org/x/tools/go/analysis"
)

// list is a fact about a package in the module cache, whose entry in the cache is for
// every module that imports it.
type list struct{ Text string }

func (*list) AFact() {}

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", FactTypes: []analysis.Fact{new(list)}, Run: func(pass *analysis.Pass) (any, error) {
	switch pass.Pkg.Name() {
	case "boom":
		panic("boom")
	case "semver":
		b, err := os.ReadFile("banned.txt")
		pass.ExportPackageFact(&list{string(b)})
		return nil, err
	}
	for _, p := range pass.Pkg.Imports() {
		var l list
		if pass.ImportPackageFact(p, &l) {
			pass.Reportf(pass.Files[0].Name.Pos(), "%s, %s", l.Text, extra())
		}
	}
	return nil, nil
}}}
`,
			".golyze/rules/extra.go": "package rules\n\nfunc extra() string { return \"no extra\" }\n",
		})
	}
	// Those of the two checkouts have to differ.
	writeFiles(t, a, map[string]string{"banned.txt": "banned in a"})
	writeFiles(t, b, map[string]string{"banned.txt": "banned in b"})

	build := func(dir string) (string, Info) {
		t.Helper()
		bin, err := Build(Options{CacheDir: cacheDir, RuleDirs: []string{filepath.Join(dir, ".golyze", "rules")}, SourceDir: src, BuildID: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return bin, InfoOf(bin)
	}
	// Both use the cache of results.
	run := func(dir, bin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"run", "--format", "text"}, args...)...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOLYZE_CACHE="+cacheDir, "GOLYZE_STATE="+os.DevNull)
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	oneFile := func(x, y string) bool {
		t.Helper()
		fx, errX := os.Stat(x)
		fy, errY := os.Stat(y)
		if errX != nil || errY != nil {
			t.Fatal(errX, errY)
		}
		return os.SameFile(fx, fy)
	}

	binA, infoA := build(a)
	binB, infoB := build(b)
	if binA == binB || !oneFile(binA, binB) {
		t.Errorf("%s and %s are not two names of one file (%s)", binA, binB, infoA.Alone)
	}
	if infoA.Origin != nil || infoB.Origin == nil || !strings.Contains(infoB.Build(), "taken from "+filepath.Join(a, ".golyze", "rules")) {
		t.Errorf("builds: %s\n%s", infoA.Build(), infoB.Build())
	}
	opens := func(i Info) string { return strings.Join(slices.Concat(i.Opening[0].Uses, i.Held), "\n") }
	if got := opens(infoA); !strings.Contains(got, a) {
		t.Errorf("the source of the rules of a: %s", got)
	}
	if got := opens(infoB); !strings.Contains(got, b) || strings.Contains(got, a) {
		t.Errorf("the source of the rules of b: %s", got)
	}
	for _, c := range []struct{ dir, bin, want, not string }{{a, binA, "banned in a, no extra", b}, {b, binB, "banned in b, no extra", a}} {
		if out := run(c.dir, c.bin, "."); !strings.Contains(out, c.want) {
			t.Errorf("want %q:\n%s", c.want, out)
		}
		if out := run(c.dir, c.bin, "./boom"); !strings.Contains(out, filepath.Join(c.dir, ".golyze", "rules", "rules.go")+":") || strings.Contains(out, c.not) {
			t.Errorf("the stack is not of %s:\n%s", c.dir, out)
		}
	}

	// The binary stays when the checkout that it was built for is gone from the cache.
	if err := os.RemoveAll(filepath.Dir(binA)); err != nil {
		t.Fatal(err)
	}
	if bin, info := build(a); !oneFile(bin, binB) || info.Origin == nil {
		t.Errorf("the binary of b was not taken for a: %s", info.Build())
	}

	// A rule that finds its files by where its source is has to find its own.
	for dir, list := range map[string]string{a: "extra of a", b: "extra of b"} {
		writeFiles(t, dir, map[string]string{
			".golyze/rules/extra.txt": list,
			".golyze/rules/extra.go": `package rules

import (
	"os"
	"path/filepath"
	"runtime"
)

func extra() string {
	_, file, _, _ := runtime.Caller(0)
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(file), "extra.txt"))
	return string(b)
}
`,
		})
	}
	for dir, want := range map[string]string{a: "banned in a, extra of a", b: "banned in b, extra of b"} {
		bin, info := build(dir)
		if info.Same != "" || !strings.Contains(info.Alone, "extra.go:10: uses runtime.Caller") {
			t.Errorf("others can use the binary: %q, %q", info.Same, info.Alone)
		}
		if out := run(dir, bin, "."); !strings.Contains(out, want) {
			t.Errorf("want %q:\n%s", want, out)
		}
	}
}

func TestInfoAt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the paths are of Unix")
	}
	first := Info{RuleDirs: []string{"/a/.golyze/rules"}, Dirs: map[string]string{"m": "/a", "m/rules": "/a/.golyze/rules"}, Held: []string{"/a/lib/l.go:1: x", "/a/.golyze/rules/r.go:2: x", "/ab/r.go:3: x"}}
	// The second is inside the first, and its rules are elsewhere.
	second := first.at([]string{"/r"}, map[string]string{"m": "/a/b", "m/rules": "/r"})
	third := second.at([]string{"/c/.golyze/rules"}, map[string]string{"m": "/c", "m/rules": "/c/.golyze/rules"})
	if got, want := strings.Join(second.Held, "|"), "/a/b/lib/l.go:1: x|/r/r.go:2: x|/ab/r.go:3: x"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := strings.Join(third.Held, "|"), "/c/lib/l.go:1: x|/c/.golyze/rules/r.go:2: x|/ab/r.go:3: x"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	// The binary is still the first one.
	if got, want := third.Here("at /a/.golyze/rules/r.go:2"), "at /c/.golyze/rules/r.go:2"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if third.Origin.RuleDirs[0] != "/a/.golyze/rules" || first.Held[0] != "/a/lib/l.go:1: x" {
		t.Errorf("the first build is %+v, and has changed to %+v", third.Origin, first)
	}
}
