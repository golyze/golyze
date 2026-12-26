package a

type P *[4]byte

type Empty *[0]byte

type Alias = P

func compare(s []byte) {
	if P(s) == nil { // want "impossible condition: non-nil == nil"
		print("unreachable")
	}
	if Alias(s) == nil { // want "impossible condition: non-nil == nil"
		print("unreachable")
	}
}

func nilSlice() {
	var s []byte
	_ = P(s)             // want "nil slice being cast to an array of len > 0 will always panic"
	_ = Alias(s)         // want "nil slice being cast to an array of len > 0 will always panic"
	if Empty(s) == nil { // want "tautological condition: nil == nil"
		print("nil")
	}
}

// A conversion to a type parameter has the type parameter as its type, and one
// to an array type parameter has a pointer to it.
func typeParams[T ~*[4]byte, A ~[4]byte, U ~*[2]byte | ~*[8]byte](s []byte) {
	if T(s) == nil { // want "impossible condition: non-nil == nil"
		print("unreachable")
	}
	var n []byte
	_ = T(n) // want "nil slice being cast to an array of len > 0 will always panic"
	_ = A(n) // a conversion to an array has no position to report
	_ = U(n) // want "nil slice being cast to an array of len > 0 will always panic"
	_ = A(s)
}

type Array [4]byte

func namedArray() {
	var n []byte
	_ = Array(n)    // a conversion to an array has no position to report
	_ = (*Array)(n) // want "nil slice being cast to an array of len > 0 will always panic"
}

func zeroTypeParam[T ~*[0]byte, A ~[0]byte]() {
	var n []byte
	if T(n) == nil { // want "tautological condition: nil == nil"
		print("nil")
	}
	_ = A(n)
}
