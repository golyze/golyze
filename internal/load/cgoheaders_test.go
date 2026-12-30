package load

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The output of cgo is of a header that no key of golyze or of go covers.
func TestCgoOutputOfAHeaderOutside(t *testing.T) {
	for name, preamble := range map[string]string{
		"-I":       "#cgo CFLAGS: -I${SRCDIR}/../inc\n#include \"h.h\"\n#include <sub/s.h>\n",
		"-isystem": "#cgo CFLAGS: -isystem ${SRCDIR}/../inc\n#include <h.h>\n#include <sub/s.h>\n",
		"-include": "#cgo CFLAGS: -include ${SRCDIR}/../inc/h.h\n",
	} {
		t.Run(name, func(t *testing.T) { testCgoOutputOfAHeaderOutside(t, preamble) })
	}
}

func testCgoOutputOfAHeaderOutside(t *testing.T, preamble string) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":    "module example.com/m\n\ngo 1.27\n",
		"inc/h.h":   "typedef int result;\n",
		"p/sub/s.h": "typedef int other;\n",
		"p/p.go":    "package p\n\n/*\n" + preamble + "*/\nimport \"C\"\n\nvar R C.result\n",
	})
	writeAged(t, filepath.Join(root, "p", "sub", "s.h"), "typedef int other;\n", time.Hour)
	header := filepath.Join(root, "inc", "h.h")
	load := func(t *testing.T, cgoDir string) (*Graph, *Package) {
		t.Helper()
		g, err := Load(Options{Dir: root, Patterns: []string{"./..."}, CgoDir: cgoDir, Env: append(os.Environ(), "CGO_ENABLED=1")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(g.StopCgo)
		return g, g.ByID["example.com/m/p"]
	}
	output := func(t *testing.T, p *Package) string {
		t.Helper()
		if len(p.Built().CgoErrors) > 0 {
			return p.Built().CgoErrors[0].Msg
		}
		b, err := os.ReadFile(p.Built().GoFiles[0])
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, kept := range []bool{true, false} {
		t.Run(map[bool]string{true: "kept", false: "not kept"}[kept], func(t *testing.T) {
			dir := ""
			if kept {
				dir = t.TempDir()
			}
			for i, tc := range []struct{ header, want string }{
				{"typedef int result;\n", "type _Ctype_result = _Ctype_int"},
				{"typedef char result;\n", "type _Ctype_result = _Ctype_char"},
				{"typedef int result;\n", "type _Ctype_result = _Ctype_int"},
			} {
				writeAged(t, header, tc.header, time.Duration(3-i)*time.Hour)
				g, p := load(t, dir)
				if got := output(t, p); !strings.Contains(got, tc.want) {
					t.Fatalf("with %q, no %q in %s", tc.header, tc.want, got)
				}
				read := slices.ContainsFunc(p.Built().Headers, func(h Header) bool { return strings.HasSuffix(h.Path, "h.h") })
				if p.Built().HeadersUnknown || !read {
					t.Errorf("headers %v, unknown %v", p.Built().Headers, p.Built().HeadersUnknown)
				}
				// go's cache now has the output of this header, and keeps it
				// after the header changes.
				build := exec.Command("go", "build", "./...")
				build.Dir, build.Env = root, append(os.Environ(), "CGO_ENABLED=1")
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
				g.StopCgo()
				if _, err := os.Stat(p.Built().GoFiles[len(p.Built().GoFiles)-1]); (err == nil) != kept {
					t.Errorf("after StopCgo, the output of cgo: %v", err)
				}
			}
		})
	}
}

// The compiler looks for a "..." in the directory of the file that has it, which
// for a preamble is one of the cgo tool, and in the package directory last.
func TestHeaderOfTheNameOfOneInThePackage(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.27\n",
		"inc/h.h": "typedef int result;\n",
		"p/h.h":   "typedef char result;\n",
		"p/p.go":  "package p\n\n/*\n#cgo CFLAGS: -I${SRCDIR}/../inc\n#include \"h.h\"\n*/\nimport \"C\"\n\nvar R C.result\n",
	})
	for _, f := range []string{"inc/h.h", "p/h.h"} {
		at := time.Now().Add(-time.Hour)
		if err := os.Chtimes(filepath.Join(root, f), at, at); err != nil {
			t.Fatal(err)
		}
	}
	g, err := Load(Options{Dir: root, Patterns: []string{"./..."}, CgoDir: t.TempDir(), Env: append(os.Environ(), "CGO_ENABLED=1")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.StopCgo)
	b := g.ByID["example.com/m/p"].Built()
	out, err := os.ReadFile(b.GoFiles[0])
	if err != nil || !strings.Contains(string(out), "type _Ctype_result = _Ctype_int") {
		t.Fatalf("cgo did not read inc/h.h: %v\n%s", err, out)
	}
	if b.HeadersUnknown || !slices.ContainsFunc(b.Headers, func(h Header) bool { return strings.HasSuffix(h.Path, "inc/h.h") }) {
		t.Errorf("headers %v, unknown %v", b.Headers, b.HeadersUnknown)
	}
}

// writeAged writes a file as one that was last changed age ago.
func writeAged(t *testing.T, path, content string, age time.Duration) {
	t.Helper()
	at := time.Now().Add(-age)
	if err := errors.Join(os.WriteFile(path, []byte(content), 0o644), os.Chtimes(path, at, at)); err != nil {
		t.Fatal(err)
	}
}

// The compiler may have read what a header had before a change during the run.
func TestScanOfAHeaderChangedDuringTheRun(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"p.go": "package p\n\n// #include \"h.h\"\nimport \"C\"\n", "h.h": ""})
	g := &Graph{GoEnv: map[string]string{"CC": "cc"}}
	p := &Package{Dir: root, cgo: cgoInfo{files: []string{filepath.Join(root, "p.go")}}}
	for age, ok := range map[time.Duration]bool{0: false, time.Hour: true} {
		writeAged(t, filepath.Join(root, "h.h"), "typedef int result;\n", age)
		if s := scanHeaders(context.Background(), g, Options{}, p, nil, time.Now()); s.ok != ok {
			t.Errorf("header changed %v before the run: known %v, want %v", age, s.ok, ok)
		}
	}
}

func TestPreambleOf(t *testing.T) {
	src := "package p\n\n// #cgo CFLAGS: -DX\n// #include <a.h>\nimport \"C\"\n\nimport (\n\t\"fmt\"\n\n\t/*\n\t\t#cgo LDFLAGS: -lm\n\t\t#include \"b.h\"\n\t*/\n\t\"C\"\n)\n"
	got, err := preambleOf("p.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"#include <a.h>", "#include \"b.h\""}
	var lines []string
	for line := range strings.SplitSeq(got, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if !slices.Equal(lines, want) {
		t.Errorf("preamble %q, want %q", lines, want)
	}
}

func TestLineMarker(t *testing.T) {
	name, flags, ok := lineMarker(`# 1 "/a \"b\"/c.h" 1 3 4` + "\n")
	if !ok || name != `/a "b"/c.h` || !slices.Equal(flags, []string{"1", "3", "4"}) {
		t.Errorf("%q %q %v", name, flags, ok)
	}
}

func TestIncludeKey(t *testing.T) {
	const want = "#include \"a.h\"\n#define B \\\n 1\n"
	for _, preamble := range []string{want, "int x;\n#include \"a.h\"\n// y\n#define B \\\n 1\nstatic void f(void) {}\n"} {
		if got := includeKey(preamble); got != want {
			t.Errorf("includeKey(%q) = %q, want %q", preamble, got, want)
		}
	}
	for _, preamble := range []string{
		"/*\n#include \"a.h\"\n*/\n",
		"%:include \"a.h\"\n",
		"??=include \"a.h\"\n",
		"// \\\n#include \"a.h\"\n",
	} {
		if got := includeKey(preamble); got != preamble {
			t.Errorf("includeKey(%q) = %q, want the preamble", preamble, got)
		}
	}
}

func TestSameHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.h")
	write := func(content string, age time.Duration) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age).Truncate(time.Second)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, age := range []time.Duration{0, time.Hour} {
		write("#define A 1\n", age)
		h, err := readHeader(path)
		if err != nil {
			t.Fatal(err)
		}
		if !SameHeaders([]Header{h}) {
			t.Errorf("age %v: unchanged header differs", age)
		}
		write("#define A 2\n", age+time.Minute)
		if SameHeaders([]Header{h}) {
			t.Errorf("age %v: changed header is the same", age)
		}
		if h.Recent { // the size and time of the other content can be equal
			write("#define A 2\n", 0)
			if err := os.Chtimes(path, time.Unix(0, h.MTime), time.Unix(0, h.MTime)); err != nil {
				t.Fatal(err)
			}
			if SameHeaders([]Header{h}) {
				t.Error("a change within the time of the file is missed")
			}
		}
	}
}

// Cgo's output is of what a file held when cgo read it, and the name of its
// directory of what golyze read.
func TestCgoOutputOfAFileSavedDuringTheRun(t *testing.T) {
	const before, after = "package p\n\n// typedef int result;\nimport \"C\"\n\nvar R C.result\n", "package p\n\n// typedef char result;\nimport \"C\"\n\nvar R C.result\n"
	const never, beforeKey, afterKey = "never", "before golyze reads it", "after golyze read it"
	for _, saved := range []string{never, beforeKey, afterKey} {
		t.Run(saved, func(t *testing.T) {
			root, dir, ctx := t.TempDir(), t.TempDir(), context.Background()
			writeFiles(t, root, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"})
			writeAged(t, filepath.Join(root, "p.go"), before, time.Hour)
			o := Options{Dir: root, Patterns: []string{"./..."}, Env: append(os.Environ(), "CGO_ENABLED=1")}
			g, err := Load(o)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(g.StopCgo)
			p := g.ByID["example.com/m"]
			early := p.Built().GoFiles // as an early listing gives them
			o.cgoStart = time.Now()
			save := func(when string) {
				if saved == when {
					writeAged(t, filepath.Join(root, "p.go"), after, 0)
				}
			}
			save(beforeKey)
			j, err := newCgoJob(ctx, g, o, dir, p)
			if err != nil {
				t.Fatal(err)
			}
			save(afterKey)
			check := func(what string) {
				t.Helper()
				if _, kept := currentHeaders(j.dir); kept != (saved == never) {
					t.Errorf("%s: kept for the next run: %v", what, kept)
				}
				if err := os.RemoveAll(j.dir); err != nil {
					t.Fatal(err)
				}
			}
			store(dir, []*cgoJob{j}, map[string][]string{p.PkgPath: early})
			check("go list")
			if problem, err := runCgo(ctx, g, o, g.GoEnv["GOTOOLDIR"], dir, j); err != nil || problem != "" {
				t.Fatal(problem, err)
			}
			check("the cgo tool")
		})
	}
}
