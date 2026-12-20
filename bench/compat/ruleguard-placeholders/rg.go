// Package rg is linted by rules found through golangci-lint's path
// placeholders.
package rg

import "fmt"

func Must(err error) {
	if err != nil {
		panic(err)
	}
}

func Name(s string) string { return fmt.Sprint(s) }
