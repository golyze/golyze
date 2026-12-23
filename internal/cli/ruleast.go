package cli

import (
	"errors"
	"flag"
	"fmt"
	"go/scanner"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/pattern"
)

var ruleASTCommand = command{
	name:    "rule ast",
	usage:   "golyze rule ast <file.go>[:line]",
	minArgs: 1,
	maxArgs: 1,
	setup:   func(*flag.FlagSet) runFunc { return ruleAST },
}

// ruleAST prints what a pattern rule sees in a file.
func ruleAST(inv invocation) int {
	stderr := inv.stderr
	file, line := splitLine(inv.args[0])
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(file)
	}
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", printableLines(err.Error(), "  "))
		return 2
	}
	t := pattern.NewTester()
	var src *pattern.Source
	if file != "-" {
		if src, err = packageSource(t, file, data, stderr); err != nil {
			fmt.Fprintln(stderr, "golyze:", printableLines(err.Error(), "  "))
			return 2
		}
	}
	if src == nil {
		if src, err = t.Snippet(string(data)); err != nil {
			fmt.Fprintf(stderr, "golyze: %s:%s\n", printable(file), printableLines(err.Error(), "  "))
			return 2
		}
	}
	if err := src.Print(inv.stdout, line); err != nil {
		fmt.Fprintf(stderr, "golyze: %s: %v\n", printable(inv.args[0]), err)
		return 2
	}
	return 0
}

// splitLine takes the line off file.go:6. A file of that whole name comes
// first.
func splitLine(arg string) (string, int) {
	i := strings.LastIndexByte(arg, ':')
	if i < 0 {
		return arg, 0
	}
	n, err := strconv.Atoi(arg[i+1:])
	if _, statErr := os.Stat(arg); err != nil || n <= 0 || statErr == nil {
		return arg, 0
	}
	return arg[:i], n
}

// packageSource checks a file with its package. It returns nil for a file to
// check alone, and says so on stderr when the file looks like part of one.
func packageSource(t *pattern.Tester, file string, data []byte, stderr io.Writer) (*pattern.Source, error) {
	if !strings.HasSuffix(file, ".go") || !pattern.HasPackageClause(string(data)) {
		return nil, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	// Only the build tags are wanted, and a rule can be written beside a
	// golyze.yaml that does not load yet.
	var tags []string
	if cfg, err := loadConfig("", dir); err != nil {
		fmt.Fprintln(stderr, "golyze: build tags of golyze.yaml are not used:", printableLines(err.Error(), "  "))
	} else {
		tags = cfg.Tags
	}
	cgoDir := cache.DefaultDir()
	if cgoDir != "" {
		cgoDir = filepath.Join(cgoDir, "cgo")
	}
	src, err := t.Package(file, tags, cgoDir)
	// A file that does not parse is as broken alone.
	var syntax scanner.ErrorList
	if errors.As(err, &syntax) {
		return nil, err
	}
	if err != nil {
		fmt.Fprintf(stderr, "golyze: %s is checked alone, so names of its package can differ from golyze run: %s\n", printable(file), printableLines(err.Error(), "  "))
		return nil, nil
	}
	return src, nil
}
