package cli

import (
	"maps"
	"os/exec"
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
		maps.Copy(files, rulesIn(t, dir, rule+"\n// "+dir+"\n"))
	}
	put(t, files)
	const gib = 1 << 30
	t.Setenv("GOGC", "")
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv("GOLYZE_INTERNAL_MEMORY", strconv.Itoa(12*gib))
	for _, tc := range []struct{ procs, part string }{
		{"8", strconv.Itoa(4 * gib)}, // both others at once, and this one
		{"4", strconv.Itoa(6 * gib)}, // one of the others at a time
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
