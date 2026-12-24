// Package sfields embeds.
package sfields

import "sync"

// guarded embeds a mutex.
type guarded struct {
	sync.Mutex

	n int
}

type base struct{} // base has no doc

// joined has no empty line.
type joined struct {
	base
	n int
}

// late embeds last.
type late struct {
	n int

	base
}

var _ = []any{guarded{}, joined{}, late{}}
