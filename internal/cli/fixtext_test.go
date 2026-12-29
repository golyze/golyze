package cli

import (
	"maps"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A file is replaced by one of the same size and modification time, which the cache
// takes for the old one. The places of the fixes are then in a comment.
func TestRunFixInAnotherTextWithTheSameStamp(t *testing.T) {
	bin := goRuleModule(t, fixRules)
	const anyBefore, anyAfter = "package a\n\nvar X interface{}\n", "package a\n\n// one two threes\n"
	const before, after = "package b\n\nvar Println = 10\n", "package b\n\n// one two three\n"
	files := map[string]string{
		".golyze.yaml":   "rules:\n  modernize/any: error\n",
		"b/.golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n",
		// Recorded only when it was there before.
		"a/a.go": anyBefore, "b/b.go": "package b\n",
	}
	maps.Copy(files, rulesIn(t, "b", fixRules))
	put(t, files)
	git(t, "init", "-q")
	git(t, "add", "-A")
	git(t, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	stamp := time.Now().Add(-time.Hour)
	golyze := func(args ...string) (int, string) {
		cmd := exec.Command(bin, args...)
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(out)
	}
	for _, tc := range []struct {
		name, file, before, after string
		first                     [][]string
		fix                       []string
		code                      int // of each run with the fixes
	}{
		// The golyze with the rules of b keeps what it knows of the file.
		{"rules of another golyze", "b/b.go", before, after, [][]string{{"run"}}, []string{"run", "--fix"}, 2},
		{"rules of another golyze, --new", "b/b.go", before, after, [][]string{{"run", "--new=HEAD"}}, []string{"run", "--new=HEAD", "--fix"}, 2},
		// Last, since the record changes what the runs share.
		{"recorded", "a/a.go", anyBefore, anyAfter, [][]string{{"baseline", "update"}, {"run", "--fix", "--recorded", "--diff"}}, []string{"run", "--fix", "--recorded"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOLYZE_CACHE", t.TempDir())
			write := func(text string) {
				put(t, map[string]string{tc.file: text})
				if err := os.Chtimes(tc.file, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			write(tc.before)
			for _, args := range tc.first {
				if code, out := golyze(args...); code == 2 {
					t.Fatalf("golyze %v: exit %d\n%s", args, code, out)
				}
			}
			write(tc.after)
			// The second run could take the result of the first.
			for range 2 {
				code, out := golyze(tc.fix...)
				if code != tc.code || code == 2 && !strings.Contains(out, "a finding is about another text of the file") {
					t.Errorf("golyze %v: exit %d, want %d\n%s", tc.fix, code, tc.code, out)
				}
				wantFiles(t, map[string]string{tc.file: tc.after})
			}
			if code, out := golyze(append(tc.fix, "--no-cache")...); code != 0 {
				t.Errorf("without the cache: exit %d\n%s", code, out)
			}
			wantFiles(t, map[string]string{tc.file: tc.after})
			put(t, map[string]string{tc.file: files[tc.file]})
		})
	}
}
