package rulescan

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

func TestLocated(t *testing.T) {
	const src = `package rule

import (
	"io"
	"log"
	"log/slog"
	. "runtime"
	"runtime/debug"
	"runtime/pprof"
	_ "unsafe"

	_ "golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "a"}}

var where = Caller // want

var version = Version() + GOOS

var logger = log.New(log.Writer(), "", log.LstdFlags|log.Lshortfile) // want

var options = slog.HandlerOptions{AddSource: true} // want

var unnamed = []*slog.HandlerOptions{{true, nil, nil}} // want

var level = slog.HandlerOptions{Level: slog.LevelInfo}

func source(r slog.Record) any { return r.Source() } // want

func frame(frames *Frames) (Frame, bool) { return frames.Next() }

func stack() []byte { return debug.Stack() } // want

func profile(w io.Writer) error { return pprof.Lookup("goroutine").WriteTo(w, 1) } // want

func free() { debug.FreeOSMemory() }

//go:linkname callers runtime.callers // want
func callers(skip int, pcs []uintptr) int
`
	dir := module(t)
	file := filepath.Join(dir, "located", "rule.go")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	scan := func() (lines []string) {
		t.Helper()
		res, err := Scan(load.Options{Dir: dir, Patterns: []string{"./located"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, place := range res.Located {
			lines = append(lines, strings.TrimPrefix(place, file+":"))
		}
		return lines
	}
	var want []string
	for i, line := range strings.Split(src, "\n") {
		if strings.HasSuffix(line, "// want") {
			want = append(want, fmt.Sprint(i+1))
		}
	}
	var got []string
	for _, line := range scan() {
		at, _, _ := strings.Cut(line, ":")
		got = append(got, at)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("got lines %q, want %q", got, want)
	}
	// It is not Go, and could ask in its own way.
	if err := os.WriteFile(filepath.Join(filepath.Dir(file), "callers.s"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := scan(); !slices.ContainsFunc(got, func(l string) bool { return strings.HasSuffix(l, "has files that are not Go") }) {
		t.Errorf("with assembly: %q", got)
	}
}
