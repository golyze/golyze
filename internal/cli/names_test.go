package cli

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
)

// A name is spelled the same in every line, so that it can be pasted: no
// quotes, and only control characters as Go writes them.
func TestOneSpellingOfANameWithSpecialCharacters(t *testing.T) {
	const name = "日　本.go"
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  modernize/any: error\nignores: [\"" + name + "\"]\n",
		name:           "package m\n",
	})
	if code, stdout, stderr := run("config", "show", name); code != 0 || !strings.Contains(stdout, `ignores "`+name+`" (.golyze.yaml:3)`) {
		t.Errorf("ignored: exit %d\n%s%s", code, stdout, stderr)
	}
	for arg, want := range map[string]string{
		"no　such.go":   "golyze: no　such.go: no such file\n",
		"a\x1b\nb.go":  `golyze: a\x1b\nb.go: no such file` + "\n",
		"a\xff\x07.go": `golyze: a\xff\a.go: no such file` + "\n",
	} {
		if code, _, stderr := run("config", "show", arg); code != 2 || stderr != want {
			t.Errorf("%q: exit %d, stderr %q, want %q", arg, code, stderr, want)
		}
	}
	put(t, map[string]string{".golyze.yaml": "extends: [\"./" + name + ".yaml\"]\n"})
	if code, _, stderr := run("config", "show", name); code != 2 || !strings.Contains(stderr, name+".yaml") || strings.Contains(stderr, `\u3000`) {
		t.Errorf("extends: exit %d, stderr %q", code, stderr)
	}

	put(t, map[string]string{".golyze.yaml": "rules:\n  modernize/any: error\n"})
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{name: "package m\n\n//golyze:ignore modernize/any why\nvar A interface{}\n"})
	want := "new suppression: " + name + ":3: //golyze:ignore modernize/any why\n"
	if code, stdout, stderr := run("run", "--new=HEAD"); code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("--new: exit %d, want %q in\n%s%s", code, want, stdout, stderr)
	}
	for glob, want := range map[string]string{
		name:    name + " is ignored\n",
		"日　\n本": `"日　\n本" is ignored` + "\n",
	} {
		put(t, map[string]string{".golyze.yaml": "rules:\n  modernize/any: error\nignores: [" + strconv.Quote(glob) + "]\n"})
		if _, stdout, stderr := run("run", "--new=HEAD"); !strings.Contains(stdout, "weaker: .golyze.yaml:3: "+want) {
			t.Errorf("weaker %q: want %q in\n%s%s", glob, want, stdout, stderr)
		}
	}
	for entry, want := range map[string]string{
		`"日　本": 1`:           `"日　本" is no entry`,
		`".:init@日　本.go": 0`: `".:init@日　本.go" has the number 0`,
	} {
		put(t, map[string]string{".golyze/baseline/modernize/any.yaml": entry + "\n"})
		if _, _, stderr := run("baseline"); !strings.Contains(stderr, want) {
			t.Errorf("baseline: stderr %q, want %q", stderr, want)
		}
	}
}

// A line break in a value or a name of the repository must not start a line of
// its own, and the other messages that quote one have the same spelling.
func TestQuotedNamesKeepOneLine(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "a.go": "package m\n"})
	for _, tc := range []struct{ config, want string }{
		{"extends: [\"x\\nfake.go:1:1: error: forged (x/y)\"]\n", `extends "x\nfake.go:1:1: `},
		{"ignores: [\"/日　本.go\"]\n", `the glob "/日　本.go" starts with /`},
		{"ignores: [\"!日　本.go\"]\n", `the list starts with "!日　本.go"`},
	} {
		put(t, map[string]string{".golyze.yaml": tc.config})
		if code, _, stderr := run("config", "show", "a.go"); code != 2 || !strings.Contains(stderr, tc.want) || strings.Contains(stderr, "\n  fake.go") {
			t.Errorf("%q: exit %d, stderr %q, want %q", tc.config, code, stderr, tc.want)
		}
	}

	put(t, map[string]string{".golyze.yaml": "rules:\n  modernize/any: error\n"})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"baseline", "日　本"}, `unknown baseline command "日　本"`},
		{[]string{"feedback", "modernize/any", "日　本", "--useful"}, `"日　本" is no place`},
	} {
		if code, _, stderr := run(tc.args...); code != 2 || !strings.Contains(stderr, tc.want) {
			t.Errorf("%q: exit %d, stderr %q, want %q", tc.args, code, stderr, tc.want)
		}
	}

	const name = "a\nb.go"
	put(t, map[string]string{".golyze.yaml": "ignores: [\"a\\nb.go\"]\n", name: "package m\n"})
	var stdout, stderr bytes.Buffer
	want := `nothing to lint: a\nb.go is left out: ignores "a\nb.go" (.golyze.yaml:1)` + "\n"
	if code := Main([]string{"run", name}, &stdout, &stderr); code != 0 || !strings.HasSuffix(stdout.String(), want) {
		t.Errorf("run: exit %d, want %q\n%q%s", code, want, stdout.String(), stderr.String())
	}
}

// A command that golyze prints can name a directory of the repository.
func TestPrintedCommandsEscapeNames(t *testing.T) {
	const dir, shown = "a\x1b[2J", `(cd 'a\x1b[2J' && golyze `
	initGit(t, map[string]string{dir + "/go.mod": goMod, dir + "/a.go": "package m\n"})
	wantInit(t, 0, `Wrote .golyze.yaml, which applies to 1 module: a\x1b[2J.`+"\nTo see what the code breaks, run:\n  "+shown+"run)\n")
	put(t, map[string]string{
		"go.work":      "go 1.27\n\nuse \"./" + dir + "\"\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		dir + "/.golyze/baseline/modernize/any.yaml": "\".:F@a.go\": 1\n",
	})
	commitAll(t)
	want := "1 recorded finding is gone; run: " + shown + "baseline update)\n"
	if code, stdout, stderr := run("run", "work"); code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("exit %d, want %q in\n%q%q", code, want, stdout, stderr)
	}
}
