package pkg

func h[P, Q any](P) (q Q) { return }

func id[T any](v T) T { return v }

// h[int] alone does not type-check: Q is inferred from the variable's type.
var F func(int) string = h[int]

func fn() {
	var f func(int) string = h[int]
	var g, k func(int) string = h[int, string], h[int]
	var i func(int) int = id[int] //@ diag(`omit type func(int) int`)

	_, _, _, _ = f, g, k, i
}
