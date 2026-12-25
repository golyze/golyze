//line scan.rl:1
package line

// The directives below mimic Ragel output: they name the .rl source and
// this file, with line numbers off by a few.

//line scan.go:5

const scanStart int = 0

func scanCopy(s []int, a int) []int {
	n := len(s)
	n = a
	return s[n:len(s)]
}

//line scan.rl:40

func scanRL(s []int, a int) []int {
	n := len(s)
	n = a
	return s[n:len(s)]
}

//line scan.go:20

const scanError int = 0

var _ = scanCopy
var _ = scanRL
