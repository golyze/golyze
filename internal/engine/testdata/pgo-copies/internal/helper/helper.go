// Package helper is imported only by the test of a main package with a PGO
// profile: go list makes copies of what it imports for that test.
package helper

import (
	"testing"

	"example.com/pgo/internal/lib"
)

// Name takes the test's *testing.T and a lib.T.
func Name(t *testing.T, v lib.T) string { return t.Name() + string(rune(v.N)) }
