package pkg

import (
	"slices"
	"strings"
)

func h[P, Q any](P) (q Q) { return }

func id[T any](v T) T { return v }

func inc(v int) int { return v + 1 }

// h[int] alone does not type-check: Q is inferred from the variable's type.
var F func(int) string = h[int]

func fn() {
	var f func(int) string = h[int]
	var g, k func(int) string = h[int, string], h[int]
	var i func(int) int = id[int] //@ diag(`omit type func(int) int`)

	_, _, _, _ = f, g, k, i
}

// A generic function without type arguments type-checks on its own, but only
// the variable's type instantiates it.
func uninstantiated() {
	var f func(int) int = id
	var c func(a, b []int) int = slices.Compare
	var g, k func(int) int = inc, id
	var u func(string) string = strings.ToUpper //@ diag(`omit type func(string) string`)

	_, _, _, _, _ = f, c, g, k, u
}
