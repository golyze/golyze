package pattern

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/third_party/xtools/stdsymbols"
)

func TestMistyped(t *testing.T) {
	for _, tt := range []struct {
		name, want string
	}{
		{"os.ReadFil", "package os has no ReadFil; did you mean os.ReadFile?"},
		{"os.Readfile", "did you mean os.ReadFile?"},
		{"os.RaedFile", "did you mean os.ReadFile?"},
		{"os.ReadFille", "did you mean os.ReadFile?"},
		{"path/filepath.Globb", "did you mean path/filepath.Glob?"},
		// Goes on.
		{"os.ReadFile", ""},
		{"os.Foobar", ""},
		{"os.newFile", ""},
		{"filepath.Glob", ""},
		{"nosuch.Thing", ""},
		{"golang.org/x/sys/cpu.HasXSAVE", ""},
		{"syscall.SIGVTARLM", ""},
		{"net/http.Timeout", ""},
		{"math/rand/v2.Uint", ""},
		{"(os.File).Clos", ""},
		{"(testing.common).ArtifactDir", ""},
		{"(encoding/json.Marshaler).MarshalJSON", ""},
		{"(hash/maphash.Hasher).Hash", ""},
		{"net/url.MustParse", ""},
		{"http.Get", ""},
		{"len", ""},
	} {
		if got := Mistyped(tt.name); (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A name that a release adds must not look like a mistyping to a golyze whose
// table is older: compare each with the names of the releases before it.
func TestMistypingSparesNewNames(t *testing.T) {
	all := 0
	for _, pkg := range stdsymbols.All() {
		added := stdsymbols.Added(pkg)
		for name, release := range added {
			for older, before := range added {
				if before < release && mistyping(name, older) {
					t.Errorf("%s.%s of go1.%d is taken for %s", pkg, name, release, older)
				}
			}
			if release > 0 {
				all++
			}
		}
	}
	if all < 1000 {
		t.Fatalf("only %d names", all)
	}
}

func TestObjectsCheck(t *testing.T) {
	build := func() map[string]bool {
		return map[string]bool{"example.com/m": true, "yaml": true}
	}
	o := NewObjects(build, func(element string) bool { return element == "http" })
	// A want that starts with note is a doubt, any other one fails.
	const (
		ok   = ""
		note = "note: "
	)
	for _, tt := range []struct{ name, want string }{
		{"os.ReadFile", ok},
		{"os.ReadFil", "package os has no ReadFil; did you mean os.ReadFile?"},
		{"os.Foobar", "package os has no Foobar"},
		{"net/http.Do", note + "did you mean (net/http.Client).Do"},
		{"unsafe.Nope", "package unsafe has no Nope"},
		{"filepath.Glob", "there is no package filepath; did you mean path/filepath.Glob?"},
		{"rand.Int", "did you mean crypto/rand.Int or math/rand.Int"},
		// The repository has a module that starts with http.
		{"http.Get", note + "did you mean net/http.Get?"},
		{"(os.File).Close", ok},
		{"(os.File).Clos", note + "golyze knows no method Clos"},
		{"(testing.common).ArtifactDir", ok},
		{"(testing.T).Errorf", ok},
		{"(*os.File).Close", note + "without *; did you mean (os.File).Close?"},
		{"net/http.Client.Do", note + "with parentheses; did you mean (net/http.Client).Do?"},
		{"(http.Client).Do", note + "did you mean (net/http.Client).Do?"},
		{"net/http.Timeout", ok},
		{"os.newFile", ok},
		{"syscall.Nope", note + "package syscall has no Nope"},
		{"unsafe.Sizeof", ok},
		{"len", ok},
		{"Error", ok},
		{"builtin.len", note + "no package"},
		{"lenn", note + "no predeclared name"},
		{"example.com/m.Nope", ok},
		{"yaml.Marshal", ok},
		{"nosuch.Thing", note + "no package nosuch is in the build"},
		{"golang.org/x/sys/cpu.HasXSAVE", note + "no package golang.org/x/sys/cpu"},
		{"(github.com/x/y.T).M", note + "no package github.com/x/y"},
		{"filepath.Nope", note + "did you mean path/filepath?"},
	} {
		v := o.Check(tt.name)
		got := v.Wrong
		if v.Doubt != "" {
			got = note + v.Doubt
		}
		if tt.want == ok && got != ok || !strings.Contains(got, strings.TrimPrefix(tt.want, note)) || strings.HasPrefix(got, note) != strings.HasPrefix(tt.want, note) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// golyze rule test fails only what is certain: a field is no package-level
// name, and what cannot be read, as of a later release, is only mentioned.
func TestObjectsCheckInstalled(t *testing.T) {
	o := NewObjects(func() map[string]bool { return nil }, func(string) bool { return false })
	// Fields that the table of the API lacks, and names of other platforms.
	for _, name := range []string{"database/sql.V", "runtime.Size", "os.FileAttributes"} {
		if v := o.Check(name); v.Wrong != "" {
			t.Errorf("%s: %s", name, v.Wrong)
		}
	}
	goroot := t.TempDir()
	for name, src := range map[string]string{
		"net/url/url.go":   "package url\n\nfunc Parse() {}\n",
		"net/url/new.go":   "package url\n\nfunc MustParse() { syntax of a later release }\n",
		"net/http/http.go": "//go:build go1.99\n\npackage http\n\nconst MethodQuery = \"QUERY\"\n\ntype T struct{ EnableConnectProtocol bool }\n",
	} {
		file := filepath.Join(goroot, "src", name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o.goroot = func() string { return goroot }
	for _, name := range []string{"net/url.MustParse", "net/url.Missing", "net/http.MethodQuery", "net/http.EnableConnectProtocol", "os.Foobar"} {
		if v := o.Check(name); v.Wrong != "" {
			t.Errorf("%s: %s", name, v.Wrong)
		}
	}
	// What was read in full is still judged.
	if v := o.Check("net/http.Missing"); v.Wrong == "" {
		t.Errorf("no failure: %+v", v)
	}
}
