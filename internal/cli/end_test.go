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
		"go.mod":                  goMod,
		"golyze.yaml":             "rules:\n  local/call: error\n",
		".golyze/rules/call.yaml": "message: A call.\nhint: h\npattern: $f($*args)\n",
		"a.go":                    src,
		"b/b.go":                  "package b\n",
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
			if is.Rule != "local/call" {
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
	const want = "5:25-5:40 8:2-8:5 9:8-9:11 10:6-10:9 11:10-11:13 12:2-13:5 14:2-none"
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

// TestEndsWithCgo checks that no end counts the code that cgo writes.
func TestEndsWithCgo(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	const src = `package m

// int h(void *p) { return 0; }
import "C"

import (
	"fmt"
	"unsafe"
)

func g(p unsafe.Pointer) {
	fmt.Println("%d", C.h(p)) // no end
	C.h(p)
	fmt.Println("%d")
}
`
	const config = "rules:\n  govet/printf: error\n"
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
	if want := []string{"12:2-none", "14:2-14:19"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
