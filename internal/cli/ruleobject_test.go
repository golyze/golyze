package cli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What golyze run and golyze rule test say of a name of object.
func TestRuleObjectNames(t *testing.T) {
	const examples = "examples:\n  invalid: ['func f() { _, _ = os.ReadFile(\"x\") }']\n  valid: ['func f() {}']\n"
	rule := func(names string) string {
		return "message: m\nhint: h\npattern: $f($*_)\nwhere:\n  f: { object: { in: [os.ReadFile, " + names + "] } }\n" + examples
	}
	const fromOption = "options:\n  functions: { type: \"[]string\", default: [os.ReadFile] }\n" +
		"message: m\nhint: h\npattern: $f($*_)\nwhere:\n  f: { object: { in: $options.functions } }\n" + examples
	for _, tc := range []struct {
		name, rule, config string
		more               map[string]string
		testCode, runCode  int
		// test and run are what the output has.
		test, run string
	}{
		{
			name: "a likely typo", rule: rule("os.ReadFil"), testCode: 1, runCode: 2,
			test: "r.yaml:5: local/r: object \"os.ReadFil\" matches nothing: package os has no ReadFil; did you mean os.ReadFile?\n",
			run:  "r.yaml:5: local/r: object \"os.ReadFil\" matches nothing: package os has no ReadFil; did you mean os.ReadFile?\n",
		},
		{
			name: "a likely typo in golyze.yaml", rule: fromOption,
			config:   "rules:\n  local/r:\n    level: error\n    options: { functions: [os.ReadFile, os.ReadFil] }\n",
			testCode: 1, runCode: 2,
			test: "golyze.yaml:2: local/r: object \"os.ReadFil\" matches nothing",
			run:  "golyze.yaml:2: local/r: object \"os.ReadFil\" matches nothing",
		},
		{
			name: "no close name", rule: rule("os.Foobar"), testCode: 1, runCode: 1,
			test: "object \"os.Foobar\" matches nothing: package os has no Foobar\n",
		},
		{
			name: "a package's name for its path", rule: rule("filepath.Glob"), testCode: 1, runCode: 1,
			test: "object \"filepath.Glob\" matches nothing: there is no package filepath; did you mean path/filepath.Glob?\n",
		},
		{
			name: "a module of the repository starts so", rule: rule("filepath.Glob"), testCode: 0, runCode: 1,
			more: map[string]string{"tools/go.mod": "module filepath\n\ngo 1.27\n"},
			test: "ok   local/r (1 invalid, 1 valid)\nnote ",
		},
		{
			name: "a package that is not in the build", rule: rule("nosuch.Thing"), testCode: 0, runCode: 1,
			test: "ok   local/r (1 invalid, 1 valid)\nnote ",
		},
		{
			name: "a package of the module", rule: rule("example.com/m.Nope"), testCode: 0, runCode: 1,
			test: "ok   local/r (1 invalid, 1 valid)\n",
		},
		{
			name: "an alias in some builds", rule: rule("(encoding/json.Marshaler).MarshalJSON, (encoding/json.RawMessage).MarshalJSON"),
			testCode: 0, runCode: 1, test: "ok   local/r",
		},
		{
			name: "golang.org/x", rule: rule("golang.org/x/sys/cpu.HasXSAVE"),
			testCode: 0, runCode: 1, test: "ok   local/r",
		},
		{
			name: "of a release without a close name", rule: rule("net/url.MustParse, (hash/maphash.Hasher).Hash, (testing.common).ArtifactDir"),
			testCode: 1, runCode: 1,
			// The installed Go lacks it too.
			test: "object \"net/url.MustParse\" matches nothing",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := tc.config
			if config == "" {
				config = "rules:\n  local/r: error\n"
			}
			files := map[string]string{
				"go.mod":               goMod,
				"golyze.yaml":          config,
				".golyze/rules/r.yaml": tc.rule,
				"a.go":                 "package a\n\nimport \"os\"\n\nfunc A() { _, _ = os.ReadFile(\"x\") }\n",
			}
			maps.Copy(files, tc.more)
			module(t, files)
			code, stdout, stderr := run("rule", "test")
			if code != tc.testCode || !strings.Contains(stdout, tc.test) {
				t.Errorf("rule test: exit %d\n%s%s", code, stdout, stderr)
			}
			code, stdout, stderr = run("run")
			if code != tc.runCode || !strings.Contains(stderr, tc.run) || strings.Contains(stderr, "matches nothing") != (tc.run != "") {
				t.Errorf("run: exit %d\n%s%s", code, stdout, stderr)
			}
		})
	}
}

// A module named http, beside the one that a run is in and in no go.work.
func TestRuleObjectNamesModuleWithoutDot(t *testing.T) {
	module(t, map[string]string{
		".git/HEAD":            "ref: refs/heads/main\n",
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: $f($*_)\nwhere:\n  f: { object: { in: [http.Get] } }\n",
		"web/go.mod":           "module http\n\ngo 1.27\n",
		"web/http.go":          "package http\n\nfunc Get() {}\n",
		"app/go.mod":           "module example.com/app\n\ngo 1.27\n",
		"app/a.go":             "package app\n\nfunc A() {}\n",
	})
	t.Chdir("app")
	if code, stdout, stderr := run("run"); code != 0 {
		t.Errorf("run: exit %d\n%s%s", code, stdout, stderr)
	}
	// Without examples rule test fails, but not for the name.
	if _, stdout, stderr := run("rule", "test"); !strings.Contains(stdout, "note ") || strings.Contains(stdout, "\" matches nothing") {
		t.Errorf("rule test:\n%s%s", stdout, stderr)
	}
}

// A module that is replaced by one outside the repository has its go.mod
// there, and the go.mod that replaces it names it.
func TestRuleTestModuleReplacedOutside(t *testing.T) {
	outside := t.TempDir()
	module(t, map[string]string{
		".git/HEAD":            "ref: refs/heads/main\n",
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: $f($*_)\nwhere:\n  f: { object: { in: [http.Get] } }\n",
		"go.mod":               goMod,
		"a.go":                 "package a\n",
		"app/go.mod":           "module example.com/app\n\ngo 1.27\n\nrequire http v0.0.0\n\nreplace http => " + filepath.ToSlash(outside) + "\n",
	})
	if _, stdout, stderr := run("rule", "test"); !strings.Contains(stdout, "note ") || strings.Contains(stdout, "\" matches nothing") {
		t.Errorf("rule test:\n%s%s", stdout, stderr)
	}
}

// Git tells where the go.mod files are, without the directories it ignores.
func TestGoModFilesSkipsIgnored(t *testing.T) {
	module(t, map[string]string{
		".gitignore":     "out/\n",
		"go.mod":         goMod,
		"tools/go.mod":   "module tools\n",
		"out/gen/go.mod": "module ignored\n",
	})
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if got := repositoryModules(dir); !slices.Equal(got, []string{"example.com/m", "tools"}) {
		t.Errorf("modules %q", got)
	}
}
