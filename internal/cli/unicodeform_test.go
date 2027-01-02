package cli

import (
	"os"
	"strings"
	"testing"
)

// macOS can list a name decomposed that git has composed, and the record applies on each
// system.
func TestRecordInAnotherUnicodeForm(t *testing.T) {
	const composed, decomposed = "caf\u00e9", "cafe\u0301"
	t.Setenv("GOARCH", "amd64")
	code := relHead + remove("F", "a") + "\nfunc init() { errors.New(\"b\") }\n"
	files := func(name string) []string { return []string{"lib/" + name + ".go", "lib/" + name + "_amd64.s"} }
	for name, forms := range map[string][2]string{"decomposed first": {decomposed, composed}, "composed first": {composed, decomposed}} {
		t.Run(name, func(t *testing.T) {
			from, to := files(forms[0]), files(forms[1])
			repository(t, map[string]string{
				"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/unusedresult: error\n  govet/asmdecl: error\n",
				from[0]: code, from[1]: asmBad, "lib/add.go": strings.Replace(asmDecl, "package m", "package lib", 1),
			})
			const entries = "lib:@" + composed + "_amd64.s:govet/asmdecl 1\n" +
				"lib:F@" + composed + ".go:govet/unusedresult 1\nlib:init@" + composed + ".go:govet/unusedresult 1\n"
			updates(t, 0, "govet/asmdecl: 1 more\ngovet/unusedresult: 2 more\n"+matches, entries)
			commitAll(t)
			const hidden = "0 findings (3 in the baseline not shown)\n"
			wantRun(t, "by the same name", 0, hidden)

			renameTo(t, from[0], to[0])
			renameTo(t, from[1], to[1])
			wantRun(t, "by the other name", 0, hidden)
			updates(t, 0, matches, entries)
			updated := func(what string) {
				t.Helper()
				if code, stdout, stderr := run("baseline", "update", "--base=HEAD", to[0]); code != 0 || !strings.Contains(stdout, "govet/unusedresult: 1 fewer\n") {
					t.Errorf("%s: exit %d\n%s%s", what, code, stdout, stderr)
				}
			}
			put(t, map[string]string{to[0]: strings.Replace(code, `errors.New("b")`, "", 1)})
			updated("a file that is named")

			if err := os.Remove(to[1]); err != nil {
				t.Fatal(err)
			}
			put(t, map[string]string{"lib/add.go": "package lib\n"})
			updates(t, 0, "govet/asmdecl: no recorded violations left\n"+matches, "lib:F@"+composed+".go:govet/unusedresult 1\n")
		})
	}
}

// git lists what it leaves out of the working tree by its own name.
func TestSparseCheckoutInAnotherUnicodeForm(t *testing.T) {
	const file = "lib/cafe\u0301.go"
	repository(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "lib/lib.go": libHead, file: relHead + remove("F", "a")})
	updates(t, 0, "govet/unusedresult: 1 more\n"+matches, "lib:F@caf\u00e9.go:govet/unusedresult 1\n")
	commitAll(t)
	git(t, "update-index", "--skip-worktree", file)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	wantRun(t, "without the file", 0, "")
}

// git composes the names of files that it does not track, which the disk lists as they
// were written.
func TestChangedNewFileInAnotherUnicodeForm(t *testing.T) {
	const file = "lib/cafe\u0301.go"
	repository(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "lib/lib.go": libHead})
	put(t, map[string]string{file: relHead + remove("F", "a")})
	if code, stdout, stderr := run("run", "--new=HEAD"); code != 1 || !strings.Contains(stdout, file+":") {
		t.Errorf("run --new: exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("baseline", "update"); code != 1 {
		t.Errorf("baseline update: exit %d\n%s%s", code, stdout, stderr)
	}
}
