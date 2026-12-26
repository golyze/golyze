package load

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
		if len(p.CgoErrors) > 0 {
			return p.CgoErrors[0].Msg
		}
		b, err := os.ReadFile(p.GoFiles[0])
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
			for _, tc := range []struct{ header, want string }{
				{"typedef int result;\n", "type _Ctype_result = _Ctype_int"},
				{"typedef char result;\n", "type _Ctype_result = _Ctype_char"},
				{"typedef int result;\n", "type _Ctype_result = _Ctype_int"},
			} {
				if err := os.WriteFile(header, []byte(tc.header), 0o644); err != nil {
					t.Fatal(err)
				}
				g, p := load(t, dir)
				if got := output(t, p); !strings.Contains(got, tc.want) {
					t.Fatalf("with %q, no %q in %s", tc.header, tc.want, got)
				}
				read := slices.ContainsFunc(p.Headers, func(h Header) bool { return strings.HasSuffix(h.Path, "h.h") })
				if p.HeadersUnknown || !read {
					t.Errorf("headers %v, unknown %v", p.Headers, p.HeadersUnknown)
				}
				// go's cache now has the output of this header, and keeps it
				// after the header changes.
				build := exec.Command("go", "build", "./...")
				build.Dir, build.Env = root, append(os.Environ(), "CGO_ENABLED=1")
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
				g.StopCgo()
				if _, err := os.Stat(p.GoFiles[len(p.GoFiles)-1]); (err == nil) != kept {
					t.Errorf("after StopCgo, the output of cgo: %v", err)
				}
			}
		})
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
