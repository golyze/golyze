package check

import (
	"bytes"
	"errors"
	"go/ast"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/report"
)

// Preparse parses, while go list runs, the files it will most likely list
// for the roots, so that their parse tasks find them done. go list stays
// the source of truth: a file parsed here is used only by a ModeFull unit
// that go list gives it to, and by one unit only, since a unit below
// ModeFull removes function bodies from its syntax. The unit has to be a
// root: with another one that holds the same files, which of the two gets
// a file would differ between runs.
type Preparse struct {
	fset    *token.FileSet
	ctxt    *gobuild.Context
	mu      sync.Mutex
	files   map[string]*preparsed
	stopped bool
	workers sync.WaitGroup
}

type preparsed struct {
	done  chan struct{}
	file  *ast.File
	text  report.TextID
	err   error
	taken bool
}

var errExcluded = errors.New("excluded by the build context")

// StartPreparse parses, with procs goroutines, the Go files that ctxt
// includes in the directories walk calls its function with. walk runs in
// a goroutine of its own and may call its function concurrently.
func StartPreparse(fset *token.FileSet, ctxt *gobuild.Context, procs int, walk func(func(dir string, entries []fs.DirEntry))) *Preparse {
	pp := &Preparse{fset: fset, ctxt: ctxt, files: map[string]*preparsed{}}
	jobs := make(chan []string, 256)
	go func() {
		defer close(jobs)
		walk(func(dir string, entries []fs.DirEntry) {
			var plain, tests []string
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() || !strings.HasSuffix(name, ".go") {
					continue
				}
				if strings.HasSuffix(name, "_test.go") {
					tests = append(tests, filepath.Join(dir, name))
				} else {
					plain = append(plain, filepath.Join(dir, name))
				}
			}
			// go list gives a package its files in this order; parsed in
			// it, they get positions in the order a parse task gives them.
			slices.Sort(plain)
			slices.Sort(tests)
			if names := append(plain, tests...); len(names) > 0 && !pp.isStopped() {
				jobs <- names
			}
		})
	}()
	for range procs {
		pp.workers.Go(func() {
			for names := range jobs {
				for _, name := range names {
					if !pp.parse(name) {
						break
					}
				}
			}
		})
	}
	return pp
}

func (pp *Preparse) isStopped() bool {
	pp.mu.Lock()
	defer pp.mu.Unlock()
	return pp.stopped
}

// parse parses the file unless a unit claimed it first, and reports
// whether to go on.
func (pp *Preparse) parse(name string) bool {
	pp.mu.Lock()
	if pp.stopped {
		pp.mu.Unlock()
		return false
	}
	if pp.files[name] != nil {
		pp.mu.Unlock()
		return true
	}
	e := &preparsed{done: make(chan struct{})}
	pp.files[name] = e
	pp.mu.Unlock()
	defer close(e.done)
	src, err := os.ReadFile(name)
	if err != nil || !pp.matches(name, src) {
		e.err = errExcluded
		return true
	}
	e.text = report.IDOf(src)
	e.file, e.err = parser.ParseFile(pp.fset, name, src, parser.ParseComments)
	return true
}

func (pp *Preparse) matches(name string, src []byte) bool {
	c := *pp.ctxt
	c.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
	ok, err := c.MatchFile(filepath.Dir(name), filepath.Base(name))
	return err == nil && ok
}

// Stop keeps the goroutines from starting on more files; those being
// parsed are finished.
func (pp *Preparse) Stop() {
	if pp == nil {
		return
	}
	pp.mu.Lock()
	pp.stopped = true
	pp.mu.Unlock()
}

// take returns the file parsed from name and the ID of its text, waiting if it
// is being parsed, and claims it so that it is not parsed later.
func (pp *Preparse) take(name string) (*ast.File, report.TextID, error, bool) {
	pp.mu.Lock()
	e := pp.files[name]
	if e == nil {
		pp.files[name] = &preparsed{taken: true}
		pp.mu.Unlock()
		return nil, report.TextID{}, nil, false
	}
	if e.taken {
		pp.mu.Unlock()
		return nil, report.TextID{}, nil, false
	}
	e.taken = true
	pp.mu.Unlock()
	<-e.done
	f, err := e.file, e.err
	e.file = nil
	if err == errExcluded {
		return nil, report.TextID{}, nil, false
	}
	return f, e.text, err, true
}
