package try

// Old breaks govet/assign before the pull request.
func Old(x int) int {
	x = x
	return x
}
