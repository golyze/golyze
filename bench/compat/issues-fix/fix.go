package fix

// The condition carries QF1001, which has a suggested fix.

func F(a, b bool) bool {
	if !(a && !b) {
		return a
	}
	return b
}
