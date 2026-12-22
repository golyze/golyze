package iface

type A interface{ Get() int }

//iface:ignore
type B interface{ Get() int }

type (
	//iface:ignore=identical
	C interface{ Get() int }
)

type D interface {
	//iface:ignore=unusedmethod
	Set(int)
	Put(int) //iface:ignore=unusedmethod
}

func F(a A, b B, c C, d D) int {
	type local interface {
		//iface:ignore=unusedmethod
		Drop(int)
	}
	var l local
	_, _ = d, l
	return a.Get() + b.Get() + c.Get()
}
