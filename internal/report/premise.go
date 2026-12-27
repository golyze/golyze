package report

// NotNeeded is a rule whose premise does not hold in a module, where it
// reports nothing.
type NotNeeded struct {
	Rule  string
	GoMod string
	// Premise is the part that does not hold, as in "go <1.22".
	Premise string
	// Found is the version that go.mod has; "" when it has none.
	Found string `json:",omitempty"`
	// Module is the required module of Premise; "" for the `go` line.
	Module string `json:",omitempty"`
	// Config lists where .golyze.yaml sets the rule.
	Config []RuleEntry
	// Removable: no other module is known to need those entries.
	Removable bool
}

// RuleEntry is where a configuration file sets a rule.
type RuleEntry struct {
	Filename string
	Line     int
}
