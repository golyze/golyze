package baseline

import (
	"maps"
	"testing"
)

func TestRename(t *testing.T) {
	r := loadRecord(t, tree(t, map[string]string{"baseline/local/a.yaml": "\".:A\": 2\n", "baseline/local/c.yaml": "\".:A\": 1\n", "baseline/l/c.yaml": "\".:B\": 1\n"}))
	r.Rename(Renames{".golyze.yaml:local/a": "local/b", "local/b": "local/c"})
	if want := (Counts{entryOf(t, ".:A:local/c"): 3, entryOf(t, ".:B:l/c"): 1}); !maps.Equal(r.Violations, want) {
		t.Errorf("violations %v, want %v", r.Violations, want)
	}
}

func TestRenamesWithMore(t *testing.T) {
	rs := Renames{"local/a": "local/b"}
	for _, tc := range []struct {
		more Renames
		both bool
	}{
		{Renames{"local/x": "local/y", "local/a": "local/b"}, true},
		{Renames{".golyze.yaml:local/b": "local/c"}, true},
		{Renames{"local/a": "local/c"}, false},
		{Renames{".golyze.yaml:local/b": "local/a"}, false},
	} {
		want := maps.Clone(rs)
		if tc.both {
			maps.Copy(want, tc.more)
		}
		if got := rs.With(tc.more); !maps.Equal(got, want) {
			t.Errorf("with %v: %v, want %v", tc.more, got, want)
		}
	}
}

func TestScopedRenames(t *testing.T) {
	rs := Renames{".golyze.yaml:local/a": "local/a", "sub/.golyze.yaml:local/a": "local/b", "../.golyze.yaml:local/x": "local/y", "local/b": "local/c", "ci.yaml:local/a": "local/d"}
	for dir, want := range map[string]string{".": "local/a", "other": "local/a", "sub": "local/c", "sub/deep/er": "local/c", "subs": "local/a", "sub..x": "local/a"} {
		if got := rs.For(dir, "local/a"); got != want {
			t.Errorf("in %s it is %s, want %s", dir, got, want)
		}
	}
	if got := rs.For("a/b", "local/x"); got != "local/y" {
		t.Errorf("above the module it is %s", got)
	}
	for dir, want := range map[string]string{".": "local/b", "sub": "local/a"} {
		if got := rs.Old(dir, "local/c"); got != want {
			t.Errorf("in %s it was %s, want %s", dir, got, want)
		}
	}
	for file, want := range map[string]string{".golyze.yaml": "local/a", "sub/.golyze.yaml": "local/c", "ci.yaml": "local/d", "gone.yaml": "local/a"} {
		if got := rs.In(file, "local/a"); got != want {
			t.Errorf("in %s it is %s, want %s", file, got, want)
		}
	}
}
