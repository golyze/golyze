package report

import (
	"path/filepath"
	"strings"
)

// beforePath stands in a message of staticcheck/SA5005 before the absolute path
// of a file, which is all that follows apart from a line, a column and a bracket.
const beforePath = "(at "

// RelativeText returns the message of is with the file that it names spelled by
// rel, which is how the output spells the place of the finding. Only the output
// does it: --new compares messages of runs in two directories, and the cache is
// shared between such runs.
func RelativeText(is Issue, rel func(string) string) string {
	before, path, found := strings.Cut(is.Text, beforePath)
	if is.Rule != "staticcheck/SA5005" || !found || !filepath.IsAbs(path) {
		return is.Text
	}
	return before + beforePath + rel(path)
}
