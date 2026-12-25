// Package m repeats m.go under other names, so that every rule has findings in two files of it.
package m

import (
	. "math"
	"net/http"
	"os"
	"strings"
	"time"

	"example.com/dep"
)

type point2 struct {
	X    int
	Long int
	n    int
}

func Set2() {
	var p point2
	p.n = 1
	_ = p.Long
}

func goRuleFunc2() {}

func goRuleOther2() {}

func calls2(w http.ResponseWriter) {
	dep.Reportf("%d", "x")
	dep.Close()
	_ = Pi
	_ = time.Now()
	_ = os.Getenv("X")
	_ = point2{}
	http.Error(w, "", 500)
}

func shadows2() {
	err := dep.Read()
	_ = err
	if err := dep.Read(); err != nil {
		_ = err
	}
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
}
