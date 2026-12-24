package uncached

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// go test caches the result of a package only without Run.
func TestRun(t *testing.T) {
	source, err := os.ReadFile("uncached.go")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":               "module example.com/m\n\ngo 1.27\n",
		"uncached/uncached.go": string(source),
		"with/a_test.go":       "package with\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t\"example.com/m/uncached\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(uncached.Run(m)) }\n\nfunc TestA(t *testing.T) {}\n",
		"without/a_test.go":    "package without\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, pkg := range []string{"with", "without"} {
		var out []byte
		for range 2 {
			cmd := exec.Command("go", "test", "./"+pkg)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
			if out, err = cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", pkg, err, out)
			}
		}
		if got, want := strings.Contains(string(out), "(cached)"), pkg == "without"; got != want {
			t.Errorf("%s: cached %t on the second run, want %t\n%s", pkg, got, want, out)
		}
	}
}
