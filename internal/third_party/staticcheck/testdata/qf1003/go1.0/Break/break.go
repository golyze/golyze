package pkg

// In a switch, the break would no longer end the loop.
func endsLoop(next func() int) {
	for {
		x := next()
		if x == 1 {
			println("one")
		} else if x == 2 {
			println("two")
		} else {
			break
		}
	}
}

func endsLoopLater(next func() int) {
	for {
		x := next()
		if x == 1 {
			println("one")
		} else if x == 2 {
			println("two")
		} else {
			if x < 0 {
				break
			}
			println("more")
		}
	}
}

func endsAnother(next func() int) {
outer:
	for {
		x := next()
		if x == 1 { //@ diag(`could use tagged switch on x`)
			println("one")
		} else if x == 2 {
			println("two")
		} else {
			for x > 0 {
				break
			}
			if x < 0 {
				break outer
			}
			continue
		}
	}
}
