package rulemod

import (
	"maps"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

// Moved is a module that the rules required directly, which a change leaves at
// another version. After is empty when the module is no longer required.
type Moved struct {
	Path, Before, After string
}

// String is a line as go get writes it.
func (m Moved) String() string {
	switch {
	case m.After == "":
		return "removed " + m.Path + " " + m.Before
	case semver.IsValid(m.Before) && semver.IsValid(m.After) && semver.Compare(m.Before, m.After) > 0:
		return "downgraded " + m.Path + " " + m.Before + " => " + m.After
	case semver.IsValid(m.Before) && semver.IsValid(m.After) && semver.Compare(m.Before, m.After) < 0:
		return "upgraded " + m.Path + " " + m.Before + " => " + m.After
	}
	return "changed " + m.Path + " " + m.Before + " => " + m.After
}

// NotAsked returns the version that the query names when go.mod ends up with
// another one, or "". A query such as @latest or @v1.2 names none.
func (a Added) NotAsked() string {
	_, asked, _ := strings.Cut(a.Query, "@")
	if !semver.IsValid(asked) || semver.Canonical(asked) != strings.TrimSuffix(asked, "+incompatible") {
		return ""
	}
	if a.Version == "" || semver.Compare(asked, a.Version) == 0 {
		return ""
	}
	return asked
}

// requirement is what go.mod has for one module.
type requirement struct {
	required string
	// built is what the go command builds, which a replace directive changes.
	built  string
	direct bool
}

func requirements(mod []byte) (map[string]requirement, error) {
	f, err := modfile.Parse("go.mod", mod, nil)
	if err != nil {
		return nil, err
	}
	out := map[string]requirement{}
	for _, r := range f.Require {
		path, version := r.Mod.Path, r.Mod.Version
		built := version
		for _, rep := range f.Replace {
			if rep.Old.Path != path || rep.Old.Version != "" && rep.Old.Version != version {
				continue
			}
			built = strings.TrimSpace(rep.New.Path + " " + rep.New.Version)
			if rep.New.Path == path {
				built = rep.New.Version
			}
			// One for the version wins over one for all versions.
			if rep.Old.Version != "" {
				break
			}
		}
		out[path] = requirement{version, built, !r.Indirect}
	}
	return out, nil
}

// settle gives each added analyzer the version that go.mod ends up with, which a
// later package of the same command can have changed, and returns what became of
// the modules that were there.
func settle(c *Change, added []Added) ([]Moved, error) {
	after, err := requirements(c.Files["go.mod"])
	if err != nil {
		return nil, err
	}
	for i, a := range added {
		if r, ok := after[a.module]; ok {
			added[i].Version = r.required
		}
	}
	if c.before["go.mod"] == nil {
		return nil, nil
	}
	before, err := requirements(c.before["go.mod"])
	if err != nil {
		return nil, err
	}
	var moved []Moved
	for _, path := range slices.Sorted(maps.Keys(before)) {
		was, now := before[path], after[path]
		if was.direct && was.built != now.built {
			moved = append(moved, Moved{path, was.built, now.built})
		}
	}
	return moved, nil
}
