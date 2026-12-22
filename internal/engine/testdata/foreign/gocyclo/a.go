package gocyclo

//gocyclo:ignore
func F(k int) int {
	switch k {
	case 1:
	case 2:
	}
	return k
}

//gocyclo:ignore
var G = func(k int) int {
	switch k {
	case 1:
	case 2:
	}
	return k
}
