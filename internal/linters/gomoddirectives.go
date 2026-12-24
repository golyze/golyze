package linters

import (
	"context"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/ldez/gomoddirectives"
	"github.com/ldez/grignotin/gomod"
	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
)

func init() { register(gomoddirectivesLinter()) }

var gomoddirectivesOpts gomoddirectives.Options

// goModReports holds the findings of each go.mod, as a func() (goModReport,
// error). Every package of the module reports them, and the run keeps one of
// each: a package that left them to another would have a cache entry without
// them, which a later run of that package alone would take for a clean go.mod.
var goModReports sync.Map

type goModReport struct {
	data    []byte
	reasons []gomoddirectives.Result
}

func readGoMod(goMod string) (goModReport, error) {
	data, err := readGoModFile(goMod)
	if err != nil {
		return goModReport{}, err
	}
	file, err := modfile.Parse(goMod, data, nil)
	if err != nil {
		return goModReport{}, fmt.Errorf("parse %s: %w", goMod, err)
	}
	return goModReport{data, gomoddirectives.AnalyzeFile(file, gomoddirectivesOpts)}, nil
}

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
		read, _ := goModReports.LoadOrStore(goMod, sync.OnceValues(func() (goModReport, error) { return readGoMod(goMod) }))
		found, err := read.(func() (goModReport, error))()
		if err != nil || len(found.reasons) == 0 {
			return nil, err
		}
		tf := pass.Fset.AddFile(goMod, -1, len(found.data))
		tf.SetLinesForContent(found.data)
		for _, r := range found.reasons {
			pass.Report(analysis.Diagnostic{Pos: runeColumn(tf, found.data, r.Start.Line, r.Start.Column), Message: r.Reason})
		}
		return nil, nil
	},
}

// mainModules are the go.mod files of the modules `go list -m` names in the
// working directory: golangci-lint checks only those, and not the other
// modules of a repository.
var mainModules = sync.OnceValue(func() map[string]bool {
	set := map[string]bool{}
	info, err := gomod.GetModuleInfo(context.Background()) //golyze:ignore local/linter-input -- a package of any other module has the module's version in its key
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
		Name: "go-mod-directive", Analyzer: gomoddirectivesAnalyzer, Default: true, GoMod: true,
		Doc: "Report replace, retract, exclude and other go.mod directives that are not allowed.",
	}}
	l.Declare = sameOptions(l, func() []Option {
		o := &gomoddirectivesOpts
		return []Option{
			option("replace-allow-list", &o.ReplaceAllowList), option("replace-local", &o.ReplaceAllowLocal),
			option("replace-allow-all", &o.ReplaceAllowAll), option("exclude-forbidden", &o.ExcludeForbidden),
			option("ignore-forbidden", &o.IgnoreForbidden), option("retract-allow-no-explanation", &o.RetractAllowNoExplanation),
			option("toolchain-forbidden", &o.ToolchainForbidden), option("tool-forbidden", &o.ToolForbidden),
			option("go-debug-forbidden", &o.GoDebugForbidden), option("check-module-path", &o.CheckModulePath),
			parsedOption("toolchain-pattern", StringType, "", &o.ToolchainPattern, optionalPattern),
			parsedOption("go-version-pattern", StringType, "", &o.GoVersionPattern, optionalPattern),
		}
	})
	l.Forget = goModReports.Clear
	return l
}

// goModOf finds the go.mod of the pass's package, the way the go command
// does: the nearest one above the package's files.
func goModOf(pass *analysis.Pass) string {
	for _, name := range sourceNames(pass) {
		if root := load.ModuleRoot(filepath.Dir(name)); root != "" {
			return filepath.Join(root, "go.mod")
		}
	}
	return ""
}

// sourceNames lists the files that the package was written in. Those that cgo
// made are in a cache, and name their source in a //line directive. In other
// files such a directive can name a file of another module.
func sourceNames(pass *analysis.Pass) []string {
	var names []string
	for _, f := range pass.Files {
		name := pass.Fset.PositionFor(f.Pos(), false).Filename
		if base := filepath.Base(name); filepath.Ext(base) != ".go" || base == "_cgo_gotypes.go" || strings.HasSuffix(base, ".cgo1.go") {
			name = pass.Fset.PositionFor(f.Pos(), true).Filename
			if filepath.Base(name) == "_cgo_gotypes.go" {
				continue
			}
		}
		names = append(names, original(name))
	}
	return names
}

// moduleRoot is what paths in messages are relative to, where the configuration
// sees it. golangci-lint takes the working directory, which a cached message
// would keep in a run from another.
func moduleRoot(pass *analysis.Pass) string {
	if goMod := goModOf(pass); goMod != "" {
		return filepath.Dir(Place(goMod))
	}
	for _, name := range sourceNames(pass) {
		return filepath.Dir(Place(name))
	}
	return ""
}

// readGoModFile reads the go.mod that goModOf found. A check that calls it must
// not set IgnoresGoMod.
func readGoModFile(goMod string) ([]byte, error) {
	return os.ReadFile(goMod) //golyze:ignore local/linter-input -- the go.mod of a package is in the key of its entry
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

// optionalPattern reads a regular expression; the empty one is none.
func optionalPattern(v any) (*regexp.Regexp, error) {
	s, err := stringOpt(v)
	if err != nil || s == "" {
		return nil, err
	}
	return regexp.Compile(s)
}
