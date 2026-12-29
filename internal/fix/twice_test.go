package fix

import (
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// Each of two fixes adds an import of maps that the other does not see.
func TestMakeImportsOnce(t *testing.T) {
	const src = "package a\n\nimport \"x/maps\"\n\nvar V = 1\n"
	path, decl := strings.Index(src, "\"x/maps\""), strings.Index(src, "var")
	fixes := []*report.Fix{
		{Edits: []report.Edit{{File: "a.go", Of: report.IDOf([]byte(src)), Start: path, End: path + len("\"x/maps\""), Text: "\"maps\""}}},
		{Edits: []report.Edit{{File: "a.go", Of: report.IDOf([]byte(src)), Start: decl, End: decl, Text: "import m \"maps\"\n\n"}}},
	}
	pass, err := Make(func(string) ([]byte, error) { return []byte(src), nil }, fixes)
	if err != nil {
		t.Fatal(err)
	}
	if pass.Made[0] == nil || pass.Made[1] != nil {
		t.Errorf("made %v, want the first fix alone", pass.Made)
	}
}

func TestImportedSecond(t *testing.T) {
	// An edit puts new in place of the first old of src.
	for name, tc := range map[string]struct{ src, old, new, want string }{
		"a new import":                 {"package a\n\nimport \"os\"\n", "import", "import \"io\"\nimport", ""},
		"under another name":           {"package a\n\nimport \"maps\"\n", "import", "import maps0 \"maps\"\n\nimport", "maps"},
		"in a group":                   {"package a\n\nimport (\n\t\"maps\"\n)\n", "\n)", "\n\tm `maps`\n)", "maps"},
		"beside a blank import":        {"package a\n\nimport _ \"maps\"\n", "import", "import \"maps\"\nimport", ""},
		"a blank one beside it":        {"package a\n\nimport \"maps\"\n", "import", "import _ \"maps\"\nimport", ""},
		"one path for another":         {"package a\n\nimport (\n\t\"io\"\n\t\"os\"\n)\n", "\"io\"", "\"fmt\"", ""},
		"a path that is there":         {"package a\n\nimport (\n\t\"io\"\n\tx \"os\"\n)\n", "\"io\"", "\"os\"", "os"},
		"twice before":                 {"package a\n\nimport \"os\"\nimport x \"os\"\n\nvar _ = 1\n", "1", "\"os\"", ""},
		"a string outside the import":  {"package a\n\nimport \"os\"\n\nvar _ = 1\n", "1", "\"os\"", ""},
		"before the first declaration": {"package a\n\nimport \"os\"\n\n// V.\nvar V = 1\n", "// V.", "import x \"os\"\n\n// V.", "os"},
		"without imports before":       {"package a\n\nvar V = 1\n", "var", "import \"os\"\n\nvar", ""},
	} {
		at := strings.Index(tc.src, tc.old)
		got := ParseImported([]byte(tc.src)).Second([]report.Edit{{Start: at, End: at + len(tc.old), Text: tc.new}})
		if got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
