package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/nilness"

	"github.com/golyze/golyze/internal/config"
)

// nestedTree is a module where each run finds the configurations by itself.
type nestedTree struct {
	t          *testing.T
	dir, cache string
}

func newNestedTree(t *testing.T, files map[string]string) *nestedTree {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n := &nestedTree{t: t, dir: dir, cache: t.TempDir()}
	n.put(map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"})
	n.put(files)
	return n
}

func (n *nestedTree) put(files map[string]string) {
	n.t.Helper()
	writeTree(n.t, n.dir, files)
}

func (n *nestedTree) remove(name string) {
	n.t.Helper()
	if err := os.Remove(filepath.Join(n.dir, name)); err != nil {
		n.t.Fatal(err)
	}
}

// run lints from a directory of the tree and returns "file:line rule" for
// each finding, and the log.
func (n *nestedTree) run(from, cache string, patterns ...string) ([]string, string, error) {
	n.t.Helper()
	var log strings.Builder
	res, err := Run(Options{Dir: filepath.Join(n.dir, from), Patterns: patterns, Configs: config.Nearest(Presets), CacheDir: cache, Log: &log})
	if err != nil {
		return nil, log.String(), err
	}
	out := []string{}
	for _, is := range res.Issues {
		out = append(out, fileLine(n.dir, is.Pos.Filename, is.Pos.Line)+" "+is.Rule)
	}
	for _, e := range res.Errors {
		out = append(out, e.Error())
	}
	slices.Sort(out)
	return out, log.String(), nil
}

func fileLine(dir, file string, line int) string {
	rel, _ := filepath.Rel(dir, file)
	return filepath.ToSlash(rel) + ":" + string(rune('0'+line%10))
}

// want checks the findings with the cache as earlier runs left it, again
// without a change, and with no cache.
func (n *nestedTree) want(what string, want ...string) {
	n.t.Helper()
	slices.Sort(want)
	for _, cache := range []string{n.cache, n.cache, ""} {
		got, log, err := n.run(".", cache, "./...")
		if err != nil {
			n.t.Fatalf("%s: %v", what, err)
		}
		if !slices.Equal(got, want) {
			n.t.Errorf("%s (cache %q):\n%s\nwant\n%s\n%s", what, cache, strings.Join(got, "\n"), strings.Join(want, "\n"), log)
		}
	}
	if _, log, _ := n.run(".", n.cache, "./..."); !strings.Contains(log, "no change since the last run") {
		n.t.Errorf("%s: a run without changes did not end at once:\n%s", what, log)
	}
}

func (n *nestedTree) wantError(from string, want ...string) {
	n.t.Helper()
	for _, cache := range []string{n.cache, ""} {
		out, _, err := n.run(from, cache, "./...")
		if _, ok := errors.AsType[*ConfigError](err); !ok {
			n.t.Fatalf("got %v, %v; want a configuration error", out, err)
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				n.t.Errorf("error %q does not have %q", err, w)
			}
		}
	}
}

func removes(pkg string) string {
	return "package " + pkg + "\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n"
}

// drops is a file of package pkg that ignores the result of a pure function.
func drops(pkg string) string {
	return "package " + pkg + "\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\") }\n"
}

func TestNearestConfiguration(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		".golyze.yaml":                  "rules:\n  staticcheck/SA4017: error\n  unused/unused-object: warning\n",
		"n.go":                          drops("m"),
		"services/billing/.golyze.yaml": "rules:\n  staticcheck/SA4017: off\n",
		"services/billing/main.go":      drops("billing") + "\nvar v = 1\n",
		"services/billing/sub/s.go":     drops("sub"),
		"services/other/o.go":           drops("other"),
	})
	const root, other, sub, billing = "n.go:5 staticcheck/SA4017", "services/other/o.go:5 staticcheck/SA4017", "services/billing/sub/s.go:5 staticcheck/SA4017", "services/billing/main.go:5 staticcheck/SA4017"
	const global = "services/billing/main.go:7 unused/unused-object"
	n.want("off in billing", root, other)
	got, _, err := n.run("services/billing", n.cache, "../../...")
	if err != nil || !slices.Equal(got, []string{root, other}) {
		t.Errorf("from billing: %v, %v", got, err)
	}
	if got, _, err = n.run(".", n.cache, "services/billing/main.go"); err != nil || len(got) > 0 {
		t.Errorf("a named file: %v, %v", got, err)
	}
	n.put(map[string]string{"services/billing/.golyze.yaml": "extends: [../../.golyze.yaml]\nrules:\n  staticcheck/SA4017: off\n"})
	n.want("extends the root", root, other, global)
	n.put(map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA4017: error\n"})
	n.want("the extended file edited", root, other)
	n.remove("services/billing/.golyze.yaml")
	n.want("removed", root, other, sub, billing)
	n.put(map[string]string{"services/billing/sub/.golyze.yaml": "{}\n"})
	n.want("added below", root, other, billing)
	n.put(map[string]string{"services/.golyze.yaml": "{}\n"})
	n.want("added between", root)
	n.put(map[string]string{"services/other/o.go": drops("other") + "\n"})
	n.want("a file edited", root)
}

// The file system above the module decides too, though no run stamps its
// directories.
func TestConfigurationAboveTheModule(t *testing.T) {
	n := newNestedTree(t, map[string]string{"n.go": drops("m")})
	mod := &nestedTree{t: t, dir: filepath.Join(n.dir, "mod"), cache: n.cache}
	mod.put(map[string]string{"go.mod": "module example.com/mod\n\ngo 1.27\n", "a.go": "package mod\n\nimport \"errors\"\n\nfunc F() { errors.New(\"x\") }\n"})
	const found = "a.go:5 staticcheck/SA4017"
	mod.want("the default rules", found)
	n.put(map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA4017: off\n"})
	mod.want("added above")
	n.remove(".golyze.yaml")
	mod.want("removed above", found)
}

func TestPathsOfAnExtendedConfiguration(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		".golyze.yaml":     "rules:\n  staticcheck/SA4017: error\noverrides:\n  - files: [\"svc/gen/**\"]\n    rules: { staticcheck/SA4017: off }\nignores: [\"svc/skip/**\"]\n",
		"svc/.golyze.yaml": "extends: [../.golyze.yaml]\noverrides:\n  - files: [\"own/**\"]\n    rules: { staticcheck/SA4017: off }\n",
		"svc/gen/a.go":     drops("gen"), "svc/own/a.go": drops("own"), "svc/skip/a.go": drops("skip"), "svc/svc/gen/a.go": drops("gen"),
	})
	n.want("globs of the root", "svc/svc/gen/a.go:5 staticcheck/SA4017")
}

func TestMistakesInNestedConfigurations(t *testing.T) {
	n := newNestedTree(t, map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA4017: error\n", "n.go": drops("m"), "a/a.go": drops("a"), "b/b.go": drops("b"), "docs/README": ""})
	n.put(map[string]string{"a/.golyze.yaml": "rules:\n  staticcheck/SA40177: error\n"})
	n.wantError(".", "a/.golyze.yaml:2: unknown rule \"staticcheck/SA40177\"")
	n.wantError("a", "a/.golyze.yaml:2")
	if _, _, err := n.run("b", n.cache, "."); err != nil {
		t.Errorf("a mistake that applies to no linted file: %v", err)
	}
	if _, _, err := n.run("a", n.cache, "../b"); err != nil {
		t.Errorf("a mistake where the run starts, which applies to no linted file: %v", err)
	}
	n.put(map[string]string{"b/.golyze.yaml": "rule: {}\n", "a/.golyze.yaml": "rules: [\n"})
	n.wantError(".", "a/.golyze.yaml", "b/.golyze.yaml")
	n.remove("a/.golyze.yaml")
	n.remove("b/.golyze.yaml")
	n.put(map[string]string{"docs/.golyze.yaml": "rule: {}\n"})
	n.want("a mistake beside no Go file", "n.go:5 staticcheck/SA4017", "a/a.go:5 staticcheck/SA4017", "b/b.go:5 staticcheck/SA4017")
}

// A configuration takes rules from the files that it extends, and a rule that it
// does not see belongs to another one.
func TestNestedRulesOfSeveralModules(t *testing.T) {
	src := func(pkg string) string {
		return "package " + pkg + "\n\nimport \"os\"\n\nvar A = os.Getenv(\"X\")\n\nvar B, _ = os.LookupEnv(\"X\")\n\n//golyze:ignore local/call -- the test\nvar C = os.Getenv(\"X\")\n"
	}
	n := newNestedTree(t, map[string]string{
		".golyze.yaml": "rules:\n  local/call: error\n", ".golyze/rules/go.mod": "module r\n",
		"m.go": src("m"), "b/b.go": "package b\n\nimport \"os\"\n\nvar A = os.Getenv(\"X\")\n", "c/c.go": src("c"), "b/.golyze.yaml": "{}\n",
		"c/.golyze.yaml": "extends: [../.golyze.yaml]\nrules:\n  local/more: error\n", "c/.golyze/rules/go.mod": "module r\n",
	})
	useGoRules(t, callRule("call", "os.Getenv"), callRule("more", "os.LookupEnv"))
	GoRuleModules, GoRuleCounts = []string{filepath.Join(n.dir, ".golyze", "rules"), filepath.Join(n.dir, "c", ".golyze", "rules")}, []int{1, 1}
	t.Cleanup(func() { GoRuleModules, GoRuleCounts = nil, nil })
	n.want("each its own", "m.go:5 local/call", "c/c.go:5 local/call", "c/c.go:7 local/more")
	n.put(map[string]string{"b/.golyze.yaml": "rules:\n  local/more: error\n"})
	n.wantError(".", "b/.golyze.yaml:2: unknown rule \"local/more\"; it belongs to "+filepath.Join(n.dir, "c/.golyze.yaml"))
	n.put(map[string]string{"b/.golyze.yaml": "{}\n"})
	GoRules[1].Name = "call"
	n.wantError(".", "local/call is defined twice, in "+filepath.Join(n.dir, ".golyze", "rules")+" and in "+filepath.Join(n.dir, "c", ".golyze", "rules"))
	GoRuleModules, GoRuleCounts = GoRuleModules[:1], []int{2}
	n.remove("c/.golyze.yaml")
	n.wantError(".", "local/call is twice in the Analyzers of "+filepath.Join(n.dir, ".golyze", "rules")+": ")
	GoRules[1].Run = nilness.Analyzer.Run
	n.wantError(".", "local/call is defined twice in the Analyzers of "+filepath.Join(n.dir, ".golyze", "rules")+", by github.com/golyze/golyze/internal/engine and by golang.org/x/tools/go/analysis/passes/nilness")
}

// Without Options.Golyzes, a configuration that turns on a Go rule of others
// is an error rather than a rule that does not run. With it, see
// TestGoRulesOfSeveralConfigurations.
func TestNestedGoRules(t *testing.T) {
	n := newNestedTree(t, map[string]string{".golyze.yaml": "{}\n", "m.go": "package m\n", "a/a.go": "package a\n", "a/.golyze.yaml": "rules:\n  local/r: error\n", "a/.golyze/rules/go.mod": "module r\n"})
	n.wantError(".", "a/.golyze.yaml:2", "local/r")
	n.put(map[string]string{"a/.golyze.yaml": "rules:\n  local/r: off\n"})
	n.want("off")

	// The Go rules of a directory above are not a mistake in a nested one,
	// though the go.mod there is linted with the configuration beside it.
	n.put(map[string]string{"a/.golyze.yaml": "{}\n", ".golyze.yaml": "rules:\n  local/r: error\n", ".golyze/rules/go.mod": "module r\n"})
	if got, _, err := n.run("a", n.cache, "."); err != nil || len(got) > 0 {
		t.Errorf("below Go rules: %v, %v", got, err)
	}

	t.Cleanup(func() { GoRules, GoRuleModules, GoRuleCounts, IsWorker = nil, nil, nil, false })
	GoRuleModules = []string{filepath.Join(n.dir, ".golyze", "rules")}
	GoRules, GoRuleCounts, IsWorker = []*analysis.Analyzer{identRule("r", "bad", func(*analysis.Pass) bool { return true })}, []int{1}, true
	n.put(map[string]string{"m.go": "package m\n\nvar bad = 1\n", "a/a.go": "package a\n\nvar bad = 1\n", "b/b.go": "package b\n\nvar bad = 1\n", "b/.golyze.yaml": "extends: [../.golyze.yaml]\n"})
	n.want("the rules this golyze has", "m.go:3 local/r", "b/b.go:3 local/r")
	n.put(map[string]string{"a/.golyze.yaml": "rules:\n  local/r: error\n"})
	n.wantError(".", "a/.golyze.yaml:2")
}

func TestNestedOptions(t *testing.T) {
	branch := func(pkg string) string {
		return "package " + pkg + "\n\nfunc GetAbc() {}\n"
	}
	initialisms := func(list string) string {
		return "rules:\n  staticcheck/ST1003: { level: error, options: { initialisms: [" + list + "] } }\n"
	}
	n := newNestedTree(t, map[string]string{".golyze.yaml": initialisms("QQ"), "m.go": branch("m"), "a/a.go": branch("a"), "a/.golyze.yaml": initialisms("ABC"), "b/b.go": branch("b"), "b/.golyze.yaml": initialisms("XY")})
	n.want("a list of its own", "a/a.go:3 staticcheck/ST1003")
	n.put(map[string]string{"b/.golyze.yaml": initialisms("ABC")})
	n.want("edited", "a/a.go:3 staticcheck/ST1003", "b/b.go:3 staticcheck/ST1003")
}

// The rules that a package's configuration turns off run there all the same
// for the facts that others need.
func TestNestedRulesWithFacts(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		".golyze.yaml":   "rules:\n  staticcheck/SA4017: error\n",
		"lib/lib.go":     "package lib\n\nimport \"fmt\"\n\n// Old does nothing.\n//\n// Deprecated: use nothing.\nfunc Old() {}\n\nfunc Logf(format string, args ...any) { fmt.Printf(format, args...) }\n",
		"a/.golyze.yaml": "rules:\n  staticcheck/SA1019: error\n  govet/printf: error\n",
		"a/a.go":         "package a\n\nimport \"example.com/m/lib\"\n\nfunc F() {\n\tlib.Old()\n\tlib.Logf(\"%d\", \"x\")\n}\n",
	})
	n.want("facts of a package without the rules", "a/a.go:6 staticcheck/SA1019", "a/a.go:7 govet/printf")
	n.put(map[string]string{"lib/lib.go": "package lib\n\nfunc Old() {}\n\nfunc Logf(format string, args ...any) {}\n"})
	n.want("no facts any more")
}

func TestNestedBuilds(t *testing.T) {
	tags := func(tag string) string { return "builds:\n  default: { tags: [" + tag + "] }\n" }
	n := newNestedTree(t, map[string]string{".golyze.yaml": "{}\n", "m.go": "package m\n", "e2e/.golyze.yaml": tags("e2e") + "rules:\n  staticcheck/SA4017: error\n", "e2e/e.go": "//go:build e2e\n\n" + drops("e2e"), "gen/.golyze.yaml": tags("other"), "gen/main.go": "//go:build ignore\n\npackage main\n"})
	n.wantError(".", filepath.Join(n.dir, ".golyze.yaml")+" sets no build tags", filepath.Join(n.dir, "e2e/.golyze.yaml")+" sets the build tags e2e")
	n.wantError("e2e/..", "different builds")
	for _, args := range [][2]string{{".", "./e2e"}, {"e2e", "."}, {".", "e2e/e.go"}, {".", "./e2e/..."}} {
		got, _, err := n.run(args[0], n.cache, args[1])
		if err != nil || !slices.Equal(got, []string{"e2e/e.go:7 staticcheck/SA4017"}) {
			t.Errorf("%v: %v, %v", args, got, err)
		}
	}
	// With no other file, the tags of the start are not asked for.
	n.remove("m.go")
	n.want("only one build has files", "e2e/e.go:7 staticcheck/SA4017")
}

func TestNestedConfigurationWithoutTests(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		".golyze.yaml": "ignores: [\"**/*_test.go\"]\nrules:\n  unused/unused-object: error\n", "m.go": "package m\n\nfunc onlyTested() {}\n", "m_test.go": "package m\n\nvar _ = onlyTested\n",
		"a/.golyze.yaml": "rules:\n  unused/unused-object: error\n  staticcheck/SA4017: error\n", "a/a.go": "package a\n\nfunc onlyTested() {}\n", "a/a_test.go": "package a\n\nimport \"strings\"\n\nfunc init() { onlyTested(); strings.ToUpper(\"x\") }\n",
	})
	n.want("tests in a only", "m.go:3 unused/unused-object", "a/a_test.go:5 staticcheck/SA4017")
}

// A glob of an extended file in a subdirectory, `**/*_test.go` too, is about the
// files below that directory.
func TestGlobsOfAnExtendedConfigurationInASubdirectory(t *testing.T) {
	src := func(pkg string) string {
		return "package " + pkg + "\n\nfunc onlyTested() {}\n"
	}
	test := func(pkg string) string {
		return "package " + pkg + "\n\nimport \"strings\"\n\nfunc init() { onlyTested(); strings.ToUpper(\"x\") }\n"
	}
	n := newNestedTree(t, map[string]string{
		".golyze.yaml":   "extends: [./lint/base.yaml]\nrules:\n  unused/unused-object: error\n  staticcheck/SA4017: error\n",
		"lint/base.yaml": "ignores: [\"**/*_test.go\"]\n",
		"a/a.go":         src("a"), "a/a_test.go": test("a"), "lint/l/l.go": src("l"), "lint/l/l_test.go": test("l"),
	})
	for range 2 {
		n.want("tests outside lint", "a/a_test.go:5 staticcheck/SA4017", "lint/l/l.go:3 unused/unused-object")
	}
}

func TestNestedBuildsOfTestsThatTheirConfigurationIgnores(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		".golyze.yaml": "{}\n", "m.go": "package m\n",
		"e2e/.golyze.yaml": "builds:\n  default: { tags: [e2e] }\nignores: [\"**/*_test.go\"]\n",
		"e2e/e_test.go":    "//go:build e2e\n\npackage e2e\n",
	})
	n.want("no file of the other build")
}

// go list does not mention a directory whose files the build tags leave out,
// so what is there decides nothing about the packages, but it decides whether
// the run has one build.
func TestNestedBuildsOfFilesLeftOut(t *testing.T) {
	const tagged = "builds:\n  default: { tags: [e2e] }\n"
	files := map[string]string{".golyze.yaml": "{}\n", "m.go": "package m\n", "e2e/.golyze.yaml": "extends: [../base.yaml]\n", "base.yaml": "{}\n", "e2e/e.go": "//go:build e2e\n\npackage e2e\n"}
	for _, tc := range []struct {
		name          string
		before, after map[string]string
	}{
		{"the configuration", nil, map[string]string{"e2e/.golyze.yaml": tagged}},
		{"the configuration and a Go file", nil, map[string]string{"e2e/.golyze.yaml": tagged, "m.go": "package m\n\nvar X = 1\n"}},
		{"what it extends", nil, map[string]string{"base.yaml": tagged}},
		{"what it extends, which had a mistake", map[string]string{"base.yaml": "rulse: {}\n"}, map[string]string{"base.yaml": tagged}},
		{"the constraint", map[string]string{"e2e/.golyze.yaml": tagged, "e2e/e.go": "//go:build ignore\n\npackage e2e\n"}, map[string]string{"e2e/e.go": "//go:build e2e\n\npackage e2e\n"}},
	} {
		n := newNestedTree(t, files)
		n.put(tc.before)
		for range 2 {
			if got, _, err := n.run(".", n.cache, "./..."); err != nil || len(got) > 0 {
				t.Errorf("%s: %v, %v before", tc.name, got, err)
			}
		}
		n.put(tc.after)
		t.Log(tc.name)
		n.wantError(".", "different builds", "e2e/.golyze.yaml")
	}
	n := newNestedTree(t, files)
	n.put(map[string]string{"e2e/.golyze.yaml": tagged})
	for _, pattern := range []string{"example.com/m/...", "example.com/...", "example.com/m...", "work", "./..."} {
		if _, _, err := n.run(".", n.cache, ".", pattern); err == nil || !strings.Contains(err.Error(), "different builds") {
			t.Errorf("%s: %v", pattern, err)
		}
	}
}

func TestNestedBuildsOfADirectoryThatGoModIgnores(t *testing.T) {
	n := newNestedTree(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n\nignore ./gen\n", ".golyze.yaml": "{}\n", "m.go": "package m\n", "gen/.golyze.yaml": "builds:\n  default: { tags: [x] }\n", "gen/g.go": "package gen\n"})
	n.want("./... has no package there")
}

// What is stored for a package tells nothing of the other configurations.
func TestCommentThatNamesARuleOfAnotherConfiguration(t *testing.T) {
	useGoRules(t, callRule("noremove", "os.Remove"))
	t.Cleanup(func() { GoRuleModules, GoRuleCounts = nil, nil })
	GoRuleCounts = []int{1} // of a module that no configuration sees yet
	n := newNestedTree(t, map[string]string{".golyze.yaml": "{}\n", "a/a.go": "package a\n\n//golyze:ignore local/noremove -- it is needed\nvar X = 1\n", "b/b.go": "package b\n"})
	text := func() string {
		res, err := Run(Options{Dir: n.dir, Configs: config.Nearest(Presets), CacheDir: n.cache})
		if err != nil || len(res.Issues) != 1 {
			t.Fatalf("%v, %v", res, err)
		}
		return res.Issues[0].Text
	}
	before := text()
	n.put(map[string]string{"b/.golyze.yaml": "rules:\n  local/noremove: error\n", "b/.golyze/rules/go.mod": "module r\n"})
	GoRuleModules, GoRuleCounts = []string{filepath.Join(n.dir, "b", ".golyze", "rules")}, []int{1}
	if after := text(); after != before {
		t.Errorf("%q, and %q after another configuration has the rule", before, after)
	}
	n.cache = ""
	if after := text(); after != before {
		t.Errorf("%q, and %q without a cache", before, after)
	}
}
