// Package assigns assigns.
package assigns

import "errors"

// escaping has an error whose address is taken.
func escaping() error {
	var err error
	p := &err
	err = errors.New("a")
	err = errors.New("b")
	_ = p
	return err
}

// plain assigns twice.
func plain() int {
	n := 1
	n = 2
	return n
}

var _ = []any{escaping, plain}
