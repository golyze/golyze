// Package m repeats m.go under other names, so that every rule has findings in two files of it.
package m

import (
	"crypto/md5"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"example.com/dep"
)

type color2 int

const (
	Red2 color2 = iota
	Green2
)

type point2 struct {
	X    int
	Long int `json:"long_name"`
	Tags int `json:"tags" yaml:"tags"`
	T    int `json:"t" yaml:"t"`
}

func (p point2) Value()    {}
func (p *point2) Pointer() {}

type stringer2 interface{ String() string }

type hidden2 struct{ Exported int }

type pair2 struct{}

func NewPairB2() *pair2 { return nil }

func NewPairA2() *pair2 { return nil }

func goRuleFunc2() {}

func goRuleOther2() {}

// the the
func dupA2() {}

// foo foo
func dupB2() {}

// The colour.
func words2() {}

func upper2(New int) {
	Local := New
	_ = Local
}

func three2(a, b, c int) {}

func asStringer2() stringer2 { return nil }

func nothing2() (*int, error) {
	return nil, nil
}

func shadow2() {
	new := 1
	_ = new
}

func switches2(c color2) {
	switch c {
	case Red2:
	}
}

func branches2(a int) {
	if a > 1 {
		a++
	}
}

func calls2(h http.Header) {
	password := "f62e5bcda4fae4f82370da0c6f20697b8f8447ef"
	_ = md5.Sum([]byte(password))
	dep.Reportf("%d", "x")
	slog.Info("m", 1, 2)
	dep.Encode(hidden2{Exported: 1})
	dep.Close()
	h.Get("x-foo")
	_ = time.Now()
	_ = os.Getenv("X")
	_ = "SELECT * FROM users"
	_ = point2{X: 1}
}

func encodes2() {
	_, _ = json.Marshal("x")
	_, _ = json.Marshal(dep.Rows{})
	json.Marshal("x")
}

func compares2() bool {
	err := dep.Read()
	return err == io.EOF
}

func sets2() {
	io.EOF = nil
}

func wraps2() error {
	return dep.Read()
}

func rows2() {
	rows2, _ := dep.Query()
	for rows2.Next() {
	}
}

func cuddles2() {
	a := 1
	b := 2
	if a > 0 {
		b++
	}
	_ = b
}

func shadows2() {
	err := dep.Read()
	_ = err
	if err := dep.Read(); err != nil {
		_ = err
	}
}

func repeats2(s string) bool {
	return s == "again" || s != "again"
}

func ignored2(n int) {
	kept := n
	if n > 1 {
		kept := n + 1
		_ = kept
	}
	_ = kept
	_ = strings.Title("x")
	dep.Old()
	_ = os.SEEK_SET
	_, _ = http.NewRequest("GET", "http://localhost", nil)
	_, _ = http.Get("http://localhost")
	_, _ = int32(n), int8(n)
}
