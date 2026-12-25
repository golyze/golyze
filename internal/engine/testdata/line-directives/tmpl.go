//line template.go:1
package line

// The package clause of this file is placed in another .go file.

const tmplUnused = 1

func tmplCopy(s []int, a int) []int {
	n := len(s)
	n = a
	return s[n:len(s)]
}

var _ = tmplCopy
