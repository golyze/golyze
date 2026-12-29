package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

// declaring is a module whose root package has these files.
func declaring(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package p\n"+content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestMeasureCountsFindings(t *testing.T) {
	root := declaring(t, map[string]string{"a.go": "func F() {}\n"})
	judgment := func(path, code string, useful, sampled bool) baseline.Judgment {
		return baseline.Judgment{Path: path, Entry: ".:F:local/x", Code: code, Useful: useful, Sampled: sampled}
	}
	current := [][]baseline.Judgment{
		// Two judgments that disagree, and one of the finding that lost its place.
		{judgment("1", "a()", true, true), judgment("2", "a()", false, true)},
		// A report on its own of a finding that is also judged from the sample.
		{judgment("3", "b()", false, false), judgment("4", "b()", true, true)},
	}
	gone := []baseline.Judgment{
		judgment("5", "a()", true, true),
		judgment("6", "c()", true, true),
		judgment("7", "c()", true, true),
		judgment("8", "d()", false, false),
	}
	want := Usefulness{Judged: 3, NotUseful: 1, Others: 1, All: true}
	if got := Measure(root, current, gone); got != want {
		t.Errorf("Measure = %+v, want %+v", got, want)
	}
	if got := Measure(root, append(current, nil), gone); got.All {
		t.Errorf("with a finding without a judgment: %+v", got)
	}
	if got := Measure(root, nil, gone); got.All {
		t.Errorf("without findings: %+v", got)
	}
}

func TestMeasureCountsARenamedFindingOnce(t *testing.T) {
	root := declaring(t, map[string]string{"b.go": "func Kept() {}\nfunc H1() {}\nfunc H2() {}\n"})
	judgment := func(decl, at, code string, useful bool) baseline.Judgment {
		return baseline.Judgment{Path: decl + at, Entry: ".:" + decl + ":local/x", At: at, Code: code, Useful: useful, Sampled: true}
	}
	for name, c := range map[string]struct {
		current, gone []baseline.Judgment
		want          Usefulness
	}{
		"a function that was renamed": {
			current: []baseline.Judgment{judgment("H1", "b.go:9", "a()", true), judgment("H2", "b.go:12", "a()", false)},
			gone:    []baseline.Judgment{judgment("F1", "b.go:3", "a()", false), judgment("F2", "b.go:6", "a()", true)},
			want:    Usefulness{Judged: 2, NotUseful: 1, All: true},
		},
		"renamed twice, on the same line": {
			current: []baseline.Judgment{judgment("H1", "b.go:3", "a()", false)},
			gone:    []baseline.Judgment{judgment("F1", "b.go:3", "a()", false), judgment("G1", "b.go:3", "a()", false)},
			want:    Usefulness{Judged: 1, NotUseful: 1, All: true},
		},
		"a file that was renamed": {
			current: []baseline.Judgment{judgment("@b.go", "b.go:1", "package p", true), judgment("init@b.go", "b.go:5", "a()", true)},
			gone:    []baseline.Judgment{judgment("@a.go", "a.go:1", "package p", true), judgment("init@a.go", "a.go:5", "a()", true)},
			want:    Usefulness{Judged: 2, All: true},
		},
		"other code, and what stands outside a function": {
			current: []baseline.Judgment{judgment("H1", "b.go:3", "a()", true)},
			gone:    []baseline.Judgment{judgment("F1", "b.go:9", "b()", true), judgment("init@a.go", "a.go:3", "a()", true)},
			want:    Usefulness{Judged: 3, All: true},
		},
		"renamed, and then both fixed": {
			gone: []baseline.Judgment{
				judgment("H1", "b.go:9", "c()", false), judgment("H2", "b.go:12", "c()", true),
				judgment("F1", "b.go:3", "c()", false), judgment("F2", "b.go:6", "c()", true),
			},
			want: Usefulness{Judged: 2, NotUseful: 1},
		},
		"a finding on the signature": {
			current: []baseline.Judgment{judgment("(*U).H1", "b.go:9", "func (this *U) H1() {}", false)},
			gone:    []baseline.Judgment{judgment("(*T).F1", "b.go:3", "func (this *T) F1() {}", false)},
			want:    Usefulness{Judged: 1, NotUseful: 1, All: true},
		},
		"a line that has the old name for something else": {
			current: []baseline.Judgment{judgment("(*S).H1", "b.go:9", "s.conn.Close()", true)},
			gone:    []baseline.Judgment{judgment("(*S).Close", "b.go:3", "s.conn.Close()", true)},
			want:    Usefulness{Judged: 1, All: true},
		},
		"a function that is still there": {
			current: []baseline.Judgment{judgment("H1", "b.go:3", "a()", true)},
			gone:    []baseline.Judgment{judgment("Kept", "b.go:3", "a()", true)},
			want:    Usefulness{Judged: 2, All: true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var current [][]baseline.Judgment
			for _, j := range c.current {
				current = append(current, []baseline.Judgment{j})
			}
			if got := Measure(root, current, c.gone); got != c.want {
				t.Errorf("Measure = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestNotAgain(t *testing.T) {
	root := declaring(t, map[string]string{"b.go": "func Kept() {}\nfunc H1() {}\nfunc H2() {}\n"})
	judgment := func(path, decl string, nth, of int) baseline.Judgment {
		return baseline.Judgment{Path: path, Entry: ".:" + decl + ":local/x", At: "b.go:1", Code: "a()", Nth: nth, Of: of}
	}
	finding := func(decl string, sampled bool) Finding {
		return Finding{Entry: baseline.Entry{Dir: ".", Decl: decl, Rule: "local/x"}, Code: "a()", Sampled: sampled}
	}
	type judgments = []baseline.Judgment
	for name, c := range map[string]struct {
		judged     Judged
		open, lost int
		again      []string
	}{
		"one of two judged again": {
			judged: Judged{
				Findings: []Finding{finding("H1", true), finding("H2", false)},
				Current:  []judgments{{judgment("3", "H1", 0, 0)}, nil},
				Ended:    []judgments{{judgment("1", "H1", 0, 0)}, {judgment("2", "H2", 0, 0)}},
			},
			open: 1, again: []string{"H2"},
		},
		"two renamed, and one of them judged again": {
			judged: Judged{
				Findings:    []Finding{finding("H1", true), finding("H2", true)},
				Current:     []judgments{nil, {judgment("3", "H2", 0, 0)}},
				Ended:       []judgments{nil, nil},
				EndedOthers: judgments{judgment("1", "F1", 0, 0), judgment("2", "F2", 0, 0)},
			},
			open: 1, again: []string{"H1"},
		},
		"judged twice before it was renamed": {
			judged: Judged{
				Findings:    []Finding{finding("H1", true)},
				Current:     []judgments{{judgment("3", "H1", 0, 0)}},
				Ended:       []judgments{nil},
				EndedOthers: judgments{judgment("1", "F1", 0, 0), judgment("2", "F1", 0, 0)},
			},
		},
		"removed, next to one with its own ended judgment": {
			judged: Judged{
				Findings:    []Finding{finding("H1", true)},
				Current:     []judgments{{judgment("3", "H1", 0, 0)}},
				Ended:       []judgments{{judgment("2", "H1", 0, 0)}},
				EndedOthers: judgments{judgment("1", "F1", 0, 0)},
			},
			lost: 1,
		},
		"removed, and one like it outside the sample": {
			judged: Judged{
				Findings:    []Finding{finding("H1", false)},
				Current:     []judgments{nil},
				Ended:       []judgments{nil},
				EndedOthers: judgments{judgment("1", "F1", 0, 0)},
			},
			lost: 1,
		},
		"a third equal line": {
			judged: Judged{
				Findings:    []Finding{finding("Kept", true), finding("Kept", true), finding("Kept", true)},
				Current:     []judgments{nil, {judgment("3", "Kept", 1, 3)}, nil},
				Ended:       []judgments{nil, nil, nil},
				EndedOthers: judgments{judgment("1", "Kept", 0, 2), judgment("2", "Kept", 1, 2)},
			},
			open: 1, again: []string{"Kept"},
		},
		"judged again and then fixed, also after a rename": {
			judged: Judged{
				Others:      judgments{judgment("3", "Kept", 0, 0), judgment("4", "H1", 0, 0)},
				EndedOthers: judgments{judgment("1", "Kept", 0, 0), judgment("2", "F1", 0, 0)},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			open, again, lost := c.judged.NotAgain(root)
			var decls []string
			for _, f := range again {
				decls = append(decls, f.Entry.Decl)
			}
			if len(open) != c.open || len(lost) != c.lost || !slices.Equal(decls, c.again) {
				t.Errorf("NotAgain = %v, %v, %v; want %d open of %v, and %d lost", open, decls, lost, c.open, c.again, c.lost)
			}
		})
	}
}
