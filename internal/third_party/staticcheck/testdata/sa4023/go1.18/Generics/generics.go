package pkg

type failure struct{}

func (*failure) Error() string { return "" }

func early[T any](T) *failure { return &failure{} }

func viaEarly() error { return early(1) }

func viaLate() error { return late(1) }

func late[T any](T) *failure { return &failure{} }

func viaTwo() error { return outer("") }

func outer[T any](x T) *failure { return late(x) }

type box[T any] struct{ x T }

func (box[T]) fail() *failure { return &failure{} }

func viaMethod(b box[int]) error { return b.fail() }

func open[T any](p *failure, _ T) *failure { return p }

func viaOpen(p *failure) error { return open(p, 1) }

func again[T any](n int, x T) *failure {
	if n > 0 {
		return again(n-1, x)
	}
	return &failure{}
}

func viaAgain() error { return again(1, "") }

func zero[T any]() (x T) { return x }

func same[T any](x T) T { return x }

func apart[T any](x T) (T, *failure) { return x, &failure{} }

func viaApart(err error) (error, error) { return apart(err) }

func use(b box[int], p *failure) {
	// None of these can hold a nil pointer, as with functions that are not generic.
	_ = viaEarly() == nil
	_ = viaLate() == nil
	_ = viaTwo() == nil
	_ = viaMethod(b) == nil

	// The type argument is an interface, which can be nil.
	_ = zero[error]() == nil
	_ = same[error](nil) == nil
	err, fail := viaApart(nil)
	_ = err == nil
	_ = fail == nil

	_ = viaOpen(p) == nil //@ diag(`never true`)
	_ = viaAgain() == nil //@ diag(`never true`)
}
