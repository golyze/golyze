package dep

func Read() error            { return nil }
func Close() error           { return nil }
func Reportf(string, ...any) {}

// Old does nothing.
//
// Deprecated: Do nothing instead.
func Old() {}
