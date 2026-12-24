package main

import (
	"flag"
	"os"
	"testing"
)

// TestMain does what internal/uncached does, which this package cannot import:
// TestShippedPackages reads the repository through go list.
func TestMain(m *testing.M) {
	flag.Parse()
	if err := flag.Set("test.testlogfile", ""); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
