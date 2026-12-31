package linters

import (
	"embed"
	"go/parser"
	"go/token"
	"strings"

	"golang.org/x/tools/txtar"
)

// examples has a file for each rule of `golyze:recommended`. Its comment says
// why the code goes wrong and what to do. The files in bad have one finding, and
// those in good have none, which a test of internal/cli checks.
//
//go:embed examples
var examples embed.FS

// Example shows what a rule reports.
type Example struct {
	// Why says what goes wrong, and what to do instead. Code is in backticks.
	Why string
	// Bad has a finding of the rule, and Good has none. Both leave out the
	// package clause and the imports.
	Bad, Good string
	// Assembly: the code has assembly in it.
	Assembly bool
}

// Example returns the example of the check, or nil when it has none.
func (c *Check) Example() *Example {
	a := c.exampleFiles()
	if a == nil {
		return nil
	}
	e := &Example{Why: strings.Join(strings.Fields(string(a.Comment)), " ")}
	for _, f := range a.Files {
		dir, name, _ := strings.Cut(f.Name, "/")
		code := &e.Good
		if dir == "bad" {
			code = &e.Bad
		}
		text := string(f.Data)
		if strings.HasSuffix(name, ".s") {
			e.Assembly = true
			text = "// " + name + "\n" + text
		} else {
			text = withoutImports(text)
		}
		if *code != "" {
			*code += "\n"
		}
		*code += strings.TrimSpace(text) + "\n"
	}
	return e
}

// ExampleFiles returns the files of the example of the check by their names,
// which start with bad/ or good/.
func (c *Check) ExampleFiles() map[string]string {
	files := map[string]string{}
	if a := c.exampleFiles(); a != nil {
		for _, f := range a.Files {
			files[f.Name] = string(f.Data)
		}
	}
	return files
}

func (c *Check) exampleFiles() *txtar.Archive {
	data, err := examples.ReadFile("examples/" + c.ID() + ".txtar")
	if err != nil {
		return nil
	}
	return txtar.Parse(data)
}

// withoutImports returns a Go file from behind its imports on. It keeps them when
// they are what the example is about, as the C code above `import "C"` is.
func withoutImports(text string) string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", text, parser.ImportsOnly)
	if err != nil {
		return text
	}
	end := f.Name.End()
	for _, s := range f.Imports {
		if s.Path.Value == `"C"` {
			return text[fset.Position(f.Name.End()).Offset:]
		}
	}
	for _, d := range f.Decls {
		end = d.End()
	}
	return text[fset.Position(end).Offset:]
}
