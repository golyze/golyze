package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"strconv"
	"strings"
)

const (
	kindTest       = "test"
	kindComment    = "comment"
	kindAPI        = "api"
	kindUnexported = "unexported"
	kindBody       = "body"
)

// editKinds lists the kinds from the one that spreads furthest to the least.
var editKinds = []string{kindAPI, kindBody, kindUnexported, kindComment, kindTest}

// classifyEdit says what kind of change turns the file before into the file
// after, by how far golyze must look past the file to check it again.
func classifyEdit(path string, before, after []byte) (string, error) {
	if strings.HasSuffix(path, "_test.go") {
		return kindTest, nil
	}
	same, err := sameTokens(before, after)
	if err != nil {
		return "", err
	}
	if same {
		return kindComment, nil
	}
	b, err := declEntries(before)
	if err != nil {
		return "", err
	}
	a, err := declEntries(after)
	if err != nil {
		return "", err
	}
	if differ(b, a, true) {
		return kindAPI, nil
	}
	if differ(b, a, false) {
		return kindUnexported, nil
	}
	return kindBody, nil
}

// sameTokens compares the token streams without comments, so that moving
// whitespace or editing a comment is not a change.
func sameTokens(a, b []byte) (bool, error) {
	ta, err := tokens(a)
	if err != nil {
		return false, err
	}
	tb, err := tokens(b)
	if err != nil {
		return false, err
	}
	if len(ta) != len(tb) {
		return false, nil
	}
	for i := range ta {
		if ta[i] != tb[i] {
			return false, nil
		}
	}
	return true, nil
}

func tokens(src []byte) ([]string, error) {
	fset := token.NewFileSet()
	var s scanner.Scanner
	var scanErr error
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, func(_ token.Position, msg string) {
		scanErr = fmt.Errorf("scan: %s", msg)
	}, 0)
	var out []string
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return out, scanErr
		}
		out = append(out, tok.String()+" "+lit)
	}
}

type declEntry struct {
	key      string
	exported bool
	text     string
}

// differ reports a change among the entries that introduce an exported name
// (exportedOnly) or among all of them: an entry added, removed or printed
// differently.
func differ(a, b []declEntry, exportedOnly bool) bool {
	index := func(es []declEntry) map[string]string {
		m := map[string]string{}
		for _, e := range es {
			if !exportedOnly || e.exported {
				m[e.key] = e.text
			}
		}
		return m
	}
	ma, mb := index(a), index(b)
	if len(ma) != len(mb) {
		return true
	}
	for k, v := range ma {
		if w, ok := mb[k]; !ok || w != v {
			return true
		}
	}
	return false
}

// declEntries prints each top-level declaration without doc comments and
// function bodies, keyed by what it declares. The bodies are left out because
// they are what a body edit changes; a function literal in a variable's value
// is cut the same way.
func declEntries(src []byte) ([]declEntry, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	stripNoise(f)
	seen := map[string]int{}
	var out []declEntry
	add := func(key string, exported bool, n ast.Node) error {
		var buf bytes.Buffer
		cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
		if err := cfg.Fprint(&buf, fset, n); err != nil {
			return err
		}
		seen[key]++
		if n := seen[key]; n > 1 {
			key += "#" + strconv.Itoa(n)
		}
		out = append(out, declEntry{key, exported, buf.String()})
		return nil
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			key := "func " + d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				var buf bytes.Buffer
				_ = printer.Fprint(&buf, fset, d.Recv.List[0].Type)
				key = "method " + buf.String() + "." + d.Name.Name
			}
			if err := add(key, d.Name.IsExported(), d); err != nil {
				return nil, err
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if err := addSpec(add, d.Tok, spec); err != nil {
					return nil, err
				}
			}
		}
	}
	return out, nil
}

func addSpec(add func(string, bool, ast.Node) error, tok token.Token, spec ast.Spec) error {
	switch s := spec.(type) {
	case *ast.ImportSpec:
		name := ""
		if s.Name != nil {
			name = s.Name.Name
		}
		return add("import "+name+" "+s.Path.Value, false, s)
	case *ast.TypeSpec:
		return add("type "+s.Name.Name, s.Name.IsExported(), s)
	case *ast.ValueSpec:
		// One entry per name, each printing the whole spec: a change to a
		// shared type or value changes every name it declares.
		for _, n := range s.Names {
			if err := add(tok.String()+" "+n.Name, n.IsExported(), s); err != nil {
				return err
			}
		}
	}
	return nil
}

func stripNoise(f *ast.File) {
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			n.Doc, n.Body = nil, nil
		case *ast.FuncLit:
			n.Body = &ast.BlockStmt{}
		case *ast.GenDecl:
			n.Doc = nil
		case *ast.TypeSpec:
			n.Doc, n.Comment = nil, nil
		case *ast.ValueSpec:
			n.Doc, n.Comment = nil, nil
		case *ast.ImportSpec:
			n.Doc, n.Comment = nil, nil
		case *ast.Field:
			n.Doc, n.Comment = nil, nil
		}
		return true
	})
	f.Comments = nil
}
