package report

// Fix is a change to the source that removes a finding.
type Fix struct {
	// Safe: the fix can be applied unseen.
	Safe bool
	// Edits are in the order of their places in each file, and do not overlap.
	Edits []Edit
}

// Edit replaces the bytes from Start to End of a file, as the run read it.
type Edit struct {
	File       string
	Start, End int
	Text       string
}

// Fix returns what SetFix set, or nil.
func (is Issue) Fix() *Fix { return is.fix }

// SetFix attaches the fix that a finding offers. It is no exported field, so
// that no encoded issue holds it: a run without a change decodes every issue
// of the last run and has no use for the fixes.
func (is *Issue) SetFix(f *Fix) { is.fix = f }
