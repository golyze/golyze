package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const boolComparison = "func F(b bool) bool { return b == true }\n"

var noRuleNote = regexp.MustCompile(`(?m)^golyze: \S+ turns on no rule: .*\n`)

// withoutNoRule is for tests of something else, whose configurations turn off
// all that they name.
func withoutNoRule(out string) string { return noRuleNote.ReplaceAllString(out, "") }

func TestRunSaysWhichConfigurationsHaveNoEffect(t *testing.T) {
	repository(t, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		"golyze.yml":     "rules: {staticcheck/S1002: error}\n",
		"a/golyze.yaml":  "rules: {staticcheck/S1002: error}\n",
		"a/a.go":         "package a\n\n" + boolComparison,
		"b/.golyze.yaml": "ignores: [\"gen/**\"]\n",
		"b/b.go":         "package b\n\n" + boolComparison,
	})
	want := "golyze: a/golyze.yaml is not read: rename it to .golyze.yaml\n" +
		"golyze: golyze.yml is not read: rename it to .golyze.yaml\n" +
		"golyze: b/.golyze.yaml turns on no rule: for the default ones, add extends: [golyze:recommended]\n"
	// The second run has the result from the cache.
	for _, args := range [][]string{{"run"}, {"run", "--new=HEAD"}} {
		for range 2 {
			if code, _, stderr := run(args...); code != 0 || stderr != want {
				t.Errorf("%v: exit %d, stderr:\n%swant:\n%s", args, code, stderr, want)
			}
		}
	}
	if err := os.Rename("golyze.yml", ".golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := run("run", "./a"); code != 1 || strings.Contains(stderr, "golyze.yml") || !strings.Contains(stdout, "staticcheck/S1002") {
		t.Errorf("exit %d after the file was renamed, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestConfigurationMistakesSayWhatToWrite(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"no level":           {"rules:\n  staticcheck/S1002: {options: {x: 1}}\n", `.golyze.yaml:2: rules: staticcheck/S1002: level is missing (want off, shadow, warning or error)`},
		"check part only":    {"rules:\n  S1002: error\n", `.golyze.yaml:2: rule ID "S1002" has no check part (want linter/check) (did you mean staticcheck/S1002?)`},
		"preset's name":      {"extends:\n  - recommended\n", `.golyze.yaml:2: extends "recommended": did you mean golyze:recommended?`},
		"linter":             {"extends: [errcheck]\n", `.golyze.yaml:1: extends "errcheck": want golyze:recommended, golyze:modern, or the path of a configuration file that starts with ./ or ../`},
		"file without ./":    {"extends: [lint/base.yaml]\n", `.golyze.yaml:1: extends "lint/base.yaml": a path starts with ./ or ../: write ./lint/base.yaml`},
		"module":             {"extends: [example.com/lint@v1.0.0]\n", `extends "example.com/lint@v1.0.0": extends takes no modules: copy the configuration into the repository and write its path, such as ./.golyze.base.yaml`},
		"absolute glob":      {"ignores:\n  - /a/a.go\n", `.golyze.yaml: ignores: line 2: the glob "/a/a.go" starts with /, but globs are relative to the directory of the configuration file`},
		"only negated globs": {"overrides:\n  - files: [\"!**/*_test.go\"]\n    rules: {staticcheck/S1002: error}\n", `for every file but these, put "**" first`},
		"ignores but a glob": {"ignores: [\"!a/**\"]\n", `ignores: line 1: the list starts with "!a/**"`},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod":         "module example.com/m\n\ngo 1.27\n",
				"a.go":           "package m\n",
				"lint/base.yaml": "rules: {staticcheck/S1002: error}\n",
				".golyze.yaml":   tc.yaml,
			})
			if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, stderr %q, want %q", code, stderr, tc.want)
			}
		})
	}
}

// A copy of the configuration outside the repository, which a change to it cannot
// rewrite, applies no rule to api.
func TestRunNamesGlobsOfAConfigurationOutside(t *testing.T) {
	repository(t, map[string]string{
		"go.mod":   "module example.com/m\n\ngo 1.27\n",
		"api/a.go": "package api\n\n" + boolComparison,
	})
	dir, err := filepath.EvalSymlinks(workingDir(t))
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(outside, "strict.yaml")
	put(t, map[string]string{config: "overrides:\n  - files: [\"api/**\"]\n    rules: {staticcheck/S1002: error}\n"})
	way, err := filepath.Rel(outside, dir)
	if err != nil {
		t.Fatal(err)
	}
	here := filepath.ToSlash(way) + "/api/**"
	want := `strict.yaml:2: the glob "api/**" matches no file that golyze lints: it is relative to the directory of `
	advice := `, so write "` + here + `", or "**/api/**" to match in every directory` + "\n"
	for range 2 { // the second run has the result from the cache
		code, _, stderr := run("run", "--config", config)
		if code != 0 || !strings.Contains(stderr, want) || !strings.HasSuffix(stderr, advice) {
			t.Errorf("exit %d, stderr:\n%swant:\n%s ... %s", code, stderr, want, advice)
		}
	}
	for _, glob := range []string{here, "**/api/**"} {
		put(t, map[string]string{config: "overrides:\n  - files: [\"" + glob + "\"]\n    rules: {staticcheck/S1002: error}\n"})
		if code, stdout, stderr := run("run", "--config", config); code != 1 || stderr != "" || !strings.Contains(stdout, "staticcheck/S1002") {
			t.Errorf("exit %d with %s, stdout %q, stderr %q", code, glob, stdout, stderr)
		}
	}
}

func TestRunNamesGlobsThatMatchNoFile(t *testing.T) {
	repository(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		"a/a.go":       "package a\n\n" + boolComparison,
		"b/b.go":       "package b\n",
		".golyze.yaml": "extends: [./lint/base.yaml]\nrules: {staticcheck/S1005: error}\noverrides: [{files: [\"none/**\"], rules: {staticcheck/S1005: off}}]\n",
		"lint/base.yaml": `overrides:
  - files: ["**/*.go"]
    rules: {staticcheck/S1002: error}
  - files: ["a/**", "a/*.go", "a/a.go"]
    rules: {staticcheck/S1005: off}
  - files:
      - a
    rules: {staticcheck/S1005: off}
`,
	})
	want := `golyze: lint/base.yaml:2: the glob "**/*.go" matches no file that golyze lints: it is only about files below the directory of lint/base.yaml, unless it starts with ../, as in "../**/*.go". ` +
		`The same holds for "a/**" (line 4), "a/*.go" (line 4), "a/a.go" (line 4), and 1 more` + "\n"
	// The second run has the result from the cache.
	for _, args := range [][]string{{"run"}, {"run", "./b"}, {"run", "--format=json"}, {"run", "--new=HEAD"}} {
		for range 2 {
			if code, _, stderr := run(args...); code != 0 || stderr != want {
				t.Errorf("%v: exit %d, stderr:\n%swant:\n%s", args, code, stderr, want)
			}
		}
	}
	// What the line says to write.
	put(t, map[string]string{"lint/base.yaml": "overrides:\n  - files: [\"../**/*.go\"]\n    rules: {staticcheck/S1002: error}\n"})
	if code, stdout, stderr := run("run"); code != 1 || stderr != "" || !strings.Contains(stdout, "staticcheck/S1002") {
		t.Errorf("exit %d with ../, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// Only what the targets cover counts, although the update lints the whole module.
func TestBaselineUpdateNamesGlobsThatMatchNoFile(t *testing.T) {
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	strict := filepath.Join(outside, "strict.yaml")
	repository(t, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		"a/a.go":         "package a\n\n" + boolComparison,
		"b/b.go":         "package b\n",
		"b/.golyze.yaml": "extends: [../lint/b.yaml]\n",
		".golyze.yaml":   "extends: [./lint/base.yaml]\n",
		"lint/base.yaml": "overrides:\n  - files: [\"a/**\"]\n    rules: {staticcheck/S1002: error}\n",
		"lint/b.yaml":    "overrides:\n  - files: [\"b/**\"]\n    rules: {staticcheck/S1002: error}\n",
	})
	put(t, map[string]string{strict: "overrides:\n  - files: [\"a/**\"]\n    rules: {staticcheck/S1002: error}\n"})
	for _, tc := range []struct {
		args  []string
		globs string
	}{
		{nil, "a/** b/**"},
		{[]string{"--base=HEAD"}, "a/** b/**"},
		{[]string{"--rules=staticcheck/S1002"}, "a/** b/**"},
		{[]string{"./a"}, "a/**"},
		{[]string{"./b"}, "a/** b/**"}, // the configuration of go.mod counts too
		{[]string{"--config", strict}, "a/**"},
		{[]string{"--config", strict, "./a/a.go"}, "a/**"},
		{[]string{"--config", strict, "./b"}, ""},
		{[]string{"--config", strict, "./b/b.go"}, ""},
	} {
		code, _, stderr := run(append([]string{"baseline", "update"}, tc.args...)...)
		var globs []string
		for line := range strings.Lines(stderr) {
			_, after, _ := strings.Cut(line, `the glob "`)
			glob, _, _ := strings.Cut(after, `" matches no file that golyze lints`)
			globs = append(globs, glob)
		}
		slices.Sort(globs)
		if code != 0 || strings.Join(globs, " ") != tc.globs {
			t.Errorf("%v: exit %d, want the globs %q, stderr %q", tc.args, code, tc.globs, stderr)
		}
	}
}
