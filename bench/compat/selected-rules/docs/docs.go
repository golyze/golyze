package docs

func Exported() {}

// It does not start with the name.
func named() {}

// long has a comment that is longer than forty columns.
func long() {}

func undocumented() {}

// A type.
type Old struct{}

var _ = []any{named, long, undocumented}
