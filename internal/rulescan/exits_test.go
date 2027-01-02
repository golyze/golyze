package rulescan

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

func TestExits(t *testing.T) {
	const src = `package rule

import (
	"errors"
	"flag"
	"log"
	"os"
	"syscall"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "a", Run: run, Flags: *flag.NewFlagSet("a", flag.ExitOnError)}}

func run(pass *analysis.Pass) (any, error) {
	switch len(pass.Files) {
	case 1:
		os.Exit(0) // exit
	case 2:
		log.Fatalf("no") // exit
	case 3:
		log.New(os.Stderr, "", 0).Fatal("no") // exit
	case 4:
		leave := syscall.Exit // exit
		leave(1)
	case 5:
		helper()
	}
	log.Print("fine")
	return nil, errors.New("fine")
}

func helper() { os.Exit(3) } // exit

func main() { os.Exit(1) }
`
	dir := module(t)
	file := filepath.Join(dir, "exits", "rule.go")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Scan(load.Options{Dir: dir, Patterns: []string{"./exits"}})
	if err != nil {
		t.Fatal(err)
	}
	var want, got []string
	for i, line := range strings.Split(src, "\n") {
		if strings.HasSuffix(line, "// exit") {
			want = append(want, strconv.Itoa(i+1))
		}
	}
	for _, e := range res.Exits {
		line, _, _ := strings.Cut(strings.TrimPrefix(e, file+":"), ":")
		got = append(got, line)
	}
	if !slices.Equal(got, want) {
		t.Errorf("got the lines %q, want %q\n%s", got, want, strings.Join(res.Exits, "\n"))
	}
}
