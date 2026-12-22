// Package m has a line that is longer than the default limit of the godoclint rule max-len allows.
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

type color int

const (
	Red color = iota
	Green
)

type point struct {
	X    int
	Long int `json:"long_name"`
	Tags int `json:"tags" yaml:"tags"`
	T    int `json:"t" yaml:"t"`
}

func (p point) Value()    {}
func (p *point) Pointer() {}

type stringer interface{ String() string }

type hidden struct{ Exported int }

type pair struct{}

func NewPairB() *pair { return nil }

func NewPairA() *pair { return nil }

func goRuleFunc() {}

func goRuleOther() {}

// the the
func dupA() {}

// foo foo
func dupB() {}

// The colour.
func words() {}

func upper(New int) {
	Local := New
	_ = Local
}

func three(a, b, c int) {}

func asStringer() stringer { return nil }

func nothing() (*int, error) {
	return nil, nil
}

func shadow() {
	new := 1
	_ = new
}

func switches(c color) {
	switch c {
	case Red:
	}
}

func branches(a int) {
	if a > 1 {
		a++
	}
}

func calls(h http.Header) {
	password := "f62e5bcda4fae4f82370da0c6f20697b8f8447ef"
	_ = md5.Sum([]byte(password))
	dep.Reportf("%d", "x")
	slog.Info("m", 1, 2)
	dep.Encode(hidden{Exported: 1})
	dep.Close()
	h.Get("x-foo")
	_ = time.Now()
	_ = os.Getenv("X")
	_ = "SELECT * FROM users"
	_ = point{X: 1}
}

func encodes() {
	_, _ = json.Marshal("x")
	_, _ = json.Marshal(dep.Rows{})
	json.Marshal("x")
}

func compares() bool {
	err := dep.Read()
	return err == io.EOF
}

func sets() {
	io.EOF = nil
}

func wraps() error {
	return dep.Read()
}

func rows() {
	rows, _ := dep.Query()
	for rows.Next() {
	}
}

func cuddles() {
	a := 1
	b := 2
	if a > 0 {
		b++
	}
	_ = b
}

func shadows() {
	err := dep.Read()
	_ = err
	if err := dep.Read(); err != nil {
		_ = err
	}
}

func repeats(s string) bool {
	return s == "again" || s != "again"
}

func ignored(n int) {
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
