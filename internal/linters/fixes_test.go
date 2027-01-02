package linters

import (
	"go/build"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/passes/modernize"
)

// setsFixes matches code that gives a diagnostic fixes.
var setsFixes = regexp.MustCompile(`SuggestedFixes: |SuggestedFixes = |report\.Fixes\(`)

// fixSources names the linter of each package, or directory of packages, that
// sets fixes. An empty linter is one whose fixes golyze never reports.
var fixSources = map[string]string{
	"github.com/golyze/golyze/internal/linters":                   "", // takes fixes away
	"github.com/golyze/golyze/internal/third_party/staticcheck":   "staticcheck",
	"github.com/golyze/golyze/internal/third_party/xtools/printf": "govet",
	"github.com/ldez/exptostd":                                    "exptostd",
	"golang.org/x/tools/go/analysis/passes":                       "govet",
	"golang.org/x/tools/go/analysis/passes/modernize":             "modernize",
	"golang.org/x/tools/go/analysis/passes/printf":                "", // golyze runs its copy
	"golang.org/x/tools/internal/analysis/intconv":                "govet",
	"honnef.co/go/tools":                                          "staticcheck",
	"honnef.co/go/tools/analysis":                                 "", // helpers
}

// fixesByName are the checks of a linter whose packages say which check a fix
// is for.
var fixesByName = map[string]func(pkg string) []string{
	"staticcheck": func(pkg string) []string {
		switch name := path.Base(pkg); name {
		case "sharedcheck":
			return []string{"QF1011", "ST1023"}
		default:
			return []string{strings.ToUpper(name)}
		}
	},
	"govet": func(pkg string) []string {
		switch name := path.Base(pkg); name {
		case "composite":
			return []string{"composites"}
		case "intconv":
			return []string{"stringintconv"}
		default:
			return []string{name}
		}
	},
}

// TestFixable compares fixable with the source of the packages that golyze is
// built from, so that an update which adds or drops fixes fails here.
func TestFixable(t *testing.T) {
	if testing.Short() {
		t.Skip("lists packages")
	}
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}\t{{.Dir}}{{end}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	found, used, byName := map[string]bool{}, map[string]bool{}, map[string]map[string]bool{}
	for line := range strings.Lines(string(out)) {
		pkg, dir, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || !packageSetsFixes(t, dir) {
			continue
		}
		source := pkg
		linter, known := fixSources[source]
		for !known && source != "." {
			source = path.Dir(source)
			linter, known = fixSources[source]
		}
		if !known {
			t.Errorf("%s sets fixes: add its checks to fixable, and the package to fixSources", pkg)
			continue
		}
		found[linter], used[source] = true, true
		if names := fixesByName[linter]; names != nil {
			if byName[linter] == nil {
				byName[linter] = map[string]bool{}
			}
			for _, n := range names(pkg) {
				byName[linter][n] = true
			}
		}
	}
	for source := range fixSources {
		if !used[source] {
			t.Errorf("fixSources: %s sets no fixes", source)
		}
	}
	delete(found, "")
	found["golyze"] = true // by the engine
	if got, want := slices.Sorted(maps.Keys(fixable)), slices.Sorted(maps.Keys(found)); !slices.Equal(got, want) {
		t.Errorf("linters in fixable: %q, want those whose packages set fixes: %q", got, want)
	}
	for linter, names := range byName {
		if got, want := slices.Sorted(slices.Values(fixable[linter])), slices.Sorted(maps.Keys(names)); !slices.Equal(got, want) {
			t.Errorf("%s: fixable %q, want %q", linter, got, want)
		}
	}
}

func packageSetsFixes(t *testing.T, dir string) bool {
	t.Helper()
	p, err := build.ImportDir(dir, build.IgnoreVendor)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range p.GoFiles {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if setsFixes.Match(data) {
			return true
		}
	}
	return false
}

// Both tables name checks, and a safe fix is one that exists.
func TestFixTablesNameChecks(t *testing.T) {
	for linter, names := range fixable {
		for _, n := range names {
			if l := Get(linter); l == nil || findCheck(l, n) == nil {
				t.Errorf("fixable: no rule %s/%s", linter, n)
			}
		}
	}
	for linter, names := range safeFixes {
		for _, n := range names {
			if !slices.Contains(fixable[linter], n) {
				t.Errorf("safeFixes: %s/%s offers no fixes", linter, n)
			}
		}
	}
	// Every analyzer of the suite has fixes; three are not in `go fix`, and
	// those of the other three change what code does.
	var suite []string
	for _, a := range modernize.Suite {
		suite = append(suite, a.Name)
	}
	if got := slices.Sorted(slices.Values(fixable["modernize"])); !slices.Equal(got, slices.Sorted(slices.Values(suite))) {
		t.Errorf("fixable modernize %q, want the suite %q", got, suite)
	}
	safe := slices.DeleteFunc(suite, func(n string) bool {
		return slices.Contains([]string{
			"importcomment", "reflecttypeassert", "slicesclip",
			"atomictypes", "slicesbackward", "waitgroupgo",
		}, n)
	})
	if got := slices.Sorted(slices.Values(safeFixes["modernize"])); !slices.Equal(got, slices.Sorted(slices.Values(safe))) {
		t.Errorf("safe modernize %q, want %q", got, safe)
	}
}

func TestSafeFixes(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"modernize/any", true},
		{"modernize/atomictypes", false},
		{"modernize/waitgroupgo", false},
		{"modernize/slicesbackward", false},
		{"modernize/slicesclip", false},
		{"golyze/unused-suppression", true},
		{"staticcheck/S1002", false},
		{"unused/unused-object", false},
	} {
		c, err := Lookup(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.SafeFixes(); got != tc.want {
			t.Errorf("%s: safe %v, want %v", tc.id, got, tc.want)
		}
	}
}
