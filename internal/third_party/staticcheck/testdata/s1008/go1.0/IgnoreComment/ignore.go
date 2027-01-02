package pkg

func suppressed(x, y int) bool {
	//golyze:ignore staticcheck/S1008 the steps are easier to follow
	if x == y { //@ diag(`should use 'return x == y'`)
		return true
	}
	return false
}

func suppressedBelow(x, y int) bool {
	if x == y { //@ diag(`should use 'return x == y'`)
		return true
	}
	return false //golyze:ignore staticcheck/S1008
}

func explained(x, y int) bool {
	// The steps are easier to follow.
	//golyze:ignore staticcheck/S1005
	if x == y {
		return true
	}
	return false
}
