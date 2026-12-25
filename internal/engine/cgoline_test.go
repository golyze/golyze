package engine

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// Below a //line directive, a file that imports "C" gets the findings that it
// gets without, at the same places, under the same configuration and comments.
func TestLineDirectivesInCgoFiles(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	const (
		head = "package p\n\n// int one(int n) { return n; }\nimport \"C\"\n\nimport \"os\"\n\n"
		body = `func F(n int, userId string) int {
	os.Remove(userId)
	if (n > 1) == true {
		n++
	}
	return int(n)
}

func G(n int) int {
	return int(n) //golyze:ignore unconvert/unnecessary-conversion -- test
}
`
	)
	// Those in the files as written, which no directive moves.
	written := []string{
		"8:15-8:21 staticcheck/ST1003", "9:11-9:19 errcheck/unchecked-error",
		"10:5-10:20 staticcheck/S1002", "13:12-0:0 unconvert/unnecessary-conversion",
	}
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": `rules:
  errcheck/unchecked-error: error
  staticcheck/S1002: error
  staticcheck/ST1003: error
  unconvert/unnecessary-conversion: error
overrides:
  - files: ["off/**", "plain/off/**"]
    rules: { staticcheck/S1002: off, errcheck/unchecked-error: off, unconvert/unnecessary-conversion: off }
ignores: ["ignored/**", "plain/ignored/**"]
`,
		"none/p.go": head + body,
	}
	var want []string
	for _, w := range written {
		want = append(want, "none/p.go:"+w)
	}
	for _, tc := range []struct {
		dir, directive string
		file           string // of the findings, which have the columns of the source
		line           int    // of the code below the directive
	}{
		{"self", "//line p.go:20:1", "p.go", 20},
		// The line of G's comment, as a directive gives it, is that of F here.
		{"low", "//line p.go:4:1", "p.go", 4},
		{"other", "//line other.go:20:1", "other.go", 20},
		{"dir", "//line ../self/q.go:20:1", "../self/q.go", 20},
		{"block", "/*line p.go:19:1*/", "p.go", 20},
		{"ragel", "//line g.rl:20", "p.go", 9},
		{"ragelcolumn", "//line g.rl:20:1", "p.go", 9},
	} {
		files[tc.dir+"/p.go"] = head + tc.directive + "\n" + body
		for _, w := range written {
			var line, col, endLine, endCol int
			var rule string
			if _, err := fmt.Sscanf(w, "%d:%d-%d:%d %s", &line, &col, &endLine, &endCol, &rule); err != nil {
				t.Fatal(err)
			}
			// As in a file without cgo, errcheck does not report a call that a
			// directive moves to a file that the package does not have.
			if rule == "errcheck/unchecked-error" && !strings.Contains(tc.directive, "p.go") {
				continue
			}
			if endLine > 0 {
				endLine += tc.line - 8
			}
			want = append(want, fmt.Sprintf("%s:%d:%d-%d:%d %s", filepath.ToSlash(filepath.Join(tc.dir, tc.file)), line+tc.line-8, col, endLine, endCol, rule))
		}
	}
	files["nocolumn/p.go"] = head + "//line p.go:20\n" + body
	want = append(want, "nocolumn/p.go:20:0-0:0 staticcheck/ST1003", "nocolumn/p.go:21:0-0:0 errcheck/unchecked-error",
		"nocolumn/p.go:22:0-0:0 staticcheck/S1002", "nocolumn/p.go:25:0-0:0 unconvert/unnecessary-conversion")
	files["ignored/p.go"] = head + "//line p.go:20\n" + body
	files["off/p.go"] = head + "//line p.go:20:1\n" + body
	want = append(want, "off/p.go:20:15-20:21 staticcheck/ST1003")
	files["clause/p.go"] = "//line q.go:30\n" + head + body
	for _, w := range []string{"9:15-9:21 staticcheck/ST1003", "10:11-10:19 errcheck/unchecked-error", "11:5-11:20 staticcheck/S1002", "14:12-0:0 unconvert/unnecessary-conversion"} {
		want = append(want, "clause/p.go:"+w)
	}
	files["broken/p.go"] = "package p\n\nimport \"C\"\n\n//line p.go:20:1\nfunc f() int { return \"a\" }\n\n//line g.rl:20\nfunc g() int { return \"a\" }\n"
	want = append(want, "broken/p.go:20:23-0:0 golyze/typecheck", "broken/p.go:9:23-0:0 golyze/typecheck")
	// The same without cgo.
	for name, text := range maps.Clone(files) {
		if strings.HasSuffix(name, ".go") {
			files["plain/"+name] = strings.Replace(text, "import \"C\"", "//", 1)
		}
	}
	for _, w := range slices.Clone(want) {
		want = append(want, "plain/"+w)
	}
	// cgo writes other code for a use of C, and a directive without a column
	// leaves it unknown where the code between two of those is.
	const uses = `	n += int(n) + int(C.one(1))
	n += int(C.one(1)) + int(n)
	n += int(C.one(1)) + int(n) + int(C.one(2))
`
	files["column/p.go"] = "package p\n\n// int one(int n) { return n; }\nimport \"C\"\n\nfunc f(n int) {\n//line g.rl:20\n" + uses + "//line g.rl:20:1\n" + uses +
		"	_ = `\n//line p.go:1\n`\n	/*line :3:1*/ n += int(n) + int(C.one(1))\n	n += int(n) //golyze:ignore unconvert/unnecessary-conversion -- test\n}\n"
	for _, at := range []string{"8:10", "9:26", "10:0", "12:10", "13:26", "14:26", "18:24"} {
		want = append(want, "column/p.go:"+at+"-0:0 unconvert/unnecessary-conversion")
	}
	slices.Sort(want)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, files)
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	lint := func(t *testing.T, edited map[string][]byte) {
		t.Helper()
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: filepath.Join(dir, ".cache"), Fresh: true, Edited: edited})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			rel, _ := filepath.Rel(dir, is.Pos.Filename)
			got = append(got, fmt.Sprintf("%s:%d:%d-%d:%d %s", filepath.ToSlash(rel), is.Pos.Line, is.Pos.Column, is.End.Line, is.End.Column, is.Rule))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	t.Run("cgo tool", func(t *testing.T) { lint(t, nil) })
	t.Run("go command", func(t *testing.T) {
		// golyze leaves the packages to the go command then, and reads the
		// output of cgo in its cache.
		t.Setenv("CGO_CFLAGS_DISALLOW", "-none-of-them")
		lint(t, nil)
	})
	t.Run("unsaved", func(t *testing.T) {
		edited := map[string][]byte{}
		for name, text := range files {
			if strings.HasSuffix(name, ".go") {
				edited[filepath.Join(dir, filepath.FromSlash(name))] = []byte(text)
			}
		}
		writeTree(t, dir, map[string]string{"self/p.go": "package p\n\nimport \"C\"\n", "low/p.go": "package p\n"})
		lint(t, edited)
	})
}
