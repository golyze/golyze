package linters

import (
	"go/parser"
	"go/token"
	"testing"
)

func TestRenamedKeepsPositions(t *testing.T) {
	const src = "// Code from cgo.\n\n//line /src/a.go:10\npackage m\n\nvar a = /*line /src/a.go:3:7*/1 + /*line :9:2*/2\n\n//line /src/b.go:5:3\nvar b = 1\nvar c = 2\n"
	fset := token.NewFileSet()
	fset.AddFile("other.go", -1, 10)
	f, err := parser.ParseFile(fset, "/cache/a.cgo1.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	overlay.copies = map[string]string{"/src/a.go": "/tmp/a.go"}
	defer func() { overlay.copies = nil }()
	tf := fset.File(f.FileStart)
	c := renamed(tf)
	names := map[string]bool{}
	for offset := range tf.Size() {
		p := tf.Pos(offset)
		want, got := tf.PositionFor(p, true), c.PositionFor(p, true)
		if want.Filename == "/src/a.go" {
			want.Filename = "/tmp/a.go"
		}
		if names[got.Filename] = true; got != want || c.PositionFor(p, false) != tf.PositionFor(p, false) {
			t.Fatalf("offset %d: %v, want %v", offset, got, want)
		}
	}
	if len(names) != 3 {
		t.Errorf("names %v", names)
	}
}
