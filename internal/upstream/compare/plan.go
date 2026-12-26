package main

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/golyze/golyze/internal/upstream"
	"github.com/golyze/golyze/internal/upstream/findings"
)

const planFile = "plan.json"

// Plan is what to compare between two commits, and what differs without
// running golyze.
type Plan struct {
	Changes []upstream.Change `json:"changes"`
	// Linters are those that both commits have and that a change affects. Without
	// one there is nothing to compare.
	Linters  []string                  `json:"linters"`
	Items    []upstream.ItemDifference `json:"items,omitempty"`
	Behind   []upstream.Behind         `json:"behind,omitempty"`
	TestCode []findings.TestCode       `json:"testCode,omitempty"`
	// Explained are the records of findings that the head commit adds, by rule,
	// and Problems what is wrong with them.
	Explained map[string][]upstream.FindingRecord `json:"explained,omitempty"`
	Problems  []string                            `json:"problems,omitempty"`
}

// writePlan compares the checkouts of two commits and writes the plan to out.
// The program is built from the head commit, whose linters it has compiled in.
func writePlan(baseRoot, root, out string) error {
	base, err := upstream.LoadEarlier(baseRoot)
	if err != nil {
		return err
	}
	head, err := upstream.Load(root)
	if err != nil {
		return err
	}
	before, err := base.Dependencies(baseRoot)
	if err != nil {
		return err
	}
	after, err := head.Dependencies(root)
	if err != nil {
		return err
	}
	p := Plan{Changes: upstream.Changes(before, after), Linters: []string{}}
	for _, c := range p.Changes {
		p.Linters = append(p.Linters, c.Linters...)
	}
	slices.Sort(p.Linters)
	p.Linters = slices.Compact(p.Linters)
	if len(p.Linters) > 0 {
		if err := p.fill(base, head, baseRoot, root, out); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(out, planFile), append(data, '\n'))
}

func (p *Plan) fill(base, head *upstream.Records, baseRoot, root, out string) error {
	code, err := upstream.ReadCode(root, head.Copies)
	if err != nil {
		return err
	}
	required, err := upstream.Required(root)
	if err != nil {
		return err
	}
	x, err := upstream.NewExtractor(root)
	if err != nil {
		return err
	}
	var imported []upstream.Module
	for _, c := range p.Changes {
		m := upstream.Module{Module: c.Module, Version: required[c.Module]}
		// A module that no linter's record names is one that a linter uses, and
		// none of its options is golyze's.
		if m.Version == "" || !head.Names(c.Module) || slices.Contains(imported, m) {
			continue
		}
		imported = append(imported, m)
	}
	for _, c := range p.Changes {
		if c.Copy != "" || c.Base == c.Head || c.Base == "" || c.Head == "" || !head.Names(c.Module) {
			continue
		}
		from, to := upstream.Module{Module: c.Module, Version: c.Base}, upstream.Module{Module: c.Module, Version: c.Head}
		sources, err := upstream.Fetch(from, to)
		if err != nil {
			return err
		}
		old, err := x.Items(sources[from], base.Options[c.Module].Scope())
		if err != nil {
			return err
		}
		now, err := x.Items(sources[to], head.Options[c.Module].Scope())
		if err != nil {
			return err
		}
		d := head.CompareItems(code, c.Module, old, now)
		d.Base, d.Head = c.Base, c.Head
		p.Items = append(p.Items, d)
	}
	if p.Behind, err = head.Behind(root, imported); err != nil {
		return err
	}

	sources, err := upstream.Fetch(imported...)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(out, "testcode")); err != nil {
		return err
	}
	for i, m := range imported {
		var own []string
		for _, name := range p.Linters {
			if slices.Contains(head.Linters[name].Modules, m.Module) {
				own = append(own, name)
			}
		}
		if len(own) == 0 {
			continue
		}
		dirs, files, err := testCode(sources[m], head.Options[m.Module].Scope())
		if err != nil {
			return err
		}
		at := path.Join("testcode", strconv.Itoa(i))
		for name, data := range files {
			if err := writeFile(filepath.Join(out, at, filepath.FromSlash(name)), data); err != nil {
				return err
			}
		}
		for _, d := range dirs {
			d.Linters = own
			d.Dir = path.Join(at, d.Dir)
			if d.GOPATH != "" {
				d.GOPATH = path.Join(at, d.GOPATH)
			}
			p.TestCode = append(p.TestCode, d)
		}
	}

	recordsBefore, err := upstream.LoadFindings(baseRoot)
	if err != nil {
		return err
	}
	records, err := upstream.LoadFindings(root)
	if err != nil {
		return err
	}
	p.Explained, p.Problems = upstream.Explained(recordsBefore, records, p.Changes)
	return nil
}
