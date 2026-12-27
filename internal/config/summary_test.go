package config

import (
	"path/filepath"
	"slices"
	"testing"
)

func allKnown(string) bool { return true }

func parsed(t *testing.T, dir, body string) *Config {
	t.Helper()
	c, err := Parse(filepath.Join(dir, FileName), []byte(body), presets)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func keysOf(found []Weakening) []string {
	var out []string
	for _, w := range found {
		out = append(out, w.Key+" "+w.From.String()+">"+w.To.String())
	}
	return out
}

func TestWeaker(t *testing.T) {
	const base = "rules:\n  a/x: error\n  a/y: warning\n"
	for _, tc := range []struct {
		name, was, now string
		want           []string
	}{
		{"the same", base, base, nil},
		{"lower", base, "rules:\n  a/x: warning\n  a/y: off\n", []string{"a/x error>warning", "a/y warning>off"}},
		{"removed", base, "rules:\n  a/x: error\n", []string{"a/y warning>off"}},
		{"higher and more", base, "rules:\n  a/x: error\n  a/y: error\n  a/z: error\n", nil},
		{"preset spelled out", "extends: [golyze:recommended]\n", "rules:\n  a/x: error\n  a/y: error\n", nil},
		{"preset removed", "extends: [golyze:recommended]\n", "rules:\n  a/x: error\n", []string{"a/y error>off"}},
		{
			"new override", base, base + "overrides:\n  - files: [\"gen/**\", \"!gen/a.go\"]\n    rules: {a/x: off, a/y: error}\n",
			[]string{"a/x in gen/** !gen/a.go error>off"},
		},
		{
			"override of an override", base + "overrides:\n  - files: [\"gen/**\"]\n    rules: {a/x: off}\n",
			base + "overrides:\n  - files: [\"gen/**\"]\n    rules: {a/x: warning}\n", nil,
		},
		{
			"strict override removed", "overrides:\n  - files: [\"gen/**\"]\n    rules: {a/x: error}\n", "rules:\n  a/z: error\n",
			[]string{"a/x in gen/** error>off"},
		},
		{
			"overrides in another order",
			base + "overrides:\n  - files: [\"a/**\"]\n    rules: {a/x: off}\n  - files: [\"b/**\"]\n    rules: {a/x: error}\n",
			base + "overrides:\n  - files: [\"b/**\"]\n    rules: {a/x: error}\n  - files: [\"a/**\"]\n    rules: {a/x: off}\n",
			[]string{"a/x in a/** error>off"},
		},
		{
			"globs of an override split",
			base + "overrides:\n  - files: [\"a/**\", \"b/**\"]\n    rules: {a/x: off}\n",
			base + "overrides:\n  - files: [\"b/**\"]\n    rules: {a/x: off}\n  - files: [\"a/**\"]\n    rules: {a/x: off}\n", nil,
		},
		{
			"exception removed",
			base + "overrides:\n  - files: [\"a/**\", \"!a/b.go\"]\n    rules: {a/x: off}\n",
			base + "overrides:\n  - files: [\"a/**\"]\n    rules: {a/x: off}\n",
			[]string{"a/x in a/** error>off"},
		},
		{
			"exception added",
			base + "overrides:\n  - files: [\"a/**\"]\n    rules: {a/x: off}\n",
			base + "overrides:\n  - files: [\"a/**\", \"!a/b.go\"]\n    rules: {a/x: off}\n", nil,
		},
		{"base lowered below an override", base + "overrides:\n  - files: [\"a/**\"]\n    rules: {a/x: error}\n", "rules:\n  a/x: off\n  a/y: warning\noverrides:\n  - files: [\"a/**\"]\n    rules: {a/x: error}\n", []string{"a/x error>off"}},
		{"ignores", base, base + "ignores: [\"gen/**\", \"!gen/a.go\"]\n", []string{"ignores gen/** !gen/a.go error>off"}},
		{"ignores removed", base + "ignores: [\"gen/**\"]\n", base, nil},
		{"ignores in another order", base + "ignores: [\"a/**\", \"b/**\"]\n", base + "ignores: [\"b/**\", \"a/**\"]\n", nil},
		{"exception of ignores removed", base + "ignores: [\"a/**\", \"!a/b.go\"]\n", base + "ignores: [\"a/**\"]\n", []string{"ignores a/** error>off"}},
		{"everything ignored, with an empty exception", base, base + "ignores: [\"**\", \"!\"]\n", []string{`ignores ** !"" error>off`}},
		{"an empty exception in an override", base, base + "overrides:\n  - files: [\"**\", \"!\"]\n    rules: {a/x: off}\n", []string{`a/x in ** !"" error>off`}},
		{"lowered, and raised for the empty glob", base, "rules:\n  a/x: off\n  a/y: warning\noverrides:\n  - files: [\"\"]\n    rules: {a/x: error}\n", []string{"a/x error>off"}},
		{"a glob with a space", base, base + "ignores: [\"a b\"]\n", []string{`ignores "a b" error>off`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			was, now := parsed(t, dir, tc.was), parsed(t, dir, tc.now)
			if got := keysOf(now.Weaker(was.Summary(), allKnown)); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Whether some file gets a lower level, by trying every path, is what weaker
// tells from the names of the globs. It must never miss one.
func TestWeakerMissesNoFile(t *testing.T) {
	overrides := []string{
		"  - files: [\"a/**\"]\n    rules: {a/x: off}\n",
		"  - files: [\"a/**\", \"!a/b/**\"]\n    rules: {a/x: warning}\n",
		"  - files: [\"**/c.go\"]\n    rules: {a/x: error}\n",
		"  - files: [\"a/b/**\", \"!a/b/**\", \"d.go\"]\n    rules: {a/x: shadow}\n",
		"  - files: [\"\", \"**\", \"!\"]\n    rules: {a/x: off}\n",
		"  - files: [\"\"]\n    rules: {a/x: error}\n",
	}
	none := len(overrides)
	var bodies []string
	for _, base := range []string{"error", "off"} {
		for i := range none + 1 {
			for j := range none + 1 {
				body := "rules:\n  a/x: " + base + "\n"
				if i < none || j < none {
					body += "overrides:\n"
				}
				for _, k := range []int{i, j} {
					if k < none {
						body += overrides[k]
					}
				}
				bodies = append(bodies, body)
			}
		}
	}
	dir := t.TempDir()
	files := []string{"a/c.go", "a/d.go", "a/b/c.go", "a/b/d.go", "c.go", "d.go", "e/d.go"}
	loaded := make([]*Config, len(bodies))
	for i, body := range bodies {
		loaded[i] = parsed(t, dir, body)
	}
	for i, was := range loaded {
		for j, now := range loaded {
			found := now.Weaker(was.Summary(), allKnown)
			lower := slices.ContainsFunc(files, func(f string) bool {
				f = filepath.Join(dir, f)
				return now.LevelFor("a/x", f) < was.LevelFor("a/x", f)
			})
			if lower && len(found) == 0 {
				t.Errorf("from\n%s to\n%s a file has a lower level, and nothing is reported", bodies[i], bodies[j])
			}
			if i == j && len(found) > 0 {
				t.Errorf("no change is reported as %q:\n%s", keysOf(found), bodies[i])
			}
		}
	}
}

func TestWeakerLeavesOutAnUnknownRule(t *testing.T) {
	dir := t.TempDir()
	was := parsed(t, dir, "rules:\n  a/x: error\n").Summary()
	gone := func(id string) bool { return id != "a/x" }
	if got := parsed(t, dir, "rules: {}\n").Weaker(was, gone); got != nil {
		t.Errorf("a rule that golyze no longer has: got %q", keysOf(got))
	}
}

func TestWeakerNamesTheLine(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "shared/.golyze.yaml", "rules:\n  a/x: error\noverrides:\n  - files: [\"gen/**\"]\n    rules:\n      a/x: off\n")
	was := parsed(t, dir, "rules:\n  a/x: error\n  a/y: error\n").Summary()
	now := parsed(t, dir, "extends: [./shared/.golyze.yaml]\nrules:\n  a/y: off\nignores:\n  - \"b/**\"\n")
	got := now.Weaker(was, allKnown)
	type place struct {
		key, file string
		line      int
	}
	var places []place
	for _, w := range got {
		rel, _ := filepath.Rel(dir, w.Source)
		places = append(places, place{w.Key, filepath.ToSlash(rel), w.Line})
	}
	want := []place{{"a/x in gen/** from shared", "shared/.golyze.yaml", 6}, {"a/y", ".golyze.yaml", 3}, {"ignores b/**", ".golyze.yaml", 5}}
	if !slices.Equal(places, want) {
		t.Errorf("got %v, want %v", places, want)
	}
}
