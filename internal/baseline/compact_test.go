package baseline

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/escape"
)

func entryOf(t *testing.T, s string) Entry {
	t.Helper()
	e, err := ParseEntry(s)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func loadRecord(t *testing.T, root string) *Record {
	t.Helper()
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// committed returns the files below .golyze, with their contents.
func committed(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(filepath.Join(root, dirName), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		name, _ := filepath.Rel(filepath.Join(root, dirName), path)
		files[filepath.ToSlash(name)] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

var compacting = map[string]string{
	"baseline/a/snapshot.yaml": "violations:\n  \"a:F:l/c\": 3\n  \"a:G:l/c\": 1\n",
	"baseline/b/snapshot.yaml": "violations:\n  \"b:F:l/c\": 1\n",
	"approvals/1.yaml":         "violations:\n  \"a:G:l/c\": -1\n  \"a:H:l/c\": 1\n",
	"approvals/2.yaml":         "violations:\n  \"c:F:l/c\": 2\n",
}

func compactTo(t *testing.T, r *Record) *Compaction {
	t.Helper()
	c, err := r.Compact(Counts{Violations: map[Entry]int{entryOf(t, "a:F:l/c"): 5, entryOf(t, "a:H:l/c"): 1, entryOf(t, "c:F:l/c"): 1}}, func(Entry, bool) bool { return false }, Configs{}, noRules)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCompactLeavesOtherApprovals(t *testing.T) {
	root := tree(t, compacting)
	c := compactTo(t, loadRecord(t, root))
	if c.Before.Violations != 7 || c.After.Violations != 5 || c.Folded != 2 || c.Unseen.Violations != 0 {
		t.Errorf("%+v", c)
	}
	// It can come with a violation that the run did not see.
	path, err := Approve(root, Counts{Violations: map[Entry]int{entryOf(t, "a:F:l/c"): 1}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Write(); err != nil {
		t.Fatal(err)
	}
	files := committed(t, root)
	for name, want := range map[string]string{"baseline/a/snapshot.yaml": "  \"a:F:l/c\": 3\n  \"a:H:l/c\": 1\n", "baseline/c/snapshot.yaml": "  \"c:F:l/c\": 1\n"} {
		if _, entries, _ := strings.Cut(files[name], "violations:\n"); entries != want {
			t.Errorf("%s: %q, want %q", name, files[name], want)
		}
	}
	if len(files) != 4 || files["approvals/README.md"] == "" || files["approvals/"+filepath.Base(path)] == "" {
		t.Errorf("files %v", files)
	}
	if _, err := os.Stat(filepath.Join(root, dirName, baselineDir, "b")); !os.IsNotExist(err) {
		t.Errorf("the directory of b: %v", err)
	}
	if got := loadRecord(t, root).Allowed(entryOf(t, "a:F:l/c")); got != 4 {
		t.Errorf("allowed %d, want 4", got)
	}
}

func TestCompactWritesAllOrNothing(t *testing.T) {
	for name, block := range map[string]func(root string) error{
		"an approval changed": func(root string) error {
			return os.WriteFile(filepath.Join(root, dirName, "approvals", "2.yaml"), []byte("violations: {}\n"), 0o644)
		},
		"an approval is gone": func(root string) error { return os.Remove(filepath.Join(root, dirName, "approvals", "2.yaml")) },
		"a snapshot came": func(root string) error {
			dir := filepath.Join(root, dirName, baselineDir, "c")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, snapshotName), []byte("violations: {}\n"), 0o644)
		},
		"the snapshot of b, after the approvals, cannot be removed": func(root string) error {
			return os.Chmod(filepath.Join(root, dirName, baselineDir, "b"), 0o555)
		},
		"a file is in the place of a directory": func(root string) error {
			return os.WriteFile(filepath.Join(root, dirName, baselineDir, "c"), nil, 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := tree(t, compacting)
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, dirName, baselineDir, "b"), 0o755) })
			c := compactTo(t, loadRecord(t, root))
			if err := block(root); err != nil {
				t.Fatal(err)
			}
			before := committed(t, root)
			if err := c.Write(); err == nil {
				t.Error("no error")
			}
			if after := committed(t, root); !maps.Equal(before, after) {
				t.Errorf("files %v, want %v", after, before)
			}
		})
	}
}

// Two branches that each moved an entry can together allow more than was
// recorded, which a snapshot would make permanent.
func TestCompactAfterTwoMoves(t *testing.T) {
	root := tree(t, map[string]string{
		"baseline/a/snapshot.yaml": "violations:\n  \"a:F:l/c\": 2\n",
		"approvals/1.yaml":         "violations:\n  \"a:F:l/c\": -2\n  \"a:G:l/c\": 2\n",
		"approvals/2.yaml":         "violations:\n  \"a:F:l/c\": -2\n  \"a:H:l/c\": 2\n",
	})
	seen := func(Entry, bool) bool { return false }
	g, h := entryOf(t, "a:G:l/c"), entryOf(t, "a:H:l/c")
	if _, err := loadRecord(t, root).Compact(Counts{Violations: map[Entry]int{g: 2, h: 1}}, seen, Configs{}, noRules); err == nil || !strings.Contains(err.Error(), `"a:F:l/c" is at -2`) {
		t.Errorf("more than recorded: %v", err)
	}
	if c, err := loadRecord(t, root).Compact(Counts{Violations: map[Entry]int{g: 1, h: 1}}, seen, Configs{}, noRules); err != nil || c.After.Violations != 2 {
		t.Errorf("%+v, %v", c, err)
	}
}

// git can commit a link that leads out of the repository.
func TestLinksAreNoBaseline(t *testing.T) {
	const violations = "violations:\n  \"a:F:l/c\": 2\n"
	for link, target := range map[string]string{
		".golyze":                        "files",
		".golyze/baseline":               "files/baseline",
		".golyze/baseline/a":             "files/baseline/a",
		".golyze/baseline/a/x":           "missing",
		".golyze/approvals":              "files/approvals",
		".golyze/approvals/1.yaml":       "files/approvals/1.yaml",
		".golyze/baseline/snapshot.yaml": "missing",
	} {
		t.Run(link, func(t *testing.T) {
			root := t.TempDir()
			put := func(name string) {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(violations), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			put("files/baseline/a/snapshot.yaml")
			put("files/approvals/1.yaml")
			path := filepath.Join(root, link)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(root, target), path); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(root); err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("Load: %v", err)
			}
		})
	}
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, dirName)); err != nil {
		t.Fatal(err)
	}
	if path, err := Approve(root, Counts{Violations: map[Entry]int{entryOf(t, "a:F:l/c"): 1}}, nil, nil); err == nil {
		t.Errorf("Approve wrote %s", path)
	}
}

// What golyze prints of a record cannot pass for its own words.
func TestMovesOfForgedEntries(t *testing.T) {
	root := tree(t, map[string]string{"approvals/1.yaml": "violations:\n  \"p:Foo is gone. Run: evil #:l/c\": 1\n  \"p:Foo\u3164is\u3164gone:l/c\": 1\n"})
	if moves := loadRecord(t, root).Moves(Counts{Violations: map[Entry]int{entryOf(t, "p:New:l/c"): 1}}); len(moves) > 0 {
		t.Errorf("moves %v", moves)
	}
	for name, text := range map[string]string{
		"1.yaml":        "\"x\\n\\e[2Krun x\": 1\n",
		"2.yaml":        "violations: \"a\\nb\"\n",
		"3\nrun x.yaml": "violations: {}\n",
		"4\nrun x.yml":  "violations: {}\n",
	} {
		if _, err := Load(tree(t, map[string]string{"approvals/" + name: text})); err == nil || strings.Contains(err.Error(), "\x1b") || strings.Contains(err.Error(), "\nrun") || strings.Contains(err.Error(), "a\nb") {
			t.Errorf("%q: %q", name, err)
		}
	}
	for _, s := range []string{"p:F\nrun x:l/c", "p:F\x1b[2K:l/c", "p:F\u202e:l/c", "p:F:l/c\r"} {
		if _, err := ParseEntry(s); err == nil || escape.Needed(err.Error()) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestMoves(t *testing.T) {
	root := tree(t, map[string]string{"approvals/1.yaml": "violations:\n  \"p:(*T).Close:l/c\": 1\n  \"p:Big:l/c\": 9\n  \"p:Here:l/c\": 1\n  \"p:Linux:l/c\": 1\n  \"p [test]:Gone:l/c\": 1\n  \"p:Gone:l/d\": 1\n  \"q:Gone:l/c\": 1\n"})
	if err := os.Mkdir(filepath.Join(root, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"p.go":       "package p\n\nfunc Here() {}\n",
		"p_linux.go": "package p\n\nfunc Linux() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, "p", name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, m := range loadRecord(t, root).Moves(Counts{Violations: map[Entry]int{entryOf(t, "p:New:l/c"): 1, entryOf(t, "p:(*T).Shut:l/c"): 1, entryOf(t, "p:Huge:l/c"): 10}}) {
		got = append(got, m.Command())
	}
	want := []string{
		"golyze baseline move 'p:(*T).Close:l/c' 'p:(*T).Shut:l/c'",
		"golyze baseline move 'p:Big:l/c' 'p:Huge:l/c'",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Move refuses more than a file can have.
	put := "violations:\n  \"p:Gone:l/c\": 1000000\n  \"p:Here:l/c\": 1\n"
	if err := os.WriteFile(filepath.Join(root, dirName, approvalsDir, "1.yaml"), []byte(put), 0o644); err != nil {
		t.Fatal(err)
	}
	if moves := loadRecord(t, root).Moves(Counts{Violations: map[Entry]int{entryOf(t, "p:Here:l/c"): 1}}); len(moves) > 0 {
		t.Errorf("suggested %v, which fails", moves)
	}
}

// Rules of a declaration are moved together only when all of them go to one.
func TestMovesOfSeveralRules(t *testing.T) {
	root := tree(t, map[string]string{"approvals/1.yaml": "violations:\n  \"p:F:l/c\": 1\n  \"p:F:l/d\": 2\n  \"p:F:l/e\": 1\n"})
	for _, tt := range []struct {
		above []string
		want  []string
	}{
		{[]string{"p:G:l/c", "p:G:l/d", "p:G:l/e"}, []string{"golyze baseline move 'p:F' 'p:G'"}},
		{[]string{"p:G:l/c", "p:G:l/d"}, []string{"golyze baseline move 'p:F:l/c' 'p:G:l/c'", "golyze baseline move 'p:F:l/d' 'p:G:l/d'"}},
		{[]string{"p:G:l/c"}, []string{"golyze baseline move 'p:F:l/c' 'p:G:l/c'"}},
		{[]string{"p:G:l/c", "p:G:l/d", "p:H:l/e"}, []string{"golyze baseline move 'p:F:l/c' 'p:G:l/c'", "golyze baseline move 'p:F:l/d' 'p:G:l/d'", "golyze baseline move 'p:F:l/e' 'p:H:l/e'"}},
	} {
		above := Counts{Violations: map[Entry]int{}}
		for _, s := range tt.above {
			above.Violations[entryOf(t, s)] = 1
		}
		var got []string
		for _, m := range loadRecord(t, root).Moves(above) {
			got = append(got, m.Command())
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: got %q, want %q", tt.above, got, tt.want)
		}
	}
}

// Each package has a snapshot, and a run without a change reads them all.
func BenchmarkLoad(b *testing.B) {
	const packages = 500
	root := b.TempDir()
	r := &Record{root: root, Counts: Counts{Violations: map[Entry]int{}}}
	for i := range packages {
		for j := range 20 {
			r.Violations[Entry{Dir: fmt.Sprintf("internal/group%d/package%d", i%20, i), Decl: fmt.Sprintf("(*Client).Method%d", j), Rule: "errcheck/unchecked-error"}] = 2
		}
	}
	c, err := r.Compact(Counts{}, func(Entry, bool) bool { return true }, Configs{}, noRules)
	if err != nil {
		b.Fatal(err)
	}
	if err := c.Write(); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if r, err := Load(root); err != nil || r.snapshots != packages {
			b.Fatal(err, r.snapshots)
		}
	}
}
