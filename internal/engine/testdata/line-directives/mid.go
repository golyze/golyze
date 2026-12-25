package line

// Only a function in the middle of this file is placed elsewhere.

//line mid.go:100
func midCopy(s []int, a int) []int {
	n := len(s)
	n = a
	return s[n:len(s)]
}

const midUnused = 1

var _ = midCopy
