package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestEnds checks the ends of the JSON report, which a run with no change reads
// from its cached result and one after an edit from the results of packages.
func TestEnds(t *testing.T) {
	const src = `package m

import "errors"

func f() error { return errors.New("x") }

func g() {
	f()
	defer f()
	_ = f()
	var _ = f()
	func(int) error { return nil }(
		1)
	f(
//line other.go:1
	)
}
`
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  errcheck/unchecked-error:\n    level: error\n    options: {check-blank: true}\n",
		"a.go":        src,
		"b/b.go":      "package b\n",
	})
	ends := func(args ...string) string {
		t.Helper()
		_, stdout, stderr := run(append([]string{"run", "--format", "json"}, args...)...)
		var report struct {
			Issues []struct {
				Rule     string
				Pos, End *struct{ Line, Column int }
			}
		}
		if err := json.Unmarshal([]byte(stdout), &report); err != nil {
			t.Fatalf("%v: %q, stderr %q", err, stdout, stderr)
		}
		var out []string
		for _, is := range report.Issues {
			if is.Rule != "errcheck/unchecked-error" {
				continue
			}
			end := "none"
			if is.End != nil {
				end = fmt.Sprintf("%d:%d", is.End.Line, is.End.Column)
			}
			out = append(out, fmt.Sprintf("%d:%d-%s", is.Pos.Line, is.Pos.Column, end))
		}
		return strings.Join(out, " ")
	}
	// The last call ends where a //line directive names another file.
	const want = "8:3-8:5 9:9-9:11 10:2-10:9 11:6-11:13 12:32-13:5 14:3-none"
	for _, args := range [][]string{{"--no-cache"}, nil, nil} {
		if got := ends(args...); got != want {
			t.Errorf("%q: got %s, want %s", args, got, want)
		}
	}
	// The findings of a.go now come from the cached result of its package.
	if err := os.WriteFile("b/b.go", []byte("package b\n\nfunc B() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ends(); got != want {
		t.Errorf("after an edit: got %s, want %s", got, want)
	}
}

// TestErrcheckRange fixes what the range of errcheck holds: it starts at the
// parenthesis, where golangci-lint reports the finding, and ends with the call.
func TestErrcheckRange(t *testing.T) {
	const src = `package m

import (
	"iter"
	"os"
)

func g(file *os.File, seq func() iter.Seq[error]) {
	file.Close()
	os.Chdir("a" + "b")
	for range seq() {
	}
}
`
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n", "a.go": src})
	_, stdout, stderr := run("run", "--format", "json", "--no-cache")
	var report struct {
		Issues []struct{ Pos, End struct{ Line, Column int } }
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("%v: %q, stderr %q", err, stdout, stderr)
	}
	lines := strings.Split(src, "\n")
	var got []string
	for _, is := range report.Issues {
		if is.Pos.Line != is.End.Line {
			t.Fatalf("from %v to %v", is.Pos, is.End)
		}
		got = append(got, lines[is.Pos.Line-1][is.Pos.Column-1:is.End.Column-1])
	}
	if want := []string{"()", `("a" + "b")`, "for range seq()"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestEndsWithCgo checks that no end counts the code that cgo writes.
func TestEndsWithCgo(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	const src = `package m

// int h(void *p) { return 0; }
import "C"

import "unsafe"

func f(any) error { return nil }

func g(p unsafe.Pointer) {
	f(C.h(p)) // no end
	C.h(p)
	f(1)
}
`
	// cgo writes an import of unsafe for that of C.
	const config = "rules:\n  errcheck/unchecked-error: error\n  depguard/import-not-allowed:\n    level: error\n    options: {rules: {main: {deny: [{pkg: unsafe, desc: no}]}}}\n"
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": config, "a.go": src})
	_, stdout, stderr := run("run", "--format", "json", "--no-cache")
	var report struct {
		Issues []struct {
			Pos, End *struct{ Line, Column int }
		}
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("%v: %q, stderr %q", err, stdout, stderr)
	}
	var got []string
	for _, is := range report.Issues {
		end := "none"
		if is.End != nil {
			end = fmt.Sprintf("%d:%d", is.End.Line, is.End.Column)
		}
		got = append(got, fmt.Sprintf("%d:%d-%s", is.Pos.Line, is.Pos.Column, end))
	}
	if want := []string{"4:8-none", "6:8-6:16", "11:3-none", "13:3-13:6"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
