package baseline

import (
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/escape"
)

// What a record is written with, it is read with.
func FuzzRecordWritten(f *testing.F) {
	f.Add(".", false, "Open", "a.go", 1)
	f.Add("internal/db", true, "(*Client).Close", "a b'\"#: 1.go", 1_000_000)
	f.Add("日本/é", false, "init@a:b.go", "", 7)
	f.Add("a [test]", false, "@go.mod", "", 2)
	f.Add("a", false, "Ünïcode", "@.go", 3)
	// Around the longest key of YAML, with the quotes, "a:", "@" and the file.
	for n := 1010; n < 1020; n++ {
		f.Add("a", false, strings.Repeat("é", n), "a.go", 3)
	}
	f.Add("a", true, strings.Repeat("LongName", 130), "a.go", 3)
	f.Fuzz(func(t *testing.T, dir string, test bool, decl, file string, n int) {
		e := Entry{Dir: dir, Test: test, Decl: decl, File: file, Rule: "local/x"}
		other := Entry{Dir: ".", Decl: "Other", File: "other.go", Rule: "local/x"}
		r := &Record{root: "/m", Violations: Counts{}}
		u, err := r.With(Counts{e: n, other: 1})
		// A name that is not in UTF-8 reads back as another.
		if n < 1 || n > most || !utf8.ValidString(e.String()) {
			return
		} else if err != nil {
			if _, wrong := ParseEntry(e.String()); wrong == nil {
				t.Errorf("%+v: %v", e, err)
			}
			return
		}
		files := u.Files()
		if len(files) != 1 {
			t.Fatalf("%+v: %d files", e, len(files))
		}
		got, err := At("/m", map[string][]byte{"local/x.yaml": files[0].After})
		if err != nil {
			t.Fatalf("%+v: %v\n%q", e, err, files[0].After)
		}
		if total := got.Violations.Total(); total != n+1 {
			t.Errorf("%+v: %d of %d\n%s", e, total, n+1, files[0].After)
		}
		if got.Violations[e] != n && !strings.Contains(e.Decl, FileMark) && !strings.HasSuffix(e.Dir, testMark) {
			t.Errorf("%+v is read as %+v\n%s", e, got.Violations, files[0].After)
		}
	})
}

// Reading a record drops nothing of it: as many entries as the YAML has, and a file that
// golyze writes itself from them reads the same.
func FuzzRecordRead(f *testing.F) {
	for _, s := range []string{
		"\".:Open@a.go\": 1\n", "a [test]:(*T).M@b.go: 2\r\n'.:init@a''b.go': 3\r\n", "# x\n\n\".:F@a.go\": 1 # y\n\".:G@a.go\": 0x10\n",
		".:F@a.go: 1e3\n", ".:F@a.go: 1_000\n", ".:F@a.go: 1.5\n", ".:F@a.go: 010\n", ".:F@a.go: 1.9\n", ".:F@a.go: '1'\n", ".:F@a.go:\n", ".:F@a.go: true\n", "{}\n", "[]\n", "\ufeff.:F@a.go: 1\n",
		"~: 3\n", "<<: {.:F@a.go: 1}\n.:F@a.go: 2\n", ".:F@a.go: 1\n---\n", ".:F@a.go: 1\n\".:F@a.go\": 2\n", "\".:F\\x40a.go\": 1\n.:F@a.go: 2\n",
		"<<<<<<< a\n.:F@a.go: 1\n=======\n>>>>>>> b\n", ".:F@a.go: 1\r\n<<<<<<< a\r\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := At("/m", map[string][]byte{"local/x.yaml": data})
		if err != nil {
			if escape.Needed(strings.ReplaceAll(err.Error(), "\n", "")) {
				t.Errorf("%q: %q", data, err)
			}
			return
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		if top := doc.Content[0]; top.Kind == yaml.MappingNode {
			want := 0
			for i := 0; i < len(top.Content); i += 2 {
				// A merge key and one in another notation are nothing that golyze writes.
				if k := top.Content[i]; k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" || strings.HasSuffix(k.Value, FileMark) {
					return
				}
				want++
			}
			if want != len(r.Violations) {
				t.Errorf("%q: %d entries of %d", data, len(r.Violations), want)
			}
		}
		again, err := At("/m", map[string][]byte{"local/x.yaml": format(r.Violations)})
		if err != nil || !maps.Equal(again.Violations, r.Violations) {
			if len(r.Violations) > 0 {
				t.Errorf("%q: %v, %v", data, again, err)
			}
		}
	})
}

// A judgment reads as it was written.
func FuzzJudgment(f *testing.F) {
	f.Add("local/x", "", "a:F:local/x", "a/b.go:3", "x := 1", "no\nneed  \n\n  for it", "opt", "v")
	f.Add("govet/printf", "v1", ".:init@a:b.go:govet/printf", "a b.go:3", "\tif x { // é", " a\r\nb\t", "1", "0x10")
	f.Add("govet/printf", "v1", ".:F:govet/printf", "a.go:3", "- a: b", "\n\n a", "a", "2001-01-01")
	f.Add("govet/printf", "v1", ".:F:govet/printf", "a.go:3", "\"", "#", "<<", "~")
	f.Add("govet/printf", "v1", ".:F:govet/printf", "a.go:3", "'", "no", "y", "\xff")
	f.Fuzz(func(t *testing.T, rule, version, entry, at, code, reason, name, value string) {
		// As golyze feedback has them.
		code, _, _ = strings.Cut(code, "\n")
		code, reason = strings.TrimSpace(code), strings.TrimSpace(reason)
		// The YAML library loses a line break at the start of a text.
		if strings.ContainsAny(name+value, "\n\r") || !utf8.ValidString(name) || !utf8.ValidString(value) {
			return
		}
		j := Judgment{Rule: rule, Golyze: version, Options: map[string]any{name: value, "l": []any{value, 1, 1.5, true, nil, map[string]any{value: name}}}, Entry: entry, At: at, Code: code, Reason: reason}
		data, err := j.Format()
		if err != nil {
			return
		}
		got, err := parseJudgment(data)
		if err != nil || !reflect.DeepEqual(got, j) {
			t.Errorf("%#v\nis read as\n%#v\n%v\n%s", j, got, err, data)
		}
	})
}

// An entry of String is read as itself.
func FuzzEntry(f *testing.F) {
	f.Add(".:F@a.go:local/x")
	f.Add("a [test]:init@a:b.go:govet/printf")
	f.Add("a:@a@b.go:govet/printf")
	f.Add("a:_@b.go:govet/printf")
	f.Add("a:F@:govet/printf")
	f.Fuzz(func(t *testing.T, s string) {
		e, err := ParseEntry(s)
		if err != nil || strings.Contains(s, FileMark+":") { // a name of no file is that of an older golyze
			return
		}
		if e.String() != s {
			t.Errorf("%q is %+v, which is %q", s, e, e)
		}
		if name := e.FileName(); name != "" && filepath.Base(name) != name {
			t.Errorf("%q has the file %q", s, name)
		}
	})
}
