package linters

import (
	"context"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"unicode/utf8"

	"github.com/ldez/gomoddirectives"
	"github.com/ldez/grignotin/gomod"
	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/analysis"
)

func init() { register(gomoddirectivesLinter()) }

var gomoddirectivesOpts gomoddirectives.Options

// moduleReported records the go.mod files a module-level analyzer has
// already reported on: it runs on every package, but go.mod is checked
// once per run.
var moduleReported sync.Map

var gomoddirectivesAnalyzer = &analysis.Analyzer{
	Name: "gomoddirectives",
	Doc:  "Manage the use of 'replace', 'retract', and 'excludes' directives in go.mod.",
	Run: func(pass *analysis.Pass) (any, error) {
		goMod := goModOf(pass)
		if goMod == "" {
			return nil, nil
		}
		if !gomoddirectivesMain(goMod) {
			return nil, nil
		}
		if _, done := moduleReported.LoadOrStore("gomoddirectives "+goMod, true); done {
			return nil, nil
		}
		data, err := os.ReadFile(goMod)
		if err != nil {
			return nil, err
		}
		file, err := modfile.Parse(goMod, data, nil)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", goMod, err)
		}
		tf := pass.Fset.AddFile(goMod, -1, len(data))
		tf.SetLinesForContent(data)
		for _, r := range gomoddirectives.AnalyzeFile(file, gomoddirectivesOpts) {
			pass.Report(analysis.Diagnostic{Pos: runeColumn(tf, data, r.Start.Line, r.Start.Column), Message: r.Reason})
		}
		return nil, nil
	},
}

// mainModules are the go.mod files of the modules `go list -m` names in the
// working directory: golangci-lint checks only those, and not the other
// modules of a repository.
var mainModules = sync.OnceValue(func() map[string]bool {
	set := map[string]bool{}
	info, err := gomod.GetModuleInfo(context.Background())
	if err != nil {
		return set
	}
	for _, m := range info {
		set[filepath.Clean(m.GoMod)] = true
	}
	return set
})

func gomoddirectivesMain(goMod string) bool { return mainModules()[filepath.Clean(goMod)] }

func gomoddirectivesLinter() *Linter {
	l := &Linter{Name: "gomoddirectives", Reporter: true}
	l.Checks = []*Check{{
		Name: "go-mod-directive", Analyzer: gomoddirectivesAnalyzer, Default: true,
		Doc: "Report replace, retract, exclude and other go.mod directives that are not allowed.",
	}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, given := range opts {
			id := "gomoddirectives/" + name
			var toolchainPattern, goVersionPattern string
			o := gomoddirectivesOpts
			if err := setOptions(id, given, map[string]any{
				"replace-allow-list": &o.ReplaceAllowList, "replace-local": &o.ReplaceAllowLocal,
				"replace-allow-all": &o.ReplaceAllowAll, "exclude-forbidden": &o.ExcludeForbidden,
				"ignore-forbidden": &o.IgnoreForbidden, "retract-allow-no-explanation": &o.RetractAllowNoExplanation,
				"toolchain-forbidden": &o.ToolchainForbidden, "toolchain-pattern": &toolchainPattern,
				"tool-forbidden": &o.ToolForbidden, "go-debug-forbidden": &o.GoDebugForbidden,
				"go-version-pattern": &goVersionPattern, "check-module-path": &o.CheckModulePath,
			}); err != nil {
				return err
			}
			for _, p := range []struct {
				option, pattern string
				dst             **regexp.Regexp
			}{{"toolchain-pattern", toolchainPattern, &o.ToolchainPattern}, {"go-version-pattern", goVersionPattern, &o.GoVersionPattern}} {
				if p.pattern == "" {
					continue
				}
				re, err := regexp.Compile(p.pattern)
				if err != nil {
					return fmt.Errorf("%s: option %q: %v", id, p.option, err)
				}
				*p.dst = re
			}
			gomoddirectivesOpts = o
		}
		return nil
	}
	return l
}

// goModOf finds the go.mod of the pass's package, the way the go command
// does: the nearest one above the package's files.
func goModOf(pass *analysis.Pass) string {
	if len(pass.Files) == 0 {
		return ""
	}
	dir := filepath.Dir(pass.Fset.PositionFor(pass.Files[0].Pos(), false).Filename)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "go.mod")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// runeColumn returns the position of a 1-based line and rune column.
func runeColumn(tf *token.File, data []byte, line, col int) token.Pos {
	if line < 1 || line > tf.LineCount() {
		return token.NoPos
	}
	start := tf.Offset(tf.LineStart(line))
	off := start
	for n := 1; n < col && off < len(data) && data[off] != '\n'; n++ {
		_, size := utf8.DecodeRune(data[off:])
		off += size
	}
	return tf.Pos(off)
}
