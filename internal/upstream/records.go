// Package upstream reads the records of what golyze takes from other projects,
// linters.yaml, options.yaml and copies.yaml, and compares them with the code.
// The comments in the files describe their fields; CONTRIBUTING.md says when to
// change them.
package upstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v3"
)

// The record files and the directory of the copies, from the repository's root.
const (
	LintersFile = "internal/upstream/linters.yaml"
	OptionsFile = "internal/upstream/options.yaml"
	CopiesFile  = "internal/upstream/copies.yaml"
	CopiesDir   = "internal/third_party"
)

// Records are the record files.
type Records struct {
	// Libraries are modules the linters use without taking a rule or an option
	// from them, by module path, with what they are used for.
	Libraries map[string]string
	Linters   map[string]Linter  // by golyze's name
	Options   map[string]Options // by the path of a module that Linters names
	Copies    map[string]Copy    // by the directory's name in CopiesDir
}

// Module is an upstream at a version.
type Module struct {
	Module  string `yaml:"module"`
	Version string `yaml:"version"`
}

// Linter is where a linter comes from: it has Modules or Own.
type Linter struct {
	Modules []string `yaml:"modules"`
	// Defaults are those that golyze sets in place of the linter's own, by option
	// or flag, with both values.
	Defaults map[string]string `yaml:"defaults"`
	Own      string            `yaml:"own"`
}

// Options says what golyze does about the options, flags and rules of a module
// that it does not offer under the same name.
type Options struct {
	Within   []string          `yaml:"within"`
	LeaveOut map[string]string `yaml:"leave-out"`
	// OfferedAs maps an item of the module to golyze's name for it.
	OfferedAs  map[Item]string `yaml:"offered-as"`
	NotOffered []Decision      `yaml:"not-offered"`
	// NotFound are golyze's options and rules that no item stands for, with
	// where they are upstream.
	NotFound map[string]string `yaml:"not-found"`
}

// Decision is why golyze does not offer some items.
type Decision struct {
	Reason string `yaml:"reason"`
	Items  []Item `yaml:"items"`
}

// Scope is the part of the module that golyze's linters can take something
// from, for Extractor.Items.
func (o Options) Scope() Scope {
	return Scope{Within: o.Within, LeaveOut: slices.Sorted(maps.Keys(o.LeaveOut))}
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
	// Vulnerabilities are known ones of the version that do not matter for the
	// copy, by an ID that OSV has for them, with the reason.
	Vulnerabilities map[string]string `yaml:"vulnerabilities"`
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
func Load(root string) (*Records, error) { return loadRecords(root, true) }

// LoadEarlier reads the records of an earlier commit, whose files can have fields that
// are gone since.
func LoadEarlier(root string) (*Records, error) { return loadRecords(root, false) }

func loadRecords(root string, strict bool) (*Records, error) {
	var linters struct {
		Libraries map[string]string `yaml:"libraries"`
		Linters   map[string]Linter `yaml:"linters"`
	}
	var copies struct {
		Copies map[string]Copy `yaml:"copies"`
	}
	if err := read(filepath.Join(root, LintersFile), &linters, strict); err != nil {
		return nil, err
	}
	var options struct {
		Modules map[string]Options `yaml:"modules"`
	}
	if err := read(filepath.Join(root, OptionsFile), &options, strict); err != nil {
		return nil, err
	}
	if err := read(filepath.Join(root, CopiesFile), &copies, strict); err != nil {
		return nil, err
	}
	return &Records{
		Libraries: linters.Libraries,
		Linters:   linters.Linters,
		Options:   options.Modules,
		Copies:    copies.Copies,
	}, nil
}

func read(name string, dst any, strict bool) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(strict)
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
