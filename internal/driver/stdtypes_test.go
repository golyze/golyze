package driver

import (
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/stdfacts"
)

// TestExportDataRefersToCheckedPackages checks a package that imports net,
// checked from its files, and crypto/tls, read from export data that has the
// types of net too.
func TestExportDataRefersToCheckedPackages(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"m.go":   "package m\n\nimport (\n\t\"crypto/tls\"\n\t\"net\"\n)\n\nvar _ net.Conn = (*tls.Conn)(nil)\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g, err := load.Load(load.Options{Dir: dir, Patterns: []string{"."}, CgoDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	std, err := stdfacts.LoadTypes(stdfacts.Key(g.Toolchain, g.GoEnv, nil))
	if err != nil {
		t.Fatal(err)
	}
	if std == nil {
		t.Skip("golyze has no types of the standard library for this build")
	}
	res := Run(g, Options{
		Fset: token.NewFileSet(), Roots: g.Roots, Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]),
		StdTypes: func(p *load.Package) func() ([]byte, error) {
			if p.PkgPath == "net" {
				return nil
			}
			return std.Package(p.PkgPath)
		},
	})
	for _, err := range res.Errors {
		t.Error(err)
	}
	for _, err := range res.Units[g.Roots[0]].TypeErrors {
		t.Error(err)
	}
}
