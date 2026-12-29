package doctest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/benchpage"
)

const updateBenchmarks = "go test ./internal/doctest -run TestBenchmarksPage -update"

func TestBenchmarksPage(t *testing.T) {
	data, err := benchpage.Read(filepath.Join(root, benchpage.File))
	if err != nil {
		t.Fatal(err)
	}
	page, err := data.Page()
	if err != nil {
		t.Fatal(err)
	}
	want := "<!-- Generated, do not edit: " + updateBenchmarks + " -->\n\n" + page
	path := filepath.Join(root, "docs", "benchmarks.md")
	if *update {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("docs/benchmarks.md is not what internal/benchpage makes of its data and template. Write it again and commit it:\n\t%s", updateBenchmarks)
	}
}

// README.md gives a bound instead of the times, so that it stays true when the
// page is measured again.
func TestReadmeEditTime(t *testing.T) {
	const bound = 0.4
	data, err := benchpage.Read(filepath.Join(root, benchpage.File))
	if err != nil {
		t.Fatal(err)
	}
	claim := fmt.Sprintf("Less than %.1f seconds after a small edit to one file, in each of %d open source repositories", bound, len(data.Repos))
	text, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), claim) {
		t.Errorf("README.md does not say %q", claim)
	}
	if got := data.SlowestEdit(); got >= bound {
		t.Errorf("README.md says %q, and docs/benchmarks.md has an edit that takes %.2f seconds", claim, got)
	}
}
