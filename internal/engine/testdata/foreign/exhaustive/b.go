package exhaustive

// Other is excluded in .golyze.yaml, so only enforce makes a switch over it
// checked.
type Other int

const (
	X Other = iota
	Y
)

func G(o Other) {
	//exhaustive:enforce
	switch o {
	case X:
	default:
	}
}
