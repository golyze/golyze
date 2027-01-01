package cli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/memory"
)

// The golyzes that lint at the same time share the memory that one may use.
func TestGolyzesShareTheMemory(t *testing.T) {
	const found = "package p\n\nfunc F() { print(1) }\n"
	rule := strings.Replace(strings.Replace(callRule("print", "x"), `Message: "x"`, `Message: os.Getenv("GOLYZE_INTERNAL_MEMORY")`, 1), "import (\n", "import (\n\t\"os\"\n", 1)
	bin := goRuleModule(t, rule)
	files := map[string]string{".golyze.yaml": "rules: {}\n", "main.go": "package main\n\nfunc main() {}\n", "a/a.go": found, "b/b.go": found}
	for _, dir := range []string{"a", "b"} {
		files[dir+"/.golyze.yaml"] = "rules:\n  local/call: error\n"
		maps.Copy(files, rulesIn(t, dir, rule))
	}
	put(t, files)
	const gib = 1 << 30
	t.Setenv("GOGC", "")
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv("GOLYZE_INTERNAL_MEMORY", strconv.Itoa(12*gib))
	for _, tc := range []struct{ procs, part string }{
		// One of the others at a time. After both at once, each would have been built,
		// while here the second takes the binary of the first, as the rules are the same.
		{"4", strconv.Itoa(6 * gib)},
		{"8", strconv.Itoa(4 * gib)}, // both others at once, and this one
	} {
		out, _ := exec.Command(bin, "run", "--no-cache", "-j", tc.procs).CombinedOutput()
		want := "a/a.go:3:12: error: " + tc.part + " (local/call)\nb/b.go:3:12: error: " + tc.part + " (local/call)\n"
		if !strings.Contains(string(out), want) {
			t.Errorf("-j %s:\n%s\nwant:\n%s", tc.procs, out, want)
		}
	}
	if !strings.Contains(memory.Maximum(gib), "GOLYZE_INTERNAL_MEMORY=") {
		t.Error("the variable has another name")
	}
}

// A golyze that waits for another one keeps its memory meanwhile, so the other gets less.
func TestWaitingGolyzeSharesTheMemory(t *testing.T) {
	const gib = 1 << 30
	rule := strings.Replace(callRule("print", "x"), "for _, f := range pass.Files {\n", `notes, err := os.OpenFile(os.Getenv("NOTES"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	fmt.Fprintln(notes, os.Getenv("GOLYZE_INTERNAL_MEMORY"))
	notes.Close()
	for _, f := range pass.Files {
`, 1)
	bin := goRuleModule(t, strings.Replace(rule, "import (\n", "import (\n\t\"fmt\"\n\t\"os\"\n", 1))
	ownGit(t)
	notes := filepath.Join(t.TempDir(), "notes")
	for name, value := range map[string]string{"GOGC": "", "GOMEMLIMIT": "", "NOTES": notes, "GOLYZE_INTERNAL_MEMORY": strconv.Itoa(12 * gib)} {
		t.Setenv(name, value)
	}
	put(t, map[string]string{".golyze.yaml": "rules:\n  local/call: error\n", "main.go": "package main\n\nfunc main() { print(1) }\n"})
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"main.go": "package main\n\nfunc main() { print(1); print(2) }\n"})
	for _, flag := range []string{"--new=HEAD", "--fix-suggestions"} {
		out, _ := exec.Command(bin, "run", "--no-cache", flag).CombinedOutput()
		seen, err := os.ReadFile(notes)
		if err != nil {
			t.Fatalf("%s: %v\n%s", flag, err, out)
		}
		got := strings.Fields(string(seen))
		slices.Sort(got)
		if want := []string{strconv.Itoa(12 * gib), strconv.Itoa(9 * gib)}; !slices.Equal(slices.Compact(got), want) {
			t.Errorf("%s: the processes may use %v, want %v\n%s", flag, got, want, out)
		}
		_ = os.Remove(notes)
	}
}
