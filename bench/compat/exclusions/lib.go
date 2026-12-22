package exclusions

import "os"

type T struct{}

func Exported_Name() {
	f, err := os.Open("x")
	defer f.Close()
	f.Sync()
	os.Remove("y")
	n := 1
	n = 2
	_ = n
	_ = err
}

func unusedHere() {}
