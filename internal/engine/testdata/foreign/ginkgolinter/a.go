package ginkgolinter

func F(x []int) int {
	// ginkgo-linter:ignore-len-assert-warning
	n := len(x)
	return n
}
