package exhaustruct

import "example.com/suppressioncomments/exhaustruct/dep"

//exhaustruct:ignore
var a = dep.T{A: 1}

func F() []dep.T {
	b := dep.T{A: 1} //exhaustruct:ignore the zero value is fine
	return []dep.T{a, b, {A: 1}}
}
