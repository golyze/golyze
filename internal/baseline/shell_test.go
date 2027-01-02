package baseline

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/escape"
)

// What golyze names has to run in the directory, whatever its name is.
func TestCommandAt(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"api", "-tools", "-", "--", "a b", "y's", "-a/-b"} {
		to := filepath.Join(dir, name)
		if err := os.MkdirAll(to, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(to, "in"), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		command := CommandAt(dir, to, escape.NewCommand("cat", "in"))
		cmd := exec.Command(sh, "-c", command.Raw())
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != name {
			t.Errorf("%s: %v, printed %q, want %q", command, err, out, name)
		}
	}
}
