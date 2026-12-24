package linters

import (
	"cmp"
	"go/token"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/tools/go/analysis"
)

// overlay holds the files that have other contents in this run than on disk.
var overlay struct {
	// copies are the paths of files with these contents, and originals the
	// other way around.
	copies, originals map[string]string
}

// Overlay sets the contents that files have in the next runs instead of those
// on disk, until done: files gives them, and written the files that hold them
// already. Like HonorComments, it must come before Configure and must not be
// called during a run.
func Overlay(files map[string][]byte, written map[string]string) (done func(), err error) {
	mu.Lock()
	defer mu.Unlock()
	if len(files) == 0 && len(written) == 0 {
		return func() {}, nil
	}
	dir := ""
	if len(files) > 0 {
		if dir, err = os.MkdirTemp("", "golyze-overlay-"); err != nil {
			return nil, err
		}
	}
	copies, originals := map[string]string{}, map[string]string{}
	for name, c := range written {
		copies[name], originals[c] = c, name
	}
	for name, src := range files {
		// Some checks look at the name of a file.
		c := filepath.Join(dir, strconv.Itoa(len(copies)), filepath.Base(name))
		if err = os.Mkdir(filepath.Dir(c), 0o700); err == nil {
			err = os.WriteFile(c, src, 0o600)
		}
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
		copies[name], originals[c] = c, name
	}
	set := func(copies, originals map[string]string) {
		overlay.copies, overlay.originals = copies, originals
	}
	set(copies, originals)
	return func() {
		mu.Lock()
		defer mu.Unlock()
		set(nil, nil)
		_ = os.RemoveAll(dir)
	}, nil
}

// onDisk is the pass for an analyzer that reads the files again from the disk.
// Where an overlay replaces some, the positions stay the same, but name the
// copies.
func onDisk(pass *analysis.Pass) *analysis.Pass {
	if len(overlay.copies) == 0 {
		return pass
	}
	copied := map[*token.File]*token.File{}
	for _, f := range pass.Files {
		tf := pass.Fset.File(f.FileStart)
		// The output of cgo names the file it was made from in //line directives.
		if overlay.copies[tf.Name()] != "" || overlay.copies[pass.Fset.PositionFor(f.Package, true).Filename] != "" {
			copied[tf] = renamed(tf)
		}
	}
	return withFiles(pass, copied)
}

// withFiles is the pass with other files in place of some of its own, at the
// same positions.
func withFiles(pass *analysis.Pass, replaced map[*token.File]*token.File) *analysis.Pass {
	if len(replaced) == 0 {
		return pass
	}
	var files []*token.File
	pass.Fset.Iterate(func(f *token.File) bool {
		if c := replaced[f]; c != nil {
			f = c
		}
		files = append(files, f)
		return true
	})
	p := *pass
	p.Fset = token.NewFileSet()
	p.Fset.AddExistingFiles(files...)
	return &p
}

// renamed is a file that gives the names of the copies.
func renamed(tf *token.File) *token.File {
	name := func(s string) string { return cmp.Or(overlay.copies[s], s) }
	c := token.NewFileSet().AddFile(name(tf.Name()), tf.Base(), tf.Size())
	c.SetLines(tf.Lines())
	// token.File does not list its //line directives.
	raw := tf.PositionFor(token.Pos(tf.Base()), false)
	last := raw
	for offset := range tf.Size() {
		p := token.Pos(tf.Base() + offset)
		adjusted := tf.PositionFor(p, true)
		at := tf.PositionFor(p, false)
		if adjusted.Filename != last.Filename || adjusted.Line-at.Line != last.Line-raw.Line || adjusted.Column-at.Column != last.Column-raw.Column {
			c.AddLineColumnInfo(offset, name(adjusted.Filename), adjusted.Line, adjusted.Column)
		}
		last, raw = adjusted, at
	}
	return c
}

// original returns the name of a file that an analyzer may know as its copy.
func original(name string) string {
	if o, ok := overlay.originals[name]; ok {
		return o
	}
	return name
}
