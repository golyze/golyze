// Command x imports testing and lib itself, so the copies its test sees
// differ from the ones its test-only imports see.
package main

import (
	"testing"

	"example.com/pgo/internal/lib"
)

func main() {
	n := 5
	n = 1
	_ = testing.Short
	_ = lib.T{N: n}
}
