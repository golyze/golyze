package report

import "crypto/sha256"

// TextID tells the text of a file from every other one. The zero value is that of
// none.
type TextID [sha256.Size]byte

// IDOf returns the ID of a text.
func IDOf(text []byte) TextID { return sha256.Sum256(text) }

// Fix is a change to the source that removes a finding.
type Fix struct {
	// Safe: the fix can be applied unseen.
	Safe bool
	// Edits are in the order of their places in each file, and do not overlap.
	Edits []Edit
	// LeftOut says why golyze does not apply the fix, which then has no edits.
	LeftOut string
}

// Edit replaces the bytes from Start to End of a file with the text Of. In
// another text they are the place of something else.
type Edit struct {
	File       string
	Of         TextID
	Start, End int
	Text       string
}

// ByFile returns the edits of each file.
func (f *Fix) ByFile() map[string][]Edit {
	out := map[string][]Edit{}
	for _, e := range f.Edits {
		out[e.File] = append(out[e.File], e)
	}
	return out
}

// Fix returns the fix that golyze can apply, or nil.
func (is Issue) Fix() *Fix {
	if is.fix == nil || is.fix.LeftOut != "" {
		return nil
	}
	return is.fix
}

// OfferedFix returns what SetFix set, also when golyze leaves it out, or nil.
func (is Issue) OfferedFix() *Fix { return is.fix }

// LeaveOutFix keeps the fix that was set from being applied, and says why.
func (is *Issue) LeaveOutFix(why string) { is.fix = &Fix{Safe: is.fix.Safe, LeftOut: why} }

// SetFix attaches the fix that a finding offers. It is no exported field, so
// that no encoded issue holds it: a run without a change decodes every issue
// of the last run and has no use for the fixes.
func (is *Issue) SetFix(f *Fix) { is.fix = f }
