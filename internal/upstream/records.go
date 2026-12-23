// Package upstream reads the records of what golyze takes from other projects,
// linters.yaml and copies.yaml, and compares them with the code. The comments
// in the two files describe their fields; CONTRIBUTING.md says when to change
// them.
package upstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// The record files and the directory of the copies, from the repository's root.
const (
	LintersFile = "internal/upstream/linters.yaml"
	CopiesFile  = "internal/upstream/copies.yaml"
	CopiesDir   = "internal/third_party"
)

// Records are both record files.
type Records struct {
	GolangciLint Module
	// GolangciFiles are files of golangci-lint that golyze follows for several
	// linters or outside them, with what golyze has of each.
	GolangciFiles map[string]string
	// Libraries are modules the linters use without taking a rule or an option
	// from them, by module path, with what they are used for.
	Libraries map[string]string
	Linters   map[string]Linter // by golyze's name
	Copies    map[string]Copy   // by the directory's name in CopiesDir
}

// Module is an upstream at a version.
type Module struct {
	Module  string `yaml:"module"`
	Version string `yaml:"version"`
}

// Linter is where a linter comes from: one of the three fields at least.
type Linter struct {
	Modules      []string     `yaml:"modules"`
	GolangciLint GolangciLint `yaml:"golangci-lint"`
	Own          string       `yaml:"own"`
}

// GolangciLint is what a linter takes from golangci-lint.
type GolangciLint struct {
	Files []string `yaml:"files"`
	// Fixed are settings that golangci-lint gives no option for, and Defaults
	// the defaults of those that have one.
	Fixed    map[string]string `yaml:"fixed"`
	Defaults map[string]string `yaml:"defaults"`
}

// Copy is a directory of upstream code. A file in it that neither Files nor
// Own lists is an unchanged copy of the upstream file at the same path.
type Copy struct {
	Module   `yaml:",inline"`
	Reviewed *Reviewed         `yaml:"reviewed"`
	Files    map[string]File   `yaml:"files"`
	Own      map[string]string `yaml:"own"`
	// Outside are files outside CopiesDir that hold something of the module, by
	// their path from the repository's root.
	Outside map[string]File `yaml:"outside"`
}

// Reviewed is an upstream version after the copied one whose changes were
// judged not to matter.
type Reviewed struct {
	Version string `yaml:"version"`
	Reason  string `yaml:"reason"`
}

// File is a copied file that differs from upstream in its content or its path.
type File struct {
	From   []string `yaml:"from"`
	Change string   `yaml:"change"`
}

// Upstream lists the upstream files that the file at path in the copy holds
// all or a part of.
func (c Copy) Upstream(path string) []string {
	if _, own := c.Own[path]; own {
		return nil
	}
	if from := c.Files[path].From; len(from) > 0 {
		return from
	}
	return []string{path}
}

// Load reads the records of the repository at root.
func Load(root string) (*Records, error) {
	var linters struct {
		GolangciLint struct {
			Module `yaml:",inline"`
			Files  map[string]string `yaml:"files"`
		} `yaml:"golangci-lint"`
		Libraries map[string]string `yaml:"libraries"`
		Linters   map[string]Linter `yaml:"linters"`
	}
	var copies struct {
		Copies map[string]Copy `yaml:"copies"`
	}
	if err := read(filepath.Join(root, LintersFile), &linters); err != nil {
		return nil, err
	}
	if err := read(filepath.Join(root, CopiesFile), &copies); err != nil {
		return nil, err
	}
	return &Records{
		GolangciLint:  linters.GolangciLint.Module,
		GolangciFiles: linters.GolangciLint.Files,
		Libraries:     linters.Libraries,
		Linters:       linters.Linters,
		Copies:        copies.Copies,
	}, nil
}

func read(name string, dst any) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
