package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/upstream/findings"
)

// script makes a program at name that runs body with sh. The file that runs is
// not one the test writes: Linux refuses to run a file that is open for writing,
// and a process that a parallel case starts holds the descriptor of the write
// until it execs (golang/go#22315).
func script(t *testing.T, name, body string) {
	t.Helper()
	run, err := filepath.Abs(filepath.Join("testdata", "script"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(name+"-body", []byte(body), 0o644), os.Symlink(run, name)); err != nil {
		t.Fatal(err)
	}
}

func TestLintBoth(t *testing.T) {
	// Stands for a build of internal/upstream/compare. It logs the rules it is
	// asked for.
	build := func(t *testing.T, does string) string {
		t.Helper()
		name := filepath.Join(t.TempDir(), "compare")
		script(t, name, "echo \"$3\" >>calls\n"+does+"\n")
		return name
	}
	finds := func(rules ...string) string {
		var fs []string
		for _, r := range rules {
			fs = append(fs, `{"rule": "`+r+`", "file": "x.go", "line": 1, "text": "bad"}`)
		}
		return `echo '{"rules": ["a/one", "b/two"], "findings": [` + strings.Join(fs, ",") + `]}'`
	}
	for _, tt := range []struct {
		name, base, head string
		calls            string
		headError        string
	}{
		{name: "same", base: finds("a/one"), head: finds("a/one"), calls: "a,b a,b a,b a,b"},
		{name: "one linter differs", base: finds("a/one"), head: finds("a/one", "b/two"), calls: "a,b a,b a,b a,b" + strings.Repeat(" b/two", 12)},
		{
			name: "a finding is missing in the fifth run", base: `[ "$(cat "$0".* 2>/dev/null | wc -l)" -ge 4 ] && { ` + finds("a/one") + `; exit; }; echo >>"$0".runs; ` + finds("a/one", "b/two"), head: finds("a/one"),
			calls: "a,b a,b a,b a,b" + strings.Repeat(" b/two", 8),
		},
		{name: "fails", base: finds("a/one"), head: "echo it broke >&2; exit 1", calls: "a,b a,b", headError: "exit 1: it broke"},
		{name: "prints no JSON", base: finds("a/one"), head: "echo nothing", calls: "a,b a,b", headError: "unreadable output"},
		{name: "hangs", base: finds("a/one"), head: "exec sleep 60", calls: "a,b a,b", headError: "timed out"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, out := t.TempDir(), t.TempDir()
			o := findingsOpts{base: build(t, tt.base), head: build(t, tt.head), out: out, timeout: 30 * time.Second}
			if tt.headError == "timed out" {
				o.timeout = 3 * time.Second
			}
			if err := o.lintBoth(findingsRun{name: "example.com/up@v1/x (2)", linters: "a,b", dir: dir, env: os.Environ()}); err != nil {
				t.Fatal(err)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(strings.Fields(string(calls)), " "); got != tt.calls {
				t.Errorf("ran with the rules %s, want %s", got, tt.calls)
			}
			var in findings.Input
			if err := readJSON(filepath.Join(out, "example.com%2Fup@v1%2Fx%20%282%29.json"), &in); err != nil {
				t.Fatal(err)
			}
			if in.Base[0].Output == nil || in.Base[0].Error != "" {
				t.Errorf("base: %+v", in.Base[0])
			}
			if head := in.Head[0]; !strings.Contains(head.Error, tt.headError) || (head.Error == "") != (tt.headError == "") || (head.Output == nil) != (tt.headError != "") {
				t.Errorf("head: %+v, want the error %q", head, tt.headError)
			}
		})
	}
}

func TestLintBothWithout(t *testing.T) {
	compare := filepath.Join(t.TempDir(), "compare")
	if err := os.WriteFile(compare, []byte("#!/bin/sh\n[ -n \"$3\" ] || exit 1\necho \"$3\" >>calls\necho '{\"rules\": [], \"findings\": []}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for linters, calls := range map[string]string{"a,b": "b b b b", "a": ""} {
		dir, out := t.TempDir(), t.TempDir()
		o := findingsOpts{base: compare, head: compare, out: out, timeout: 30 * time.Second}
		if err := o.lintBoth(findingsRun{name: "x", linters: linters, without: map[string]string{"a": "It hangs."}, dir: dir, env: os.Environ()}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if got := strings.Join(strings.Fields(string(got)), " "); got != calls {
			t.Errorf("%s: ran with the rules %q, want %q", linters, got, calls)
		}
		var in findings.Input
		if err := readJSON(filepath.Join(out, "x.json"), &in); err != nil {
			t.Fatal(err)
		}
		c := findings.Compare([]findings.Input{in})
		if want := []string{"a: It hangs."}; len(c.Failures) > 0 || !slices.Equal(c.Without["x"], want) {
			t.Errorf("%s: failures %v, without %q, want %q", linters, c.Failures, c.Without["x"], want)
		}
	}
}

func TestLintBothUnfetched(t *testing.T) {
	work, out := Workdir(t.TempDir()), t.TempDir()
	gone := Repo{Name: "gone", URL: filepath.Join(t.TempDir(), "none"), Rev: strings.Repeat("0", 40)}
	err := lintBoth(&Corpus{}, work, []Repo{gone, {Name: "too", URL: gone.URL, Rev: gone.Rev}}, findingsOpts{linters: "a", out: out})
	if err == nil {
		t.Error("the command does not fail")
	}
	for _, name := range []string{"gone", "too"} {
		var in findings.Input
		if err := readJSON(filepath.Join(out, name+".json"), &in); err != nil {
			t.Fatal(err)
		}
		if !in.Failed() || !strings.HasPrefix(in.Base[0].Error, "fetch "+name+": ") {
			t.Errorf("%s: %+v", name, in)
		}
	}
}
