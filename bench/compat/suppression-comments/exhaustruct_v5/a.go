package exhaustruct_v5

import "example.com/suppressioncomments/exhaustruct_v5/dep"

type own struct {
	A int
	B int //exhaustruct:optional
}

//exhaustruct:ignore
var a = dep.T{A: 1}

func F() (dep.T, dep.Ignored, dep.Both, own) {
	_ = a
	_ = own{A: 1}
	x := dep.T{} /*exhaustruct:ignore*/
	y := dep.Ignored{A: 1}
	z := dep.Both{A: 1}
	return x, y, z, own{} //exhaustruct:ignore
}
