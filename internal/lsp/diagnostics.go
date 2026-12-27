package lsp

import (
	"bytes"
	"crypto/sha256"
	"os"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/golyze/golyze/internal/config"
)

// byteOrderMark can start a file. Editors leave it out of the text, and count no
// character for it.
var byteOrderMark = []byte("\ufeff")

// document is a Go file that is open in the editor.
type document struct {
	uri     string
	version *int
	text    []byte // never changed in place
}

// shown is what the editor has of a file: findings, and the text that they are
// placed in.
type shown struct {
	// text is zero when the findings have to be sent again, and base is the text
	// in any case.
	text        [sha256.Size]byte
	base        []byte // never changed in place
	diagnostics []diagnostic
	version     *int
	// placed is what a check placed, when the diagnostics are moved from there to
	// a later text: an edit that is undone brings back what an earlier one left out.
	placed *shown
	// edited is the text after the last edit that sent nothing, and lines where
	// the editor has its underlines in it. Both are nil when there was none.
	edited []byte // never changed in place
	lines  []int
}

// in returns the diagnostics on the lines where the editor has them in a text, or
// nil when that is not known.
func (sh shown) in(text []byte) []diagnostic {
	if sh.edited == nil {
		if !bytes.Equal(sh.base, text) {
			return nil
		}
		return sh.diagnostics
	}
	if !bytes.Equal(sh.edited, text) {
		return nil
	}
	out := slices.Clone(sh.diagnostics)
	for i := range out {
		out[i].Range.Start.Line, out[i].Range.End.Line = sh.lines[i], sh.lines[i]
	}
	return out
}

// place turns findings into diagnostics by file, with an entry for each open
// document and each of the other files too. A position counts in the units of the encoding, for which a
// file that is not open is read.
func place(findings []Finding, others []string, docs map[string]document, encoding string) map[string]shown {
	byFile := map[string][]Finding{}
	for path := range docs {
		byFile[path] = nil
	}
	for _, path := range others {
		byFile[path] = nil
	}
	for _, f := range findings {
		byFile[f.File] = append(byFile[f.File], f)
	}
	out := make(map[string]shown, len(byFile))
	for path, findings := range byFile {
		doc, open := docs[path]
		text := doc.text
		if !open {
			// Without its text, the start of the line is still right.
			text, _ = os.ReadFile(path)
		}
		sh := shown{text: sha256.Sum256(text), base: text, version: doc.version, diagnostics: make([]diagnostic, 0, len(findings))}
		// The columns of the first line count the mark of the text that the check
		// read, which for an open file without changes is the one on disk.
		read := text
		if open && onDisk(path, text) {
			read, _ = os.ReadFile(path)
		}
		marked := bytes.TrimPrefix(text, byteOrderMark)
		if bytes.HasPrefix(read, byteOrderMark) {
			marked = slices.Concat(byteOrderMark, marked)
		}
		lines := splitLines(marked, findings)
		for _, f := range findings {
			sh.diagnostics = append(sh.diagnostics, diagnosticOf(f, lines[f.Line], encoding))
		}
		out[path] = sh
	}
	return out
}

func diagnosticOf(f Finding, line []byte, encoding string) diagnostic {
	severity := severityWarning
	if f.Level == config.Error.String() {
		severity = severityError
	}
	// The line has the mark when the columns count it.
	mark := len(line) - len(bytes.TrimPrefix(line, byteOrderMark))
	start := min(max(f.Column-1, mark), len(line))
	at := max(f.Line-1, 0)
	var offer Finding
	if f.Fix != "" {
		offer = f
	}
	return diagnostic{
		Range: textRange{
			Start: position{at, units(line[mark:start], encoding)},
			End:   position{at, units(line[mark:rangeEnd(f, line, start)], encoding)},
		},
		Severity: severity, Code: f.Rule, Source: "golyze", Message: f.Message, offer: offer, canIgnore: f.CanIgnore,
	}
}

// splitLines returns the lines, by number, that the findings are on.
func splitLines(text []byte, findings []Finding) map[int][]byte {
	wanted := map[int][]byte{}
	last := 0
	for _, f := range findings {
		wanted[f.Line] = nil
		last = max(last, f.Line)
	}
	for n := 1; n <= last; n++ {
		line, rest, _ := bytes.Cut(text, []byte("\n"))
		if _, ok := wanted[n]; ok {
			wanted[n] = bytes.TrimSuffix(line, []byte("\r"))
		}
		text = rest
	}
	return wanted
}

// rangeEnd returns where the range that starts at start ends on its line: a
// finding over several lines ends there with the line, so that one about a loop
// does not underline its body.
func rangeEnd(f Finding, line []byte, start int) int {
	end := 0
	switch {
	case f.EndLine > f.Line:
		end = len(line)
	case f.EndLine == f.Line:
		end = min(f.EndColumn-1, len(line))
	}
	if end > start {
		return end
	}
	return wordEnd(line, start)
}

// wordEnd returns the end of the name or number at start, or of the one
// character there, for a finding without an end: editors show an empty range
// each in another way.
func wordEnd(line []byte, start int) int {
	end := start
	for end < len(line) {
		r, size := utf8.DecodeRune(line[end:])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			if end == start {
				end += size
			}
			break
		}
		end += size
	}
	return end
}

// units counts the characters of a text as the encoding does.
func units(text []byte, encoding string) int {
	if encoding == utf8Encoding {
		return len(text)
	}
	n := 0
	for len(text) > 0 {
		r, size := utf8.DecodeRune(text)
		n++
		if r > 0xFFFF {
			n++ // a surrogate pair
		}
		text = text[size:]
	}
	return n
}

// onDisk reports whether a file holds this text, with or without the byte order
// mark.
func onDisk(path string, text []byte) bool {
	b, err := os.ReadFile(path)
	return err == nil && bytes.Equal(bytes.TrimPrefix(b, byteOrderMark), bytes.TrimPrefix(text, byteOrderMark))
}
