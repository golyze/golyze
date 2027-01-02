package changed

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/pathname"
)

func TestLinkedModules(t *testing.T) {
	base := pathname.Real(t.TempDir())
	for _, dir := range []string{"top/plain/nested", "top/real/deep", "beside"} {
		if err := os.MkdirAll(filepath.Join(base, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"top/link": "real", "top/out": "../beside", "besidelink": "beside", "entry": "top"} {
		if err := os.Symlink(to, filepath.Join(base, link)); err != nil {
			t.Fatal(err)
		}
	}
	work := "go 1.27\n\nuse (\n\t.\n\t./plain\n\t./plain/nested\n\t./link\n\t./link/deep\n\t./out\n\t../beside\n\t../besidelink\n)\n"
	if err := os.WriteFile(filepath.Join(base, "top/go.work"), []byte(work), 0o644); err != nil {
		t.Fatal(err)
	}
	// Through entry, a link is above the go.work, which makes no module a linked one.
	for _, top := range []string{"top", "entry"} {
		var got []string
		for _, m := range linkedModules(filepath.Join(base, top, "go.work")) {
			link, err := filepath.Rel(filepath.Join(base, top), m.Link)
			if err != nil {
				t.Fatal(err)
			}
			dir, err := filepath.Rel(base, m.Dir)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, link+" > "+dir)
		}
		want := []string{"link > top/real", "link/deep > top/real/deep", "out > beside", "../besidelink > beside"}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", top, got, want)
		}
	}
}
