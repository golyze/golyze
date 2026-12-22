package api

type T struct {
	// Deprecated: Use G.
	F int
}

// Deprecated: Use N.
func (*T) M() {}

// Deprecated: Use nothing.
func Other() {}
