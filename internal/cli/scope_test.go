package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

const (
	anyRule  = "rules:\n  modernize/any: error\n"
	oldFunc  = "func Old(x interface{}) {}\n"
	newFunc  = "\nfunc New(x interface{}) {}\n"
	anyEntry = ".golyze/baseline/modernize/any.yaml"
)

// Flags choose among the findings, and not where golyze looks for them. The directory
// that it runs in decides neither.
func TestCommandsWithoutPathsCoverTheModule(t *testing.T) {
	branch(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": anyRule,
		"a/a.go": "package a\n\n" + oldFunc, "b/b.go": "package b\n\n" + oldFunc, "docs/x.md": "",
	})
	if code, stdout, stderr := run("baseline", "update"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	commitAll(t)
	changed := map[string]string{"a/a.go": "package a\n\n" + oldFunc + newFunc, "b/b.go": "package b\n\n" + oldFunc + newFunc}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args string
		want []string // in the output, once each
	}{
		{"run", []string{"a/a.go:5:", "b/b.go:5:", "2 findings (2 in the baseline not shown)"}},
		{"run --rules modernize/any", []string{"a/a.go:5:", "b/b.go:5:", "2 findings (2 in the baseline not shown)"}},
		{"run --new=HEAD", []string{"a/a.go:5:", "b/b.go:5:", "2 new since HEAD (2 existing not shown)"}},
		{"run --fix --diff", []string{"+++ b/PATHa/a.go", "+++ b/PATHb/b.go"}},
		{"run --fix --new=HEAD --diff", []string{"+++ b/PATHa/a.go", "+++ b/PATHb/b.go"}},
		{"run --fix", []string{"a/a.go:5:12: fixed:", "b/b.go:5:12: fixed:", "0 findings (2 in the baseline not shown)"}},
		{"run --fix --recorded", []string{"a/a.go:3:", "a/a.go:5:", "b/b.go:3:", "b/b.go:5:", "run: golyze baseline update\n"}},
		{"baseline", []string{"modernize/any  2\n"}},
	} {
		for dir, up := range map[string]string{".": "", "docs": "../"} {
			t.Run(tc.args+" in "+dir, func(t *testing.T) {
				put(t, changed)
				t.Chdir(dir)
				_, stdout, stderr := run(strings.Fields(tc.args)...)
				for _, want := range tc.want {
					want = strings.ReplaceAll(want, "PATH", up)
					if strings.HasPrefix(want, "a/") || strings.HasPrefix(want, "b/") {
						want = "\n" + up + want
					}
					if n := strings.Count("\n"+filepath.ToSlash(stdout), want); n != 1 {
						t.Errorf("%d times %q in\n%s%s", n, want, stdout, stderr)
					}
				}
				const alone = "or pass ./... for the files below this one alone\n"
				if strings.Contains(stderr, alone) != (up != "" && strings.HasSuffix(tc.args, "--diff")) {
					t.Errorf("stderr %q", stderr)
				}
			})
		}
	}

	put(t, changed)
	t.Chdir("a")
	wantRun(t, "only here", 1, "a.go:5 modernize/any\n1 finding can be fixed with --fix\n1 finding (1 in the baseline not shown)\n", "./...")
	if code, stdout, stderr := run("run", "--fix", "."); code != 0 {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{filepath.Join(top, "b/b.go"): changed["b/b.go"]})
}

// The command that accepts what a change caused elsewhere accepts no more than the run
// listed.
func TestPrintedUpdateCoversWhatTheRunListed(t *testing.T) {
	const sa, record = "staticcheck/SA1019", ".golyze/baseline/staticcheck/SA1019.yaml"
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  " + sa + ": error\n  modernize/any: error\n",
		"lib/lib.go": loads, "app/app.go": loader("app", "F"), "app/more.go": loader("app", "G"), "job/job.go": loader("job", "F"), "docs/x.md": "",
	}
	for _, tc := range []struct {
		dir, args, command string
		want               []string // the entries that it records
	}{
		{args: "", want: []string{"app:F@app.go", "app:G@more.go", "job:F@job.go"}},
		{args: "./...", want: []string{"app:F@app.go", "app:G@more.go", "job:F@job.go"}},
		{args: "./app", command: " ./app", want: []string{"app:F@app.go", "app:G@more.go"}},
		{args: "app/app.go", command: " app/app.go", want: []string{"app:F@app.go"}},
		{args: "example.com/m/job", command: " example.com/m/job", want: []string{"job:F@job.go"}},
		{args: "--rules " + sa + " app/... lib/...", command: " --rules " + sa + " app/... lib/...", want: []string{"app:F@app.go", "app:G@more.go"}},
		{dir: "docs", args: "../job", command: " ../job", want: []string{"job:F@job.go"}},
		{dir: "docs", args: "", want: []string{"app:F@app.go", "app:G@more.go", "job:F@job.go"}},
	} {
		// The name becomes that of a directory, where ... is a pattern.
		t.Run(strings.ReplaceAll(strings.TrimSpace(tc.dir+" "+tc.args), "...", "all"), func(t *testing.T) {
			branch(t, files)
			put(t, map[string]string{"lib/lib.go": deprecated})
			top, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			t.Chdir(filepath.Join(top, tc.dir))
			command := "golyze baseline update" + tc.command
			args := append([]string{"run", "--new"}, strings.Fields(tc.args)...)
			if _, stdout, stderr := run(args...); !strings.Contains(stdout, "the files that it changes: "+command+"\n") {
				t.Errorf("no %q in\n%s%s", command, stdout, stderr)
			}
			_, stdout, stderr := run(append(args, "--format=json")...)
			var out struct{ Unedited []report.Unedited }
			if err := json.Unmarshal([]byte(stdout), &out); err != nil || len(out.Unedited) != 1 || out.Unedited[0].Command != command {
				t.Errorf("%v, %+v, want the command %q\n%s", err, out.Unedited, command, stderr)
			}
			if code, stdout, stderr := run(strings.Fields(command)[1:]...); code != 0 {
				t.Errorf("%s: exit %d\n%s%s", command, code, stdout, stderr)
			}
			var got []string
			for line := range strings.Lines(read(t, filepath.Join(top, record))) {
				if entry, ok := strings.CutSuffix(line, "\": 1\n"); ok {
					got = append(got, strings.TrimPrefix(entry, `"`))
				}
			}
			if slices.Sort(got); !slices.Equal(got, tc.want) {
				t.Errorf("%s records %q, want %q", command, got, tc.want)
			}
		})
	}
}

func TestSameScope(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(top)
	put(t, map[string]string{
		"a/go.mod": "module a\n", "a/x/x.go": "package x\n", "a/it's/y.go": "package y\n", "b/go.mod": "module b\n", "b/b.go": "package b\n",
		"hidden/work/w.go": "package w\n", "hidden/go.mod": "module hidden\n",
	})
	for _, tc := range []struct {
		dir, module, targets, want string
	}{
		{".", "a", "work", ""},
		{".", "a", "./a/... ./b/...", ""},
		{".", "a", "./a/x ./b/...", "./x"},
		{".", "b", "./a/x ./b/...", ""},
		{".", "b", "./a/x ./b/b.go", "./b.go"},
		{".", "b", "b", "."},
		{".", "a", "a/x/...", "./x/..."},
		{".", "a", "a/x...", "./x..."},
		{"a", "a", "x/...", "x/..."},
		{"a", "a", "it's/...", `'it'\''s/...'`},
		{"a/x", "a", "../...", ""},
		{"a/x", "a", ".", "."},
		{"a", "a", "a/x", "a/x"},
		{"a", "b", "../b/b.go", "./b.go"},
		{"hidden", "hidden", "work", "work"},
	} {
		got := sameScope(filepath.Join(top, tc.dir), filepath.Join(top, tc.module), strings.Fields(tc.targets), nil).Raw()
		if got != tc.want {
			t.Errorf("in %s for %s, %q: got %q, want %q", tc.dir, tc.module, tc.targets, got, tc.want)
		}
	}
	if got, want := sameScope(top, filepath.Join(top, "a"), nil, []string{"a/b", "c/d"}).Raw(), "--rules 'a/b,c/d'"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBaselineUpdateOfRules(t *testing.T) {
	const bools = ".golyze/baseline/govet/bools.yaml"
	const code = "package a\n\nfunc Old(a bool, b interface{}) bool { return a || a }\n"
	branch(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": anyRule + "  govet/bools: error\n", "a/a.go": code})
	if code, stdout, stderr := run("baseline", "update", "--rules", "modernize/any"); code != 0 || stdout != "modernize/any: 1 more\ngolyze: pass: the record matches the code\n" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	if _, err := os.Stat(bools); err == nil {
		t.Errorf("recorded %s", read(t, bools))
	}
	if code, stdout, stderr := run("baseline", "update"); code != 0 {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	commitAll(t)

	// The change fixes one of each rule, and writes one of each.
	put(t, map[string]string{"a/a.go": "package a\n\nfunc Old(a bool, b any) bool { return a }\n\nfunc New(a bool, b interface{}) bool { return a || a }\n"})
	was := read(t, anyEntry)
	code2, stdout, stderr := run("baseline", "update", "--rules=govet/bools")
	if code2 != 1 || strings.Contains(stdout, "modernize/any") || strings.Count(stdout, "(govet/bools)") != 1 {
		t.Errorf("exit %d\n%s%s", code2, stdout, stderr)
	}
	if _, err := os.Stat(bools); err == nil || read(t, anyEntry) != was {
		t.Errorf("the record of another rule is %s, or the fixed one is there", read(t, anyEntry))
	}

	if code, stdout, stderr := run("baseline", "update", "--rules=govet/bool"); code != 2 || !strings.Contains(stderr, "--rules: unknown rule") {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
}
