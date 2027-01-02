// Package pkg has functions that can return before they pass a slice on.
package pkg

import "os"

type recorder interface{ Record() }

func even(kv ...string) { //@ fact(kv, "needs even elements")
	if len(kv)%2 != 0 {
		panic("odd")
	}
}

func after(r recorder, kv ...string) {
	if len(kv) == 0 {
		r.Record()
		return
	}
	even(kv...)
}

func before(kv ...string) { //@ fact(kv, "needs even elements")
	even(kv...)
	if len(kv) == 0 {
		return
	}
	even("a", "b")
}

func noReturn(kv ...string) { //@ fact(kv, "needs even elements")
	if len(kv) == 0 {
		os.Exit(1)
		return
	}
	even(kv...)
}

func exit() int {
	os.Exit(1)
	return 1
}

func returnsCall(kv ...string) int { //@ fact(kv, "needs even elements")
	if len(kv) == 0 {
		return exit()
	}
	even(kv...)
	return 0
}

func panics(kv ...string) { //@ fact(kv, "needs even elements")
	if len(kv) == 0 {
		panic("none")
	}
	even(kv...)
}

func inLiteral(kv ...string) { //@ fact(kv, "needs even elements")
	if func() bool { return true }() {
		_ = func() int { return 1 }
	}
	even(kv...)
}

func back(kv ...string) { //@ fact(kv, "needs even elements")
	i := 0
	goto call
done:
	i++
	if i > 0 {
		return
	}
call:
	even(kv...)
	goto done
}

// The test that moves every second declaration to a generated file needs the calls twice.
func callers(r recorder) {
	after(r, "a")
	before("a")      //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	noReturn("a")    //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	returnsCall("a") //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	panics("a")      //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	inLiteral("a")   //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	back("a")        //@ diag(re`variadic argument "kv".+ but has 1 elements`)
}

func callersToo(r recorder) {
	after(r, "a")
	before("a")      //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	noReturn("a")    //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	returnsCall("a") //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	panics("a")      //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	inLiteral("a")   //@ diag(re`variadic argument "kv".+ but has 1 elements`)
	back("a")        //@ diag(re`variadic argument "kv".+ but has 1 elements`)
}
