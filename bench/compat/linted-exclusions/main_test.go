package main

import (
	"os"
	"testing"
)

func TestOnly(t *testing.T) {
	onlyTests()
	os.Chdir("x")
}
