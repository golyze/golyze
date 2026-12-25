package cli

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const cgoPatternSource = `package m

// #include <stdlib.h>
// struct pt { int x; };
// static int width;
// #define LIMIT 3
// static int add(int a, int b) { return a + b; }
// static int fill(struct pt *p, void *buf) { return 0; }
import "C"

import "unsafe"

func leak() { s := C.CString("a"); _ = s }

func freed() {
	s := C.CString("b")
	defer C.free(unsafe.Pointer(s))
	C.width = 4
}

func fill(b []byte, _cgo0 *C.struct_pt) {
	n, err := C.fill(_cgo0, unsafe.Pointer(&b[0]))
	if C.fill(nil, C.CBytes(b[1:C.add(1, 2)])) == C.LIMIT {
		panic(err)
	}
	_ = n
}

//line p.go:50:1
func line() { C.add(1, 2) }

//line gram.y:7
func ragel() { C.add(1, 2) }
`

// cgo rewrites a file that imports "C", and golyze checks the result. Rules
// match the file as it is written, with the types of what cgo made of it.
func TestPatternRulesMatchCgoFilesAsWritten(t *testing.T) {
	cgoRunner(t)
	t.Setenv("CGO_ENABLED", "1")
	module(t, map[string]string{"go.mod": goMod, "a.go": cgoPatternSource, "golyze.yaml": "rules:\n  local/r: error\n"})
	for name, tc := range map[string]struct {
		rule string
		want []string
	}{
		"call":       {`{ message: "{s}", hint: h, pattern: C.CString($s) }`, []string{`a.go:13:20-34 "a"`, `a.go:16:7-21 "b"`}},
		"any call":   {`{ message: "{f}", hint: h, pattern: $f($*_), where: { f: { text: ^C\. } } }`, []string{"a.go:13:20-34 C.CString", "a.go:16:7-21 C.CString", "a.go:17:8-33 C.free", "a.go:22:12-48 C.fill", "a.go:23:5-44 C.fill", "a.go:33:16-27 C.add", "p.go:50:15-26 C.add"}},
		"has":        {`{ message: "{f}", hint: h, pattern: "func $f($*_) { $*_ }", has: [C.CString($_)], not-has: [C.free($_)] }`, []string{"a.go:13:1-43 leak"}},
		"not-inside": {`{ message: "{f}", hint: h, pattern: "$_ := C.CString($f)", not-inside: ["$x := C.CString($_); $*_; defer C.free(unsafe.Pointer($x)); $*_"] }`, []string{`a.go:13:15-34 "a"`}},
		"names":      {`{ message: "{x}", hint: h, pattern: "$x = $_" }`, []string{"a.go:13:36-41 _", "a.go:18:2-13 C.width", "a.go:26:2-7 _"}},
		"constant":   {`{ message: "{x}", hint: h, pattern: "$x == C.LIMIT" }`, []string{"a.go:23:5-55 C.fill(nil, C.CBytes(b[1:C.add(1, 2)]))"}},
		"type":       {`{ message: "{x}", hint: h, pattern: "$x := $_", where: { x: { type: "*example.com/m._Ctype_char" } } }`, []string{"a.go:13:15-34 s", "a.go:16:2-21 s"}},
		// The arguments are in variables of cgo's function literals.
		"argument": {`{ message: "{x}", hint: h, pattern: "C.fill($x, $_)", where: { x: { type: "*example.com/m._Ctype_struct_pt" } } }`, []string{"a.go:22:12-48 _cgo0"}},
		"index":    {`{ message: "{x}", hint: h, pattern: "$x[$_]", where: { x: { type: "[]byte" } } }`, []string{"a.go:22:42-46 b"}},
		"slice":    {`{ message: "{x}", hint: h, pattern: "$_[$_:$x]", where: { x: { type: example.com/m._Ctype_int } } }`, []string{"a.go:23:26-42 C.add(1, 2)"}},
		"object":   {`{ message: "{f}", hint: h, pattern: $f($*_), where: { f: { object: { in: [example.com/m._Cfunc_free, example.com/m._C2func_fill] } } } }`, []string{"a.go:17:8-33 C.free", "a.go:22:12-48 C.fill"}},
		// Those of cgo's own code are in no file of the author.
		"generated": {`{ message: "{x}", hint: h, pattern: "$x := $_", where: { x: { text: _cgo } } }`, nil},
		"import":    {`{ message: found, hint: h, pattern: import _ "unsafe" }`, nil},
		"fix":       {`{ message: found, hint: h, pattern: panic($x), fix: os.Exit($x), fix-safety: safe }`, []string{"a.go:24:3-13 found"}},
	} {
		t.Run(name, func(t *testing.T) {
			put(t, map[string]string{".golyze/rules/r.yaml": tc.rule + "\n"})
			_, stdout, stderr := run("run", "--format", "json", "--fix")
			wantFiles(t, map[string]string{"a.go": cgoPatternSource})
			var report struct {
				Issues []struct {
					Text     string
					Pos, End struct {
						Filename     string
						Line, Column int
					}
				}
			}
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatalf("%v: stdout %q, stderr %q", err, stdout, stderr)
			}
			var got []string
			for _, is := range report.Issues {
				got = append(got, fmt.Sprintf("%s:%d:%d-%d %s", is.Pos.Filename[strings.LastIndexByte(is.Pos.Filename, '/')+1:], is.Pos.Line, is.Pos.Column, is.End.Column, is.Text))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q\nwant %q\nstderr %q", got, tc.want, stderr)
			}
		})
	}
}

func TestRuleTryAndASTShowCgoFilesAsWritten(t *testing.T) {
	cgoRunner(t)
	t.Setenv("CGO_ENABLED", "1")
	module(t, map[string]string{
		"go.mod": goMod, "a.go": cgoPatternSource,
		"r.yaml": "{ message: '{f}', hint: h, pattern: $f($*_), fix: g(), where: { f: { text: 'C\\.(free|add)' } } }\n",
	})
	const noFix = "\n  no fix here: golyze fixes no file that imports \"C\"\n"
	want := "a.go:17:8: C.free" + noFix + "a.go:23:30: C.add" + noFix + "a.go:30:15: C.add" + noFix + "a.go:33:16: C.add" + noFix
	if code, stdout, stderr := run("rule", "try", "r.yaml", "a.go"); code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stdout %q, stderr %q, want %q", code, stdout, stderr, want)
	}
	want = `17:2  DeferStmt
17:8    CallExpr              example.com/m._Ctype_void
17:8      SelectorExpr        func(p0 unsafe.Pointer) (r1 example.com/m._Ctype_void)   object: example.com/m._Cfunc_free
17:8        Ident C
17:10       Ident free        func(p0 unsafe.Pointer) (r1 example.com/m._Ctype_void)   object: example.com/m._Cfunc_free
17:15     CallExpr            unsafe.Pointer
17:15       SelectorExpr      unsafe.Pointer            object: unsafe.Pointer
17:15         Ident unsafe
17:22         Ident Pointer   unsafe.Pointer            object: unsafe.Pointer
17:30       Ident s           *example.com/m._Ctype_char
`
	if code, stdout, stderr := run("rule", "ast", "a.go:17"); code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, stderr, stdout, want)
	}
}

// With -trimpath, the go command keeps one output of cgo for equal packages in two
// checkouts, and it names the files of the first.
func TestCgoOutputOfAnotherCheckout(t *testing.T) {
	cgoRunner(t)
	t.Setenv("CGO_ENABLED", "1")
	t.Setenv("GOFLAGS", "-trimpath")
	// golyze leaves the packages to the go command then.
	t.Setenv("CGO_CFLAGS_DISALLOW", "-none-of-them")
	const src = `package m

// #include <stdlib.h>
import "C"

import "errors"

func F() {
	C.free(nil)
	println("x")
}

//line gen/g.go:20:1
func H() {
	C.free(nil)
	errors.New("a")
}

//line gram.y:7
func I() { errors.New("a") }
`
	const other = "package m\n\nimport \"C\"\n"
	want := "a.go:10 local/no-println\n\thint: Use the logger.\na.go:20 govet/unusedresult\ngen/g.go:22 govet/unusedresult\n"
	for name, change := range map[string]func() error{
		"same":    func() error { return nil },
		"changed": func() error { return os.WriteFile("a/a.go", []byte(other), 0o644) },
		"gone":    func() error { return os.RemoveAll("a") },
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{}
			for _, dir := range []string{"a/", "b/"} {
				files[dir+"go.mod"] = goMod
				// No earlier run of the test has built this text.
				files[dir+"a.go"] = src + "\n// " + rand.Text() + "\n"
				files[dir+"golyze.yaml"] = "rules:\n  local/no-println: error\n  govet/unusedresult: error\n"
				files[dir+".golyze/rules/no-println.yaml"] = "message: Do not call println.\nhint: Use the logger.\npattern: println($*args)\n"
			}
			files["b/a.go"] = files["a/a.go"]
			module(t, files)
			build := exec.Command("go", "list", "-compiled")
			build.Dir = "a"
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if err := change(); err != nil {
				t.Fatal(err)
			}
			t.Chdir("b")
			wantRun(t, name, 1, want, "--no-cache")
		})
	}
}
