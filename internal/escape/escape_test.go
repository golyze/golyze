package escape

import "testing"

func TestLine(t *testing.T) {
	for in, want := range map[string]string{
		"as it is, \"quoted\", 日本\u3000語": "as it is, \"quoted\", 日本\u3000語",
		"x &\n\t0 always equals 0":        "x & 0 always equals 0",
		"a\r\n\r\nb\n":                    "a b",
		"a\rb\x1b[2Jc\x00":                `a\rb\x1b[2Jc\x00`,
		"a\u2028b\u202ec\u0085d":          `a\u2028b\u202ec\u0085d`,
		"a\xffb\xe6\x97 \uFFFD":           `a\xffb\xe6\x97 ` + "\uFFFD",
	} {
		got := Line(in)
		if got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
		if Needed(got) {
			t.Errorf("Line(%q) = %q, which needs escaping", in, got)
		}
	}
}
