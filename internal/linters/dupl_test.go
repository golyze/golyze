package linters

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

// unexpected drops what analysistest says of findings that no comment wants.
type unexpected struct{}

func (unexpected) Errorf(string, ...any) {}

// At a threshold of 1, dupl matches fragments across both sides of an
// assignment, which it puts on line 0.
func TestDuplThresholdOfOne(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{"a/a.go": `package a

func f(a int) int {
	if a > 0 {
		println("hello", a)
	}
	s := "hello"
	t := "hello"
	println(s, t)
	return a + 1234
}
`})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	l := duplLinter()
	if err := l.Configure(map[string]map[string]any{"duplicate-code": {"threshold": 1}}); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, r := range analysistest.Run(unexpected{}, dir, l.Checks[0].Analyzer, "a") {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		for _, d := range r.Diagnostics {
			found++
			if strings.HasPrefix(d.Message, "0-") || strings.Contains(d.Message, ":0-") {
				t.Error(d.Message)
			}
		}
	}
	if found == 0 {
		t.Error("no findings")
	}
}
