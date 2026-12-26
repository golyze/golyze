package pkg

type S struct{}

func (S) generic[T any](v T) T { return v }

func (S) plain(v int) int { return v }

func fn(s S) {
	var f func(int) int = s.generic
	var g func(S, int) int = S.generic
	var p func(int) int = s.plain //@ diag(`omit type func(int) int`)

	_, _, _ = f, g, p
}
