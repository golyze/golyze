package exhaustive

// Other has a switch that a comment asks exhaustive to check, though it is
// checked here anyway.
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
