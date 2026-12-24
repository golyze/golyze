package baseline

import (
	"reflect"
	"testing"
)

func TestJudgmentWithAWrongPosition(t *testing.T) {
	for _, position := range []string{"nth: -1", "nth: 1", "of: -1", "nth: 2\nof: 2"} {
		data := "rule: local/r\nuseful: true\nentry: \".:F:local/r\"\nat: a.go:1\ncode: x\n" + position + "\n"
		if _, err := parseJudgment([]byte(data)); err == nil {
			t.Errorf("%q was read", position)
		}
	}
}

// What a judgment says has to be read back as it was, whatever a line of code or
// a reason holds: the code is how golyze finds the finding again.
func TestJudgmentsReadBackAsWritten(t *testing.T) {
	root := t.TempDir()
	for _, text := range []string{
		`println("a")`, "x :=\t1", "- x", "# x", "a: b", "{", "[", "&x", "*p = 1", "!ok {", "null", "true", "123", "<<", "'", `"`, "|", ">", "%v", "@x", "`raw`",
		"end:", "a  #b", "\u00a0x", "x\u2028y", "\ufeffx", "x\u0085y", "a\x01b", "a\rb", "two\nlines\n",
	} {
		want := Judgment{Rule: "local/r", Detects: "0123456789012345", Useful: true, Entry: ".:F:local/r", At: "a.go:1", Code: text, Reason: text, Options: map[string]any{}}
		path, err := AddJudgment(root, want)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		got, err := ReadJudgment(path)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		want.Path = path
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q was read back as code %q and reason %q", text, got.Code, got.Reason)
		}
	}
}
