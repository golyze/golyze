package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
)

// notNeeded runs with a warm cache and returns the entries of the rules whose
// premise does not hold, as "rule module premise|found places removable".
func (n *nestedTree) notNeeded(patterns ...string) []string {
	n.t.Helper()
	res, err := Run(Options{Dir: n.dir, Patterns: patterns, Configs: config.Nearest(Presets), CacheDir: n.cache})
	if err != nil {
		n.t.Fatal(err)
	}
	out := []string{}
	for _, r := range res.NotNeeded {
		var at []string
		for _, e := range r.Config {
			at = append(at, fileLine(n.dir, e.Filename, e.Line))
		}
		gomod, _ := filepath.Rel(n.dir, r.GoMod)
		out = append(out, fmt.Sprintf("%s %s %s|%s %s %v", r.Rule, filepath.ToSlash(gomod), r.Premise, r.Found, strings.Join(at, ","), r.Removable))
	}
	return out
}

func (n *nestedTree) wantNotNeeded(what string, patterns []string, want ...string) {
	n.t.Helper()
	// The second run has no change, and takes the entries from the last one.
	for range 2 {
		if got := n.notNeeded(patterns...); !slices.Equal(got, want) {
			n.t.Errorf("%s:\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

const (
	noRemove     = "message: m\nhint: h\npattern: os.Remove($_)\n"
	belowGo122   = "premise:\n  go: \"<1.22\"\n"
	removeConfig = "rules:\n  local/r: error\n"
)

func TestPremiseOfTheGoLine(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.21\n", "m.go": removes("m"),
		"golyze.yaml": removeConfig, ".golyze/rules/r.yaml": noRemove + belowGo122,
	})
	n.want("go 1.21", "m.go:5 local/r")
	n.wantNotNeeded("go 1.21", []string{"./..."})
	// With the cache warm, only the go line changes.
	n.put(map[string]string{"go.mod": "module example.com/m\n\ngo 1.24\n"})
	n.want("go 1.24")
	n.wantNotNeeded("go 1.24", []string{"./..."}, "local/r go.mod go <1.22|1.24 golyze.yaml:2 true")
	n.put(map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n"})
	n.want("back to go 1.21", "m.go:5 local/r")
}

func TestPremiseInTwoModules(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		"go.work": "go 1.27\n\nuse (\n\t./a\n\t./b\n)\n", "go.mod": "module example.com/unused\n\ngo 1.27\n",
		"a/go.mod": "module example.com/a\n\ngo 1.21\n", "b/go.mod": "module example.com/b\n\ngo 1.24\n",
		"a/a.go": removes("a"), "b/b.go": removes("b"),
		"golyze.yaml": removeConfig, ".golyze/rules/r.yaml": noRemove + belowGo122,
	})
	got, _, err := n.run(".", n.cache, "./a/...", "./b/...")
	if err != nil || !slices.Equal(got, []string{"a/a.go:5 local/r"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	// Module a needs the entry, so nothing proposes to remove it.
	n.wantNotNeeded("two modules", []string{"./a/...", "./b/..."}, "local/r b/go.mod go <1.22|1.24 golyze.yaml:2 false")
}

func TestPremiseOfARequiredModule(t *testing.T) {
	gomod := "module example.com/m\n\ngo 1.27\n"
	with := gomod + "\nrequire example.com/dep v1.2.0\n\nreplace example.com/dep => ./dep\n"
	n := newNestedTree(t, map[string]string{
		"go.mod": with, "m.go": removes("m"),
		"dep/go.mod":  "module example.com/dep\n",
		"golyze.yaml": removeConfig, ".golyze/rules/r.yaml": noRemove + "premise:\n  require:\n    example.com/dep: \">=v1.0.0 <v2.0.0\"\n",
	})
	n.want("required", "m.go:5 local/r")
	n.put(map[string]string{"go.mod": gomod})
	n.want("not required")
	n.wantNotNeeded("not required", []string{"./..."}, "local/r go.mod example.com/dep >=v1.0.0 <v2.0.0| golyze.yaml:2 true")
}

// The version of a required module is the one on the require line, also when
// the line is indirect, go.mod replaces the module or the workspace of the run
// selects a newer one.
func TestPremiseReadsTheRequireLine(t *testing.T) {
	gomod := func(module, version string) string {
		return "module example.com/" + module + "\n\ngo 1.27\n\nrequire example.com/dep " + version + " // indirect\n\nreplace example.com/dep => ../dep\n"
	}
	n := newNestedTree(t, map[string]string{
		"go.work":  "go 1.27\n\nuse (\n\t./a\n\t./b\n)\n",
		"a/go.mod": gomod("a", "v1.2.0"), "b/go.mod": gomod("b", "v1.5.0"),
		"a/a.go": removes("a"), "b/b.go": removes("b"),
		"dep/go.mod":  "module example.com/dep\n",
		"golyze.yaml": removeConfig, ".golyze/rules/r.yaml": noRemove + "premise:\n  require:\n    example.com/dep: \"<v1.4.0\"\n",
	})
	got, _, err := n.run(".", n.cache, "./a/...", "./b/...")
	if err != nil || !slices.Equal(got, []string{"a/a.go:5 local/r"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	n.wantNotNeeded("two versions", []string{"./a/...", "./b/..."}, "local/r b/go.mod example.com/dep <v1.4.0|v1.5.0 golyze.yaml:2 false")
}

// Every configuration of a module that has the rule gets one entry together,
// and an entry of an extended file is never one to remove.
func TestPremiseAcrossConfigurations(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "m.go": removes("m"), "a/a.go": removes("a"),
		"golyze.yaml": removeConfig, "a/golyze.yaml": "extends: [../golyze.yaml]\n",
		".golyze/rules/r.yaml": noRemove + belowGo122,
	})
	n.wantNotNeeded("extended by a nested file", []string{"./..."}, "local/r go.mod go <1.22|1.24 golyze.yaml:2 false")
	n.put(map[string]string{"a/golyze.yaml": "extends: [../golyze.yaml]\nrules:\n  local/r: warning\n"})
	n.wantNotNeeded("set by two files", []string{"./..."}, "local/r go.mod go <1.22|1.24 a/golyze.yaml:3,golyze.yaml:2 true")
}

// Removing what the line names must not make the rule report anything, here
// or in another module.
func TestPremiseIsNotRemovable(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "m.go": removes("m"),
		"tools/go.mod": "module example.com/tools\n\ngo 1.21\n", "tools/t.go": removes("tools"),
		"golyze.yaml": removeConfig, ".golyze/rules/r.yaml": noRemove + belowGo122,
	})
	n.wantNotNeeded("a nested module keeps it", []string{"./..."}, "local/r go.mod go <1.22|1.24 golyze.yaml:2 false")
	// Only the go line of a module that the run does not lint changes.
	n.put(map[string]string{"tools/go.mod": "module example.com/tools\n\ngo 1.24\n"})
	n.wantNotNeeded("no module keeps it", []string{"./..."}, "local/r go.mod go <1.22|1.24 golyze.yaml:2 true")

	n.put(map[string]string{"golyze.yaml": "rules:\n  local/r: {level: error, premise: {go: \"<1.22\"}}\noverrides:\n  - files: [\"**\"]\n    rules:\n      local/r: warning\n", ".golyze/rules/r.yaml": noRemove})
	n.wantNotNeeded("an override turns it on too", []string{"./..."}, "local/r go.mod go <1.22|1.24 golyze.yaml:2,golyze.yaml:6 true")

	n.put(map[string]string{"lint/base.yaml": removeConfig, "golyze.yaml": "extends: [./lint/base.yaml]\nrules:\n  local/r: {level: error, premise: {go: \"<1.22\"}}\n"})
	n.wantNotNeeded("it replaces an entry", []string{"./..."}, "local/r go.mod go <1.22|1.24 golyze.yaml:3 false")

	// The first of two extended files applies again without the second.
	n.put(map[string]string{
		"lint/premise.yaml": "rules:\n  local/r: {level: error, premise: {go: \"<1.22\"}}\n",
		"golyze.yaml":       "extends: [./lint/base.yaml, ./lint/premise.yaml]\n",
	})
	n.wantNotNeeded("among extended files", []string{"./..."}, "local/r go.mod go <1.22|1.24 lint/premise.yaml:2 false")
}

// go spells the directories as $PWD does, which can go through a link.
func TestPremiseThroughASymbolicLink(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "m.go": removes("m"),
		"tools/go.mod": "module example.com/tools\n\ngo 1.21\n",
		"golyze.yaml":  removeConfig, ".golyze/rules/r.yaml": noRemove + belowGo122,
	})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(n.dir, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWD", link)
	n.dir = link
	n.wantNotNeeded("through a link", []string{"./..."}, "local/r go.mod go <1.22|1.24 golyze.yaml:2 false")
}

func TestPremisesThatConfigurationsDifferIn(t *testing.T) {
	config := func(premise string) string {
		return "rules:\n  local/r: {level: error, premise: " + premise + "}\n"
	}
	n := newNestedTree(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "a/a.go": removes("a"), "b/b.go": removes("b"),
		"a/golyze.yaml": config("{go: \"<1.22\"}"), "a/.golyze/rules/r.yaml": noRemove,
		"b/golyze.yaml": config("{require: {example.com/x: }}"), "b/.golyze/rules/r.yaml": noRemove,
	})
	n.wantNotNeeded("two premises", []string{"./..."},
		"local/r go.mod example.com/x| b/golyze.yaml:2 true", "local/r go.mod go <1.22|1.24 a/golyze.yaml:2 true")

	// The same part fails for both, and a module below keeps one premise only.
	n.put(map[string]string{
		"b/golyze.yaml": config("{go: \"<1.22\", require: {example.com/x: }}"),
		"a/n/go.mod":    "module example.com/n\n\ngo 1.21\n",
	})
	n.wantNotNeeded("one failing part", []string{"./..."}, "local/r go.mod go <1.22|1.24 a/golyze.yaml:2,b/golyze.yaml:2 false")
}

// Of two files of extends that set a rule, removing what the line lists must
// not bring back the first, also when the second replaces an entry itself.
func TestPremiseWithTwoExtendedFiles(t *testing.T) {
	const own = "  local/r: {level: error, premise: {go: \"<1.22\"}}\n"
	n := newNestedTree(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "m.go": removes("m"), "a/a.go": removes("a"), "b/b.go": removes("b"),
		"golyze.yaml":          "rules:\n" + own,
		"b/golyze.yaml":        "extends: [../golyze.yaml]\nrules:\n" + own,
		"a/golyze.yaml":        "extends: [../lint/base.yaml, ../b/golyze.yaml]\nrules:\n" + own,
		"lint/base.yaml":       removeConfig,
		".golyze/rules/r.yaml": noRemove,
	})
	n.wantNotNeeded("chain", []string{"./..."}, "local/r go.mod go <1.22|1.24 a/golyze.yaml:3,b/golyze.yaml:3,golyze.yaml:2 false")
}

func TestPremiseOfAGoRule(t *testing.T) {
	GoRules = []*analysis.Analyzer{{Name: "g", Doc: "g", Run: func(pass *analysis.Pass) (any, error) {
		pass.Reportf(pass.Files[0].Package, "found")
		return nil, nil
	}}}
	t.Cleanup(func() { GoRules = nil })
	n := newNestedTree(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.21\n", "m.go": "package m\n",
		"golyze.yaml": "rules:\n  local/g: {level: error, premise: {go: \"<1.22\"}}\n",
	})
	n.want("go 1.21", "m.go:1 local/g")
	n.put(map[string]string{"go.mod": "module example.com/m\n\ngo 1.24\n"})
	n.want("go 1.24")
	n.wantNotNeeded("go 1.24", []string{"./..."}, "local/g go.mod go <1.22|1.24 golyze.yaml:2 true")
}

// A rule that is not needed hides nothing, so a comment for it is not one to
// remove: the run would then differ by more than the findings of the rule.
func TestCommentForARuleThatIsNotNeeded(t *testing.T) {
	n := newNestedTree(t, map[string]string{
		"go.mod":               "module example.com/m\n\ngo 1.24\n",
		"m.go":                 "package m\n\nimport \"os\"\n\n//golyze:ignore local/r -- the test\nfunc F() { os.Remove(\"x\") }\n",
		"golyze.yaml":          removeConfig + "  golyze/unused-suppression: error\n",
		".golyze/rules/r.yaml": noRemove + belowGo122,
	})
	n.want("comment")
}

func TestPremiseMistakes(t *testing.T) {
	const inConfig = "rules:\n  local/r:\n    level: error\n    premise: {go: \"<1.22\"}\n"
	n := newNestedTree(t, map[string]string{
		"m.go": "package m\n", "golyze.yaml": inConfig, ".golyze/rules/r.yaml": noRemove,
	})
	// golyze.yaml can give a pattern rule that declares none a premise.
	n.wantNotNeeded("in golyze.yaml", []string{"./..."}, "local/r go.mod go <1.22|1.27 golyze.yaml:2 true")
	n.put(map[string]string{".golyze/rules/r.yaml": noRemove + belowGo122})
	n.wantError(".", "golyze.yaml:2: local/r: premise is declared both here and in "+filepath.Join(n.dir, ".golyze/rules/r.yaml"))
	n.put(map[string]string{".golyze/rules/r.yaml": noRemove + "premise: {gotoolchain: \"<1.22\"}\n"})
	n.wantError(".", "r.yaml:4: premise: unknown key \"gotoolchain\"")
	n.put(map[string]string{".golyze/rules/r.yaml": noRemove, "golyze.yaml": "rules:\n  modernize/any: {level: error, premise: {go: \"<1.22\"}}\n"})
	n.wantError(".", "modernize/any: premise is only for the repository's own rules")
	n.put(map[string]string{"golyze.yaml": "rules:\n  local/r: error\noverrides:\n  - files: [\"**\"]\n    rules:\n      local/r: {level: error, premise: {go: \"<1.22\"}}\n"})
	n.wantError(".", "golyze.yaml:6: rules: local/r: premise is allowed under rules only")
	n.put(map[string]string{"golyze.yaml": "rules:\n  local/r: {level: error, premise: {go: \"1.22.x\"}}\n"})
	n.wantError(".", "golyze.yaml:2: rules: local/r: premise: go: cannot read")
}

func TestStyleMistakes(t *testing.T) {
	const inConfig = "rules:\n  local/r:\n    level: error\n    style: false\n"
	n := newNestedTree(t, map[string]string{
		"m.go": "package m\n", "golyze.yaml": inConfig, ".golyze/rules/r.yaml": noRemove + "style: true\n",
	})
	n.wantError(".", "golyze.yaml:2: local/r: style belongs in the file of a pattern rule, "+filepath.Join(n.dir, ".golyze/rules/r.yaml"))
	n.put(map[string]string{"golyze.yaml": "rules:\n  modernize/any: {level: error, style: true}\n"})
	n.wantError(".", "modernize/any: style is only for the repository's own rules")
	n.put(map[string]string{"golyze.yaml": "rules:\n  local/r: error\noverrides:\n  - files: [\"**\"]\n    rules:\n      local/r: {level: error, style: true}\n"})
	n.wantError(".", "golyze.yaml:6: rules: local/r: style is allowed under rules only")
}
