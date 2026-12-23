package suppress

import (
	"fmt"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestParseForeign(t *testing.T) {
	for _, tc := range []struct {
		comments string
		want     []string
	}{
		{"// plain //nolint", nil},
		{"//nolint", []string{"nolint"}},
		{"// nolint because it is fine", []string{"nolint (because it is fine)"}},
		{"//nolint:errcheck, GoSec // a reason", []string{"nolint errcheck,GoSec (a reason)"}},
		{"//nolint:all // a reason", []string{"nolint (a reason)"}},
		{"//nolint:all legacy code", []string{"nolint (legacy code)"}},
		{"//nolint:errcheck,ALL", []string{"nolint"}},
		{"//nolintlint", nil},
		{"//nolint:contextcheck // a reason", []string{"nolint contextcheck (a reason)", "contextcheck (a reason)"}},
		{"//exhaustive:ignore", []string{"exhaustive"}},
		{"//exhaustive:ignore-default-case-required", []string{"exhaustive"}},
		{"//exhaustive:defrequire=0", []string{"exhaustive"}},
		{"//exhaustive:defrequire=1", nil},
		{"//exhaustive:enforce", nil},
		{"// exhaustive:ignore", nil},
		{"//exhaustive:ignore a reason", nil}, // an error to exhaustive
		{"//exhaustruct:ignore a reason", []string{"exhaustruct (a reason)", "exhaustruct_v5 (a reason)"}},
		{"//exhaustruct:optional,ignore a reason", []string{"exhaustruct_v5 (a reason) and optional"}},
		{"//exhaustruct:ignore,enforce a reason", []string{"exhaustruct (a reason) and enforce", "exhaustruct_v5 (a reason) and enforce"}},
		{"/*exhaustruct:ignore*/", []string{"exhaustruct_v5"}},
		{"//exhaustruct:optional", nil},
		{"//exhaustruct:enforce", nil},
		{"// ginkgo-linter:ignore-len-assert-warning", []string{"ginkgolinter"}},
		{"/*\n\tginkgo-linter:ignore-nil-assert-warning\n*/", []string{"ginkgolinter"}},
		{"// ginkgo-linter:ignore-all", nil},
		{"//gocognit:ignore", []string{"gocognit"}},
		{"//gocognit:ignore a reason", nil},
		{"//gocyclo:ignore", []string{"gocyclo"}},
		{"//gocyclo:ignore a reason", nil},
		{"//godoclint:disable", []string{"godoclint"}},
		{"//godoclint:disable max-len pkg-doc", []string{"godoclint max-len,pkg-doc"}},
		{"// #nosec", []string{"gosec"}},
		{"// #nosec G304 G401 -- a reason", []string{"gosec G304,G401 (a reason) justified"}},
		{"// text\n// #nosec G304\n// G401 -- a reason", []string{"gosec G304,G401 justified"}},
		{"// #nosec G304 --", []string{"gosec G304"}},
		{"// #nosec G304 G401: a reason\n// goes on", []string{"gosec G304,G401 (a reason)"}},
		{"/* #nosec (G304) a reason, not G401 */", []string{"gosec G304,G401 (a reason, not G401)"}},
		{"// #nosec G304 -- (known) a reason", []string{"gosec G304 ((known) a reason) justified"}},
		{"// text #nosec", nil},
		{"//gosec:disable G304 -- a reason", []string{"gosec G304 (a reason) justified"}},
		{"//gosec:disabled", nil},
		{"//iface:ignore", []string{"iface"}},
		{"//iface:ignore=unused, identical", []string{"iface unused,identical"}},
		{"//iface:ignore a reason", nil},
		{"// nozero", []string{"makezero"}},
		{"//nozero: a reason", []string{"makezero (a reason)"}},
		{"// text\n// nozero", nil},
		{"//lint:ignore U1000 a reason", []string{"unused (a reason)"}},
		{"//lint:file-ignore SA1019,U1000 a reason", []string{"unused (a reason) and SA1019"}},
		{"//lint:ignore U1000", []string{"unused"}},
		{"//lint:ignore SA4006 a reason", nil},
		{"// lint:ignore nilerr a reason", []string{"nilerr (a reason)"}},
		{"//lint:ignore nilerr", nil},
		{"//revive:disable", []string{"revive"}},
		{"// revive:disable-next-line:exported,var-naming a reason", []string{"revive exported,var-naming (a reason)"}},
		{"//revive:enable:exported", []string{"revive exported ends"}},
		{"//bodyclose:handled\n// @contextcheck(req_has_ctx)\n//go:noinline\n//golyze:ignore errcheck/unchecked-error", nil},
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "a.go", "package p\n\n"+tc.comments+"\nvar x int\n", parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if len(tc.want) > 0 && !MayHoldForeign([]byte(tc.comments)) {
			t.Errorf("%q: MayHoldForeign finds nothing", tc.comments)
		}
		var got []string
		for _, c := range ParseForeign(f) {
			s := c.Reader
			if len(c.Names) > 0 {
				s += " " + strings.Join(c.Names, ",")
			}
			if c.Reason != "" {
				s += fmt.Sprintf(" (%s)", c.Reason)
			}
			if len(c.Others) > 0 {
				s += " and " + strings.Join(c.Others, ",")
			}
			if c.Justified {
				s += " justified"
			}
			if c.Ends {
				s += " ends"
			}
			got = append(got, s)
		}
		if strings.Join(got, "; ") != strings.Join(tc.want, "; ") {
			t.Errorf("%q: got %q, want %q", tc.comments, got, tc.want)
		}
	}
}

func TestParseForeignGosecTags(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "a.go", "package p\n\n// #audited G304\nvar x int\n\n// #nosec\nvar y int\n", parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	got := ParseForeign(f, "#audited")
	if len(got) != 1 || got[0].Names[0] != "G304" {
		t.Errorf("got %+v", got)
	}
}

// TestWithout checks that no reader finds its comments in what Without
// returns, and that all of it stays in place.
func TestWithout(t *testing.T) {
	const src = `package p

//exhaustive:ignore
//nolint:contextcheck // contextcheck is wrong here
//exhaustruct:ignore a reason
//gocognit:ignore
//gocyclo:ignore
//iface:ignore=unused
/*
  ginkgo-linter:ignore-len-assert-warning
  ginkgo-linter:ignore-nil-assert-warning
*/
//godoclint:disable max-len //godoclint:disable
//lint:ignore nilerr a reason
var x int // nozero
`
	f, err := parser.ParseFile(token.NewFileSet(), "a.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	for _, reader := range []string{"contextcheck", "exhaustive", "exhaustruct", "ginkgolinter", "gocognit", "gocyclo", "godoclint", "iface", "makezero", "nilerr"} {
		groups := Without(f, reader)
		if len(groups) != 1 {
			t.Errorf("%s: %d groups changed, want 1", reader, len(groups))
		}
		file := *f
		file.Comments = nil
		for from, to := range groups {
			if from.Pos() != to.Pos() || from.End() != to.End() {
				t.Errorf("%s: the group moved", reader)
			}
			file.Comments = append(file.Comments, to)
		}
		if again := Without(&file, reader); again != nil {
			t.Errorf("%s: still finds %v", reader, again)
		}
	}
	if got := string(WithoutGodoclint([]byte(src))); got != strings.ReplaceAll(src, "godoclint", "xxxxxxxxx") {
		t.Errorf("godoclint: got\n%s", got)
	}
}
