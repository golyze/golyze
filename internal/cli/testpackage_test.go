package cli

import (
	"strings"
	"testing"
)

// go names a directory after its first file, here a test file of another
// package, and the rename of a package changes what an unchanged test file
// has to be called.
func TestExternalTestOfAnotherPackage(t *testing.T) {
	for _, tc := range []struct{ name, test string }{
		{"after the other files", "a/z_test.go"},
		{"before the other files", "a/0_test.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod": goMod,
				"a/a.go": "package a\n",
				tc.test:  "package a_test\n",
			})
			wantRun := func(code int, want string) {
				t.Helper()
				for _, flags := range [][]string{nil, {"--no-cache"}} {
					got, stdout, stderr := run(append([]string{"run"}, flags...)...)
					if got != code || !strings.Contains(stdout, want) {
						t.Errorf("run %v: exit %d\n%s%s", flags, got, stdout, stderr)
					}
				}
			}
			wantRun(0, "")
			put(t, map[string]string{tc.test: "package b_test\n"})
			wantRun(1, tc.test+":1:1: package b_test; expected package a_test (golyze/typecheck)")
			put(t, map[string]string{tc.test: "package a_test\n"})
			wantRun(0, "")
			put(t, map[string]string{"a/a.go": "package c\n"})
			wantRun(1, tc.test+":1:1: package a_test; expected package c_test (golyze/typecheck)")
		})
	}
}
