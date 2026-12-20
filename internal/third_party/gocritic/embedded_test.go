package gocritic

import (
	"bufio"
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/go-critic/go-critic/linter"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/packages"
)

// TestEmbedded runs go-critic's own test data of every embedded checker
// against the copy, as go-critic's linttest does. The test data is copied
// out of the module cache into a module of go-critic's path, since some
// of it imports go-critic's importable test packages.
func TestEmbedded(t *testing.T) {
	fromExport := os.Getenv("GOLYZE_TEST_STD") == "export"
	if fromExport {
		SetStdExport(goListExport(t))
	}
	if err := InitEmbeddedRules(); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/go-critic/go-critic").Output()
	if err != nil {
		t.Fatalf("locating go-critic: %v", err)
	}
	src := filepath.Join(strings.TrimSpace(string(out)), "checkers", "testdata")
	root := t.TempDir()
	if err := os.CopyFS(filepath.Join(root, "checkers", "testdata"), os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/go-critic/go-critic\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tested := 0
	for _, info := range linter.GetCheckersInfo() {
		if !info.EmbeddedRuleguard {
			continue
		}
		dir := filepath.Join(root, "checkers", "testdata", info.Name)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		tested++
		t.Run(info.Name, func(t *testing.T) { checkDir(t, dir, info) })
	}
	if tested < 35 {
		t.Errorf("tested %d embedded checkers: the test data moved", tested)
	}
	if !fromExport {
		return
	}
	for _, ce := range cached {
		e, err := ce.get()
		if err != nil {
			t.Fatal(err)
		}
		if extra := slices.DeleteFunc(slices.Collect(maps.Keys(pkgCache(e))), func(p string) bool {
			return slices.Contains(stdPreload, p)
		}); len(extra) > 0 {
			slices.Sort(extra)
			t.Errorf("group %s imported %v from source: add the packages its rules load to stdPreload", ce.groupName, extra)
		}
	}
}

// TestEmbeddedFromExport runs TestEmbedded again in a process whose
// engines read the standard library from export data, as golyze's runs do:
// the engines' packages are read once per process.
func TestEmbeddedFromExport(t *testing.T) {
	if os.Getenv("GOLYZE_TEST_STD") != "" {
		t.Skip("run by TestEmbedded's own process")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestEmbedded$", "-test.count=1")
	cmd.Env = append(os.Environ(), "GOLYZE_TEST_STD=export")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// goListExport returns the export data of standard library packages as
// the go command builds it, in the form golyze bundles.
func goListExport(t *testing.T) func(string) []byte {
	return func(path string) []byte {
		out, err := exec.Command("go", "list", "-export", "-f", "{{.Export}}", path).Output()
		if err != nil {
			t.Errorf("go list -export %s: %v", path, err)
			return nil
		}
		f, err := os.Open(strings.TrimSpace(string(out)))
		if err != nil {
			t.Error(err)
			return nil
		}
		defer f.Close()
		r, err := gcexportdata.NewReader(bufio.NewReader(f))
		if err != nil {
			t.Error(err)
			return nil
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Error(err)
		}
		return data
	}
}

var sizes = types.SizesFor("gc", runtime.GOARCH)

func checkDir(t *testing.T, dir string, info *linter.CheckerInfo) {
	fset := token.NewFileSet()
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports |
			packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedTypesSizes,
		Tests: true,
		Fset:  fset,
		Dir:   dir,
	}
	pkgs, err := packages.Load(cfg, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range variants(pkgs) {
		if len(pkg.Errors) != 0 {
			t.Fatal(pkg.Errors)
		}
		ctx := &linter.Context{SizesInfo: sizes, FileSet: fset, TypesInfo: pkg.TypesInfo, Pkg: pkg.Types}
		c, err := linter.NewChecker(ctx, info)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range pkg.Syntax {
			checkFile(t, c, ctx, dir, f)
		}
	}
}

// variants keeps, as go-toolsmith's pkgload does, a package's test variant
// in place of the package and drops the generated test mains.
func variants(pkgs []*packages.Package) []*packages.Package {
	withTests := map[string]bool{}
	for _, p := range pkgs {
		if p.ForTest != "" && p.PkgPath == p.ForTest {
			withTests[p.PkgPath] = true
		}
	}
	var out []*packages.Package
	for _, p := range pkgs {
		switch {
		case strings.HasSuffix(p.PkgPath, ".test"):
		case p.ForTest == "" && withTests[p.PkgPath]:
		default:
			out = append(out, p)
		}
	}
	return out
}

var warningRE = regexp.MustCompile(`^\s*/\*! (.*) \*/`)

func checkFile(t *testing.T, c *linter.Checker, ctx *linter.Context, dir string, f *ast.File) {
	filename := filepath.Base(ctx.FileSet.Position(f.Pos()).Filename)
	want := map[int][]string{}
	file, err := os.Open(filepath.Join(dir, filename))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var pending []string
	s := bufio.NewScanner(file)
	for line := 1; s.Scan(); line++ {
		if m := warningRE.FindStringSubmatch(s.Text()); m != nil {
			pending = append(pending, m[1])
		} else if len(pending) != 0 {
			want[line] = pending
			pending = nil
		}
	}
	for _, cg := range f.Comments {
		for _, cm := range cg.List {
			if strings.HasPrefix(cm.Text, "/// ") {
				cm.Text = "//"
			}
		}
	}
	ctx.SetFileInfo(filename, f)
	for _, w := range c.Check(f) {
		line := ctx.FileSet.Position(w.Pos).Line
		i := indexOf(want[line], w.Text)
		if i < 0 {
			t.Errorf("%s:%d: unexpected warning: %s", filename, line, w.Text)
			continue
		}
		want[line] = append(want[line][:i], want[line][i+1:]...)
	}
	for line, ws := range want {
		for _, w := range ws {
			t.Errorf("%s:%d: unmatched %q", filename, line, w)
		}
	}
}

func indexOf(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}
