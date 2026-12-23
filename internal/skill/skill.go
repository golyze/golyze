// Package skill holds the instructions for agents that golyze prints, in the
// Agent Skills format. Each <name>.md in this directory is one skill.
package skill

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed *.md
var files embed.FS

// Skill is one set of instructions.
type Skill struct {
	Name, Description string
	// Text is the whole file, with the frontmatter that has the name and the
	// description.
	Text string `yaml:"-"`
}

// All returns every skill, sorted by the names of their files.
func All() ([]Skill, error) {
	return read(files)
}

func read(fsys fs.FS) ([]Skill, error) {
	names, err := fs.Glob(fsys, "*.md")
	if err != nil {
		return nil, err
	}
	var skills []Skill
	for _, name := range names {
		text, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		s, err := parse(string(text))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if want := strings.TrimSuffix(name, path.Ext(name)); s.Name != want {
			return nil, fmt.Errorf("%s: the name in the frontmatter is %q, want %q", name, s.Name, want)
		}
		skills = append(skills, s)
	}
	return skills, nil
}

func parse(text string) (Skill, error) {
	rest, opened := strings.CutPrefix(text, "---\n")
	header, _, closed := strings.Cut(rest, "\n---\n")
	if !opened || !closed {
		return Skill{}, fmt.Errorf("no frontmatter between two lines of ---")
	}
	s := Skill{Text: text}
	err := yaml.Unmarshal([]byte(header), &s)
	return s, err
}
