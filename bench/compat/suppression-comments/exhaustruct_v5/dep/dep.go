package dep

type T struct {
	A int
	B int
	//exhaustruct:optional
	C int
}

//exhaustruct:ignore
type Ignored struct{ A, B int }

//exhaustruct:ignore,optional
type Both struct {
	A int
	//exhaustruct:enforce
	B int
}
