package linters

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/token"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
)

func init() { register(lllLinter()) }

func lllLinter() *Linter {
	lineLength, tabWidth := 120, 1
	a := &analysis.Analyzer{
		Name: "lll",
		Doc:  "Reports long lines",
		Run: func(pass *analysis.Pass) (any, error) {
			spaces := strings.Repeat(" ", tabWidth)
			for _, file := range pass.Files {
				position, ok := cxGoFilePosition(pass, file)
				if !ok {
					continue
				}
				src, err := os.ReadFile(position.Filename)
				if err != nil {
					return nil, fmt.Errorf("can't open file %s: %w", position.Filename, err)
				}
				nonAdj := pass.Fset.PositionFor(file.Pos(), false)
				ft := pass.Fset.File(file.Pos())
				lineStart := func(n int) token.Pos { return ft.LineStart(n + nonAdj.Line - position.Line) }

				lineNumber, multiImport := 0, false
				scanner := bufio.NewScanner(bytes.NewReader(src))
				for scanner.Scan() {
					lineNumber++
					line := strings.ReplaceAll(scanner.Text(), "\t", spaces)
					if strings.HasPrefix(line, "//go:") {
						continue
					}
					if strings.HasPrefix(line, "import") {
						multiImport = strings.HasSuffix(line, "(")
						continue
					}
					if multiImport {
						if line == ")" {
							multiImport = false
						}
						continue
					}
					if n := utf8.RuneCountInString(line); n > lineLength {
						pass.Report(analysis.Diagnostic{
							Pos:     lineStart(lineNumber),
							Message: fmt.Sprintf("The line is %d characters long, which exceeds the maximum of %d characters.", n, lineLength),
						})
					}
				}
				if err := scanner.Err(); err != nil {
					// A generated file may hold a line longer than the scanner's
					// buffer; report it as long rather than failing the run.
					if !errors.Is(err, bufio.ErrTooLong) || lineLength >= bufio.MaxScanTokenSize {
						return nil, fmt.Errorf("can't scan file %s: %w", position.Filename, err)
					}
					pass.Report(analysis.Diagnostic{
						Pos:     lineStart(lineNumber),
						Message: fmt.Sprintf("line is more than %d characters", bufio.MaxScanTokenSize),
					})
				}
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "lll"}
	l.Checks = []*Check{{Name: "long-line", Analyzer: a, Default: true, Doc: "Report lines longer than the limit."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("lll/"+name, o, map[string]any{"line-length": &lineLength, "tab-width": &tabWidth}); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
