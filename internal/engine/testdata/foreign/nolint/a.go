package nolint

func F(a, b, c int) {
	// Each assignment is one of govet's.
	//
	a = a //nolint:vet,gosec // a reason
	b = b // nolint
	c = c
}

//nolint:govet,gosec
func G(d int) {
	d = d
}
