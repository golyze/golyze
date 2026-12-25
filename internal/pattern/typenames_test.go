package pattern

import (
	"strings"
	"testing"
)

const stringerExamples = `
examples:
  invalid: ["type V struct{}; func (V) String() string { return \"\" }; func sink(any) {}; func f(v V) { sink(v) }"]
  valid: ["func sink(any) {}; func f(n int) { sink(n) }"]
`

// TestTypeWithoutImport gives rules a source that does not import the package
// of the type they name.
func TestTypeWithoutImport(t *testing.T) {
	const src = "package p\n\ntype V struct{}\n\nfunc (V) String() string { return \"\" }\n\nfunc sink(any) {}\n\nfunc f(v V, n int) { sink(v); sink(n) }\n"
	for _, tc := range []struct{ condition, want, missing string }{
		{"implements: fmt.Stringer", "v", ""},
		{"not: { implements: fmt.Stringer }", "n", ""},
		{"implements: heap.Interface", "", ""},
		{"not: { implements: heap.Interface }", "v n", ""},
		{"assignable-to: fmt.Stringer", "v", ""},
		{"not: { assignable-to: '[]fmt.Stringer' }", "v n", ""},
		// Which values have a type that does not exist is not known, and what
		// decides without it still does.
		{"implements: fmt.Strnger", "", "fmt.Strnger"},
		{"not: { implements: fmt.Strnger }", "", "fmt.Strnger"},
		{"not: { not: { implements: fmt.Strnger } }", "", "fmt.Strnger"},
		{"type: int, implements: fmt.Strnger", "", "fmt.Strnger"},
		{"not: { type: int, implements: fmt.Strnger }", "v", "fmt.Strnger"},
		{"not: { assignable-to: Missing }", "", "Missing"},
		{"implements: rand.Source", "", "rand.Source"},
	} {
		r := rule(t, "message: '{x}'\nhint: h\npattern: sink($x)\nwhere:\n  x: { "+tc.condition+" }\n")
		tester := NewTester()
		found, err := tester.Run(r, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(messages(found), " "); got != tc.want {
			t.Errorf("%s: reports %q, want %q", tc.condition, got, tc.want)
		}
		if got := strings.Join(tester.Missing(), " "); got != tc.missing {
			t.Errorf("%s: misses %q, want %q", tc.condition, got, tc.missing)
		}
	}
}

// TestExampleOfAMissingType checks that only golyze rule test, which the author
// of a rule runs, fails for a type that an example does not have: golyze run
// would stop on a rule for a type of the repository.
func TestExampleOfAMissingType(t *testing.T) {
	for _, tc := range []struct{ condition, test, check string }{
		{"implements: fmt.Stringer", "", ""},
		{"implements: fmt.Strnger", "cannot find the type fmt.Strnger", "cannot find the type fmt.Strnger"},
		{"implements: example.com/none.I", "cannot find the type example.com/none.I", ""},
		{"not: { type: int, implements: Missing }", "", ""},
		{"not: { implements: Missing }", "cannot find the type Missing", ""},
	} {
		r := rule(t, "message: '{x}'\nhint: h\npattern: sink($x)\nwhere:\n  x: { "+tc.condition+" }"+stringerExamples)
		for name, run := range map[string]struct {
			errs []error
			want string
		}{"Test": {NewTester().Test(r), tc.test}, "Check": {NewTester().Check(r), tc.check}} {
			var got []string
			for _, err := range run.errs {
				got = append(got, err.Error())
			}
			if (len(got) > 0) != (run.want != "") || !strings.Contains(strings.Join(got, "\n"), run.want) {
				t.Errorf("%s: %s: got %q, want %q", tc.condition, name, got, run.want)
			}
		}
	}
}
