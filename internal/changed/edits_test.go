package changed

import (
	"fmt"
	"slices"
	"strings"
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

// The findings of a declaration that became another are old there, so a new one that only
// looks a little like it must not pass for it.
func TestAlikeChoosesWhatADeclarationBecame(t *testing.T) {
	f := func(name string, calls ...string) string {
		return "func " + name + "() {\n\t" + strings.Join(calls, "()\n\t") + "()\n}\n"
	}
	load := f("Load", "a", "b", "c", "d")
	for name, tc := range map[string]struct{ here, elsewhere, want string }{
		"most lines":          {f("Save", "a", "b", "x", "d"), "", "p Save"},
		"a line and its form": {f("Save", "a", "x", "y", "z"), "", ""},
		"the one with more lines in common": {
			f("Save", "a", "b", "x", "d") + f("Store", "a", "b", "c", "d"), "", "p Store"},
		"the one that kept its name": {f("Copy", "a", "b", "c", "d"), load, "q Load"},
		"the one that stayed":        {f("Save", "a", "b", "c", "d"), f("Copy", "a", "b", "c", "d"), "p Save"},
	} {
		t.Run(name, func(t *testing.T) {
			decls := func(file, src string) []*unit { return unitsOf(file, file, []byte("package p\n\n"+src)) }
			added := slices.Concat(decls("q/a.go", tc.elsewhere), decls("p/a.go", tc.here))
			var got []string
			for _, r := range alike(decls("p/a.go", load), added, (*divergence)(nil).became) {
				got = append(got, r.now.at.dir+" "+r.now.at.decl)
			}
			if got := strings.Join(got, ", "); got != tc.want {
				t.Errorf("became %q, want %q", got, tc.want)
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
