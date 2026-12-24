package linters

import (
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/golyze/golyze/internal/report"
)

const nilWrapErrors = `package errors

func Wrap(err error, message string) error                  { return nil }
func Wrapf(err error, format string, args ...any) error     { return nil }
func WrapWithDepth(depth int, err error, msg string) error  { return nil }
func WithMessage(err error, message string) error           { return nil }
func Annotate(err error, message string) error              { return nil }
func Annotatef(err error, format string, args ...any) error { return nil }
func Trace(err error) error                                 { return nil }
func WrapOther(other, replacement error) error              { return nil }
func WithStack(err error) error                             { return nil }
func New(message string) error                              { return nil }
`

const nilWrapCases = `package a

import (
	"fmt"
	"io"
	"log"
	"os"

	"github.com/pkg/errors"
)

type E struct{}

func (*E) Error() string { return "" }

var global error

func do() error           { return nil }
func ok() bool            { return true }
func take(*error)         {}
func pair() (int, error)  { return 0, nil }
func concrete() *E        { return nil }
func Wrap(error, string) error { return nil }

func issue(path string) ([]byte, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !ok() {
		return nil, fmt.Errorf("no certificate in %s: %w", path, err) // want ` + "`" + `^err is nil here, so the text of this error will contain %!w\(<nil>\)$` + "`" + `
	}
	if !ok() {
		return nil, errors.Wrap(err, "no certificate") // want ` + "`" + `^err is nil here, so errors.Wrap returns nil and the failure is lost$` + "`" + `
	}
	return pem, errors.Trace(err)
}

func wrappers() error {
	err := do()
	if err != nil {
		return err
	}
	_ = errors.Wrapf(err, "%d", 1)          // want "errors.Wrapf returns nil"
	_ = errors.WrapWithDepth(1, err, "x")   // want "errors.WrapWithDepth returns nil"
	_ = errors.WithMessage(err, "x")        // want "errors.WithMessage returns nil"
	_ = errors.Annotate(err, "x")           // want "errors.Annotate returns nil"
	_ = errors.Annotatef((err), "x")        // want "errors.Annotatef returns nil"
	_ = fmt.Errorf("%% %-5s %[2]w", "", err) // want "the text of this error"
	_ = errors.WithStack(err)
	_ = errors.WrapOther(err, io.EOF)
	_ = errors.Wrap(nil, "x")
	var other any = 1
	_ = fmt.Errorf("%v: %w", err, other)
	_ = fmt.Errorf("%*d %w", 3, 4, err)      // want "the text of this error"
	_ = fmt.Errorf("%-*.*f: %w", 1, 2, 3.0, err) // want "the text of this error"
	_ = fmt.Errorf("%[2]v %[1]w", err, other)    // want "the text of this error"
	_ = fmt.Errorf("%[2]w %[1]v", err, other)
	_ = fmt.Errorf("x: %w", nil)
	_ = fmt.Errorf("x: %v", err)
	_ = fmt.Errorf("%w: %w", err, io.EOF)
	_ = fmt.Errorf("%w: %v", io.EOF, err)
	_ = Wrap(err, "x")
	return nil
}

func conditions(a, b error) {
	if a == nil {
		_ = errors.Wrap(a, "x") // want "a is nil"
	} else {
		_ = errors.Wrap(a, "x")
	}
	_ = errors.Wrap(a, "x")
	if nil != a {
		return
	} else {
		_ = errors.Wrap(a, "x") // want "a is nil"
	}
	if b != nil || !ok() {
		_ = errors.Wrap(b, "x")
		return
	}
	_ = errors.Wrap(b, "x") // want "b is nil"
}

func shortCircuit(a error) bool {
	if a == nil && errors.Wrap(a, "x") != nil { // want "a is nil"
		return true
	}
	if !(a == nil && ok()) {
		_ = errors.Wrap(a, "x")
		return false
	}
	_ = errors.Wrap(a, "x") // want "a is nil"
	return a != nil || errors.Wrap(a, "x") == nil // want "a is nil"
}

func oneBranch(a error) {
	if ok() {
		if a != nil {
			return
		}
	}
	_ = errors.Wrap(a, "x")
}

func assignments() {
	var a error
	_ = errors.Wrap(a, "x") // want "a is nil"
	b := a
	_ = errors.Wrap(b, "x") // want "b is nil"
	a = do()
	_ = errors.Wrap(a, "x")
	a = nil
	_ = errors.Wrap(a, "x") // want "a is nil"
	_, a = pair()
	_ = errors.Wrap(a, "x")
	a = errors.Wrap(b, "x") // want "b is nil"
	_ = errors.Wrap(a, "x")
	var e error = concrete()
	_ = errors.Wrap(e, "x")
	var p *E
	if p == nil {
		_ = errors.Wrap(p, "x")
	}
	if global == nil {
		_ = errors.Wrap(global, "x")
	}
}

func named() (err error) {
	if ok() {
		return errors.Wrap(err, "x") // want "err is nil"
	}
	err = do()
	return errors.Wrap(err, "x")
}

func exits() {
	a, b, c := do(), do(), do()
	if a != nil {
		log.Fatalf("%v", a)
	}
	_ = errors.Wrap(a, "x") // want "a is nil"
	if b != nil {
		os.Exit(1)
	}
	_ = errors.Wrap(b, "x") // want "b is nil"
	if c != nil {
		panic(c)
	}
	_ = errors.Wrap(c, "x") // want "c is nil"
}

func loops() {
	err := do()
	if err != nil {
		return
	}
	for ok() {
		_ = errors.Wrap(err, "x") // want "err is nil"
	}
	for range 3 {
		_ = errors.Wrap(err, "x")
		err = do()
	}
	_ = errors.Wrap(err, "x")
	for {
		err = do()
		if err == nil {
			break
		}
	}
	_ = errors.Wrap(err, "x") // want "err is nil"
	for {
		err = do()
		if ok() {
			break
		}
		if err != nil {
			return
		}
	}
	_ = errors.Wrap(err, "x")
	if err != nil {
		return
	}
	for _, err = range []error{do()} {
	}
	_ = errors.Wrap(err, "x")
}

func labels(a error) {
	if a != nil {
		return
	}
	b := do()
outer:
	for ok() {
		switch {
		case ok():
			break outer
		}
		b = nil
	}
	_ = errors.Wrap(b, "x")
	_ = errors.Wrap(a, "x") // want "a is nil"
}

func switches(a, b error) {
	switch {
	case a != nil:
		return
	case ok():
		_ = errors.Wrap(a, "x") // want "a is nil"
	default:
		_ = errors.Wrap(a, "x") // want "a is nil"
	}
	_ = errors.Wrap(a, "x") // want "a is nil"
	switch b {
	case nil:
		_ = errors.Wrap(b, "x") // want "b is nil"
	case io.EOF:
		_ = errors.Wrap(b, "x")
	}
	_ = errors.Wrap(b, "x")
	switch {
	case b == nil:
		fallthrough
	case ok():
		_ = errors.Wrap(b, "x")
	}
	switch {
	default:
		_ = errors.Wrap(b, "x") // want "b is nil"
	case b != nil:
		return
	}
}

func typeSwitch(a error) {
	switch a.(type) {
	case nil:
		_ = errors.Wrap(a, "x") // want "a is nil"
	case *E:
		_ = errors.Wrap(a, "x")
		return
	}
	_ = errors.Wrap(a, "x")
}

func selects(c chan error) {
	var a error
	select {
	case a = <-c:
		_ = errors.Wrap(a, "x")
	default:
		_ = errors.Wrap(a, "x") // want "a is nil"
	}
	_ = errors.Wrap(a, "x")
}

func closures() {
	var a, b, c error
	set := func() { a = do() }
	set()
	_ = errors.Wrap(a, "x")
	take(&b)
	_ = errors.Wrap(b, "x")
	// A closure may run after c has changed.
	f := func() {
		_ = errors.Wrap(c, "x")
		d := do()
		if d == nil {
			_ = errors.Wrap(d, "x") // want "d is nil"
		}
	}
	c = do()
	f()
}

// A type parameter can be a struct, whose zero value is no nil error.
func generic[T error]() (named T) {
	var zero T
	_ = errors.Wrap(zero, "x")
	_ = errors.Wrap(named, "x")
	_ = fmt.Errorf("%w", zero)
	return named
}

// What a closure reads from around it can change while it runs.
func rangeOverFunc() {
	var err error
	seq := func(yield func(int) bool) {
		if err != nil {
			return
		}
		if !yield(1) {
			_ = errors.Wrap(err, "stopped")
		}
	}
	for range seq {
		err = do()
		if err != nil {
			break
		}
	}
}

func goroutine(done chan bool) {
	var err error
	go func() {
		if err != nil {
			return
		}
		<-done
		_ = errors.Wrap(err, "x")
	}()
	err = do()
	close(done)
}

var initialized = func() error {
	var err error
	return errors.Wrap(err, "x") // want "err is nil"
}

func jumps() {
	var a error
	_ = errors.Wrap(a, "x")
	goto end
end:
}
`

func TestNilWrap(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{
		"github.com/pkg/errors/errors.go": nilWrapErrors,
		"a/a.go":                          nilWrapCases,
		"a/a_test.go":                     "package a\n\nimport \"github.com/pkg/errors\"\n\nfunc inTest() {\n\tvar err error\n\t_ = errors.Wrap(err, \"x\")\n}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	analysistest.Run(t, dir, nilWrapCheck().Analyzer, "a")
}

// The rules of golyze that report on code are suppressed like those of other
// linters, unlike those about golyze itself.
func TestAboutGolyze(t *testing.T) {
	for _, c := range Get(report.OwnLinter).Checks {
		if got, want := report.AboutGolyze(report.OwnLinter, c.ID()), !slices.Contains([]string{"nil-wrap", "lost-write", "late-header", "new-pointer-comparison", "scanner-err-in-loop", "local-time-as-utc"}, c.Name); got != want {
			t.Errorf("report.AboutGolyze(%q) = %v", c.ID(), got)
		}
	}
}
