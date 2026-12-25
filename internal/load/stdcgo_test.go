package load

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChooseCgo(t *testing.T) {
	packages := func() []*Package {
		return []*Package{
			{ID: "example.com/m", PkgPath: "example.com/m", Cgo: true},
			{ID: "errors", PkgPath: "errors", Standard: true, Target: true},
			{ID: "plugin", PkgPath: "plugin", Standard: true, Cgo: true},
			{ID: "net", PkgPath: "net", Standard: true, Cgo: true},
			{ID: "net [net.test]", PkgPath: "net", Standard: true, Cgo: true, Target: true},
			{ID: "cmd/cgo/internal/test/issue9510a", PkgPath: "cmd/cgo/internal/test/issue9510a", Standard: true, Cgo: true},
		}
	}
	for _, tc := range []struct {
		name string
		o    Options
		want map[string]bool
	}{
		{"targets", Options{}, map[string]bool{"example.com/m": true, "net": true, "net [net.test]": true, "cmd/cgo/internal/test/issue9510a": true}},
		{"dependencies", Options{Dependencies: true}, map[string]bool{"example.com/m": true, "cmd/cgo/internal/test/issue9510a": true}},
	} {
		g := &Graph{Packages: packages()}
		chooseCgo(g, tc.o)
		for _, p := range g.Packages {
			if p.RunsCgo != tc.want[p.ID] {
				t.Errorf("%s: RunsCgo of %s is %v", tc.name, p.ID, p.RunsCgo)
			}
		}
	}
}

// Packages of the standard library that a module only imports need no C
// compiler.
func TestImportedStandardPackagesKeepTheirFiles(t *testing.T) {
	dir, cgoDir := t.TempDir(), t.TempDir()
	for name, src := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"m.go":   "package m\n\nimport (\n\t_ \"net\"\n\t_ \"os/user\"\n\t_ \"plugin\"\n)\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g, err := Load(Options{Dir: dir, Patterns: []string{"./..."}, CgoDir: cgoDir, Env: append(os.Environ(), "CGO_ENABLED=1")})
	if err != nil {
		t.Fatal(err)
	}
	if !g.ByID["plugin"].Cgo {
		t.Fatal("plugin does not use cgo")
	}
	if err := g.Extend(Options{Dir: dir, CgoDir: cgoDir, Env: append(os.Environ(), "CGO_ENABLED=1")}, []string{"runtime/cgo", "net/internal/cgotest"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range g.Packages {
		if p.Compiled || len(p.CgoErrors) > 0 {
			t.Errorf("cgo ran for %s", p.ID)
		}
	}
	if made, err := os.ReadDir(cgoDir); err != nil || len(made) > 0 {
		t.Errorf("cgo's output: %v, %v", made, err)
	}
}
