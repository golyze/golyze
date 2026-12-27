package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

const scannerErrCases = `package a

import (
	"bufio"
	"io"
)

func example(r io.Reader) ([]string, error) {
	var res []string
	sc := bufio.NewScanner(r)
	for sc.Scan() { // want "^check sc.Err\\(\\) after the loop: a check inside it can miss the error that ends the loop$"
		if err := sc.Err(); err != nil {
			return nil, err
		}
		res = append(res, sc.Text())
	}
	return res, nil
}

func checkedAfter(r io.Reader) error {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if err := sc.Err(); err != nil {
			return err
		}
	}
	return sc.Err()
}

func neverChecked(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		_ = sc.Text()
	}
}

func twice(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for n := 0; n < 10 && (sc.Scan()); n++ { // want "check sc.Err"
		_ = sc.Err()
		_ = sc.Err()
	}
}

func value(r io.Reader) {
	var sc bufio.Scanner = *bufio.NewScanner(r)
	for sc.Scan() { // want "check sc.Err"
		_ = sc.Err()
	}
}

func reassigned(r io.Reader) {
	var sc *bufio.Scanner
	sc = nil
	if sc == nil {
		sc = bufio.NewScanner(r)
	}
	for sc.Scan() { // want "check sc.Err"
		_ = sc.Err()
	}
}

func ownClosure(r io.Reader) {
	func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() { // want "check sc.Err"
			_ = sc.Err()
		}
	}()
}

func otherScanner(r io.Reader) error {
	sc, other := bufio.NewScanner(r), bufio.NewScanner(r)
	for sc.Scan() { // want "check sc.Err"
		_ = sc.Err()
	}
	return other.Err()
}

func checkedBefore(r io.Reader) {
	sc := bufio.NewScanner(r)
	_ = sc.Err()
	for sc.Scan() { // want "check sc.Err"
		_ = sc.Err()
	}
}

func deferred(r io.Reader) (err error) {
	sc := bufio.NewScanner(r)
	defer func() { err = sc.Err() }()
	for sc.Scan() {
		_ = sc.Err()
	}
	return nil
}

func byClosure(r io.Reader) error {
	sc := bufio.NewScanner(r)
	check := func() error { return sc.Err() }
	for sc.Scan() {
		_ = sc.Err()
	}
	return check()
}

func byMethodValue(r io.Reader) error {
	sc := bufio.NewScanner(r)
	check := sc.Err
	for sc.Scan() {
		_ = sc.Err()
	}
	return check()
}

func aroundClosure(r io.Reader) error {
	sc := bufio.NewScanner(r)
	func() {
		for sc.Scan() {
			_ = sc.Err()
		}
	}()
	return sc.Err()
}

func outerLoop(r io.Reader) {
	sc := bufio.NewScanner(r)
	for range 2 {
		if sc.Err() != nil {
			return
		}
		for sc.Scan() {
			_ = sc.Err()
		}
	}
}

func forever(r io.Reader) {
	sc := bufio.NewScanner(r)
	for {
		if !sc.Scan() {
			break
		}
		_ = sc.Err()
	}
}

func negated(r io.Reader) {
	sc := bufio.NewScanner(r)
	for !sc.Scan() {
		_ = sc.Err()
	}
}

func use(*bufio.Scanner) {}

func passed(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		_ = sc.Err()
	}
	use(sc)
}

func returned(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		_ = sc.Err()
		break
	}
	return sc
}

func parameter(sc *bufio.Scanner) {
	for sc.Scan() {
		_ = sc.Err()
	}
}

func result(r io.Reader) (sc *bufio.Scanner) {
	sc = bufio.NewScanner(r)
	for sc.Scan() {
		_ = sc.Err()
	}
	return
}

func orErr(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() || sc.Err() != nil {
		_ = sc.Err()
	}
}

func indexed(scs []*bufio.Scanner) {
	sc := scs[0]
	for sc.Scan() {
		_ = sc.Err()
	}
}

func looked(m map[string]*bufio.Scanner, v any) {
	a, _ := m["a"]
	for a.Scan() {
		_ = a.Err()
	}
	b, _ := v.(*bufio.Scanner)
	for b.Scan() {
		_ = b.Err()
	}
}

type lines struct{ *bufio.Scanner }

func promoted(r io.Reader) error {
	l := lines{bufio.NewScanner(r)}
	for l.Scanner.Scan() {
		_ = l.Scanner.Err()
	}
	return l.Err()
}

func promotedInLoop(r io.Reader) {
	l := lines{bufio.NewScanner(r)}
	for l.Scanner.Scan() { // want "check l.Scanner.Err"
		_ = l.Err()
	}
}

func embedded(r io.Reader) {
	l := lines{bufio.NewScanner(r)}
	for l.Scan() { // want "check l.Err"
		_ = l.Err()
	}
}

func both(r io.Reader) {
	a, b := bufio.NewScanner(r), bufio.NewScanner(r)
	for a.Scan() && b.Scan() { // want "check a.Err"
		_, _ = a.Err(), b.Err()
	}
}

func switched(r any) {
	switch sc := r.(type) {
	case *bufio.Scanner:
		for sc.Scan() {
			_ = sc.Err()
		}
	}
}

type outer struct{ inner }

type inner struct{ sc *bufio.Scanner }

func deep(o outer) error {
	for o.sc.Scan() {
		_ = o.sc.Err()
	}
	return o.inner.sc.Err()
}

func deferredInLoop(r io.Reader) (err error) {
	sc := bufio.NewScanner(r)
	for first := true; sc.Scan(); first = false {
		_ = sc.Err()
		if first {
			defer func() { err = sc.Err() }()
		}
	}
	return nil
}

type reader struct{ sc *bufio.Scanner }

func second(x *reader) {
	sc := x.sc
	for sc.Scan() {
		_ = sc.Err()
	}
}

// The caller can check it once next returns false.
func (x *reader) next() bool {
	for x.sc.Scan() {
		if x.sc.Err() != nil {
			return false
		}
	}
	return false
}

func fieldOfParameter(x *reader) {
	for x.sc.Scan() {
		_ = x.sc.Err()
	}
}

func fieldOfVariable(r io.Reader) {
	x := &reader{sc: bufio.NewScanner(r)}
	for x.sc.Scan() { // want "^check x.sc.Err\\(\\) after the loop"
		_ = x.sc.Err()
	}
}

func fieldCheckedByMethod(r io.Reader) error {
	x := &reader{sc: bufio.NewScanner(r)}
	for x.sc.Scan() {
		_ = x.sc.Err()
	}
	return x.fieldChecked()
}

func fieldCheckedByHelper(r io.Reader) {
	x := &reader{sc: bufio.NewScanner(r)}
	for x.sc.Scan() {
		_ = x.sc.Err()
	}
	fieldOfParameter(x)
}

func (x *reader) fieldChecked() error {
	for x.sc.Scan() {
		_ = x.sc.Err()
	}
	return x.sc.Err()
}

var global = bufio.NewScanner(nil)

func packageVariable() {
	for global.Scan() {
		_ = global.Err()
	}
}

var inVariable = func(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() { // want "check sc.Err"
		_ = sc.Err()
	}
}

type own struct{}

func (own) Scan() bool { return false }
func (own) Err() error { return nil }

func notBufio(s own) {
	var t own
	for t.Scan() {
		_ = t.Err()
	}
}
`

func TestScannerErrInLoop(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{"a/a.go": scannerErrCases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	analysistest.Run(t, dir, scannerErrInLoopCheck().Analyzer, "a")
}
