// Package ignoredfiles parses the Go files a build leaves out of a package,
// once and in parallel, for the analyzers that check them.
package ignoredfiles

import (
	"go/ast"
	"go/parser"
	"reflect"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
)

// File is one of the package's ignored files. AST is nil when Name is not
// a Go file or does not parse.
type File struct {
	Name string
	AST  *ast.File
}

var Analyzer = &analysis.Analyzer{
	Name:       "ignoredfiles",
	Doc:        "parse the Go files the build ignores",
	Run:        run,
	ResultType: reflect.TypeFor[[]File](),
}

// run parses with the comments and without object resolution, which is all
// directive and buildtag read; each used to parse every file again, which
// took most of the time spent on golang.org/x/sys/unix and its hundreds of
// files for other platforms.
func run(pass *analysis.Pass) (any, error) {
	files := make([]File, len(pass.IgnoredFiles))
	work := make(chan int)
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(files)) {
		wg.Go(func() {
			for i := range work {
				name := pass.IgnoredFiles[i]
				files[i].Name = name
				if !strings.HasSuffix(name, ".go") {
					continue
				}
				if f, err := parser.ParseFile(pass.Fset, name, nil, parser.ParseComments|parser.SkipObjectResolution); err == nil {
					files[i].AST = f
				}
			}
		})
	}
	for i := range files {
		work <- i
	}
	close(work)
	wg.Wait()
	return files, nil
}
