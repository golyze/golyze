package engine

import (
	"os"
	"path/filepath"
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
