package cli

import (
	"maps"
	"strings"
	"testing"
)

// golyze run --new and golyze baseline update agree on which findings of a renamed
// declaration are old, also when a message has more than the name itself.
func TestFindingsOfRenamedDeclarations(t *testing.T) {
	const (
		names    = "rules:\n  staticcheck/ST1003: error\n"
		calls    = "rules:\n  staticcheck/SA1019: error\n"
		recorded = "staticcheck/ST1003: "
		gone     = "1 recorded finding is gone; run: golyze baseline update\n"
	)
	left := uncovered + inOld("1 finding", "staticcheck/ST1003 1", "golyze baseline update")
	load := func(name, param string) string {
		return "package m\n\nfunc " + name + "(" + param + " int) int {\n\tprintln(1)\n\tprintln(2)\n\treturn " + param + "\n}\n"
	}
	inPackage := func(pkg, src string) string { return strings.Replace(src, "package m", "package "+pkg, 1) }
	for name, tc := range map[string]struct {
		config        string
		before, after map[string]string
		found         string // the new findings
		lines         string // after them, of golyze run
		existing      int
		updated       string // what golyze baseline update prints beside the new findings
	}{
		"from one bad name to another": {
			before: map[string]string{"a.go": load("Load_user", "id")}, after: map[string]string{"a.go": load("Load_account", "id")},
			lines: left + gone, existing: 1, updated: recorded + "1 moved\n",
		},
		"a constant of a group": {
			before: map[string]string{"a.go": "package m\n\nconst (\n\tA     = 1\n\tB_two = 2\n)\n"}, after: map[string]string{"a.go": "package m\n\nconst (\n\tA       = 1\n\tC_three = 2\n)\n"},
			lines: left + gone, existing: 1, updated: recorded + "1 moved\n",
		},
		"moved to another package too": {
			before: map[string]string{"a/a.go": inPackage("a", load("Load_user", "id")), "b/b.go": "package b\n"},
			after:  map[string]string{"a/a.go": "package a\n", "b/b.go": inPackage("b", load("Load_account", "id"))},
			lines:  left + gone, existing: 1, updated: recorded + "1 moved\n",
		},
		"edited elsewhere too": {
			before: map[string]string{"a.go": load("Load_user", "id")}, after: map[string]string{"a.go": strings.Replace(load("Load_account", "id"), "\tprintln(1)", "\tnew_v := 1\n\tprintln(new_v)", 1)},
			found: "a.go:4: staticcheck/ST1003\n", lines: left + gone, existing: 1, updated: recorded + "1 moved\n",
		},
		"from a good name to a bad one": {
			before: map[string]string{"a.go": load("Load", "id")}, after: map[string]string{"a.go": load("Load_user", "id")},
			found: "a.go:3: staticcheck/ST1003\n",
		},
		"from a good name to a bad one beside an old violation": {
			before: map[string]string{"a.go": load("Load", "my_id")}, after: map[string]string{"a.go": load("Load_user", "my_id")},
			found: "a.go:3: staticcheck/ST1003\n", lines: left + gone, existing: 1, updated: recorded + "1 moved\n",
		},
		"beside a copy": {
			before: map[string]string{"a.go": load("Load_user", "id")},
			after:  map[string]string{"a.go": load("Load_account", "id") + strings.TrimPrefix(load("Load_other", "id"), "package m\n")},
			found:  "a.go:9: staticcheck/ST1003\n", lines: left + gone, existing: 1, updated: recorded + "1 moved\n",
		},
		// The new name is the cause, and the line of the finding has none.
		"on a line without the name": {
			config: "rules:\n  govet/printf: error\n",
			before: map[string]string{"a.go": "package m\n\nimport \"fmt\"\n\ntype T struct{}\n\nfunc (t T) Text() string {\n\treturn fmt.Sprintf(\"%s\", t)\n}\n"},
			after:  map[string]string{"a.go": "package m\n\nimport \"fmt\"\n\ntype T struct{}\n\nfunc (t T) String() string {\n\treturn fmt.Sprintf(\"%s\", t)\n}\n"},
			found:  "a.go:8: govet/printf\n",
		},
		"a renamed function that is deprecated now, in a caller": {
			config: calls,
			before: map[string]string{"lib/lib.go": loads, "app/app.go": loader("app", "A")},
			after:  map[string]string{"lib/lib.go": strings.Replace(deprecated, "Load", "LoadAll", 1), "app/app.go": strings.Replace(loader("app", "A"), "Load", "LoadAll", 1)},
			found:  "app/app.go:5: staticcheck/SA1019\n",
		},
		// golyze did not see the old finding, so it cannot call this one new code.
		"moved from another module": {
			before: map[string]string{"go.work": "go 1.25\n\nuse (\n\t.\n\t./sub\n)\n", "sub/go.mod": "module example.com/sub\n\ngo 1.25\n", "sub/s.go": inPackage("sub", load("Load_user", "id")), "a.go": "package m\n"},
			after:  map[string]string{"sub/s.go": "package sub\n", "a.go": load("Load_account", "id")},
			found:  "a.go:3: staticcheck/ST1003\n", lines: unedited("golyze baseline update", "a.go:3"), updated: recorded + "1 more\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"go.mod": goMod, ".golyze.yaml": tc.config}
			if tc.config == "" {
				files[".golyze.yaml"] = names
			}
			maps.Copy(files, tc.before)
			repository(t, files)
			if code, stdout, stderr := run("baseline", "update", "--base=HEAD"); code != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			git(t, "add", "-A")
			git(t, "commit", "-q", "--allow-empty", "-m", "record")
			put(t, tc.after)
			failed, refused := strings.Count(tc.found, "\n"), strings.Count(tc.found, "\n")
			if strings.Contains(tc.lines, "did not edit") {
				refused = 0
			}

			code, stdout, stderr := run("run", "--new=HEAD")
			out := placed.ReplaceAllString(stdout, "$1: $2")
			if want := tc.found + tc.lines; code != min(failed, 1) || !strings.HasPrefix(out, want) || strings.Count(out, "\n") != strings.Count(want, "\n")+1 {
				t.Errorf("golyze run --new: exit %d\n%swant\n%sstderr: %s", code, out, want, stderr)
			}
			if want := count(tc.existing, "existing"); !strings.Contains(stdout, strings.TrimSuffix(want, "s")) {
				t.Errorf("golyze run --new: want %d existing\n%s", tc.existing, stdout)
			}
			code, stdout, stderr = run("baseline", "update", "--base=HEAD")
			if code != min(refused, 1) || strings.Count(stdout, "not recorded, since the code is new or edited since HEAD") != refused || !strings.Contains(stdout, tc.updated) {
				t.Errorf("golyze baseline update: exit %d, want %d refused and %q\n%sstderr: %s", code, refused, tc.updated, stdout, stderr)
			}
		})
	}
}
