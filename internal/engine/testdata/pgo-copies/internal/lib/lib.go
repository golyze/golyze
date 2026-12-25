// Package lib is imported by the main package and by a package only its
// test imports, so go list makes a PGO copy of it for each.
package lib

// T is passed from the test to the test-only package.
type T struct{ N int }
