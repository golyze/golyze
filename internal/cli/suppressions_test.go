package cli

import (
	"strings"
	"testing"
)

// A comment needs a reason, and golyze run --new lists the ones that a change added.
func TestSuppressionNeedsAReason(t *testing.T) {
	file := func(comment string) map[string]string {
		return map[string]string{"a.go": "package m\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\") //golyze:ignore govet/unusedresult" + comment + "\n}\n"}
	}
	repository(t, map[string]string{"go.mod": goMod, ".golyze.yaml": dropped + "  golyze/suppression-reason: error\n", "a.go": "package m\n"})

	const missing = "a.go:6 golyze/suppression-reason\n"
	put(t, file(""))
	wantFindings(t, "no reason", 1, missing)
	record(t, 0, "recorded 1 finding in FILE\n")
	wantFindings(t, "an old violation", 0, "0 findings (1 in the baseline not shown)\n")
	git(t, "clean", "-q", "-f", "-d", ".golyze")

	put(t, file(" the error has no use here"))
	wantFindings(t, "a reason", 0, "")
	if code, stdout, stderr := run("run", "--new=HEAD"); code != 0 || !strings.Contains(stdout, "new suppression: a.go:6") {
		t.Errorf("--new: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
