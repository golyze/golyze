package dep

type Rows struct{}

func (*Rows) Next() bool   { return false }
func (*Rows) Err() error   { return nil }
func (*Rows) Close() error { return nil }

func Query() (*Rows, error) { return &Rows{}, nil }

func Read() error            { return nil }
func Close() error           { return nil }
func Reportf(string, ...any) {}
func Encode(any)             {}

// Old does nothing.
//
// Deprecated: Do nothing instead.
func Old() {}
