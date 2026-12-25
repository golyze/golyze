package engine

import (
	"slices"
	"strings"
	"testing"
)

// t.Parallel panics in a test that sets the environment or the directory, also
// when a helper does it, so asking for the call there would break the test.
func TestParalleltestBlockingHelper(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "extends: [golyze:paralleltest]\n",
		"a_test.go": `package m

import "testing"

func setenv(t *testing.T) { t.Setenv("APP_HOME", t.TempDir()) }

func chdir(t *testing.T) { t.Chdir(t.TempDir()) }

func TestSetenv(t *testing.T) { setenv(t) }

func TestChdir(t *testing.T) { chdir(t) }

func TestPlain(t *testing.T) {}
`,
	})
	want := []string{"a_test.go:13:1 paralleltest/missing-parallel Function TestPlain missing the call to method parallel\n"}
	if got, _ := lintTree(t, dir, ""); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
