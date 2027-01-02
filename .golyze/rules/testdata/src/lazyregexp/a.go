package lazyregexp

import (
	"regexp"

	"lazyregexp/internal/lazyregexp"
)

var word = regexp.MustCompile(`\w+`) // want `Use lazyregexp.New`

var (
	several = []*regexp.Regexp{
		regexp.MustCompile("a"),      // want `Use lazyregexp.New`
		regexp.MustCompilePOSIX("b"), // want `Use lazyregexp.New`
	}
	digits, err = regexp.Compile(`\d+`) // want `Use lazyregexp.New`
)

var later = func() *regexp.Regexp { return regexp.MustCompile("a") }

var quoted = regexp.QuoteMeta("a.b")

func inFunction(expr string) *regexp.Regexp { return regexp.MustCompile(expr) }

var (
	valid   = lazyregexp.New("a")
	invalid = lazyregexp.New("(") // want `no valid regular expression`
)

func unknown(expr string) *lazyregexp.Regexp { return lazyregexp.New(expr) }
