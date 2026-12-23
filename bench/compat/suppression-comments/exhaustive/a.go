package exhaustive

type Kind int

const (
	A Kind = iota
	B
)

//exhaustive:ignore
var names = map[Kind]string{A: "a"}

var inner = []func(k Kind) map[Kind]string{
	func(k Kind) map[Kind]string {
		//exhaustive:ignore
		var m = map[Kind]string{A: "a"}
		return m
	},
}

func F(k Kind) {
	//exhaustive:ignore
	switch k {
	case A:
	default:
	}
	//exhaustive:ignore-default-case-required
	switch k {
	case A, B:
	}
	//exhaustive:enforce
	switch k {
	case A:
	default:
	}
	_, _ = names, inner
}
