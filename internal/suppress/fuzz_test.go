package suppress

import (
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// FuzzSpots puts a comment where For says for a line, and expects it to cover that
// line, to change no token and to leave what the other comments cover.
func FuzzSpots(f *testing.F) {
	for _, src := range []string{
		"package p\n\nvar x = 1\n",
		"package p\n\n// F does.\nfunc F() {\n\tg(1, `a\nb`) // c\n\n\tif x { // c\n\t}\n}\n",
		"package p\n\nfunc f() {\n\t//golyze:ignore a/c r\n\t/*\n\t\ta\n\t\tb\n\t\tc\n\t*/\n\tg()\n}\n",
		"package p\n\nfunc f() {\n\tswitch x {\n\tcase 1: // c\n\t\tg() //golyze:ignore a/c,a/d r\n\t}\n}",
		"package p\n\ntype T[P any] struct {\n\t//lint:ignore U1000 r\n\ta, b int /* c */\n}\n",
	} {
		for line := range strings.Count(src, "\n") + 1 {
			f.Add(src, line+1)
		}
	}
	f.Fuzz(func(t *testing.T, src string, line int) {
		if strings.Contains(src, "\r") || line < 1 || line > strings.Count(src, "\n")+1 {
			return
		}
		was, ok := scopes(src)
		if !ok {
			return
		}
		at, ok := ReadSpots([]byte(src)).For("a/b", line)
		if !ok {
			return
		}
		now := string(at.Insert([]byte(src), "//golyze:ignore a/b r"))
		if !slices.Equal(tokensOf(src), tokensOf(now)) {
			t.Fatalf("other tokens in\n%s", now)
		}
		// Each comment stays as it was, a line further down below the new one.
		moved := func(l int) int {
			if at.Above && l >= at.Line {
				l++
			}
			return l
		}
		after, ok := scopes(now)
		if !ok || len(after) != len(was)+1 {
			t.Fatalf("%d comments were %d in\n%s", len(after), len(was), now)
		}
		added := slices.IndexFunc(after, func(c *Comment) bool { return c.Pos.Line == at.Line && c.Rules != nil && c.Rules[0].ID == "a/b" })
		if added < 0 || len(after[added].Problems) > 0 || !after[added].Covers(moved(line)) {
			t.Fatalf("line %d is not covered in\n%s", line, now)
		}
		for i, c := range slices.Delete(after, added, added+1) {
			for l := 1; l <= strings.Count(src, "\n")+1; l++ {
				if c.Covers(moved(l)) != was[i].Covers(l) {
					t.Fatalf("the comment of line %d covers other code in\n%s", was[i].Pos.Line, now)
				}
			}
		}
	})
}

// FuzzLineEnds expects comments to cover the same lines with \r\n at their ends.
func FuzzLineEnds(f *testing.F) {
	f.Add("package p\n\n//golyze:ignore a/b r\nfunc F() {\n\tg(`a\nb`)\n}\n")
	f.Add("package p\n\n/*\nF does.\n*/\n//golyze:ignore a/b r\nfunc F() {}\n")
	f.Add("package p\n\n//golyze:ignore a/b r\n/*\na\nb\nc\n*/\nfunc F() {}\n")
	f.Add("package p\n\n/* a\nb */ var x = 1 //golyze:ignore a/b r\n\n//golyze:ignore a/b r\n")
	f.Fuzz(func(t *testing.T, src string) {
		lf, ok := scopes(src)
		if !ok || strings.Contains(src, "\r") {
			return
		}
		crlf, ok := scopes(strings.ReplaceAll(src, "\n", "\r\n"))
		if !ok || len(crlf) != len(lf) {
			t.Fatalf("%d comments with \\r\\n, %d without", len(crlf), len(lf))
		}
		for i, c := range crlf {
			if got, want := fmt.Sprint(c.Scope, c.Problems), fmt.Sprint(lf[i].Scope, lf[i].Problems); got != want {
				t.Errorf("line %d: %s with \\r\\n, %s without", c.Pos.Line, got, want)
			}
		}
	})
}

// scopes returns the comments of a file that parses.
func scopes(src string) ([]*Comment, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	return Parse(fset, f), true
}

func tokensOf(src string) []string {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), []byte(src), nil, 0)
	var out []string
	for {
		_, tok, text := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok != token.SEMICOLON || text == ";" {
			out = append(out, tok.String()+" "+text)
		}
	}
}
