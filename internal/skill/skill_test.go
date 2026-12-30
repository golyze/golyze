package skill

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

var validName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// checkLimits checks a skill against https://agentskills.io/specification.
func checkLimits(t *testing.T, s Skill) {
	t.Helper()
	if !validName.MatchString(s.Name) || len(s.Name) > 64 {
		t.Errorf("%q is no name for a skill", s.Name)
	}
	if s.Description == "" || len(s.Description) > 1024 || strings.ContainsAny(s.Description, "\n\t") {
		t.Errorf("%s: want a description of one line and at most 1024 bytes, not %q", s.Name, s.Description)
	}
}

func TestAll(t *testing.T) {
	skills, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) == 0 {
		t.Fatal("no skills")
	}
	for _, s := range skills {
		checkLimits(t, s)
	}
}

// gh skill finds the wrapper by this path, and golyze init and the documentation
// name it.
func TestWrapper(t *testing.T) {
	text, err := os.ReadFile("../../skills/golyze/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	s, err := parse(string(text))
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, s)
	if s.Name != "golyze" {
		t.Errorf("the name is %q, want that of the directory, golyze", s.Name)
	}
	if !strings.Contains(s.Text, "`golyze skill get golyze`") {
		t.Error("the wrapper does not name golyze skill get golyze")
	}
}

func TestReadRejects(t *testing.T) {
	for text, want := range map[string]string{
		"# a\n":                                  "a.md: no frontmatter",
		"---\nname: a\ndescription: d\n":         "a.md: no frontmatter",
		"---\nname: b\ndescription: d\n---\n":    `a.md: the name in the frontmatter is "b", want "a"`,
		"---\nname: a\ndescription: d: e\n---\n": "a.md: yaml:",
	} {
		_, err := read(fstest.MapFS{"a.md": {Data: []byte(text)}})
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", text, err, want)
		}
	}
}
