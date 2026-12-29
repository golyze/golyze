package baseline

import (
	"os"
	"path/filepath"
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

func TestJudgmentWithin(t *testing.T) {
	top := t.TempDir()
	for _, dir := range []string{"lib", "lib/deep"} {
		if err := os.MkdirAll(filepath.Join(top, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, dir, "go.mod"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ root, entry, at, wantEntry, wantAt string }{
		{".", "a:F:local/r", "a/a.go:1", "a:F:local/r", "a/a.go:1"},
		{".", "library:F:local/r", "library/a.go:1", "library:F:local/r", "library/a.go:1"},
		{".", "lib:F:local/r", "lib/a.go:1", "", ""},
		{"lib", "lib:F:local/r", "lib/a.go:1", ".:F:local/r", "a.go:1"},
		{"lib", "lib/x [test]:(*T).M:local/r", "lib/x/a_test.go:12", "x [test]:(*T).M:local/r", "x/a_test.go:12"},
		{"lib", "lib:F:local/r", "gen/a.y:3", ".:F:local/r", "gen/a.y:3"},
		{"lib", "library:F:local/r", "library/a.go:1", "", ""},
		{"lib", ".:F:local/r", "a.go:1", "", ""},
		{"lib", "lib/deep:F:local/r", "lib/deep/a.go:1", "", ""},
		{"lib/deep", "lib/deep:F:local/r", "lib/deep/a.go:1", ".:F:local/r", "a.go:1"},
	} {
		got, ok := Judgment{Entry: tc.entry, At: tc.at}.Within(top, filepath.Join(top, tc.root))
		if ok != (tc.wantEntry != "") || ok && (got.Entry != tc.wantEntry || got.At != tc.wantAt) {
			t.Errorf("%s at %s in %s: %t, %s at %s", tc.entry, tc.at, tc.root, ok, got.Entry, got.At)
		}
	}
}
