package excl

func Kept() int {
	n := 5
	n = 1
	return n + skipped()
}
