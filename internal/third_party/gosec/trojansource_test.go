package gosec

import (
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"testing"

	"github.com/securego/gosec/v2"
	"github.com/securego/gosec/v2/testutils"
)

// bidiUpstream is upstream's test for a file's content.
func bidiUpstream(content []byte) bool {
	chars := map[rune]struct{}{
		'\u202a': {}, '\u202b': {}, '\u202c': {}, '\u202d': {}, '\u202e': {},
		'\u2066': {}, '\u2067': {}, '\u2068': {}, '\u2069': {}, '\u200e': {}, '\u200f': {},
	}
	for _, ch := range string(content) {
		if _, ok := chars[ch]; ok {
			return true
		}
	}
	return false
}

// TestContainsBidi compares the byte scan with upstream's decoding on
// random byte strings drawn from the bytes of the encodings, their
// neighbors, other UTF-8 lead bytes, ASCII, and whole encodings.
func TestContainsBidi(t *testing.T) {
	var tokens []string
	for _, c := range []byte{'a', '\n', 0xE2, 0x80, 0x81, 0x8D, 0x8E, 0x8F, 0x90, 0xA5, 0xA6, 0xA9, 0xAA, 0xAD, 0xAE, 0xAF, 0xC2, 0xE0, 0xE3, 0xF0, 0xFF} {
		tokens = append(tokens, string([]byte{c}))
	}
	tokens = append(tokens, "\u200d", "\u200e", "\u200f", "\u2029", "\u202a", "\u202e", "\u202f", "\u2065", "\u2066", "\u2069", "\u206a", "\xe2\x80", "\xf0\xe2")
	r := rand.New(rand.NewPCG(1, 2))
	found := 0
	for range 200000 {
		var b []byte
		for range r.IntN(10) {
			b = append(b, tokens[r.IntN(len(tokens))]...)
		}
		want := bidiUpstream(b)
		if got := containsBidi(b); got != want {
			t.Fatalf("containsBidi(% x) = %v, upstream %v", b, got, want)
		}
		if want {
			found++
		}
	}
	if found < 50000 {
		t.Errorf("only %d inputs held a bidirectional character", found)
	}
}

// TestTrojanSourceSamples runs gosec's own samples for G116 against the copy.
func TestTrojanSourceSamples(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	for n, sample := range testutils.SampleCodeG116 {
		a := gosec.NewAnalyzer(sample.Config, false, false, false, 1, logger)
		a.LoadRules(map[string]gosec.RuleBuilder{"G116": NewTrojanSource}, nil)
		pkg := testutils.NewTestPackage()
		defer pkg.Close()
		for i, code := range sample.Code {
			pkg.AddFile(fmt.Sprintf("sample_%d_%d.go", n, i), code)
		}
		if err := pkg.Build(); err != nil {
			t.Fatal(err)
		}
		if err := a.Process(nil, pkg.Path); err != nil {
			t.Fatal(err)
		}
		if issues, _, _ := a.Report(); len(issues) != sample.Errors {
			t.Errorf("sample %d: %d issues, want %d", n, len(issues), sample.Errors)
		}
	}
}
