package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// fakeFixer has a file with the text and a lint in place of golyze's.
func fakeFixer(t *testing.T, text string, lint func(name string, text string) *passResult) (f *fixer, name string, stderr *bytes.Buffer) {
	t.Helper()
	name, stderr = filepath.Join(t.TempDir(), "a.go"), &bytes.Buffer{}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	runs := 0
	return &fixer{
		stderr: stderr, start: time.Now(), disk: map[string][]byte{}, now: map[string][]byte{}, dropped: map[ruleIn]bool{},
		lint: func(edited map[string][]byte) (*passResult, error) {
			if runs++; runs > 100 {
				t.Fatal("golyze does not stop linting")
			}
			text := text
			if now, ok := edited[name]; ok {
				text = string(now)
			}
			return lint(name, text), nil
		},
	}, name, stderr
}

// inText returns the fix for a file with the text.
func inText(fx *report.Fix, text []byte) *report.Fix {
	out := *fx
	out.Edits = slices.Clone(fx.Edits)
	for i := range out.Edits {
		out.Edits[i].Of = report.IDOf(text)
	}
	return &out
}

func swap(name, rule, text string) report.Issue {
	src, _ := os.ReadFile(name)
	is := report.Issue{Rule: rule, Level: "error"}
	is.Pos.Filename = name
	is.SetFix(inText(&report.Fix{Safe: true, Edits: []report.Edit{{File: name, Start: 0, End: 1, Text: text}}}, src))
	return is
}

// Someone else can break a package that the fixes have nothing to do with.
func TestFixerWithoutARuleAtFault(t *testing.T) {
	f, name, stderr := fakeFixer(t, "x", func(name, text string) *passResult {
		return &passResult{Packages: []engine.Package{
			{ID: "a", Path: "a", Dir: filepath.Dir(name), Root: true},
			{ID: "b", Path: "b", Dir: "/b", Root: true, Untyped: text != "x"},
		}}
	})
	err := f.run([]report.Issue{swap(name, "r", "y")})
	if err == nil || !strings.HasPrefix(err.Error(), "b no longer type-checks") || stderr.Len() > 0 {
		t.Errorf("error %v, stderr %s", err, stderr)
	}
}

// Only the first pass has the files where they are, so what a later one says
// of a suppression comment can be wrong.
func TestFixerWithASuppressionThatSeemsUnused(t *testing.T) {
	f, name, _ := fakeFixer(t, "x", func(name, text string) *passResult {
		is := swap(name, linters.UnusedSuppression, "z")
		return &passResult{Issues: []report.Issue{is}, Fixes: map[int]*report.Fix{0: is.Fix()}}
	})
	if err := f.run([]report.Issue{swap(name, "r", "y")}); err != nil {
		t.Fatal(err)
	}
	if files, fixed := f.result(); len(files) != 1 || string(files[0].After) != "y" || len(fixed) != 1 {
		t.Errorf("files %v, fixed %v", files, fixed)
	}
}

// So its fix goes before one that it meets.
func TestFixerRemovesSuppressionsFirst(t *testing.T) {
	f, name, _ := fakeFixer(t, "x", func(string, string) *passResult { return &passResult{} })
	if err := f.run([]report.Issue{swap(name, "r", "y"), swap(name, linters.UnusedSuppression, "z")}); err != nil {
		t.Fatal(err)
	}
	if files, fixed := f.result(); len(files) != 1 || string(files[0].After) != "z" || len(fixed) != 1 {
		t.Errorf("files %v, fixed %v", files, fixed)
	}
}

// Fixes that undo each other are left out, and what the others did stays.
func TestFixerWithFixesThatUndoEachOther(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		// next leads from a line to the one after the fix of a finding in it.
		next                map[string]string
		after, fixed, notes string
	}{
		{"nothing else", "x", map[string]string{"x": "y", "y": "x"}, "x", "", "the fixes of x and y in a.go undo each other: change the code by hand at line 1"},
		{"of one line", "1\nx\n3", map[string]string{"1": "2", "x": "y", "y": "x", "3": "4", "4": "5"}, "2\nx\n5", "1 3 4", "the fixes of x and y in a.go undo each other: change the code by hand at line 2"},
		{"in a longer circle", "x", map[string]string{"x": "y", "y": "z", "z": "x"}, "x", "", "the fixes of x and y and z in a.go undo each other: change the code by hand at line 1"},
		{"after another one", "1", map[string]string{"1": "x", "x": "y", "y": "x"}, "x", "1", "the fixes of x and y in a.go undo each other: change the code by hand at line 1"},
		{"in circles of 2 and 3", "x\na", map[string]string{"x": "y", "y": "x", "a": "b", "b": "c", "c": "a"}, "x\na", "", "the fixes of a and b and c and x and y in a.go undo each other: change the code by hand at line 1, 2"},
		{"only after the last pass", "1", map[string]string{"1": "2", "2": "3", "3": "4", "4": "5", "5": "6", "6": "7", "7": "8", "8": "9", "9": "x", "x": "y", "y": "x"}, "x", "1 2 3 4 5 6 7 8 9", "the fixes of x and y in a.go undo each other: change the code by hand at line 1"},
		// Another run has something to do here.
		{"while others go on", "1\nx", map[string]string{"1": "2", "2": "3", "3": "4", "4": "5", "5": "6", "6": "7", "7": "8", "8": "9", "9": "10", "10": "11", "11": "12", "x": "y", "y": "x"}, "11\nx", "1 10 2 3 4 5 6 7 8 9", "fixes are left after 10 passes; run the command again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			find := func(name, text string) *passResult {
				res := &passResult{Fixes: map[int]*report.Fix{}}
				at := 0
				for i, line := range strings.Split(text, "\n") {
					if to, ok := tc.next[line]; ok {
						is := report.Issue{Rule: line, Level: "error"}
						is.Pos.Filename, is.Pos.Line = name, i+1
						is.SetFix(inText(&report.Fix{Safe: true, Edits: []report.Edit{{File: name, Start: at, End: at + len(line), Text: to}}}, []byte(text)))
						res.Fixes[len(res.Issues)] = is.Fix()
						res.Issues = append(res.Issues, is)
					}
					at += len(line) + 1
				}
				return res
			}
			f, name, stderr := fakeFixer(t, tc.text, find)
			f.dir = filepath.Dir(name)
			if err := f.run(find(name, tc.text).issues()); err != nil {
				t.Fatal(err)
			}
			files, fixed := f.result()
			after := tc.text
			if len(files) > 0 {
				after = string(files[0].After)
			}
			var rules []string
			for _, is := range fixed {
				rules = append(rules, is.Rule)
			}
			slices.Sort(rules)
			if after != tc.after || strings.Join(rules, " ") != tc.fixed || stderr.String() != "golyze: "+tc.notes+"\n" {
				t.Errorf("text %q, want %q\nfixed %v, want %s\nstderr %swant golyze: %s", after, tc.after, rules, tc.fixed, stderr, tc.notes)
			}
		})
	}
}

// A package that imports the broken one is broken too, without an error of its own.
func TestBrokenByNamesThePackageOfTheError(t *testing.T) {
	a := &attempt{
		broken: []engine.Package{{Path: "example.com/m", Dir: "/m"}, {Path: "example.com/m/lib", Dir: "/m/lib"}},
		res:    &passResult{TypeErrors: []engine.TypeError{{File: "/m/lib/lib.go", Message: "undefined: old"}}},
	}
	if got, want := brokenBy(a), "example.com/m/lib does not type-check with it: undefined: old"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
