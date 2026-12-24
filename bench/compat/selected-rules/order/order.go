// Package order has functions.
package order

// t is a type.
type t struct{ n int }

// get is before Set.
func (v *t) get() int { return v.n }

// Set comes last.
func (v *t) Set(n int) { v.n = v.get() + n }

// newT is a constructor after the methods.
func newT() *t { return &t{} }

// helper is not exported.
func helper() int { return newT().n }

// Exported comes after helper.
func Exported() int { return helper() }
