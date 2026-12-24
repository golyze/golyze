package engine

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestStdTypes checks that reading the standard library from the bundled
// export data gives the issues of checking it from source, including those
// that need the standard library's facts.
func TestStdTypes(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "extends: [golyze:recommended]\nrules:\n  errcheck/unchecked-error: error\n  musttag/missing-tag: error\n  staticcheck/SA1019: error\n",
		"m.go": `package m

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
)

func F(s string) {
	os.Remove(s)
	fmt.Printf("%d", s)
	log.Printf("%s")
	_ = runtime.GOROOT()
	_ = strings.Title(s)
	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s", s))
	_, _ = json.Marshal(text{})
}

// text implements encoding.TextMarshaler, which encoding/json's API does
// not mention, so musttag must find it through json's imports.
type text struct{ V string }

func (t text) MarshalText() ([]byte, error) { return []byte(t.V), nil }
`,
	})
	run := func() ([]string, string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir(), Log: &log})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) > 0 {
			t.Fatalf("errors: %v", res.Errors)
		}
		var out []string
		for _, is := range res.Issues {
			out = append(out, fmt.Sprintf("%s %s %s", is.Pos, is.Rule, is.Text))
		}
		slices.Sort(out)
		return out, log.String()
	}
	got, log := run()
	if !strings.Contains(log, "standard library types") || !strings.Contains(log, ": true") {
		t.Fatalf("no standard library types for this toolchain (run `just stdfacts`):\n%s", log)
	}
	t.Setenv("GOLYZE_STDFACTS", "off")
	want, _ := run()
	if len(want) < 5 || !slices.Equal(got, want) {
		t.Errorf("with bundled types:\n%s\nfrom source:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
