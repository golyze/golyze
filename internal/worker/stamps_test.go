package worker

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/cache"
)

// TestTouched changes something between two looks at the content and puts it back.
func TestTouched(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no stamps here")
	}
	root, work := realTemp(t), realTemp(t)
	rules := filepath.Join(root, "in", "rules")
	at := func(name string) string { return filepath.Join(root, "in", filepath.FromSlash(name)) }
	must := func(errs ...error) {
		t.Helper()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	writeFiles(t, filepath.Join(root, "in"), map[string]string{
		"rules/go.mod": `module example.com/rules

go 1.26

require (
	example.com/m v0.0.0
	example.com/unused v0.0.0
)

replace (
	example.com/m => ../link
	example.com/unused => ../unused
)
`,
		"rules/rules.go":              "package rules\n\nimport (\n\t_ \"example.com/m/deep/lib\"\n\t_ \"example.com/rules/words\"\n)\n",
		"rules/words/words.go":        "package words\n\nimport \"embed\"\n\n//go:embed list\nvar list embed.FS\n",
		"rules/words/list/one.txt":    "a\n",
		"rules/words/list/none/.keep": "",
		"one/go.mod":                  "module example.com/m\n\ngo 1.26\n",
		"one/deep/lib/lib.go":         "package lib\n",
		"one/deep/lib/later.go":       "//go:build go1.999\n\npackage lib\n",
		"one/app/app.go":              "package app\n",
		"two/go.mod":                  "module example.com/m\n\ngo 1.26\n",
		"two/deep/lib/lib.go":         "package lib\n\nvar X int\n",
		"unused/go.mod":               "module example.com/unused\n\ngo 1.26\n",
	})
	must(os.Symlink("one", at("link")))
	writeFiles(t, work, map[string]string{
		"go.mod":  "module golyze.local/worker\n\ngo 1.26\n",
		"main.go": "package main\n\nimport _ \"example.com/rules\"\n\nfunc main() {}\n",
		"go.work": "go 1.26\n\nuse (\n\t" + quote(work) + "\n\t" + quote(rules) + "\n)\n",
	})
	env := append(os.Environ(), "GOWORK="+filepath.Join(work, "go.work"), "GOFLAGS=-mod=readonly", "GOTMPDIR="+t.TempDir())
	look := func() content {
		t.Helper()
		c, err := contentOf(Options{RuleDirs: []string{rules}}, work, source{dir: "/golyze"}, []string{"example.com/rules"}, "go 1.26", &modfile.File{}, env)
		must(err)
		return c
	}
	// settled looks again while the last change is so recent that another one could
	// leave the stamps as they are. A look runs the go command, and few are needed.
	settled := func() content {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); ; {
			c := look()
			if c.stamps.doubt == "" {
				return c
			}
			if time.Now().After(deadline) {
				t.Fatalf("without a change: %s", c.stamps.doubt)
			}
		}
	}
	// edit writes to the file in place, and puts its content and time back.
	edit := func(name string) func() {
		return func() {
			info, err := os.Stat(at(name))
			must(err)
			was, err := os.ReadFile(at(name))
			must(err, os.WriteFile(at(name), []byte("other"), 0o644), os.WriteFile(at(name), was, 0o644), os.Chtimes(at(name), info.ModTime(), info.ModTime()))
		}
	}
	add := func(name string) func() {
		return func() { must(os.WriteFile(at(name), nil, 0o644), os.Remove(at(name))) }
	}
	// swap puts something else in the place of name for a moment.
	swap := func(name string) func() {
		return func() {
			must(os.Rename(at(name), at("aside")), os.WriteFile(at(name), nil, 0o644), os.Remove(at(name)), os.Rename(at("aside"), at(name)))
		}
	}
	for _, tc := range []struct {
		name   string
		change func()
		want   string // what is named, in the directory "in"
	}{
		{"nothing", func() {}, ""},
		{"a file next to the modules", add("x.go"), ""},
		{"a package that no rule imports", edit("one/app/app.go"), ""},
		{"a rule", edit("rules/rules.go"), "rules/rules.go"},
		{"a rule that is renamed", swap("rules/rules.go"), "rules"},
		{"a rule more", add("rules/more.go"), "rules"},
		{"a file that a constraint leaves out", edit("one/deep/lib/later.go"), "link/deep/lib/later.go"},
		{"an embedded file", edit("rules/words/list/one.txt"), "rules/words/list/one.txt"},
		{"an embedded file more", add("rules/words/list/none/x.txt"), "rules/words/list/none"},
		{"a module between a package and its module", add("one/deep/go.mod"), "link/deep"},
		{"the go.mod of the rules", edit("rules/go.mod"), "rules/go.mod"},
		{"the go.mod of a module without packages in the build", edit("unused/go.mod"), "unused/go.mod"},
		{"a go.sum more", add("rules/go.sum"), "rules"},
		{"the directory of the rules", swap("rules"), "rules"},
		{"a symbolic link", func() {
			must(os.Remove(at("link")), os.Symlink("two", at("link")), os.Remove(at("link")), os.Symlink("one", at("link")))
		}, "link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := settled()
			tc.change()
			after := look()
			if after.sum != before.sum {
				t.Error("the content is another one")
			}
			want := ""
			if tc.want != "" {
				want = at(tc.want) + " changed during the build"
			}
			if got := after.stamps.touched(before.stamps); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}

	// Another change can follow in the same tick of the clock.
	fresh := newStamps()
	must(os.WriteFile(at("rules/rules.go"), nil, 0o644))
	fresh.add(at("rules/rules.go"))
	if got, want := fresh.touched(fresh), at("rules/rules.go")+" changed right before the build"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestUndoneEdit has two checkouts with the same rules, and an edit in the first that is
// there only while the go command runs.
func TestUndoneEdit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds golyze")
	}
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	src, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(src, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	// Of one length, for the scripts below.
	const settled, between = "the text of the rule", "the text in the edit"
	const more = "the text of a file more"
	text := func(s string) string { return fmt.Sprintf("package rules\n\nvar text = %q\n", s) }
	bin := t.TempDir()
	checkout := func(t *testing.T) string {
		dir := realTemp(t)
		writeFiles(t, dir, map[string]string{
			"go.mod":   "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n",
			"go.sum":   string(sum),
			"rules.go": "package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{{Name: \"r\", Doc: text, Run: func(*analysis.Pass) (any, error) { return nil, nil }}}\n",
			"text.go":  text(settled),
		})
		return dir
	}
	goCmd, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, bin, map[string]string{
		"between.go": text(between),
		"settled.go": text(settled),
		"more.go":    fmt.Sprintf("package rules\n\nfunc init() { text += %q }\n", more),
	})
	// golyze reads the rules while the compiler runs. With >, it could find the file empty.
	scripts := map[string]string{
		"go": `#!/bin/sh
[ "$1" = build ] && [ -n "$EDITED" ] || exec "$REAL_GO" "$@"
shift
[ "$EDIT" = text ] || cp "$TEXTS/more.go" "$EDITED/more.go"
"$REAL_GO" build -toolexec "$TEXTS/tool" "$@"
code=$?
rm -f "$EDITED/more.go"
cat "$TEXTS/settled.go" 1<>"$EDITED/text.go"
exit $code
`,
		// By then, the go command has the key of the package for its build cache.
		"tool": `#!/bin/sh
case "$1 $2 $TOOLEXEC_IMPORTPATH" in
*-V=full*) ;;
*/compile*" example.com/m/rules")
	: >"$TEXTS/compiled $EDIT"
	[ "$EDIT" = more ] || cat "$TEXTS/between.go" 1<>"$EDITED/text.go" ;;
esac
exec "$@"
`,
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	t.Setenv("REAL_GO", goCmd)
	t.Setenv("TEXTS", bin)

	build := func(t *testing.T, cacheDir, dir, edited string) (Info, []byte) {
		t.Helper()
		t.Setenv("EDITED", edited)
		path, err := Build(Options{CacheDir: cacheDir, RuleDirs: []string{dir}, SourceDir: src, BuildID: "test"})
		if err != nil {
			t.Fatal(err)
		}
		binary, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return InfoOf(path), binary
	}
	for _, edit := range []string{"text", "more"} {
		t.Run(edit, func(t *testing.T) {
			t.Setenv("EDIT", edit)
			a, b, cacheDir := checkout(t), checkout(t), t.TempDir()
			info, binary := build(t, cacheDir, a, a)
			if _, err := os.Stat(filepath.Join(bin, "compiled "+edit)); err != nil {
				t.Fatalf("the edit did not come while the rules were compiled: %v", err)
			}
			if got := bytes.Contains(binary, []byte(more)); got != (edit == "more") {
				t.Errorf("the binary has a file more: %t", got)
			}
			if info.Once == "" || info.Same != "" {
				t.Errorf("others can use the binary: %q, %q", info.Once, info.Same)
			}
			// In this order: a binary of the second checkout would do for the first.
			for i, dir := range []string{a, b} {
				info, binary := build(t, cacheDir, dir, "")
				if info.Once != "" || !bytes.Contains(binary, []byte(settled)) || bytes.Contains(binary, []byte(between)) || bytes.Contains(binary, []byte(more)) {
					t.Errorf("checkout %d does not have the rules as they are: %s", i, info.Build())
				}
			}
			// The binary of the edit is gone, and each of the others has its key.
			entries, err := os.ReadDir(cache.Worker.In(cacheDir))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if _, err := hex.DecodeString(e.Name()); e.IsDir() && err != nil {
					t.Errorf("%s is left", e.Name())
				}
			}
		})
	}
}
