package load

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEmbedDirs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"testdata/sub/b.txt", "testdata/_under/c.txt", "testdata/other/go.mod", "_assets/x/a.txt", "_assets/x/.dot/a.txt", "_assets/y/b.txt", "_assets/x/.git/HEAD", "unnamed/a.txt",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		patterns, want []string
	}{
		{nil, nil},
		{[]string{"a.txt"}, []string{"."}},
		{[]string{"testdata"}, []string{".", "testdata", "testdata/other", "testdata/sub"}},
		{[]string{"all:testdata"}, []string{".", "testdata", "testdata/_under", "testdata/other", "testdata/sub"}},
		{[]string{"_assets/*/*.txt"}, []string{".", "_assets", "_assets/x", "_assets/y"}},
		{[]string{"all:_assets/x"}, []string{".", "_assets", "_assets/x", "_assets/x/.dot"}},
		// The directory of a pattern without a file can get one.
		{[]string{"testdata/sub/none.txt"}, []string{".", "testdata", "testdata/sub"}},
		{[]string{"none/a.txt", "../a.txt"}, []string{"."}},
	} {
		var got []string
		for _, d := range EmbedDirs(dir, tc.patterns) {
			rel, err := filepath.Rel(dir, d)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, filepath.ToSlash(rel))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("EmbedDirs(%q) = %q, want %q", tc.patterns, got, tc.want)
		}
	}
}
