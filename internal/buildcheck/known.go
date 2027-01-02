package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// knownFile lists the differences that are accepted.
const knownFile = "internal/buildcheck/known.yaml"

// knownGroup is differences of one class with one reason.
type knownGroup struct {
	Why   string `yaml:"why"`
	Class string `yaml:"class"`
	// OS is the only one that has them, or empty.
	OS     string   `yaml:"os"`
	Inputs []string `yaml:"inputs"`
}

func readKnown(path string) ([]knownGroup, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []knownGroup
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	type entry struct{ class, input string }
	seen := map[entry]bool{}
	for _, g := range out {
		if g.Why == "" || len(g.Inputs) == 0 {
			return nil, fmt.Errorf("%s: an entry needs why, class and inputs", path)
		}
		if _, ok := classNamed(g.Class); !ok {
			return nil, fmt.Errorf("%s: %q is no class", path, g.Class)
		}
		for _, input := range g.Inputs {
			if e := (entry{g.Class, input}); seen[e] {
				return nil, fmt.Errorf("%s has %s twice", path, input)
			} else {
				seen[e] = true
			}
		}
	}
	return out, nil
}

func classNamed(name string) (class, bool) {
	for c := range classes {
		if c.key() == name {
			return c, true
		}
	}
	return 0, false
}

// unknown returns the differences that known does not have, and what is wrong with
// known: an input that is gone, or that no longer differs. ran has the inputs that
// this run checked.
func unknown(found []difference, known []knownGroup, root string, ran map[string]bool) (rest []difference, problems []string) {
	type entry struct {
		class class
		input string
	}
	accepted, met := map[entry]bool{}, map[entry]bool{}
	for _, g := range known {
		c, _ := classNamed(g.Class)
		for _, input := range g.Inputs {
			if _, err := os.Stat(filepath.Join(root, input)); err != nil {
				problems = append(problems, fmt.Sprintf("%s has %s, which Go's tests do not have: remove it", knownFile, input))
			} else if g.OS == "" || g.OS == runtime.GOOS {
				accepted[entry{c, input}] = true
			}
		}
	}
	for _, d := range found {
		if e := (entry{d.class, d.input()}); accepted[e] {
			met[e] = true
		} else {
			rest = append(rest, d)
		}
	}
	for e := range accepted {
		if ran[e.input] && !met[e] {
			problems = append(problems, fmt.Sprintf("%s no longer differs (%s): remove it from %s", e.input, e.class.key(), knownFile))
		}
	}
	slices.Sort(problems)
	return rest, problems
}

// input is the file of d in the source of Go. A script has several states, each with
// its line and targets in the name.
func (d difference) input() string {
	if name, _, ok := strings.Cut(d.name, ".txt"); ok && strings.HasPrefix(name, scriptDir) {
		return name + ".txt"
	}
	return d.name
}
