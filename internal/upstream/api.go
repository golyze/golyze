package upstream

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// CheckAPI compares what the packages of a copy export with upstream. It looks
// at the copies that replace a module in go.mod: golyze builds the Go rules of a
// repository with them, and the author tests a rule with the original. A copy
// can export more than upstream, and leave out a package.
func (r *Records) CheckAPI(root string, sources map[Module]Source) ([]string, error) {
	mod, err := readGoMod(root)
	if err != nil {
		return nil, err
	}
	var p problems
	for _, rep := range mod.Replace {
		name, _ := copyAt(rep)
		c, ok := r.Copies[name]
		if !ok {
			continue // see CheckGoMod
		}
		src := sources[c.Module]
		if src.Dir == "" {
			return nil, fmt.Errorf("%s %s was not fetched", c.Module.Module, c.Version)
		}
		dir := filepath.Join(root, CopiesDir, name)
		files, err := filesIn(dir)
		if err != nil {
			return nil, err
		}
		packages := map[string]bool{}
		for f := range files {
			if strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, "_test.go") {
				packages[path.Dir(f)] = true
			}
		}
		for _, pkg := range slices.Sorted(maps.Keys(packages)) {
			if slices.Contains(strings.Split(pkg, "/"), "internal") {
				continue
			}
			has, err := exports(filepath.Join(dir, pkg))
			if err != nil {
				return nil, err
			}
			want, err := exports(filepath.Join(src.Dir, pkg))
			if err != nil {
				return nil, err
			}
			for _, decl := range slices.Sorted(maps.Keys(want)) {
				if !has[decl] {
					p.add("%s/%s/%s does not export what %s %s does, so a Go rule that uses it does not build in golyze: declare as upstream\n\t%s",
						CopiesDir, name, pkg, c.Module.Module, c.Version, strings.ReplaceAll(decl, "\n", "\n\t"))
				}
			}
		}
	}
	return p, nil
}

// exports returns the exported declarations of the package in dir, without
// comments and function bodies. A field of a struct is a declaration of its own.
// It is empty when there is no such package.
func exports(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	out := map[string]bool{}
	fset := token.NewFileSet()
	add := func(prefix string, n any) error {
		var b bytes.Buffer
		if err := printer.Fprint(&b, fset, n); err != nil {
			return err
		}
		out[prefix+b.String()] = true
		return nil
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		ast.FileExports(f)
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				d.Body = nil
				err = add("", d)
			case *ast.GenDecl:
				err = addSpecs(add, d)
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func addSpecs(add func(prefix string, n any) error, d *ast.GenDecl) error {
	for i, spec := range d.Specs {
		prefix := d.Tok.String() + " "
		switch s := spec.(type) {
		case *ast.TypeSpec:
			if st, ok := s.Type.(*ast.StructType); ok {
				for _, field := range st.Fields.List {
					names := field.Names
					if len(names) == 0 {
						names = []*ast.Ident{{Name: "(embedded)"}}
					}
					for _, name := range names {
						if err := add("field "+s.Name.Name+"."+name.Name+" ", field.Type); err != nil {
							return err
						}
					}
				}
				st.Fields.List, st.Incomplete = nil, false
			}
		case *ast.ValueSpec:
			if d.Tok == token.CONST && len(s.Values) == 0 {
				// The value comes from the position.
				prefix = fmt.Sprintf("%s%d after %s: ", prefix, i, firstName(d.Specs[0]))
			}
			for _, v := range s.Values {
				ast.Inspect(v, dropWork)
			}
		default:
			continue
		}
		if err := add(prefix, spec); err != nil {
			return err
		}
	}
	return nil
}

func firstName(s ast.Spec) string {
	if v, ok := s.(*ast.ValueSpec); ok && len(v.Names) > 0 {
		return v.Names[0].Name
	}
	return ""
}

// dropWork leaves out of the analyzers in a value how they come to their result.
func dropWork(n ast.Node) bool {
	lit, ok := n.(*ast.CompositeLit)
	if !ok {
		return true
	}
	if t, ok := lit.Type.(*ast.SelectorExpr); ok && t.Sel.Name == "Analyzer" {
		lit.Elts = slices.DeleteFunc(lit.Elts, func(e ast.Expr) bool {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				return false
			}
			key, ok := kv.Key.(*ast.Ident)
			return ok && slices.Contains([]string{"Requires", "Run", "FactTypes"}, key.Name)
		})
	}
	return true
}
