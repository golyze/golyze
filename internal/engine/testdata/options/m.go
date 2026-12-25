// Package m has what the rules with options report.
package m

import (
	. "math"
	"net/http"
	"os"
	"strings"
	"time"

	"example.com/dep"
)

type point struct {
	X    int
	Long int
	n    int
}

func Set() {
	var p point
	p.n = 1
	_ = p.Long
}

func goRuleFunc() {}

func goRuleOther() {}

func calls(w http.ResponseWriter) {
	dep.Reportf("%d", "x")
	dep.Close()
	_ = Pi
	_ = time.Now()
	_ = os.Getenv("X")
	_ = point{}
	http.Error(w, "", 500)
}

func shadows() {
	err := dep.Read()
	_ = err
	if err := dep.Read(); err != nil {
		_ = err
	}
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
}
