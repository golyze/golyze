package suppress

import (
	"cmp"
	"fmt"
	"go/parser"
	"go/token"
	"slices"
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
		{"//nolint:contextcheck // a reason", []string{"nolint contextcheck (a reason)"}},
		{"// +checklocksignore", []string{"checklocks"}},
		{"// +checklocks:mu", nil},
		{"//exhaustive:ignore", []string{"exhaustive"}},
		{"//exhaustive:ignore-default-case-required", []string{"exhaustive"}},
		{"//exhaustive:defrequire=0", []string{"exhaustive"}},
		{"//exhaustive:defrequire=1", nil},
		{"//exhaustive:enforce", nil},
		{"// exhaustive:ignore", nil},
		{"//exhaustive:ignore a reason", nil}, // an error to exhaustive
		{"//exhaustruct:ignore a reason", []string{"exhaustruct (a reason)", "exhaustruct (a reason)"}},
		{"//exhaustruct:optional,ignore a reason", []string{"exhaustruct (a reason)"}},
		{"//exhaustruct:ignore,enforce a reason", []string{"exhaustruct (a reason)", "exhaustruct (a reason)"}},
		{"/*exhaustruct:ignore*/", []string{"exhaustruct"}},
		{"//exhaustruct:optional", nil},
		{"//exhaustruct:enforce", nil},
		{"//permit:fmt.Println a reason", []string{"forbidigo fmt.Println"}},
		{"// permit:fmt.Println", []string{"forbidigo fmt.Println"}},
		{"// see permit:fmt.Println", nil},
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
		{"// #nosec G304 G401 -- a reason", []string{"gosec G304,G401 (a reason)"}},
		{"// text\n// #nosec G304\n// G401 -- a reason", []string{"gosec G304,G401"}},
		{"// #nosec G304 --", []string{"gosec G304"}},
		{"// #nosec G304 G401: a reason\n// goes on", []string{"gosec G304,G401 (a reason)"}},
		{"/* #nosec (G304) a reason, not G401 */", []string{"gosec G304,G401 (a reason, not G401)"}},
		{"// #nosec G304 -- (known) a reason", []string{"gosec G304 ((known) a reason)"}},
		{"// text #nosec", nil},
		{"//gosec:disable G304 -- a reason", []string{"gosec G304 (a reason)"}},
		{"//gosec:disabled", nil},
		{"//iface:ignore", []string{"iface"}},
		{"//iface:ignore=unused, identical", []string{"iface unused,identical"}},
		{"//iface:ignore a reason", nil},
		{"// nozero", []string{"makezero"}},
		{"//nozero: a reason", []string{"makezero (a reason)"}},
		{"// text\n// nozero", nil},
		{"//lint:ignore U1000 a reason", []string{"unused (a reason)"}},
		{"//lint:file-ignore SA1019,U1000 a reason", []string{"unused (a reason)"}},
		{"//lint:ignore U1000", []string{"unused"}},
		{"//lint:ignore SA4006 a reason", nil},
		{"// lint:ignore nilerr a reason", []string{"nilerr (a reason)"}},
		{"//lint:ignore nilerr", nil},
		{"//revive:disable", []string{"revive"}},
		{"// revive:disable-next-line:exported,var-naming a reason", []string{"revive exported,var-naming (a reason)"}},
		{"//revive:enable:exported", []string{"revive exported ends"}},
		{"//bodyclose:handled\n// @contextcheck(req_has_ctx)\n//go:noinline\n//golyze:ignore errcheck/unchecked-error", nil},
		{"// about +checklocksignore\n// about //revive:disable\n//godoclint:enable", nil},
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "a.go", "package p\n\n"+tc.comments+"\nvar x int\n", parser.ParseComments)
		if err != nil {
			t.Fatal(err)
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
			if c.Ends {
				s += " ends"
			}
			got = append(got, s)
		}
		if strings.Join(got, "; ") != strings.Join(tc.want, "; ") {
			t.Errorf("%q: got %q, want %q", tc.comments, got, tc.want)
		}
		for _, c := range ForeignComments(f) {
			if c.Form == "" {
				t.Errorf("%q: golyze has no name for the comment", tc.comments)
			}
			if slices.ContainsFunc(c.Readings, func(r Foreign) bool { return r.Ends }) {
				t.Errorf("%q: the comment hides nothing", tc.comments)
			}
		}
	}
}

func TestForeignCommentWithin(t *testing.T) {
	for _, tc := range []struct {
		comment, other string
		want           bool
	}{
		{"//nolint:errcheck", "//nolint:errcheck,gosec", true},
		{"//nolint:errcheck,gosec", "//nolint:errcheck", false},
		{"//nolint:gosec, errcheck // a reason", "// nolint:Errcheck,gosec", true},
		{"//nolint:errcheck", "//nolint", true},
		{"//nolint", "//nolint:errcheck", false},
		{"//nolint:all", "//nolint", true},
		{"//nolint:contextcheck", "//nolint:contextcheck,gosec", true},
		{"//nolint:contextcheck", "//nolint", true},
		{"//nolint:contextcheck", "//nolint:gosec", false},
		{"// #nosec G104", "// #nosec G104 G304", true},
		{"// #nosec", "// #nosec G104", false},
		{"// #nosec G104", "//nolint:gosec", false},
		{"//lint:ignore SA1019 a reason", "//lint:ignore SA1019,U1000 a reason", true},
		{"//lint:ignore U1000 a reason", "//lint:ignore SA1019 a reason", false},
		{"//lint:ignore SA1019 a reason", "//lint:ignore SA4006 a reason", false},
		{"//lint:file-ignore SA1019 a reason", "//lint:ignore SA1019 a reason", false},
		{"//revive:disable:exported", "//revive:disable", true},
		{"//revive:disable", "//revive:disable-line", false},
	} {
		var cs []ForeignComment
		for _, text := range []string{tc.comment, tc.other} {
			f, err := parser.ParseFile(token.NewFileSet(), "a.go", "package p\n\n"+text+"\nvar x int\n", parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			cs = append(cs, ForeignComments(f)...)
		}
		if len(cs) != 2 {
			t.Fatalf("%q, %q: %d comments", tc.comment, tc.other, len(cs))
		}
		if got := cs[0].Within(cs[1]); got != tc.want {
			t.Errorf("%q within %q: %t", tc.comment, tc.other, got)
		}
	}
}

func TestForeignCommentSplit(t *testing.T) {
	rules := []string{"contextcheck", "ireturn", "gosec"}
	for _, tc := range []struct {
		comment   string
		runner    string // what golangci-lint or staticcheck reads: the names, or "all"
		part      string
		analyzers string
	}{
		{comment: "//nolint", runner: "all"},
		{comment: "//nolint:errcheck,gosec", runner: "errcheck,gosec"},
		{comment: "//nolint:contextcheck", analyzers: "contextcheck"},
		{comment: "//nolint:nilaway,errortype", runner: "nilaway,errortype"}, // no such rules
		{comment: "//nolint:IReturn,errcheck", runner: "errcheck", part: "errcheck", analyzers: "ireturn"},
		{comment: "//nolint:errcheck //godoclint:disable", runner: "errcheck", analyzers: "godoclint"},
		{comment: "// #nosec G304", analyzers: "gosec"},
		{comment: "//exhaustruct:ignore", analyzers: "exhaustruct"},
		{comment: "//revive:disable", analyzers: "revive"},
		{comment: "//nozero", analyzers: "makezero"},
		{comment: "//lint:ignore SA1019 why", runner: "SA1019"},
		{comment: "//lint:file-ignore U1000,ST* why", runner: "U1000,ST*"},
		{comment: "//lint:ignore * why", runner: "*"},
		{comment: "//lint:ignore sa1019 why", runner: "sa1019"},
		{comment: "//lint:ignore nilerr why", analyzers: "nilerr"},
		{comment: "// lint:ignore nilerr why", analyzers: "nilerr"},
		{comment: "//lint:ignore SA1019,nilerr,called why", runner: "SA1019", part: "SA1019", analyzers: "called,nilerr"},
		{comment: "//lint:ignore", runner: "all"},
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "a.go", "package p\n\n"+tc.comment+"\nvar x int\n", parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		cs := ForeignComments(f)
		if len(cs) != 1 {
			t.Fatalf("%q: %d comments", tc.comment, len(cs))
		}
		runner, analyzers, ok := cs[0].Split(rules)
		names := runner.Checks
		for _, r := range runner.Readings {
			if r.Reader == Nolint {
				names = r.Names
			}
		}
		got := ""
		if ok {
			got = cmp.Or(strings.Join(names, ","), "all")
		}
		if got != tc.runner || strings.Join(runner.Part, ",") != tc.part || strings.Join(analyzers, ",") != tc.analyzers {
			t.Errorf("%q: got %q, part %q, analyzers %q", tc.comment, got, runner.Part, analyzers)
		}
	}
}
