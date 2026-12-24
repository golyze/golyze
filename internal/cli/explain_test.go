package cli

import (
	"os"
	"strings"
	"testing"
)

const noTimeNow = `message: Do not call time.Now.
hint: Use clock.Now so tests can control time.
pattern: time.Now()
examples:
  invalid:
    - func f() { _ = time.Now() }
  valid:
    - func f() { _ = time.Unix(0, 0) }
`

func TestExplainPatternRule(t *testing.T) {
	module(t, map[string]string{
		"golyze.yaml":                    "extends: [golyze:recommended]\nrules:\n  local/no-time-now: error\n",
		".golyze/rules/no-time-now.yaml": noTimeNow,
	})
	code, stdout, stderr := run("explain", "local/no-time-now")
	want := `local/no-time-now: Do not call time.Now.

Instead: Use clock.Now so tests can control time.
Pattern: time.Now()

Reported:
  func f() { _ = time.Now() }
Not reported:
  func f() { _ = time.Unix(0, 0) }

Level here: error (golyze.yaml:3)
Defined in: .golyze/rules/no-time-now.yaml
`
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
}

func TestExplainConditionsAndOptions(t *testing.T) {
	module(t, map[string]string{
		".golyze/rules/banned.yaml": `message: "Do not call {f}."
hint: |
  Use another function.
  Level here: off
pattern: $f($*_)
where:
  f: { object: { in: $options.functions } }
options:
  functions: { type: "[]string", default: [os.Exit] }
`,
		"golyze.yaml": "overrides:\n  - files: [\"gen/**\"]\n    rules:\n      local/banned: warning\n",
	})
	code, stdout, stderr := run("explain", "local/banned")
	want := `local/banned: Do not call {f}.

Instead:
  Use another function.
  Level here: off
Pattern: $f($*_)
Where $f: {object: {in: $options.functions}}

Options:
  functions ([]string, default [os.Exit])

Level here: off
  warning in gen/** (golyze.yaml:4)
Defined in: .golyze/rules/banned.yaml
`
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
}

// Text of the repository must not pass for a line of golyze's.
func TestExplainForgedLines(t *testing.T) {
	module(t, map[string]string{
		"golyze.yaml":          "rules:\n  local/a: warning\noverrides:\n  - files: [\"gen/**\"]\n    rules:\n      local/a: warning\n",
		".golyze/rules/a.yaml": "message: \"Do not call f.\\nlocal/forged\\tForged.\"\nhint: h\npattern: f()\n",
	})
	if code, stdout, stderr := run("explain", "local"); code != 0 || stdout != "local/a\tDo not call f.\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	// An override that keeps the level is not listed.
	if code, stdout, stderr := run("explain", "local/a"); code != 0 || strings.Contains(stdout, "gen/**") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if err := os.WriteFile(".golyze/rules/a.yaml", []byte("options: {\"\\e\\nforged\": {type: bad}}\nmessage: m\nhint: h\npattern: f()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run("explain", "local/a"); code != 2 || strings.Contains(stderr, "\x1b") || strings.Contains(stderr, "\nforged") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestErrorsWithForgedLines(t *testing.T) {
	module(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.25\n",
		"a.go":        "package m\n",
		"golyze.yaml": "rules: {\"\\e]52;x\\a\\ngolyze: forged\": bogus}\n",
	})
	for _, args := range [][]string{{"run"}, {"config", "show", "a.go"}, {"baseline", "record"}, {"rule", "test"}, {"explain", "local"}} {
		code, _, stderr := run(args...)
		if code == 0 || !strings.Contains(stderr, "forged") || strings.ContainsRune(stderr, '\x1b') || strings.Contains(stderr, "\ngolyze: forged") {
			t.Errorf("%q: exit %d, stderr %q", args, code, stderr)
		}
	}
}

func TestExplainBuiltIn(t *testing.T) {
	// A broken rule of the repository must not hide the built-in ones.
	module(t, map[string]string{
		"golyze.yaml":               "extends: [golyze:recommended]\nrules:\n  govet/printf: warning\n",
		".golyze/rules/broken.yaml": "nonsense: true\n",
	})
	for name, want := range map[string][]string{
		"errcheck/unchecked-error": {"Options:\n", "  exclude-functions ([]string, default [])\n", "In golyze:recommended: off\nLevel here: off\n"},
		"staticcheck/SA4006":       {"URL: https://staticcheck.dev/docs/checks/#SA4006\n"},
		"govet/printf":             {"\nThe check applies to calls of the formatting functions", "Level here: warning (golyze.yaml:3)\n"},
		"golyze/typecheck":         {"Level here: error (always on; golyze.yaml cannot set it)\n"},
		"staticcheck/SA1000":       {"In golyze:recommended: error, but not in test files\nLevel here: error (golyze:recommended)\n  off in **/*_test.go (golyze:recommended)\n"},
		"errcheck":                 {"errcheck/unchecked-error\t"},
		"govet":                    {"govet/unusedresult (recommended)\t", "govet/copylocks\t"},
		"govet/unusedresult":       {"In golyze:recommended: error\nLevel here: error (golyze:recommended)\n"},
		"gosec":                    {"gosec/G115\t"},
		"staticcheck/S1003":        {"staticcheck/S1003: Replace call to strings.Index with strings.Contains\n\nBefore:"},
		"gocritic/captLocal":       {"gocritic/captLocal: Detects capitalized names for local variables\n\nBefore:\n\n    "},
		"revive/exported":          {"URL: https://github.com/mgechev/revive/blob/master/RULES_DESCRIPTIONS.md#exported\n"},
	} {
		code, stdout, stderr := run("explain", name)
		for _, w := range want {
			if code != 0 || !strings.Contains(stdout, w) {
				t.Errorf("%s: exit %d, stderr %q, no %q in:\n%s", name, code, stderr, w, stdout)
			}
		}
	}
}

func TestExplainUnknown(t *testing.T) {
	module(t, nil)
	for name, want := range map[string]string{
		"errcheck/unchecked-eror": "did you mean errcheck/unchecked-error?",
		"golyze/typechek":         "did you mean golyze/typecheck?",
		"errchek":                 "did you mean errcheck?",
		"gas":                     "did you mean gosec?",
		"local":                   `there are no rules in "local"`,
	} {
		code, stdout, stderr := run("explain", name)
		if code != 2 || stdout != "" || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, stdout, stderr)
		}
	}
}

// explain judges a premise by the module of the current directory, and says of
// it what config show says.
func TestExplainPremise(t *testing.T) {
	gomod := func(lines string) string { return "module example.com/m\n\n" + lines }
	const (
		inFile  = "message: m\nhint: h\npattern: interface{}\npremise:\n  go: \"<1.22\"\n"
		without = "message: m\nhint: h\npattern: interface{}\n"
		on      = "rules:\n  local/r: error\n"
		given   = "rules:\n  local/r:\n    level: error\n    premise:\n      require:\n        golang.org/x/sync: \"<v1.0.0\"\n"
		unmet   = "go <1.22  (does not hold: go.mod has 1.24)"
	)
	for name, c := range map[string]struct {
		files map[string]string
		// dir is where explain runs, args what it gets before the rule.
		dir, args string
		level     string
		premise   string // "" for no premise line
	}{
		"holds": {
			files: map[string]string{"go.mod": gomod("go 1.21\n"), "golyze.yaml": on, ".golyze/rules/r.yaml": inFile},
			level: "error (golyze.yaml:2)", premise: "go <1.22",
		},
		"does not hold": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), "golyze.yaml": on, ".golyze/rules/r.yaml": inFile},
			level: "error (golyze.yaml:2)", premise: unmet,
		},
		"no go line": {
			files: map[string]string{"go.mod": gomod(""), "golyze.yaml": on, ".golyze/rules/r.yaml": "message: m\nhint: h\npattern: interface{}\npremise:\n  go: \">=1.22\"\n"},
			level: "error (golyze.yaml:2)", premise: "go >=1.22  (does not hold: go.mod has no go line, which means 1.16)",
		},
		"module not required": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), "golyze.yaml": given, ".golyze/rules/r.yaml": without},
			level: "error (golyze.yaml:2)", premise: "golang.org/x/sync <v1.0.0  (does not hold: go.mod does not require it)",
		},
		"module at another version": {
			files: map[string]string{"go.mod": gomod("go 1.24\n\nrequire golang.org/x/sync v1.2.0\n"), "golyze.yaml": given, ".golyze/rules/r.yaml": without},
			level: "error (golyze.yaml:2)", premise: "golang.org/x/sync <v1.0.0  (does not hold: go.mod has v1.2.0)",
		},
		"outside a module": {
			files: map[string]string{"golyze.yaml": on, ".golyze/rules/r.yaml": inFile},
			level: "error (golyze.yaml:2)", premise: "go <1.22",
		},
		"level from extends": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), "golyze.yaml": "extends: [./base/golyze.yaml]\n", "base/golyze.yaml": on, "base/.golyze/rules/r.yaml": inFile},
			level: "error (base/golyze.yaml:2 (extends))", premise: unmet,
		},
		"level from an override": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), "golyze.yaml": "overrides:\n  - files: [\"gen/**\"]\n    rules:\n      local/r: warning\n", ".golyze/rules/r.yaml": inFile},
			level: "off\n  warning in gen/** (golyze.yaml:4)", premise: unmet,
		},
		"golyze.yaml above the module": {
			files: map[string]string{"go.mod": gomod("go 1.21\n"), "golyze.yaml": on, ".golyze/rules/r.yaml": inFile, "sub/go.mod": "module example.com/sub\n\ngo 1.24\n"},
			dir:   "sub", level: "error (../golyze.yaml:2)", premise: unmet,
		},
		"configuration of another directory": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), "other/go.mod": "module example.com/other\n\ngo 1.21\n", "other/golyze.yaml": on, "other/.golyze/rules/r.yaml": inFile},
			args:  "--config other/golyze.yaml", level: "error (other/golyze.yaml:2)", premise: unmet,
		},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, c.files)
			if c.dir != "" {
				t.Chdir(c.dir)
			}
			code, stdout, stderr := run(append(append([]string{"explain"}, strings.Fields(c.args)...), "local/r")...)
			want := "Level here: " + c.level + "\nPremise: " + c.premise + "\nDefined in: "
			if code != 0 || !strings.Contains(stdout, want) || stderr != "" {
				t.Errorf("exit %d, stderr %q, want %q in:\n%s", code, stderr, want, stdout)
			}
		})
	}
}
