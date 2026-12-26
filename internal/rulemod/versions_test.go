package rulemod

import (
	"path/filepath"
	"slices"
	"testing"
)

// needs has a version of itself for each of rootless, which it requires.
func needs(t *testing.T) {
	t.Helper()
	out := proxy(t)
	versions := map[string]string{"v1.0.0": "v1.0.0", "v1.1.0": "v1.1.0"}
	files := map[string]map[string]string{}
	for v, rootless := range versions {
		files[v] = map[string]string{
			"go.mod": "module example.com/needs\n\ngo 1.26\n\nrequire (\n\texample.com/rootless " + rootless + "\n\tgolang.org/x/tools v0.54.0\n)\n",
			"n/n.go": declare("n", "import \"example.com/rootless/made\"\n\nvar _ = made.Analyzer\n\nvar Analyzer = ANALYZER"),
		}
	}
	publish(t, out, "needs", files)
}

func TestAddSaysWhatMoved(t *testing.T) {
	needs(t)
	for name, tc := range map[string]struct {
		have    string // the analyzer that the rules have
		queries []string
		moved   []string
		added   []string // versions, with what was asked for and not got
	}{
		"a downgrade": {
			have: "needs/n@v1.1.0", queries: []string{"example.com/rootless/made@v1.0.0"},
			moved: []string{"downgraded example.com/needs v1.1.0 => v1.0.0"},
			added: []string{"v1.0.0"},
		},
		"an upgrade": {
			have: "rootless/made@v1.0.0", queries: []string{"example.com/needs/n@v1.1.0"},
			moved: []string{"upgraded example.com/rootless v1.0.0 => v1.1.0"},
			added: []string{"v1.1.0"},
		},
		"a dependency of an analyzer": {
			// The rules did not require rootless themselves.
			have: "needs/n@v1.0.0", queries: []string{"example.com/rootless/made@v1.1.0"},
			added: []string{"v1.1.0"},
		},
		"a later package takes the version of an earlier one": {
			queries: []string{"example.com/rootless/made@v1.0.0", "example.com/needs/n@v1.1.0"},
			added:   []string{"v1.1.0 (not v1.0.0)", "v1.1.0"},
		},
		"nothing moves": {
			have: "needs/n@v1.0.0", queries: []string{"example.com/lints/one"},
			added: []string{"v1.1.0"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "rules")
			m := Module{Dir: dir, Path: "example.com/m/rules", Tools: "v0.54.0"}
			if tc.have != "" {
				change, _, err := addOne(m, "example.com/"+tc.have)
				if err != nil {
					t.Fatal(err)
				}
				if err := Write(filepath.Dir(dir), dir, change); err != nil {
					t.Fatal(err)
				}
			}
			change, added, refused, err := Add(m, tc.queries, nil)
			if err != nil || len(refused) > 0 {
				t.Fatal(err, refused)
			}
			var moved, got []string
			for _, m := range change.Moved {
				moved = append(moved, m.String())
			}
			for _, a := range added {
				v := a.Version
				if asked := a.NotAsked(); asked != "" {
					v += " (not " + asked + ")"
				}
				got = append(got, v)
			}
			if !slices.Equal(moved, tc.moved) || !slices.Equal(got, tc.added) {
				t.Errorf("moved %q, added %q", moved, got)
			}
		})
	}
}

func TestRequirements(t *testing.T) {
	got, err := requirements([]byte("module m\n\ngo 1.26\n\nrequire (\n\ta.com/a v1.0.0\n\ta.com/b v1.0.0 // indirect\n\ta.com/c v1.0.0\n\ta.com/d v1.0.0\n)\n\n" +
		"replace a.com/c => ../c\n\nreplace (\n\ta.com/d v1.0.0 => a.com/d v1.2.0\n\ta.com/d => a.com/fork v1.0.0\n)\n"))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]requirement{
		"a.com/a": {"v1.0.0", "v1.0.0", true},
		"a.com/b": {"v1.0.0", "v1.0.0", false},
		"a.com/c": {"v1.0.0", "../c", true},
		"a.com/d": {"v1.0.0", "v1.2.0", true},
	} {
		if got[path] != want {
			t.Errorf("%s: got %+v, want %+v", path, got[path], want)
		}
	}
}

func TestMovedAndNotAsked(t *testing.T) {
	for want, m := range map[string]Moved{
		"removed a v1.0.0":                 {"a", "v1.0.0", ""},
		"upgraded a v1.0.0 => v1.1.0":      {"a", "v1.0.0", "v1.1.0"},
		"changed a ../a => a.com/f v1.0.0": {"a", "../a", "a.com/f v1.0.0"},
	} {
		if got := m.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	for query, want := range map[string]string{
		"a.com/p": "", "a.com/p@latest": "", "a.com/p@v1": "", "a.com/p@v1.2": "",
		"a.com/p@v1.2.0": "v1.2.0", "a.com/p@v1.3.0": "",
	} {
		if got := (Added{Query: query, Version: "v1.3.0"}).NotAsked(); got != want {
			t.Errorf("%s: got %q, want %q", query, got, want)
		}
	}
}
