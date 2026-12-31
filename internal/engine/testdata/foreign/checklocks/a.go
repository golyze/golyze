package checklocks

import "sync"

type T struct {
	mu sync.Mutex
	// +checklocks:mu
	n int
}

// +checklocksignore
func (t *T) add() { t.n++ }
