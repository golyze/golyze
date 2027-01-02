package cli

import (
	"fmt"
	"io/fs"
	"syscall"
	"testing"

	"github.com/golyze/golyze/internal/driver"
)

// A rule that misses a file of its own failed, and a check after it would fail too.
func TestLSPTellsUnreadSourcesFromFailedRules(t *testing.T) {
	gone := &fs.PathError{Op: "open", Path: "a.go", Err: syscall.ENOENT}
	broken := &fs.PathError{Op: "open", Path: "b.go", Err: syscall.EIO}
	var res lspResult
	for _, err := range []error{&driver.SourceError{Err: gone}, &driver.SourceError{Err: broken}, gone} {
		res.fail(err, err.Error())
	}
	got := fmt.Sprintf("gone %q, unread %q, failures %q", res.Gone, res.Unread, res.Failures)
	if want := fmt.Sprintf("gone [%q], unread [%q], failures [%q]", gone, broken, gone); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
