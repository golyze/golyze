package try

// New breaks govet/assign in the pull request.
func New(x int) int {
	x = x
	return x
}
