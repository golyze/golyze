package changed

import (
	"fmt"
	"slices"
	"testing"
)

func TestAlikeWithCallsOfTheSameName(t *testing.T) {
	for name, tc := range map[string]struct{ before, after string }{
		"method": {
			"func (s *S) Close() {\n\ts.db.Close()\n\ts.cache.Close()\n\ts.log.Close()\n}",
			"func (s *S) Shutdown() {\n\ts.db.Close()\n\ts.cache.Close()\n\ts.log.Close()\n}",
		},
		"method on one line": {
			"func (s *S) Close() error { return s.db.Close() }",
			"func (s *S) Shutdown() error { return s.db.Close() }",
		},
		"function": {
			"func Close() {\n\ts.db.Close()\n}",
			"func Shutdown() {\n\ts.db.Close()\n}",
		},
		"recursion beside another of the same name": {
			"func (s *S) Close() { s.next.Close(); s.db.Close() }",
			"func (s *S) Shutdown() { s.next.Shutdown(); s.db.Close() }",
		},
	} {
		t.Run(name, func(t *testing.T) {
			decls := func(src string) []*unit {
				return unitsOf("a.go", "a.go", []byte("package a\n\n"+src+"\n"))
			}
			got := alike(decls(tc.before), decls(tc.after), (*divergence)(nil).became)
			if len(got) != 1 {
				t.Errorf("got %d renames, want 1", len(got))
			}
		})
	}
}

// Once every name is hidden, many declarations of one shape have the same
// lines, which then find no pair.
func TestAlikeAmongManyOfOneShape(t *testing.T) {
	decls := func(typ, name, first string) []*unit {
		src := "package a\n"
		for i := range 60 {
			last := "x"
			if i == 0 {
				last = first
			}
			src += fmt.Sprintf("func (s *%[1]s) %[2]s%[3]d() {\n\ts.load%[3]d()\n\ts.check%[3]d()\n\tlog(%[4]q)\n}\n"+
				"func (s *%[1]s) load%[3]d() {}\nfunc (s *%[1]s) check%[3]d() {}\n", typ, name, i, last)
		}
		return unitsOf("a.go", "a.go", []byte(src))
	}
	got := alike(decls("Server", "Handle", "x"), decls("API", "Serve", "y"), (*divergence)(nil).became)
	if !slices.ContainsFunc(got, func(r renaming) bool {
		return r.was.at.decl == "(*Server).Handle0" && r.now.at.decl == "(*API).Serve0"
	}) {
		t.Error("(*Server).Handle0 has no pair")
	}
}
