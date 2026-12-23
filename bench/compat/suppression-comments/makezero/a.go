package makezero

func F(n int) []int {
	x := make([]int, n)
	x = append(x, 1) // nozero: the zeros are wanted
	x = append(x, 2)
	return x
}
