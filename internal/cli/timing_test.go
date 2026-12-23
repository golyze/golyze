package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestRunTiming(t *testing.T) {
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	module(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "extends: [golyze:recommended]\nrules:\n  govet/assign: error\n",
		"m.go":        "package m\n\nfunc F(a int) {\n\ta = a\n}\n",
		"b/b.go":      "package b\n",
	})
	ownGit(t)
	git(t, "init", "-q")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "base")
	code, want, stderr := run("run", "--no-cache", "--format", "text")
	if code != 1 || !strings.Contains(want, "govet/assign") || stderr != "" {
		t.Fatalf("without --timing: exit %d, stdout %q, stderr %q", code, want, stderr)
	}
	const phase = "golyze:   root  parse"
	profile := t.TempDir() + "/cpu"
	for _, c := range []struct {
		name     string
		args     []string
		contains []string
		lacks    []string
	}{
		{"alone", []string{"--timing", "--no-cache"}, []string{"times for 2 of 2 packages\n", "\nrule ", "\nlinter ", "\nshared by several rules ", " more (-v lists them)"}, []string{phase, "golyze: "}},
		{"-v alone", []string{"-v", "--no-cache"}, []string{"golyze: "}, []string{phase, "times for"}},
		{"with -v", []string{"-v", "--timing", "--no-cache"}, []string{phase, "times for 2 of 2 packages\n", "\ngovet/assign "}, []string{"more (-v"}},
		{"with a profile", []string{"--timing", "--no-cache", "--cpuprofile", profile}, []string{"times for 2 of 2 packages\n"}, nil},
		{"first with a cache", []string{"--timing"}, []string{"times for 2 of 2 packages\n"}, nil},
		{"no change", []string{"--timing"}, []string{"no times: ", "--no-cache"}, []string{"times for"}},
		{"after an edit", []string{"--timing"}, []string{"times for 1 of 2 packages; ", "--no-cache"}, nil},
		{"nothing added", []string{"--timing", "--changed=HEAD"}, []string{"no times: "}, nil},
		{"changed, no cache", []string{"--timing", "--no-cache", "--changed=HEAD"}, []string{"times for 2 of 2 packages\n"}, nil},
	} {
		code, out := 1, want
		switch c.name {
		case "after an edit":
			put(t, map[string]string{"b/b.go": "package b\n\n// Edited.\n"})
		case "nothing added", "changed, no cache":
			code, out = 0, ""
		}
		gotCode, stdout, stderr := run(append([]string{"run", "--format", "text"}, c.args...)...)
		if gotCode != code || out != "" && stdout != out {
			t.Errorf("%s: exit %d, stdout %q, want exit %d and %q", c.name, gotCode, stdout, code, out)
		}
		for _, s := range c.contains {
			if !strings.Contains(stderr, s) {
				t.Errorf("%s: %q is not in\n%s", c.name, s, stderr)
			}
		}
		for _, s := range c.lacks {
			if strings.Contains(stderr, s) {
				t.Errorf("%s: %q is in\n%s", c.name, s, stderr)
			}
		}
	}
	if fi, err := os.Stat(profile); err != nil || fi.Size() == 0 {
		t.Errorf("the profile: %v, %v", fi, err)
	}
}

// wantOneTable checks that the golyzes of a run add their times up in one
// table, which has a row for each of the rules.
func wantOneTable(t *testing.T, stderr string, packages string, rules ...string) {
	t.Helper()
	if strings.Count(stderr, "times for ") != 1 || !strings.Contains(stderr, "times for "+packages+" packages\n") {
		t.Errorf("no single table for %s packages in\n%s", packages, stderr)
	}
	for _, r := range rules {
		if n := len(regexp.MustCompile(`(?m)^`+regexp.QuoteMeta(r)+` `).FindAllString(stderr, -1)); n != 1 {
			t.Errorf("%d rows for %s in\n%s", n, r, stderr)
		}
	}
}
