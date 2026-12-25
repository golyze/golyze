package changed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeMakesAbsolutePathsRelative(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "package m\n"})
	shared := t.TempDir()
	link := filepath.Join(shared, "link")
	if err := os.Symlink(r.Root, link); err != nil {
		t.Skip(err)
	}
	// Findings are matched by their lines, so nothing else can change. The
	// spaces and the blank lines are not those of go mod edit.
	text := strings.NewReplacer("ROOT", filepath.ToSlash(r.Root), "LINK", filepath.ToSlash(link)).Replace(
		"module m\n\ngo 1.25\nreplace   (\n\n\n  a.example/a v1.0.0  =>   \"ROOT/a b\" // why\n\ta.example/b => ROOT/gone/b\n\ta.example/l => LINK/l\n\ta.example/r => ./r\n)\n\nreplace a.example/v => a.example/w v1.0.0\n")
	want := "module m\n\ngo 1.25\nreplace   (\n\n\n  a.example/a v1.0.0  =>   \"./a b\" // why\n\ta.example/b => ./gone/b\n\ta.example/l => ./l\n\ta.example/r => ./r\n)\n\nreplace a.example/v => a.example/w v1.0.0\n"
	r.write(map[string]string{"go.mod": text})
	r.commit()
	r.ref = r.reference("HEAD")
	cacheDir := t.TempDir()
	for range 2 {
		tree := r.before(cacheDir)
		if got, err := os.ReadFile(filepath.Join(tree.Path(r.Root), "go.mod")); err != nil || string(got) != want {
			t.Errorf("go.mod is %v\n%swant\n%s", err, got, want)
		}
		tree.Close()
	}
	if got, err := os.ReadFile(filepath.Join(r.Root, "go.mod")); err != nil || string(got) != text {
		t.Errorf("the user's go.mod is now %v\n%s", err, got)
	}
}

// The user's directory is linked where no path in its go.mod leads into the
// repository, and stays as it is where one does.
func TestTreeLeavesAModuleOutsideTheRepository(t *testing.T) {
	shared, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := newRepo(t, map[string]string{"go.mod": "module m\n", "go.work": "go 1.25\n\nuse (\n\t.\n\t" + filepath.ToSlash(shared) + "\n)\n"})
	file := filepath.Join(shared, "go.mod")
	for to, linked := range map[string]bool{filepath.Join(filepath.Dir(shared), "x"): true, filepath.Join(r.Root, "x"): false} {
		text := "module o\n\nreplace a.example/x => " + filepath.ToSlash(to) + "\n"
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		tree := r.before(t.TempDir())
		at, err := filepath.EvalSymlinks(tree.Path(file))
		if err != nil {
			t.Fatal(err)
		}
		if (at == file) != linked {
			t.Errorf("with %s, the go.mod is at %s", to, at)
		}
		if got, err := os.ReadFile(file); err != nil || string(got) != text {
			t.Errorf("the user's go.mod is now %v\n%s", err, got)
		}
		tree.Close()
	}
}
