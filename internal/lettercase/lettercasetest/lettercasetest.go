// Package lettercasetest is for tests that need a file system which finds a file by
// another letter case or Unicode form of its name, as that of macOS does.
package lettercasetest

import (
	"os"
	"regexp"
	"testing"
)

// picked is the -run of the job release-go-rules in .github/workflows/ci.yaml, the
// only one on macOS.
var picked = regexp.MustCompile(`LetterCase|UnicodeForm`)

// Need skips t unless the file system finds a file by other, another spelling of
// the path of one that exists.
func Need(t testing.TB, other string) {
	t.Helper()
	if !Finds(t, other) {
		t.Skip("the file system tells the spellings of a name apart")
	}
}

// Finds is Need for a test that has something to check in either case.
func Finds(t testing.TB, other string) bool {
	t.Helper()
	if !picked.MatchString(t.Name()) {
		t.Fatalf("no job of CI runs this test on macOS: its name has to match %s", picked)
	}
	_, err := os.Stat(other)
	if err != nil && os.Getenv("GOLYZE_TEST_SPELLINGS") != "" {
		t.Fatalf("this file system was to find files by another spelling: %v", err)
	}
	return err == nil
}
