package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// listedPackage is the subset of `go list -json` output the harness reads.
type listedPackage struct {
	ImportPath      string
	Dir             string
	Name            string
	Standard        bool
	DepOnly         bool
	ForTest         string
	Module          *struct{ Path string }
	GoFiles         []string
	CgoFiles        []string
	TestGoFiles     []string
	XTestGoFiles    []string
	IgnoredGoFiles  []string
	SFiles          []string
	EmbedPatterns   []string
	Imports         []string
	Error           *struct{ Err string }
	DepsErrors      []struct{ Err string }
	Incomplete      bool
	TestEmbedFiles  []string
	XTestEmbedFiles []string
}

// isVariant reports a test-only copy of a package (`p [p.test]`) or a
// generated test main, which `go list -test` adds next to the real package.
func (p listedPackage) isVariant() bool {
	return p.ForTest != "" || strings.HasSuffix(p.ImportPath, ".test")
}

func goList(c *Corpus, w Workdir, r Repo) ([]listedPackage, error) {
	args := append([]string{"go", "list", "-e", "-deps", "-test", "-json"}, r.patterns(w.repo(r))...)
	out, err := output(w.repo(r), c.env(w, r, map[string]string{"GOPROXY": "off"}), args...)
	if err != nil {
		return nil, err
	}
	var pkgs []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// closure counts distinct real packages: all, standard library, and the
// repository's own (those matched by its patterns).
type closure struct {
	Total, Std, Own int
}

func countClosure(pkgs []listedPackage) closure {
	var c closure
	for _, p := range pkgs {
		if p.isVariant() {
			continue
		}
		c.Total++
		if p.Standard {
			c.Std++
		}
		if !p.DepOnly {
			c.Own++
		}
	}
	return c
}
