package baseline

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// golyze names the old entry and the command that takes its violations along, so a wrong
// pair sends the reader to the wrong declaration.
func TestRenamed(t *testing.T) {
	const code = "package lib\n\nfunc There() {}\n"
	for name, tc := range map[string]struct {
		record string // the entries of one rule, as in its file
		above  string // those of the code that the record has no room for
		code   string // instead of code
		absent bool   // what is gone is only left out of the working tree
		want   []string
	}{
		"another name":               {record: "lib:Old@a.go: 1", above: "lib:New@a.go: 1", want: []string{"lib:Old@a.go > lib:New@a.go"}},
		"another file before a name": {record: "lib:F@a.go: 1", above: "lib:F@b.go: 5, lib:G@b.go: 1", want: []string{"lib:F@a.go > lib:F@b.go"}},
		"the closest number":         {record: "lib:A@a.go: 3, lib:B@a.go: 1", above: "lib:Ax@a.go: 1, lib:Bx@a.go: 4", want: []string{"lib:B@a.go > lib:Ax@a.go", "lib:A@a.go > lib:Bx@a.go"}},
		"the closest name":           {record: "lib:getFile@a.go: 1, lib:getUser@a.go: 1", above: "lib:getTheUser@a.go: 1, lib:openFile@a.go: 1", want: []string{"lib:getUser@a.go > lib:getTheUser@a.go", "lib:getFile@a.go > lib:openFile@a.go"}},
		"the same directory":         {record: "a:Old@a.go: 1, lib:Old@a.go: 1", above: "lib:New@a.go: 1", want: []string{"lib:Old@a.go > lib:New@a.go"}},
		"without its file":           {record: "lib:There: 1, lib:Old@a.go: 1", above: "lib:There@a.go: 1", want: []string{"lib:There > lib:There@a.go"}},

		"without a file, and another name": {record: "lib:Old: 1", above: "lib:New@a.go: 1"},
		"recorded before":                  {record: "lib:Old@a.go: 1, lib:New@a.go: 1", above: "lib:New@a.go: 1"},
		"still there":                      {record: "lib:There@a.go: 1", above: "lib:New@a.go: 1"},
		"in a file that does not parse":    {record: "lib:Old@a.go: 1", above: "lib:New@b.go: 1", code: "package lib\n\nfunc Old( {\n"},
		"left out of the working tree":     {record: "lib:Old@a.go: 1", above: "lib:New@b.go: 1", absent: true},
		"a name that reads as a sentence":  {record: "lib:F is gone. Run x@a.go: 1", above: "lib:New@a.go: 1"},
	} {
		t.Run(name, func(t *testing.T) {
			counts := func(list string) Counts {
				out := Counts{}
				for s := range strings.SplitSeq(list, ", ") {
					at := strings.LastIndex(s, ": ")
					out[entryOf(t, s[:at]+":l/c")] = int(s[at+2] - '0')
				}
				return out
			}
			src := code
			if tc.code != "" {
				src = tc.code
			}
			r := loadRecord(t, tree(t, map[string]string{"../lib/a.go": src}))
			r.Violations = counts(tc.record)
			// Another rule's entry of the same name is no candidate.
			r.Violations[Entry{Dir: "lib", Decl: "New", File: "a.go", Rule: "l/other"}] = 1
			above := counts(tc.above)
			var got []string
			for _, g := range r.Renamed(above, maps.Clone(above), func(Entry) bool { return tc.absent }) {
				old, now := g.Old, g.New
				old.Rule, now.Rule = "", ""
				got = append(got, old.String()+" > "+now.String())
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
