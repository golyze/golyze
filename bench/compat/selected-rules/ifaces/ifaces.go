// Package ifaces has interfaces.
package ifaces

// Unused is not used.
type Unused interface{ A() }

// Same is the same as Unused.
type Same interface{ A() }

// reader is not exported.
type reader interface{ Read() }

// Use takes an interface of its own.
func Use(r reader) { r.Read() }
