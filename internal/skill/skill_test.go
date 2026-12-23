package skill

import (
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// The limits are those of https://agentskills.io/specification.
func TestAll(t *testing.T) {
	skills, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) == 0 {
		t.Fatal("no skills")
	}
	name := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	for _, s := range skills {
		if !name.MatchString(s.Name) || len(s.Name) > 64 {
			t.Errorf("%q is no name for a skill", s.Name)
		}
		if s.Description == "" || len(s.Description) > 1024 || strings.ContainsAny(s.Description, "\n\t") {
			t.Errorf("%s: want a description of one line and at most 1024 bytes, not %q", s.Name, s.Description)
		}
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
