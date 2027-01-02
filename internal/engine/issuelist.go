package engine

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// issueList is the issues of a manifest, each text once and without their
// fixes. A run with no change does little else than read them, and gob's own
// form of 326 issues took such a run on lo 2% longer.
type issueList []report.Issue

func issueTexts(is *report.Issue) [10]*string {
	return [...]*string{&is.Rule, &is.Linter, &is.Level, &is.Text, &is.Note, &is.Pos.Filename, &is.Source.Filename, &is.Place.Dir, &is.Place.Decl, &is.ReportedIn}
}

func issueNumbers(is *report.Issue) [8]*int {
	return [...]*int{&is.Pos.Offset, &is.Pos.Line, &is.Pos.Column, &is.End.Line, &is.End.Column, &is.Source.Offset, &is.Source.Line, &is.Source.Column}
}

// GobEncode writes the length of all texts, the texts, and then each issue: the
// place and length of its texts, its numbers, and a last one for its flags.
func (l issueList) GobEncode() ([]byte, error) {
	var texts []byte
	var issues []byte
	at := map[string]int{}
	for i := range l {
		for _, s := range issueTexts(&l[i]) {
			p, ok := at[*s]
			if !ok {
				p, at[*s] = len(texts), len(texts)
				texts = append(texts, *s...)
			}
			issues = binary.AppendVarint(issues, int64(p))
			issues = binary.AppendVarint(issues, int64(len(*s)))
		}
		for _, n := range issueNumbers(&l[i]) {
			issues = binary.AppendVarint(issues, int64(*n))
		}
		issues = binary.AppendVarint(issues, boolInt(l[i].Place.ExternalTest)|boolInt(l[i].CgoFailed)<<1|boolInt(l[i].WholeFile)<<2|boolInt(l[i].Related)<<3|boolInt(l[i].Undefined != "")<<4|boolInt(l[i].Suppressed)<<5|boolInt(l[i].Undownloaded != "")<<6)
		// Only type errors have them, so that the others need not say they do not.
		for _, s := range []string{l[i].Undefined, l[i].Undownloaded} {
			if s != "" {
				issues = binary.AppendVarint(issues, int64(len(texts)))
				issues = binary.AppendVarint(issues, int64(len(s)))
				texts = append(texts, s...)
			}
		}
	}
	out := binary.AppendVarint(nil, int64(len(l)))
	out = binary.AppendVarint(out, int64(len(texts)))
	return append(append(out, texts...), issues...), nil
}

var errIssueList = errors.New("not a list of issues")

// GobDecode reads what GobEncode wrote.
func (l *issueList) GobDecode(data []byte) error {
	broken := false
	next := func() int {
		v, n := binary.Varint(data)
		if n <= 0 {
			broken = true
			return 0
		}
		data = data[n:]
		return int(v)
	}
	count, size := next(), next()
	if broken || count < 0 || count > len(data) || size < 0 || size > len(data) {
		return errIssueList
	}
	texts := string(data[:size])
	data = data[size:]
	if count == 0 {
		*l = nil
		return nil
	}
	text := func(s *string) bool {
		from, n := next(), next()
		if from < 0 || n < 0 || from > size || n > size-from {
			return false
		}
		*s = texts[from : from+n]
		return true
	}
	out := make(issueList, count)
	for i := range out {
		for _, s := range issueTexts(&out[i]) {
			if !text(s) {
				return errIssueList
			}
		}
		for _, n := range issueNumbers(&out[i]) {
			*n = next()
		}
		flags := next()
		out[i].Place.ExternalTest, out[i].CgoFailed, out[i].WholeFile, out[i].Related, out[i].Suppressed = flags&1 != 0, flags&2 != 0, flags&4 != 0, flags&8 != 0, flags&32 != 0
		if flags&16 != 0 && !text(&out[i].Undefined) || flags&64 != 0 && !text(&out[i].Undownloaded) {
			return errIssueList
		}
	}
	if broken {
		return errIssueList
	}
	*l = out
	return nil
}

// OfBaseline is what the baseline says of the findings. Most
// runs have neither, and gob prepares to read the types of all fields, also of
// those that are left out. This hides the types from it until there is something to read.
type OfBaseline struct {
	// Renamed are the entries of the baseline that the ones above it may have been.
	Renamed []Renamed
	// Fewer are the entries of the baseline, by the directory of the module, that the
	// code has fewer findings of, and how many: only what the run could see.
	Fewer map[string]baseline.Fewer
	// Beside has, for the entries of Fewer whose file another build has too, such a
	// build, which can still have the findings: of those that have a Go file which this
	// one leaves out, the one with most of them.
	Beside map[string]map[string]load.OtherBuild
}

type plainOfBaseline OfBaseline

// GobEncode is not called for the zero value, which gob leaves out.
func (o OfBaseline) GobEncode() ([]byte, error) {
	var buf bytes.Buffer
	err := gob.NewEncoder(&buf).Encode(plainOfBaseline(o))
	return buf.Bytes(), err
}

// GobDecode reads what GobEncode wrote.
func (o *OfBaseline) GobDecode(data []byte) error {
	return gob.NewDecoder(bytes.NewReader(data)).Decode((*plainOfBaseline)(o))
}
