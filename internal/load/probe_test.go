package load

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const probeFixture = `package p

/*
typedef int myint;
struct s { int a; };
enum e { E1 = 3 };
int f(int x) { return x; }
int v;
char *ptr;
#define N 7
#define F 1.5
#define S "str"
#define EXPR (N + 1)
*/
import "C"

var (
	_ C.myint
	_ C.struct_s
	_ = C.f
	_ = C.v
	_ = C.ptr
	_ = C.E1
	_ = C.N
	_ = C.F
	_ = C.S
	_ = C.EXPR
)
`

// TestProbeDecl checks that declaring the not-type probe's variable leaves
// what cgo writes unchanged for every kind of name: types, a function,
// variables, an enum constant and macros.
func TestProbeDecl(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the C compiler")
	}
	tooldir, err := exec.Command("go", "env", "GOTOOLDIR").Output()
	if err != nil {
		t.Skip("no go command:", err)
	}
	cc, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Skip("no go command:", err)
	}
	if _, err := exec.LookPath(strings.Fields(string(cc))[0]); err != nil {
		t.Skip("no C compiler:", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(probeFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe.h"), []byte(probeDecl), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(name string, extra ...string) map[string][]byte {
		obj := filepath.Join(dir, name) + string(filepath.Separator)
		args := slices.Concat([]string{"-objdir", obj, "-importpath", "p", "--", "-I", obj}, extra, []string{"./p.go"})
		cmd := exec.Command(filepath.Join(strings.TrimSpace(string(tooldir)), "cgo"), args...)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("cgo %v: %v\n%s", extra, err, stderr.String())
		}
		out := map[string][]byte{}
		files, _ := filepath.Glob(filepath.Join(obj, "*.go"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			out[filepath.Base(f)] = bytes.ReplaceAll(b, []byte(obj), nil)
		}
		return out
	}
	want := run("plain")
	got := run("declared", "-include", filepath.Join(dir, "probe.h"))
	if len(want) == 0 {
		t.Fatal("cgo wrote no Go files")
	}
	for name, w := range want {
		if !bytes.Equal(got[name], w) {
			t.Errorf("%s differs with the probe declared", name)
		}
	}
}
