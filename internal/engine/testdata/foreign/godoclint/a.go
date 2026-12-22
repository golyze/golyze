package godoclint

// Does something.
//
//godoclint:disable start-with-name
func F() {}

// Does something else, in a line that is longer than the limit allows.
//
//godoclint:disable
func G() {}

// Does something else.
func H() {}
