package load

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The rest of ResolveEmbed is compared with go list in testdata/listown/embed.txtar.
// A txtar has no links, and no name that Windows refuses.
func TestResolveEmbedRefuses(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"real/a.txt", "deep/real/a.txt", "reserved/ok.txt", "reserved/con.txt", "hidden/ok.txt", "hidden/.a'b", "sub/ok.txt", "sub/a'b/c.txt"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"assets": "real", "deep/link": "real", "sub/link": "../real"} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		pattern string
		want    []string // nil when go refuses the pattern
	}{
		{"real/a.txt", []string{"real/a.txt"}},
		{"assets/a.txt", nil},
		{"assets/*", nil},
		{"*/a.txt", nil},
		{"deep/link/a.txt", nil},
		{"deep", []string{"deep/real/a.txt"}},
		{"assets", nil},
		{"reserved", nil},
		{"reserved/ok.txt", []string{"reserved/ok.txt"}},
		{"all:hidden", []string{"hidden/ok.txt"}},
		{"sub", []string{"sub/ok.txt"}},
		{"none.txt", nil},
		{"real/../real/a.txt", nil},
	} {
		got, err := ResolveEmbed(dir, []string{tc.pattern})
		if !slices.Equal(got, tc.want) || (err != nil) != (tc.want == nil) {
			t.Errorf("ResolveEmbed(%q) = %q, %v, want %q", tc.pattern, got, err, tc.want)
		}
	}
}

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
