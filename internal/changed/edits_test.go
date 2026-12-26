package changed

import "testing"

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
			got := alike(decls(tc.before), decls(tc.after))
			if len(got) != 1 {
				t.Errorf("got %d renames, want 1", len(got))
			}
		})
	}
}
