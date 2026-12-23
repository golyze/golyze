package db

type Conn struct{}

func (*Conn) Close() error { return nil }

func (*Conn) Sync() error { return nil }

// Deprecated: Use New.
func OldName() {}

// Deprecated: Use New.
func Older() {}
