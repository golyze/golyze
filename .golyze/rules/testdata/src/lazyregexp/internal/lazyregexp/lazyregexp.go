package lazyregexp

type Regexp struct{ expr string }

func New(expr string) *Regexp { return &Regexp{expr} }
