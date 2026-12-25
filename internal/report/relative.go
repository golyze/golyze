package report

import (
	"path/filepath"
	"strings"
)

// beforePath is, for each rule whose message names a file by its absolute
// path, what stands between the text of the rule and that path. The path is all
// that follows, apart from a line, a column and a bracket.
var beforePath = map[string]string{
	"goconst/repeated-string": "` at ",
	"revive/confusing-naming": "' in ",
	"staticcheck/SA5005":      "(at ",
}

// RelativeText returns the message of is with the file that it names spelled by
// rel, which is how the output spells the place of the finding. Only the output
// does it: --new compares messages of runs in two directories, and the cache is
// shared between such runs.
func RelativeText(is Issue, rel func(string) string) string {
	words, ok := beforePath[is.Rule]
	if !ok {
		return is.Text
	}
	before, path, found := strings.Cut(is.Text, words)
	// The other message of goconst quotes a string of the code, which can hold
	// anything.
	if !found || !filepath.IsAbs(path) || is.Rule == "goconst/repeated-string" && !strings.HasPrefix(before, "This constant is a duplicate of ") {
		return is.Text
	}
	return before + words + rel(path)
}
