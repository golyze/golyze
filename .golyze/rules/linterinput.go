package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

// inputs are functions that read something from outside the program.
var inputs = map[string]bool{
	"os.Environ":                 true,
	"os.Getenv":                  true,
	"os.Getwd":                   true,
	"os.LookupEnv":               true,
	"os.Lstat":                   true,
	"os.Open":                    true,
	"os.OpenFile":                true,
	"os.ReadDir":                 true,
	"os.ReadFile":                true,
	"os.Stat":                    true,
	"os/exec.Command":            true,
	"os/exec.CommandContext":     true,
	"path/filepath.Abs":          true,
	"path/filepath.EvalSymlinks": true,
	"path/filepath.Glob":         true,
	"path/filepath.Walk":         true,
	"path/filepath.WalkDir":      true,
}

// LinterInput is the rule local/linterinput. golyze.yaml turns it on for
// internal/linters only: the other packages read what a run depends on, and
// record it.
var LinterInput = &analysis.Analyzer{
	Name: "linterinput",
	Doc:  "report what a linter reads without the cache of golyze seeing it",
	Run: calls(
		"The cache does not see what a linter reads by itself, so a change to it leaves an old result.",
		"Take it from the pass.",
		func(pass *analysis.Pass, call *ast.CallExpr) bool { return inputs[callee(pass, call)] },
	),
}
