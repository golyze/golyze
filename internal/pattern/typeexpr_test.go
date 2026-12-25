package pattern

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const typeSource = `import ("bytes"; "container/list"; "io"; "net/url"; "sync/atomic")

type local struct{}

func sink(any) {}
func f(r *list.List, h url.Values, b []byte, n *int, m map[string][]error, l *local, p *atomic.Pointer[local], c chan int,
	fn func(io.Writer, *list.List), arr [2]int, u struct{ n int }, buf *bytes.Buffer, rc io.ReadCloser, va func(...io.Reader)) {
	sink(r); sink(h); sink(b); sink(n); sink(m); sink(l); sink(p); sink(c)
	sink(fn); sink(arr); sink(u); sink(buf); sink(rc); sink(1); sink(va)
}
`

// What type takes, assignable-to takes too.
func TestAssignableToTypes(t *testing.T) {
	for typ, want := range map[string]string{
		"*container/list.List":                  "r",
		"*list.List":                            "r",
		"( * container/list.List )":             "r",
		"net/url.Values":                        "h",
		"map[string][]string":                   "h",
		"[]byte":                                "b",
		"[]uint8":                               "b",
		"*int":                                  "n",
		"map[string][]error":                    "m",
		"*local":                                "l",
		"*sync/atomic.Pointer[local]":           "p",
		"chan int":                              "c",
		"<-chan int":                            "c",
		"func(io.Writer, *container/list.List)": "fn",
		"func(w io.Writer, l *container/list.List)": "fn",
		"[2]int":                     "arr",
		"struct{ n int }":            "u",
		"interface{ Close() error }": "rc",
		"interface{ Read(p []byte) (n int, err error); io.Writer }": "buf",
		"*no/such.Type":              "",
		"*nosuch":                    "",
		"func(...io.Reader)":         "va",
		"func(a...io.Reader)":        "va",
		"func(a ...io.Reader)":       "va",
		"*example.com/.gen/x-y.v2.T": "",
	} {
		r := rule(t, "message: '{x}'\nhint: h\npattern: sink($x)\nwhere:\n  x: { assignable-to: '"+typ+"' }\n")
		got, err := NewTester().Run(r, typeSource, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(messages(got), " "); got != want {
			t.Errorf("%s: got %q, want %q", typ, got, want)
		}
	}
}

func TestImplementsTypes(t *testing.T) {
	for typ, want := range map[string][]string{
		"io.Closer":                  {"rc"},
		"any":                        {"r", "h", "b", "n", "m", "l", "p", "c", "fn", "arr", "u", "buf", "rc", "1", "va"},
		"error":                      nil,
		"(error)":                    nil,
		"interface{ Close() error }": {"rc"},
		"interface{ io.Reader; WriteString(string) (int, error) }": {"buf"},
	} {
		r := rule(t, "message: '{x}'\nhint: h\npattern: sink($x)\nwhere:\n  x: { implements: '"+typ+"' }\n")
		got, err := NewTester().Run(r, typeSource, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := messages(got); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", typ, got, want)
		}
	}
}

func TestLoadRejectsWhatIsNoType(t *testing.T) {
	anywhere := []string{
		"net/http", "http.", ".Request", "[]", "*", "[N]int", "[...]int", "*len", "*nil", "map[[]int]int", "(int, error)",
		"untyped nil", "int | string", "f()", "func() {}", "[]int{1}", "time Duration", "net/http.Request/x", "...int",
		"struct{ net/http.Request }", " ", "func", "map", "go/token.func", "net/http..Request", "net//http.Request", "net/http/.Request",
	}
	for key, types := range map[string][]string{
		"assignable-to": anywhere,
		"implements":    append(anywhere, "*net/http.Request", "(*io.Reader)", "[]byte", "func()", "chan int", "struct{}", "string", "int", "(int)", "nil"),
	} {
		for _, typ := range types {
			for _, cond := range []string{"{ " + key + ": '" + typ + "' }", "{ not: { " + key + ": '" + typ + "' } }"} {
				p := filepath.Join(t.TempDir(), "r.yaml")
				if err := writeFile(p, "message: m\nhint: h\npattern: f($x)\nwhere:\n  x: "+cond+"\n"); err != nil {
					t.Fatal(err)
				}
				if _, err := LoadFile(p); err == nil || !strings.Contains(err.Error(), "where.x: "+key+": ") || !strings.Contains(err.Error(), `"`+typ+`"`) {
					t.Errorf("%s: got %v", cond, err)
				}
			}
		}
	}
}

// The cache keeps the result for a package as long as nothing that a rule
// finds by name can have changed.
func TestFindsByName(t *testing.T) {
	for cond, want := range map[string]bool{
		"assignable-to: net/http.Header":            true,
		"assignable-to: '*net/http.Request'":        true,
		"assignable-to: 'map[string]time.Time'":     true,
		"implements: 'interface{ io.Reader }'":      true,
		"not: { assignable-to: '[]time.Duration' }": true,
		"assignable-to: '[]byte'":                   false,
		"implements: error":                         false,
		"type: '*net/http.Request'":                 false,
	} {
		r := rule(t, "message: m\nhint: h\npattern: f($x)\nwhere:\n  x: { "+cond+" }\n")
		if got := r.FindsByName(); got != want {
			t.Errorf("%s: got %v, want %v", cond, got, want)
		}
	}
}
