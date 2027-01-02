package cli

import (
	"strings"
	"testing"
)

var noTimeNow = rulesOf(callsRule{Name: "r", Func: "time.Now", Message: "Do not call time.Now."})

func TestExplainLocalRule(t *testing.T) {
	module(t, map[string]string{
		".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  local/r: error\n",
		rulesFile:      noTimeNow,
	})
	code, stdout, stderr := run("explain", "local/r")
	want := `local/r: Do not call time.Now.

Level here: error (.golyze.yaml:3)
Defined in: .golyze/rules
`
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
	put(t, map[string]string{".golyze.yaml": "overrides:\n  - files: [\"gen/**\"]\n    rules:\n      local/r: warning\n"})
	want = `local/r: Do not call time.Now.

Level here: off
  warning in gen/** (.golyze.yaml:4)
Defined in: .golyze/rules
`
	if code, stdout, stderr := run("explain", "local/r"); code != 0 || stdout != want || stderr != "" {
		t.Errorf("an override: exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
}

// Text of the repository must not pass for a line of golyze's.
func TestExplainForgedLines(t *testing.T) {
	module(t, map[string]string{
		".golyze.yaml": "rules:\n  local/a: warning\noverrides:\n  - files: [\"gen/**\"]\n    rules:\n      local/a: warning\n",
		rulesFile:      rulesOf(callsRule{Name: "a", Func: "f", Message: "Do not call f.\nlocal/forged\tForged."}),
	})
	if code, stdout, stderr := run("explain", "local"); code != 0 || stdout != "local/a\tDo not call f.\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	// An override that keeps the level is not listed.
	if code, stdout, stderr := run("explain", "local/a"); code != 0 || strings.Contains(stdout, "gen/**") || strings.Contains(stdout, "\nlocal/forged") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{".golyze/rules/\x1b\nforged.yaml": ""})
	if code, _, stderr := run("explain", "local/a"); code != 2 || strings.Contains(stderr, "\x1b") || strings.Contains(stderr, "\nforged") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestErrorsWithForgedLines(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.25\n",
		"a.go":         "package m\n",
		".golyze.yaml": "rules: {\"\\e]52;x\\a\\ngolyze: forged\": bogus}\n",
	})
	for _, args := range [][]string{{"run"}, {"config", "show", "a.go"}, {"baseline"}, {"baseline", "update"}, {"explain", "local"}} {
		code, _, stderr := run(args...)
		if code == 0 || !strings.Contains(stderr, "forged") || strings.ContainsRune(stderr, '\x1b') || strings.Contains(stderr, "\ngolyze: forged") {
			t.Errorf("%q: exit %d, stderr %q", args, code, stderr)
		}
	}
}

func TestExplainBuiltIn(t *testing.T) {
	// A broken rule of the repository must not hide the built-in ones.
	module(t, map[string]string{
		".golyze.yaml":              "extends: [golyze:recommended]\nrules:\n  govet/printf: warning\n",
		".golyze/rules/broken.yaml": "nonsense: true\n",
	})
	for name, want := range map[string][]string{
		"govet/shadow":       {"Options:\n", "  ignore-names ([]string, default [])\n", "In golyze:recommended: off\nLevel here: off\n"},
		"staticcheck/SA4006": {"URL: https://staticcheck.dev/docs/checks/#SA4006\n"},
		"govet/printf":       {"\nThe check applies to calls of the formatting functions", "Level here: warning (.golyze.yaml:3)\n"},
		"golyze/typecheck":   {"Level here: error (always on; .golyze.yaml cannot set it)\n"},
		"staticcheck/SA1000": {"In golyze:recommended: error, but not in test files\nLevel here: error (golyze:recommended)\n  off in **/*_test.go (golyze:recommended)\n"},
		"staticcheck":        {"staticcheck/SA1000"},
		"govet":              {"govet/assign (recommended)\t", "govet/inline (modern)\t", "govet/copylocks\t"},
		"staticcheck/SA5000": {"\nA map that was only declared is nil, and", "\nReported:\n    func index(", "\nNot reported:\n    func index("},
		"govet/assign":       {"In golyze:recommended: error\nLevel here: error (golyze:recommended)\n"},
		"modernize/any":      {"In golyze:recommended: off\nIn golyze:modern: error\nLevel here: off\n"},
		"staticcheck/S1003":  {"staticcheck/S1003: Replace call to strings.Index with strings.Contains\n\nBefore:"},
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
		"govet/unusedresul": "did you mean govet/unusedresult?",
		"golyze/typechek":   "did you mean golyze/typecheck?",
		"govett":            "did you mean govet?",
		"SA4006":            "did you mean staticcheck/SA4006?",
		"sa4006":            "did you mean staticcheck/SA4006?",
		"printf":            "did you mean govet/printf?",
		"STATICCHECK":       "did you mean staticcheck?",
		"GOVET/PRINTF":      "did you mean govet/printf?",
		"local":             `there are no rules in "local"`,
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
		on    = "rules:\n  local/r: { level: error, premise: { go: \"<1.22\" } }\n"
		given = "rules:\n  local/r:\n    level: error\n    premise:\n      require:\n        golang.org/x/sync: \"<v1.0.0\"\n"
		unmet = "go <1.22  (does not hold: go.mod has 1.24)"
	)
	for name, c := range map[string]struct {
		files map[string]string
		// dir is where explain runs, args what it gets before the rule.
		dir, args string
		level     string
		premise   string // "" for no premise line
	}{
		"holds": {
			files: map[string]string{"go.mod": gomod("go 1.21\n"), ".golyze.yaml": on, rulesFile: noTimeNow},
			level: "error (.golyze.yaml:2)", premise: "go <1.22",
		},
		"does not hold": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), ".golyze.yaml": on, rulesFile: noTimeNow},
			level: "error (.golyze.yaml:2)", premise: unmet,
		},
		"no go line": {
			files: map[string]string{"go.mod": gomod(""), ".golyze.yaml": strings.Replace(on, "<1.22", ">=1.22", 1), rulesFile: noTimeNow},
			level: "error (.golyze.yaml:2)", premise: "go >=1.22  (does not hold: go.mod has no go line, which means 1.16)",
		},
		"module not required": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), ".golyze.yaml": given, rulesFile: noTimeNow},
			level: "error (.golyze.yaml:2)", premise: "golang.org/x/sync <v1.0.0  (does not hold: go.mod does not require it)",
		},
		"module at another version": {
			files: map[string]string{"go.mod": gomod("go 1.24\n\nrequire golang.org/x/sync v1.2.0\n"), ".golyze.yaml": given, rulesFile: noTimeNow},
			level: "error (.golyze.yaml:2)", premise: "golang.org/x/sync <v1.0.0  (does not hold: go.mod has v1.2.0)",
		},
		"outside a module": {
			files: map[string]string{".golyze.yaml": on, rulesFile: noTimeNow},
			level: "error (.golyze.yaml:2)", premise: "go <1.22",
		},
		"level from extends": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), ".golyze.yaml": "extends: [./base/.golyze.yaml]\n", "base/.golyze.yaml": on, "base/" + rulesFile: noTimeNow},
			level: "error (base/.golyze.yaml:2 (extends))", premise: unmet,
		},
		"level from an override": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), ".golyze.yaml": "rules:\n  local/r: { level: off, premise: { go: \"<1.22\" } }\noverrides:\n  - files: [\"gen/**\"]\n    rules:\n      local/r: warning\n", rulesFile: noTimeNow},
			level: "off (.golyze.yaml:2)\n  warning in gen/** (.golyze.yaml:6)", premise: unmet,
		},
		".golyze.yaml above the module": {
			files: map[string]string{"go.mod": gomod("go 1.21\n"), ".golyze.yaml": on, rulesFile: noTimeNow, "sub/go.mod": "module example.com/sub\n\ngo 1.24\n"},
			dir:   "sub", level: "error (../.golyze.yaml:2)", premise: unmet,
		},
		"configuration of another directory": {
			files: map[string]string{"go.mod": gomod("go 1.24\n"), "other/go.mod": "module example.com/other\n\ngo 1.21\n", "other/.golyze.yaml": on, "other/" + rulesFile: noTimeNow},
			args:  "--config other/.golyze.yaml", level: "error (other/.golyze.yaml:2)", premise: unmet,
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
