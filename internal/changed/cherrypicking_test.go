package changed

import (
	"os/exec"
	"testing"
)

func TestCherryPicking(t *testing.T) {
	for _, format := range []string{"files", "reftable"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("GIT_DEFAULT_REF_FORMAT", format) // an older git passes over it
			r := newRepo(t, map[string]string{"a.go": "1\n"})
			r.run("branch", "other")
			r.write(map[string]string{"a.go": "2\n"})
			r.commit()
			r.run("switch", "-q", "other")
			r.write(map[string]string{"a.go": "3\n"})
			r.commit()
			if r.CherryPicking() {
				t.Error("it is so without one")
			}
			for _, tc := range []struct {
				command         string
				picking, merges bool
			}{{"cherry-pick", true, false}, {"rebase", false, false}, {"merge", false, true}} {
				cmd := exec.Command("git", tc.command, "main")
				cmd.Dir = r.Root
				if out, err := cmd.CombinedOutput(); err == nil {
					t.Fatalf("git %s has no conflict: %s", tc.command, out)
				}
				merged, err := r.merging()
				if err != nil {
					t.Fatal(err)
				}
				if picking := r.CherryPicking(); picking != tc.picking || (len(merged) == 1) != tc.merges {
					t.Errorf("in a %s: %v, and merging %q", tc.command, picking, merged)
				}
				r.run(tc.command, "--abort")
			}
			if r.CherryPicking() {
				t.Error("it is so after the end")
			}
		})
	}
}
