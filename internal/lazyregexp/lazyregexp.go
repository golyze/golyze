// Package lazyregexp compiles a regular expression when it is first needed. One in a
// variable of a package is otherwise compiled in every run of golyze, which needs few of
// them when it has nothing to check.
package lazyregexp

import (
	"regexp"
	"sync"
)

// Regexp is a regular expression that is not compiled yet.
type Regexp struct {
	expr     string
	once     sync.Once
	compiled *regexp.Regexp
}

// New takes an expression that is valid. The rule local/lazyregexp checks the constant ones.
func New(expr string) *Regexp { return &Regexp{expr: expr} }

// Get compiles the expression at the first call.
func (r *Regexp) Get() *regexp.Regexp {
	r.once.Do(func() { r.compiled = regexp.MustCompile(r.expr) })
	return r.compiled
}
