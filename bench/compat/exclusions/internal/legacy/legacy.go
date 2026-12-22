package legacy

import "os"

func Old_Name() {
	os.Mkdir("x", 0o755)
}

func unusedInLegacy() {}
