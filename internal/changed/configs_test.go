package changed

import (
	"os"
	"path/filepath"
	"testing"
)

// The copy gets the ignored files that are read, and no other one, such as a
// secret, also when the root is one of the paths.
func TestConfigsAtCopiesOnlyTheIgnoredFilesThatAreRead(t *testing.T) {
	r := newRepo(t, map[string]string{".gitignore": "*.gen\n", "lib/a.go": "package lib\n"})
	r.write(map[string]string{"lib/b.gen": "read", "secret.gen": "not read", "conf/secret.gen": "not read", "lib/a.go": "package lib\n\nvar A = 1\n"})
	c, err := r.ConfigsAt(r.ref, Depends{
		Dirs: []string{filepath.Join(r.Root, "lib")},
		// As a link to a directory beside C files is taken for one of them.
		Files: []string{filepath.Join(r.Root, "lib", "a.go"), filepath.Join(r.Root, "lib", "b.gen"), filepath.Join(r.Root, "conf")},
		Links: []string{r.Root},
	})
	if err != nil || c == nil {
		t.Fatal(c, err)
	}
	defer c.Close()
	for name, want := range map[string]bool{"lib/a.go": true, "lib/b.gen": true, "secret.gen": false, "conf/secret.gen": false} {
		if _, err := os.Stat(filepath.Join(c.Dir, filepath.FromSlash(name))); (err == nil) != want {
			t.Errorf("%s in the copy: %v, want %v", name, err == nil, want)
		}
	}
}

// A directory that was a link at the reference is one in the copy too, which must
// not lead a write out of it.
func TestConfigsAtWritesNothingThroughALink(t *testing.T) {
	outside := t.TempDir()
	r := newRepo(t, map[string]string{".gitignore": "*.gen\n"})
	lib := filepath.Join(r.Root, "lib")
	if err := os.Symlink(outside, lib); err != nil {
		t.Skip(err)
	}
	r.commit()
	r.ref = r.reference("HEAD")
	if err := os.Remove(lib); err != nil {
		t.Fatal(err)
	}
	r.write(map[string]string{"lib/b.gen": "read"})
	c, err := r.ConfigsAt(r.ref, Depends{
		Trees: []string{lib},
		Files: []string{filepath.Join(lib, "b.gen")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c != nil {
		defer c.Close()
	} else {
		t.Fatal("no copy")
	}
	if _, err := os.Stat(filepath.Join(outside, "b.gen")); err == nil {
		t.Error("written through the link")
	}
}
