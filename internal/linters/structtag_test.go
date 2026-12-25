package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
	"golang.org/x/tools/go/analysis/passes/structtag"
)

// Without the guard, the first two packages overflow the stack, which ends
// the test binary.
func TestStructtagSelfEmbedding(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{
		"direct/a.go": `package direct

import "unsafe"

type T[P any] struct{ T[P] }

const _ = unsafe.Sizeof(T[int]{})

var _ struct{ T[int] }
`,
		"mutual/a.go": `package mutual

import "unsafe"

type T[P any] struct{ U[P] }

type U[P any] struct{ T[P] }

const _ = unsafe.Sizeof(T[int]{})

var _ struct{ T[int] }
`,
		// The same generic type twice on a way down is no cycle.
		"valid/a.go": `package valid

type Inner struct {
	A int ` + "`json:\"a\"`" + `
}

type Box[P any] struct {
	Inner
	V P
}

type Twice struct {
	Box[Box[int]]
	B int ` + "`json:\"b\"`" + `
	C int ` + "`json:\"b\"`" + ` // want "repeats json tag"
}
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	analysistest.Run(t, dir, structtag.Analyzer, "direct", "mutual", "valid")
}
