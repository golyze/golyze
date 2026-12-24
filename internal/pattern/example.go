package pattern

import (
	"cmp"
	"errors"
	"fmt"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/imports"
	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/report"
)

// Example is code that a rule reports. In a rule file it is the code alone, or
// a mapping of code and fixed.
type Example struct {
	Code string
	// Fixed is the code with the fixes of the rule, or "" when the rule file
	// does not say.
	Fixed string
}

// UnmarshalYAML reads both forms.
func (e *Example) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return n.Decode(&e.Code)
	}
	for i := 0; i < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		into := &e.Code
		switch k.Value {
		case "code":
		case "fixed":
			into = &e.Fixed
		default:
			return fmt.Errorf("line %d: an invalid example has the keys code and fixed, not %q", k.Line, k.Value)
		}
		if err := v.Decode(into); err != nil {
			return err
		}
		if strings.TrimSpace(*into) == "" {
			return fmt.Errorf("line %d: %s is empty", k.Line, k.Value)
		}
	}
	if e.Code == "" {
		return fmt.Errorf("line %d: the example has no code", n.Line)
	}
	return nil
}

// loadFix reads the keys of a rule file that are about its fix.
func (r *Rule) loadFix(f *file) error {
	if f.Fix == nil {
		if f.FixSafety != "" {
			return errors.New("fix-safety needs the key fix")
		}
		for i, ex := range r.Invalid {
			if ex.Fixed != "" {
				return fmt.Errorf("examples: invalid[%d]: fixed needs the key fix", i)
			}
		}
		return nil
	}
	switch f.FixSafety {
	case "", "suggestion":
	case "safe":
		r.FixSafe = true
	default:
		return fmt.Errorf("fix-safety: %q is neither safe nor suggestion", f.FixSafety)
	}
	var err error
	if r.fix, err = parseFix(*f.Fix, r.pattern); err != nil {
		return fmt.Errorf("fix: %v", err)
	}
	r.pattern.marks = true
	r.Written.Fix = *f.Fix
	return nil
}

// Fixable reports whether the rule has a fix.
func (r *Rule) Fixable() bool { return r.fix != nil }

// Finding is what a rule reports in a source text.
type Finding struct {
	Message string
	// Pos is where the match starts, in the file as its author has it. Only
	// the findings of a Source have it.
	Pos token.Position
	pos token.Pos
	// Fixed are the lines that the fix changes, as they are afterwards. NoFix
	// says why a match has none, when the rule has a fix. One finding can have
	// both: that of a block with several matches.
	Fixed string
	NoFix error
	edits []report.Edit
}

// maxFixes is how many times the fixes of an example are applied, as often as
// golyze run does it.
const maxFixes = 10

// checkFixed applies the fixes of the rule to an example until none is left,
// as golyze run does, and says how the result differs from what the example
// says. res is what the rule finds in the example.
func checkFixed(ex Example, res result, opts map[string]any, run runFunc) (string, error) {
	src := ex.Code
	for range maxFixes {
		files, noFix, err := applyFixes(res.text, res.findings)
		if err != nil {
			return "", err
		}
		if len(files) == 0 {
			if sameCode(src, ex.Fixed) {
				return "", nil
			}
			diff := fmt.Sprintf("is fixed to:\n%s\n  and not to:\n%s", indent(snippet(src, ex.Code)), indent(ex.Fixed))
			if noFix != nil {
				diff += "\n  a finding is left without a fix: " + noFix.Error()
			}
			return diff, nil
		}
		src = string(files[0].After)
		var ran bool
		if res, ran, err = run(src, opts); err != nil || !ran {
			return "", err
		}
	}
	return fmt.Sprintf("still has something to fix after %d fixes:\n%s", maxFixes, indent(snippet(src, ex.Code))), nil
}

// shown fills in what the fix of each finding makes of its lines.
func shown(res result) []Finding {
	out := slices.Clone(res.findings)
	for i := range out {
		f := &out[i]
		if len(f.edits) == 0 {
			continue
		}
		files, noFix, err := applyFixes(res.text, res.findings[i:i+1])
		if f.NoFix = cmp.Or(err, noFix); len(files) > 0 {
			f.Fixed = fixedLines(files[0], f.edits)
		}
	}
	return out
}

// applyFixes applies the fixes of the findings in text, and returns no file
// when nothing changes. noFix says why a finding was not fixed.
func applyFixes(text string, findings []Finding) (files []fix.File, noFix, err error) {
	var fixes []*report.Fix
	for _, f := range findings {
		if len(f.edits) > 0 {
			fixes = append(fixes, &report.Fix{Edits: f.edits})
		}
		if f.NoFix != nil {
			noFix = f.NoFix
		}
	}
	files, applied, err := fix.Apply(func(string) ([]byte, error) { return []byte(text), nil }, fixes)
	if slices.Contains(applied, false) && noFix == nil {
		noFix = errKept
	}
	return files, noFix, err
}

var errKept = errors.New("it would change which code a //golyze:ignore covers")

// fixedLines returns the lines of a file that edits changed, as they are
// afterwards, without their common indentation.
func fixedLines(f fix.File, edits []report.Edit) string {
	before, after := string(f.Before), strings.Split(string(f.After), "\n")
	last := edits[len(edits)-1].End
	// Whole lines, not only those that differ: a fix can keep a line in its
	// middle or at its end.
	start := strings.Count(before[:edits[0].Start], "\n")
	after = after[start:max(start, len(after)-strings.Count(before[last:], "\n"))]
	tabs := -1
	for _, l := range after {
		if n := len(l) - len(strings.TrimLeft(l, "\t")); l != "" && (tabs < 0 || n < tabs) {
			tabs = n
		}
	}
	for i, l := range after {
		after[i] = l[min(max(tabs, 0), len(l)):]
	}
	return strings.Join(after, "\n")
}

// snippet returns src as its author would write it: without the package
// clause and the imports, when code leaves them out.
func snippet(src, code string) string {
	if HasPackageClause(code) {
		return src
	}
	return strings.TrimSpace(src[afterImports(src):])
}

// afterImports returns where the declarations after the imports start.
func afterImports(src string) int {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ImportsOnly)
	if err != nil {
		return 0
	}
	end := f.Name.End()
	for _, d := range f.Decls {
		end = d.End()
	}
	return fset.PositionFor(end, false).Offset
}

// sameCode reports whether two sources have the same code after their imports,
// however it is laid out.
func sameCode(a, b string) bool {
	return slices.Equal(tokens(a), tokens(b))
}

func tokens(src string) []string {
	src = withPackage(src)
	// gofmt changes tokens too, such as 0XFF.
	if b, err := format.Source([]byte(src)); err == nil {
		src = string(b)
	}
	src = src[afterImports(src):]
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(src))
	s.Init(file, []byte(src), nil, scanner.ScanComments)
	var out []string
	for {
		_, tok, lit := s.Scan()
		text := tok.String()
		switch tok {
		case token.EOF:
			return out
		case token.SEMICOLON: // written, or a line break
		case token.RPAREN, token.RBRACE:
			// A line break before it needs one of these.
			for len(out) > 0 && (out[len(out)-1] == ";" || out[len(out)-1] == ",") {
				out = out[:len(out)-1]
			}
		default:
			if lit != "" {
				text = lit
			}
		}
		if tok == token.SEMICOLON && (len(out) == 0 || out[len(out)-1] == ";") {
			continue
		}
		out = append(out, text)
	}
}

// goimports adds the imports that src needs, removes those it does not, and
// formats it. It returns src when it cannot be parsed.
func goimports(src string) string {
	fixed, err := imports.Process("example.go", []byte(src), &imports.Options{Comments: true, TabIndent: true, TabWidth: 8})
	if err != nil {
		return src
	}
	return string(fixed)
}

// editsOf places the edits of a diagnostic in the only file of an example.
func editsOf(fset *token.FileSet, d analysis.Diagnostic) []report.Edit {
	var out []report.Edit
	for _, f := range d.SuggestedFixes {
		for _, e := range f.TextEdits {
			file := fset.File(e.Pos)
			out = append(out, report.Edit{File: file.Name(), Start: file.Offset(e.Pos), End: file.Offset(e.End), Text: string(e.NewText)})
		}
	}
	return out
}
