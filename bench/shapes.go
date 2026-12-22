package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Shape measures the kinds of input a repository puts in front of a linter,
// counted over the packages its patterns match.
type Shape struct {
	Repo             string `json:"repo"`
	Packages         int    `json:"packages"`
	StdPackages      int    `json:"stdPackages"`
	OwnPackages      int    `json:"ownPackages"`
	Modules          int    `json:"modules"`
	Files            int    `json:"files"`
	TestFiles        int    `json:"testFiles"`
	XTestFiles       int    `json:"xtestFiles"`
	CgoFiles         int    `json:"cgoFiles"`
	AsmFiles         int    `json:"asmFiles"`
	EmbedPackages    int    `json:"embedPackages"`
	GeneratedFiles   int    `json:"generatedFiles"`
	GenericDecls     int    `json:"genericDecls"`
	LinknameFiles    int    `json:"linknameFiles"`
	ConstrainedFiles int    `json:"constrainedFiles"`
	IgnoredFiles     int    `json:"ignoredFiles"`
	MaxFileKB        int    `json:"maxFileKB"`
	MaxPackageKB     int    `json:"maxPackageKB"`
	Vendor           int    `json:"vendor"`
	Workspace        int    `json:"workspace"`
}

func measureShape(c *Corpus, w Workdir, r Repo) (Shape, error) {
	pkgs, err := goList(c, w, r)
	if err != nil {
		return Shape{}, err
	}
	cl := countClosure(pkgs)
	s := Shape{Repo: r.Name, Packages: cl.Total, StdPackages: cl.Std, OwnPackages: cl.Own}
	modules := map[string]bool{}
	fset := token.NewFileSet()
	for _, p := range pkgs {
		if p.isVariant() || p.DepOnly {
			continue
		}
		if p.Module != nil {
			modules[p.Module.Path] = true
		}
		s.CgoFiles += len(p.CgoFiles)
		s.AsmFiles += len(p.SFiles)
		s.TestFiles += len(p.TestGoFiles)
		s.XTestFiles += len(p.XTestGoFiles)
		s.IgnoredFiles += len(p.IgnoredGoFiles)
		if len(p.EmbedPatterns) > 0 {
			s.EmbedPackages++
		}
		files := slices.Concat(p.GoFiles, p.CgoFiles, p.TestGoFiles, p.XTestGoFiles)
		pkgBytes := 0
		for _, name := range files {
			path := filepath.Join(p.Dir, name)
			src, err := os.ReadFile(path)
			if err != nil {
				return Shape{}, err
			}
			s.Files++
			pkgBytes += len(src)
			s.MaxFileKB = max(s.MaxFileKB, len(src)/1024)
			f, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				continue // a syntax error shows up in admission, not here
			}
			if ast.IsGenerated(f) {
				s.GeneratedFiles++
			}
			if hasConstraint(f) {
				s.ConstrainedFiles++
			}
			if strings.Contains(string(src), "//go:linkname") {
				s.LinknameFiles++
			}
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Type.TypeParams != nil {
						s.GenericDecls++
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if ts, ok := spec.(*ast.TypeSpec); ok && ts.TypeParams != nil {
							s.GenericDecls++
						}
					}
				}
			}
		}
		s.MaxPackageKB = max(s.MaxPackageKB, pkgBytes/1024)
	}
	s.Modules = len(modules)
	if _, err := os.Stat(filepath.Join(w.repo(r), "vendor", "modules.txt")); err == nil {
		s.Vendor = 1
	}
	if r.Workspace || fileExists(filepath.Join(w.repo(r), "go.work")) {
		s.Workspace = 1
	}
	return s, nil
}

func hasConstraint(f *ast.File) bool {
	for _, g := range f.Comments {
		if g.Pos() >= f.Package {
			break
		}
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//go:build ") {
				return true
			}
		}
	}
	return false
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (s Shape) metric(name string) (int, bool) {
	b, _ := json.Marshal(s)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	v, ok := m[name].(float64)
	return int(v), ok
}

// checkShapes fails when a required shape has no repository in its group that
// reaches the threshold, so dropping or re-scoping a repo cannot silently lose
// coverage.
func checkShapes(c *Corpus, shapes map[string]Shape) []string {
	var problems []string
	for _, rule := range c.Shapes {
		var holders []string
		for _, r := range c.Repos {
			s, ok := shapes[r.Name]
			if !ok || !r.in(rule.Group) {
				continue
			}
			v, known := s.metric(rule.Metric)
			if !known {
				problems = append(problems, fmt.Sprintf("shape %s: unknown metric %q", rule.Name, rule.Metric))
				break
			}
			if v >= rule.Min {
				holders = append(holders, r.Name)
			}
		}
		if len(holders) == 0 {
			problems = append(problems, fmt.Sprintf("shape %s: no repo in group %s has %s >= %d", rule.Name, rule.Group, rule.Metric, rule.Min))
		} else {
			logf("shape %-12s %s", rule.Name, strings.Join(holders, ", "))
		}
	}
	return problems
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	bw := bufio.NewWriter(f)
	enc := json.NewEncoder(bw)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return bw.Flush()
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
