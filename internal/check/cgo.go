package check

import (
	"bytes"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/golyze/golyze/internal/load"
)

// relativeNames makes the relative names in the //line directives of f, which
// cgo wrote for p, name files next to the one that cgo read. go/scanner takes
// them from the directory of the file that it reads, which is golyze's cache or
// the go command's. src is the text of f.
//
// Rejected: writing the names into the cached output, since the output in the go
// command's cache, which golyze reads for packages with flags of their own, is
// not golyze's to change.
func relativeNames(fset *token.FileSet, f *token.File, src []byte, p *load.Package) {
	if !p.Compiled || slices.Contains(p.Sources, f.Name()) {
		return
	}
	dir := filepath.Dir(f.Name())
	names := map[string]string{} // by the name that go/scanner gave
	var starts []int             // of the text after each directive
	for at := 0; ; {
		i := bytes.Index(src[at:], []byte("line "))
		if i < 0 {
			break
		}
		at += i + len("line ")
		text, end, ok := lineDirective(src, at)
		if !ok || end >= f.Size() {
			continue
		}
		starts = append(starts, end)
		// Text that only looks like a directive, as in a string, has not this name.
		if made := filepath.Join(dir, text); text != "" && !filepath.IsAbs(text) && f.PositionFor(f.Pos(end), true).Filename == made {
			names[made] = filepath.Join(p.Dir, text)
		}
	}
	if len(names) == 0 {
		return
	}
	// A token.File does not let go of its directives.
	c := token.NewFileSet().AddFile(f.Name(), f.Base(), f.Size())
	c.SetLines(f.Lines())
	for _, start := range starts {
		pos := f.PositionFor(f.Pos(start), true)
		if name := names[pos.Filename]; name != "" {
			pos.Filename = name
		}
		c.AddLineColumnInfo(start, pos.Filename, pos.Line, pos.Column)
	}
	fset.RemoveFile(f)
	fset.AddExistingFiles(c)
}

// lineDirective returns the file name of the directive whose name starts at
// at, and where the code that it is for starts.
func lineDirective(src []byte, at int) (name string, end int, ok bool) {
	start := at - len("//line ")
	if start < 0 {
		return "", 0, false
	}
	var text []byte
	switch string(src[start : start+2]) {
	case "//":
		n := bytes.IndexByte(src[at:], '\n')
		if n < 0 || start > 0 && src[start-1] != '\n' {
			return "", 0, false
		}
		text, end = bytes.TrimSuffix(src[at:at+n], []byte("\r")), at+n+1
	case "/*":
		n := bytes.Index(src[at:], []byte("*/"))
		if n < 0 {
			return "", 0, false
		}
		text, end = src[at:at+n], at+n+2
	default:
		return "", 0, false
	}
	// The line, and before it the column when there are two numbers.
	for range 2 {
		i := bytes.LastIndexByte(text, ':')
		if i < 0 {
			break
		}
		if _, err := strconv.ParseUint(string(text[i+1:]), 10, 0); err != nil {
			break
		}
		text = text[:i]
	}
	return string(text), end, true
}
