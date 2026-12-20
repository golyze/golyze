// Package keys is linted with settings that hold keys golangci-lint does
// not read.
package keys

import "fmt"

func Hello() int {
	fmt.Println("hello")
	n := 5
	n = 1
	return n
}
