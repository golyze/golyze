package load

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestAllowsCgoFlags(t *testing.T) {
	for _, tc := range []struct {
		flags string
		want  bool
	}{
		{"", true},
		{"-DX=1 -I/usr/include -O2 -Wall -std=c11 -pthread", true},
		{"-I include -x objective-c -isystem /usr/include", true},
		{"-fno-ident", false},
		{"-O2 -fno-ident", false},
		{"-x unknown", false},
		{"-I", false},
		{"-I -fno-ident", false},
		{"-I @file", false},
		{"@file", false},
		{"-gen-x", false},
		{"file.c", false},
	} {
		if got := allowsCgoFlags(strings.Fields(tc.flags)); got != tc.want {
			t.Errorf("%q: %v, want %v", tc.flags, got, tc.want)
		}
	}
}

func TestAllowsPkgConfig(t *testing.T) {
	for _, tc := range []struct {
		names string
		want  bool
	}{
		{"", true},
		{"gtk+-3.0 libpng", true},
		{"./x.pc", false},
		{"x.PC", false},
		{"dir/x", false},
		{"..", false},
		{"--static x", false},
		{"x >= 1", false},
	} {
		if got := allowsPkgConfig(strings.Fields(tc.names)); got != tc.want {
			t.Errorf("%q: %v, want %v", tc.names, got, tc.want)
		}
	}
}

func TestPkgConfigArgs(t *testing.T) {
	for _, tc := range []struct {
		names string
		want  string // empty: only the go command can ask
	}{
		{"x", "--cflags -- x"},
		{"x --static y", "--cflags --static -- x y"},
		{"--define-variable=prefix=/usr -- x", "--cflags --define-variable=prefix=/usr -- x"},
		{"--define-variable=prefix=$x x", ""},
		{"--log-file=x x", ""},
		{"--static=x x", ""},
		{"-static x", ""},
		{"./x.pc", ""},
	} {
		got, ok := pkgConfigArgs(strings.Fields(tc.names))
		if ok != (tc.want != "") || ok && strings.Join(got, " ") != tc.want {
			t.Errorf("%q: %q, %v, want %q", tc.names, got, ok, tc.want)
		}
	}
}

// TestCgoFlagsMatchGo fails when the installed Go refuses a flag that the
// lists here allow. A flag that only Go allows costs time and nothing else.
func TestCgoFlagsMatchGo(t *testing.T) {
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Skip(err)
	}
	path := filepath.Join(strings.TrimSpace(string(goroot)), "src/cmd/go/internal/work/security.go")
	if _, err := os.Stat(path); err != nil {
		t.Skip("no source of the go command:", err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	upstream := map[string][]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Values) != 1 {
			return true
		}
		ast.Inspect(spec.Values[0], func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				upstream[spec.Names[0].Name] = append(upstream[spec.Names[0].Name], s)
			}
			return true
		})
		return false
	})
	subset := func(name string, part, whole []string) {
		if len(part) == 0 || len(whole) == 0 {
			t.Errorf("%s: nothing to compare", name)
		}
		for _, s := range part {
			if !slices.Contains(whole, s) {
				t.Errorf("%s: %s is on one side only; update cgoflags.go from %s", name, s, path)
			}
		}
	}
	subset("cgoFlags", cgoFlags, upstream["validCompilerFlags"])
	subset("cgoFlagsWithArg", cgoFlagsWithArg, upstream["validCompilerFlagsWithNextArg"])
	subset("cgoLanguage", []string{cgoLanguage.Get().String()}, upstream["validCompilerXLang"])
	subset("pkgConfigOptions", pkgConfigOptions, upstream["validPkgConfigFlags"])
	subset("cgoFlagsRefused", upstream["invalidCompilerFlags"], cgoFlagsRefused)
}

// script makes a program at name that runs body with sh. The file that runs is
// not one the test writes: Linux refuses to run a file that is open for writing,
// and a process that a parallel case starts holds the descriptor of the write
// until it execs (golang/go#22315).
func script(t *testing.T, name, body string) {
	t.Helper()
	run, err := filepath.Abs(filepath.Join("testdata", "script"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(name+"-body", []byte(body), 0o644), os.Symlink(run, name)); err != nil {
		t.Fatal(err)
	}
}

// TestCgoFlagsReachCompiler checks with a compiler that records its arguments
// that it never gets a flag the go command refuses, that the error is the go
// command's, and that the user's settings for flags hold.
func TestCgoFlagsReachCompiler(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and the C compiler")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the compiler is a shell script")
	}
	out, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Skip(err)
	}
	cc, err := exec.LookPath(strings.TrimSpace(string(out)))
	if err != nil {
		t.Skip("no C compiler:", err)
	}
	const flag = "-fno-ident" // harmless, and not among those of the go command
	for _, tc := range []struct {
		name, line string
		env        map[string]string
		err        string // empty when the package loads
		reaches    bool
	}{
		{"allowed", "CFLAGS: -DX=1", nil, "", false},
		{"cflags", "CFLAGS: " + flag, nil, "invalid flag in #cgo CFLAGS: " + flag, false},
		{"cppflags", "CPPFLAGS: " + flag, nil, "invalid flag in #cgo CPPFLAGS: " + flag, false},
		{"pkg-config output", "pkg-config: refused", nil, "invalid flag in pkg-config --cflags: " + flag, false},
		{"pkg-config name", "pkg-config: ./refused.pc", nil, "invalid pkg-config package name: ./refused.pc", false},
		{"user allows", "CFLAGS: " + flag, map[string]string{"CGO_CFLAGS_ALLOW": flag}, "", true},
		{"user disallows", "CFLAGS: -DX=1", map[string]string{"CGO_CFLAGS_DISALLOW": "-DX=1"}, "invalid flag in #cgo CFLAGS: -DX=1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, bin := t.TempDir(), t.TempDir()
			log := filepath.Join(bin, "log")
			writeFiles(t, root, map[string]string{
				"go.mod": "module example.com/m\n\ngo 1.21\n",
				"a/a.go": "package a\n\n// #cgo " + tc.line + "\n// #define VAL 7\nimport \"C\"\n\nconst V = C.VAL\n",
			})
			script(t, filepath.Join(bin, "cc"), "echo \"$@\" >>'"+log+"'\nexec '"+cc+"' \"$@\"\n")
			script(t, filepath.Join(bin, "pkg-config"), "echo "+flag+"\n")
			env := map[string]string{
				"CGO_ENABLED": "1", "GOCACHE": t.TempDir(),
				"CC": filepath.Join(bin, "cc"), "PKG_CONFIG": filepath.Join(bin, "pkg-config"),
				"CGO_CFLAGS_ALLOW": "", "CGO_CFLAGS_DISALLOW": "", "CGO_CPPFLAGS_ALLOW": "", "CGO_CPPFLAGS_DISALLOW": "",
			}
			maps.Copy(env, tc.env)
			g, err := Load(Options{Dir: root, Patterns: []string{"./..."}, CgoDir: t.TempDir(), Env: Env(env)})
			if err != nil {
				t.Fatal(err)
			}
			switch p := g.ByID["example.com/m/a"]; {
			case tc.err == "" && !p.Built().Compiled:
				t.Error("the package has no files from cgo")
			case tc.err != "" && (len(p.Built().CgoErrors) != 1 || !strings.HasPrefix(p.Built().CgoErrors[0].Msg, tc.err)):
				t.Errorf("errors %v, want %q", p.Built().CgoErrors, tc.err)
			}
			b, err := os.ReadFile(log)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if got := strings.Contains(string(b), flag); got != tc.reaches {
				t.Errorf("the flag reached the compiler: %v, want %v\n%s", got, tc.reaches, b)
			}
		})
	}
}
