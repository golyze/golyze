package nolint

import "os"

func F() {
	os.Remove("a") //nolint:errcheck,gosec // a reason
	os.Remove("b") // nolint
	os.Remove("c")
}

//nolint:errcheck,gosec
func G() {
	os.Remove("d")
}
