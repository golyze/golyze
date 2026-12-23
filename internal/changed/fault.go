package changed

import "os"

// Fault drops an error.
func Fault() {
	os.Remove("a")
}
