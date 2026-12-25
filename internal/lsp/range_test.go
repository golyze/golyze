package lsp

import "testing"

func TestDiagnosticRangeWithEnd(t *testing.T) {
	const line = "/* 日𝒳 */ é2(a, b) // c"
	for _, tc := range []struct {
		name               string
		endLine, endColumn int
		encoding           string
		start, end         int
	}{
		{"on the line", 3, 24, utf16Encoding, 10, 18},
		{"in bytes", 3, 24, utf8Encoding, 14, 23},
		{"several lines", 5, 2, utf16Encoding, 10, 23},
		{"past the line", 3, 99, utf16Encoding, 10, 23},
		{"not after the start", 3, 15, utf16Encoding, 10, 12},
		{"none", 0, 0, utf16Encoding, 10, 12},
	} {
		f := Finding{Line: 3, Column: 15, EndLine: tc.endLine, EndColumn: tc.endColumn}
		got := diagnosticOf(f, []byte(line), tc.encoding).Range
		if want := (textRange{position{2, tc.start}, position{2, tc.end}}); got != want {
			t.Errorf("%s: got %v, want %v", tc.name, got, want)
		}
	}
}
