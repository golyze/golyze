package cli

import (
	"bytes"
	"flag"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/engine"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		line    []string
		targets []string
		format  string
		all     bool
	}{
		{line: []string{"--format", "json", "a"}, targets: []string{"a"}, format: "json"},
		{line: []string{"a", "--format", "json", "b"}, targets: []string{"a", "b"}, format: "json"},
		{line: []string{"a", "-format=json"}, targets: []string{"a"}, format: "json"},
		{line: []string{"--all", "a"}, targets: []string{"a"}, all: true},
		{line: []string{"a", "--all=false", "b"}, targets: []string{"a", "b"}},
		{line: []string{"-", "--all"}, targets: []string{"-"}, all: true},
		{line: []string{"a", "--", "--all", "--", "b"}, targets: []string{"a", "--all", "--", "b"}},
		{line: []string{"a", "--format", "--", "b"}, targets: []string{"a", "b"}, format: "--"},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		format := fs.String("format", "", "")
		all := fs.Bool("all", false, "")
		targets, err := parse(fs, tc.line)
		if err != nil {
			t.Errorf("%q: %v", tc.line, err)
			continue
		}
		if !slices.Equal(targets, tc.targets) || *format != tc.format || *all != tc.all {
			t.Errorf("%q: targets %q, format %q, all %v", tc.line, targets, *format, *all)
		}
	}
}

// run calls Main and returns what it printed.
func run(args ...string) (code int, stdout, stderr string) {
	var out, errs bytes.Buffer
	code = Main(args, &out, &errs)
	return code, summarized(out.String()), summarized(errs.String())
}

func TestUnknownFlagAfterAnArgument(t *testing.T) {
	for _, c := range commands {
		args := append(strings.Fields(c.name), "arg", "--no-such-flag")
		code, stdout, stderr := run(args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "not defined: -no-such-flag") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}

func TestRunFlagAfterTarget(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n",
		"n.go":   "package m\n\nimport \"errors\"\n\nfunc F() {\n\terrors.New(\"x\")\n}\n",
	})
	code, stdout, stderr := run("run", "n.go", "--format", "json", "--no-cache")
	if code != 1 || !strings.HasPrefix(stdout, "{") || !strings.Contains(stdout, "govet/unusedresult") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestMigrateFlagsAfterName(t *testing.T) {
	module(t, map[string]string{"c.yml": "version: \"2\"\n", "go.mod": goMod, "m.go": "package m\n"})
	code, stdout, stderr := run("migrate", "golangci-lint", "-o", "-", "--config", "c.yml")
	if code != 0 || !strings.Contains(stdout, "rules:") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("migrate", "golangci-lint", "c.yml", "-o", "-")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "usage: golyze migrate golangci-lint") {
		t.Errorf("extra argument: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRuleTryFlagAfterFiles(t *testing.T) {
	code, _, stderr := run("rule", "try", "rule.yaml", "f.go", "--no-such-flag")
	if code != 2 || !strings.Contains(stderr, "-no-such-flag") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	// After "--" the same words are arguments, one too many here.
	code, _, stderr = run("rule", "try", "--", "rule.yaml", "f.go", "--no-such-flag")
	if code != 2 || strings.Contains(stderr, "not defined") {
		t.Errorf("after --: exit %d, stderr %q", code, stderr)
	}
}

func TestIsServer(t *testing.T) {
	for args, want := range map[string]bool{"lsp": true, "run": false, "internal-lsp-check": false, "": false, "nosuch": false} {
		if got := IsServer(strings.Fields(args)); got != want {
			t.Errorf("IsServer(%q) = %v", args, got)
		}
	}
}

func TestCommandNames(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
	}{
		{"", "usage: golyze <command>\n\ncommands: run, init, explain, config, rule, approve, baseline, migrate, feedback, skill, lsp, version\n"},
		{"rule", "usage: golyze rule list | golyze rule test [rule.yaml...] | golyze rule try <rule.yaml> <file.go> | golyze rule ast <file.go>[:line] | golyze rule new <name> | golyze rule rename <old> <new> [--config FILE] | golyze rule sample <rule> [--config FILE] | golyze rule stats [<rule>] [--config FILE] [--format text|json] | golyze rule demote [--config FILE]\n"},
		{"rules", "golyze: there is no \"rules\" command; use `golyze rule list` to list the rules\n"},
		{"rule foo", "golyze: unknown rule command \"foo\"\n"},
		{"config", "usage: golyze config show [--config FILE] <file.go> | golyze config schema\n"},
		{"migrate foo", "golyze: unknown migrate command \"foo\"\n"},
		{"skill", "usage: golyze skill list | golyze skill get <name>\n"},
		{"lint ./...", "golyze: there is no \"lint\" command; use `golyze run` to lint\n"},
		{"frob", "golyze: unknown command \"frob\"; use `golyze run` to lint\n"},
	} {
		code, _, stderr := run(strings.Fields(tc.line)...)
		if code != 2 || stderr != tc.want {
			t.Errorf("golyze %s: exit %d, stderr %q", tc.line, code, stderr)
		}
	}
	for _, name := range []string{"version", "--version"} {
		if code, stdout, _ := run(name); code != 0 || stdout != "golyze "+version()+"\n" {
			t.Errorf("golyze %s: exit %d, stdout %q", name, code, stdout)
		}
	}
}

const goMod = "module example.com/m\n\ngo 1.25\n"

// module makes a directory holding files the working directory. A test gets the
// output for people whoever runs it.
func module(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	cacheDir := t.TempDir()
	t.Setenv("GOLYZE_CACHE", cacheDir)
	t.Cleanup(func() { checkRemoval(t, cacheDir) })
	for name, src := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunTargetThatMatchesNothing(t *testing.T) {
	module(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n", "n.go": "package m\n"})
	code, stdout, stderr := run("run", "./nosuch/...", "--no-cache")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "matches no packages") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestMigrateFindsTheConfiguration(t *testing.T) {
	module(t, map[string]string{".golangci.yaml": "version: \"2\"\n", "go.mod": goMod, "m.go": "package m\n"})
	code, _, stderr := run("migrate", "golangci-lint")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	b, err := os.ReadFile("golyze.yaml")
	if err != nil || !strings.Contains(string(b), "rules:") {
		t.Errorf("golyze.yaml: %q, %v", b, err)
	}
}

func TestMigrateWithoutConfiguration(t *testing.T) {
	module(t, map[string]string{"go.mod": "module example.com/m\n"})
	code, _, stderr := run("migrate", "golangci-lint")
	if code != 2 || !strings.Contains(stderr, "-config") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat("golyze.yaml"); err == nil {
		t.Error("golyze.yaml was written")
	}
}

func TestMigrateLeavesAnExistingFile(t *testing.T) {
	module(t, map[string]string{".golangci.yml": "version: \"2\"\n", "golyze.yaml": "# mine\n", "go.mod": goMod, "m.go": "package m\n"})
	code, stdout, stderr := run("migrate", "golangci-lint")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "golyze.yaml already exists") || !strings.Contains(stderr, "--output") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if b, err := os.ReadFile("golyze.yaml"); err != nil || string(b) != "# mine\n" {
		t.Errorf("golyze.yaml: %q, %v", b, err)
	}
	if code, _, stderr := run("migrate", "golangci-lint", "--output", "other.yaml"); code != 0 {
		t.Errorf("with --output: exit %d, stderr %q", code, stderr)
	}
}

// config show from the command line: without a golyze.yaml, with --config,
// and on what exits 2.
func TestConfigShow(t *testing.T) {
	module(t, map[string]string{
		"go.mod":          "module example.com/m\n\ngo 1.25\n",
		"a.go":            "package m\n",
		"other.yaml":      "rules:\n  govet/printf: warning\n",
		"wrong.yaml":      "rules:\n  govet/prinft: warning\n",
		"testdata/x/f.go": "package x\n",
	})
	for _, tc := range []struct {
		args string
		code int
		want []string
	}{
		{"a.go", 0, []string{"configuration: golyze:recommended without the rules that need a baseline (there is no golyze.yaml)", "golyze:recommended\n"}},
		{"--config other.yaml a.go", 0, []string{"configuration: other.yaml", "govet/printf                warning  other.yaml:2"}},
		{"testdata/x/f.go", 0, []string{"note: it is under testdata/"}},
		{"--config wrong.yaml a.go", 2, []string{"did you mean govet/printf?"}},
		{"nothing.go", 2, []string{"nothing.go: no such file"}},
		{"testdata", 2, []string{"is a directory"}},
	} {
		code, stdout, stderr := run(append([]string{"config", "show"}, strings.Fields(tc.args)...)...)
		for _, want := range tc.want {
			if code != tc.code || !strings.Contains(stdout+stderr, want) {
				t.Errorf("config show %s: exit %d, want %d with %q:\n%s%s", tc.args, code, tc.code, want, stdout, stderr)
			}
		}
	}
	// Run from inside testdata, ./... lints the files there.
	t.Chdir("testdata/x")
	if code, stdout, stderr := run("config", "show", "f.go"); code != 0 || strings.Contains(stdout, "note:") {
		t.Errorf("from testdata: exit %d\n%s%s", code, stdout, stderr)
	}
}

// A file of the repository is quoted even without a line.
func TestFormatPlace(t *testing.T) {
	quote := printable
	for _, tc := range []struct {
		place engine.Place
		want  string
	}{
		{engine.Place{Source: "golyze:recommended"}, "golyze:recommended"},
		{engine.Place{Source: "a\nb", Extended: true}, `"a\nb" (extends)`},
		{engine.Place{Source: "a.yaml", Line: 2}, "a.yaml:2"},
	} {
		if got := formatPlace(tc.place, quote); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.place, got, tc.want)
		}
	}
}

// migrating is a module with a finding for what migrate converts, one for what
// it cannot, and one that no exclusion matches.
var migrating = map[string]string{
	"go.mod": goMod,
	".golangci.yml": `version: "2"
linters:
  default: none
  enable: [errcheck, staticcheck]
  settings:
    staticcheck: { checks: [SA4006] }
  exclusions:
    rules:
      - { path: gen/, linters: [errcheck] }
      - { source: mustNot, linters: [errcheck] }
`,
	"gen/gen.go": "package gen\n\nimport \"os\"\n\nfunc F() {\n\tos.Remove(\"x\")\n}\n",
	"m.go":       "package m\n\nimport \"os\"\n\nfunc mustNot() error { return nil }\n\nfunc F() {\n\tos.Remove(\"x\")\n\tmustNot()\n}\n",
}

// tree is the content of every file under the current directory.
func tree(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

// --dry-run writes nothing, and lists the findings that migrating records.
func TestMigrateDryRun(t *testing.T) {
	module(t, migrating)
	before := tree(t)
	code, dry, stderr := run("migrate", "golangci-lint", "--dry-run")
	if code != 1 || stderr != "" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if after := tree(t); !maps.Equal(before, after) {
		t.Errorf("files before %v, after %v", before, after)
	}
	const other = "m.go:8:11: Error return value of `os.Remove` is not checked (errcheck/unchecked-error)\n"
	for _, want := range []string{
		"\nExclusions that need a decision, since golyze still reports findings they match:\n  linters.exclusions.rules: source \"mustNot\", linters errcheck: 1 finding\n    errcheck/unchecked-error: 1 (first at m.go:9:9)\n",
		"\nOther findings:\n" + other + "\n",
		": module example.com/m.",
		"golyze finds 2 findings: 1 that exclusions above match, and 1 other.\nMigrating records the findings in a baseline, so that golyze run reports only what comes on top.\n" + guardsOff + "Nothing was written.\n",
	} {
		if !strings.Contains("\n"+dry, want) {
			t.Errorf("no %q in:\n%s", want, dry)
		}
	}

	code, stdout, stderr := run("migrate", "golangci-lint")
	if code != 0 || stdout != "" || !strings.Contains(stderr, "mustNot\", linters errcheck: 1 finding\n") || !strings.Contains(stderr, "\nOther findings:\n"+other+"\n") ||
		!strings.HasSuffix(approval.ReplaceAllString(stderr, "FILE"), "\nWrote golyze.yaml.\nRecorded 2 findings in FILE, which golyze run leaves out from now on.\n") {
		t.Errorf("migrate: exit %d, stdout %q, stderr:\n%s", code, stdout, stderr)
	}
	wantRun(t, "after migrating", 0, "0 findings (2 in the baseline not shown)\n")
}

// An exclusion that golyze.yaml can only follow in part.
func TestMigrateDryRunPartOfAnExclusion(t *testing.T) {
	module(t, map[string]string{
		"go.mod":        goMod,
		".golangci.yml": "version: \"2\"\nlinters:\n  default: none\n  enable: [errcheck]\n  exclusions: { presets: [std-error-handling] }\n",
		"m.go":          "package m\n\nimport \"os\"\n\nfunc F(f *os.File) {\n\tdefer f.Close()\n\tos.Stdout.Write(nil)\n\tf.Write(nil)\n}\n",
	})
	code, dry, stderr := run("migrate", "golangci-lint", "--dry-run")
	if code != 1 || stderr != "" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{
		"  linters.exclusions.presets: std-error-handling: 1 finding\n    errcheck/unchecked-error: 1 (first at m.go:7:17)\n",
		"golyze finds 2 findings: 1 that exclusions above match, and 1 other.\n",
	} {
		if !strings.Contains(dry, want) {
			t.Errorf("no %q in:\n%s", want, dry)
		}
	}
	if code, _, stderr := run("migrate", "golangci-lint"); code != 0 {
		t.Fatalf("migrate: exit %d, stderr %q", code, stderr)
	}
	wantRun(t, "after migrating", 0, "0 findings (2 in the baseline not shown)\n")
}

// A dry run beside a golyze.yaml neither reads nor changes it, and leaves no
// result behind that a run with that file would take for its own.
func TestMigrateDryRunBesideAnExistingFile(t *testing.T) {
	module(t, migrating)
	const own = "rules:\n  errcheck/unchecked-error: off\n"
	if err := os.WriteFile("golyze.yaml", []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if code, _, stderr := run("migrate", "golangci-lint", "--dry-run"); code != 1 {
			t.Errorf("dry run: exit %d, stderr %q", code, stderr)
		}
		if code, stdout, stderr := run("run"); code != 0 || stdout != "" {
			t.Errorf("run: exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	}
	if b, err := os.ReadFile("golyze.yaml"); err != nil || string(b) != own {
		t.Errorf("golyze.yaml: %q, %v", b, err)
	}
}

// commented is a module with a comment that moves into a function, one that
// becomes too long and one that hides nothing.
var commented = map[string]string{
	"go.mod":        goMod,
	".golangci.yml": "version: \"2\"\nlinters:\n  default: none\n  enable: [errcheck, lll, staticcheck]\n  settings: { lll: { line-length: 70 } }\n",
	"m.go": `package m

import "os"

//nolint:errcheck // cleaning up
func F() {
	os.Remove("x")
}

func G() {
	os.Remove("x") //nolint:errcheck // it may be missing
	os.Remove("y")
} //nolint:staticcheck
`,
}

// A dry run reports the comments and the findings with the lines of the files
// on disk; migrating, with those of the files it writes.
func TestMigrateComments(t *testing.T) {
	module(t, commented)
	before := tree(t)
	code, dry, stderr := run("migrate", "golangci-lint", "--dry-run")
	if code != 1 || stderr != "" {
		t.Errorf("dry run: exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{
		"Suppression comments that would be left as they are:\n  m.go:13: //nolint:staticcheck\n    it hides nothing of staticcheck here, which has several rules in golyze\n",
		"New findings, because of the rewritten comments:\n  m.go:11:1: The line is 74 characters long, which exceeds the maximum of 70 characters. (lll/long-line)\n",
		"m.go:12:11: Error return value of `os.Remove` is not checked (errcheck/unchecked-error)\n",
		"Would rewrite 2 of 3 suppression comments to golyze's, in 1 file.\n",
		"The Go files keep 1 suppression comment of other tools, the first at m.go:13. ",
		"golyze finds 3 findings.\nMigrating records the findings in a baseline, so that golyze run reports only what comes on top.\n" + guardsOff + "Nothing was written.\n",
	} {
		if !strings.Contains(dry, want) {
			t.Errorf("no %q in:\n%s", want, dry)
		}
	}
	code, stdout, stderr := run("migrate", "golangci-lint", "-o", "-")
	if code != 0 || !strings.Contains(stdout, "\nrules:\n") || !strings.Contains(stderr, "--output - changes no Go file") || strings.Contains(stderr, "Other findings") || strings.Contains(stderr, "ecords the") || strings.Contains(stderr, "Recorded") {
		t.Errorf("-o -: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if after := tree(t); !maps.Equal(before, after) {
		t.Errorf("files before %v, after %v", before, after)
	}

	if err := os.Chmod("m.go", 0o640); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = run("migrate", "golangci-lint")
	for _, want := range []string{
		"\nSuppression comments left as they are:\n  m.go:12: //nolint:staticcheck\n",
		"\n  m.go:10:1: The line is 74",
		"\nRewrote 2 of 3 suppression comments to golyze's, in 1 file.\nThe Go files keep 1 suppression comment of other tools, the first at m.go:12. ",
		"\nOther findings:\nm.go:10:1: The line is 74 characters long, which exceeds the maximum of 70 characters. (lll/long-line)\nm.go:11:11: Error return",
		"\nWrote golyze.yaml.\nWrote m.go.\nRecorded 3 findings in .golyze/approvals/",
	} {
		if code != 0 || !strings.Contains("\n"+stderr, want) {
			t.Errorf("exit %d, no %q in:\n%s", code, want, stderr)
		}
	}
	after := tree(t)
	const own = " //golyze:ignore errcheck/unchecked-error "
	want := strings.Replace(before["m.go"], "//nolint:errcheck // cleaning up\n", "", 1)
	want = strings.Replace(want, "\tos.Remove(\"x\")\n", "\tos.Remove(\"x\")"+own+"cleaning up\n", 1)
	want = strings.Replace(want, " //nolint:errcheck // it", own+"it", 1)
	if after["m.go"] != want {
		t.Errorf("m.go:\n%swant:\n%s", after["m.go"], want)
	}
	if info, err := os.Stat("m.go"); err != nil || info.Mode().Perm() != 0o640 || len(after) != len(before)+2 {
		t.Errorf("m.go: %v, %v; %d files, want %d", info.Mode(), err, len(after), len(before)+2)
	}
	wantRun(t, "after migrating", 0, "0 findings (3 in the baseline not shown)\n")
}

// The rules of a directory with a golyze.yaml of its own are not those that
// migrate judges the comments by, and the one about these comments is not that
// of the written file.
func TestMigrateLeavesFilesOfAnotherConfiguration(t *testing.T) {
	files := maps.Clone(commented)
	files["sub/golyze.yaml"] = "rules: { gosec/G104: error, errcheck/unchecked-error: error }\n"
	files["sub/a.go"] = "package sub\n\nimport \"os\"\n\nfunc F() {\n\tos.Remove(\"a\") //nolint:errcheck,gosec // x\n}\n"
	module(t, files)
	code, _, stderr := run("migrate", "golangci-lint")
	if want := "  sub/a.go:6: //nolint:errcheck,gosec // x\n    sub/golyze.yaml applies to this file"; code != 0 || !strings.Contains(stderr, want) || strings.Contains(stderr, "Wrote sub/") {
		t.Errorf("exit %d, no %q in:\n%s", code, want, stderr)
	}
	// Those of errcheck and gosec, and none about the comment.
	if code, stdout, stderr := run("run", "./sub"); code != 0 || stdout != "0 findings (2 in the baseline not shown)\n" {
		t.Errorf("run: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// When one file cannot be written, migrate writes none.
func TestMigrateWritesAllOrNothing(t *testing.T) {
	for name, block := range map[string]func() error{
		"unreadable baseline": func() error {
			put(t, map[string]string{".golyze/approvals/1.yaml": "violations: 3\n"})
			return nil
		},
		"golyze.yaml exists": func() error { return os.WriteFile("golyze.yaml", []byte("rules: {}\n"), 0o644) },
		"read-only file":     func() error { return os.Chmod("n.go", 0o444) },
	} {
		t.Run(name, func(t *testing.T) {
			files := maps.Clone(commented)
			files["n.go"] = strings.NewReplacer("F()", "f()", "G()", "g()").Replace(files["m.go"])
			module(t, files)
			if err := block(); err != nil {
				t.Fatal(err)
			}
			before := tree(t)
			code, _, stderr := run("migrate", "golangci-lint")
			if after := tree(t); code != 2 || strings.Contains(stderr, "Wrote") || !maps.Equal(before, after) {
				t.Errorf("exit %d, stderr %q, files %v", code, stderr, slices.Sorted(maps.Keys(after)))
			}
		})
	}
}

func TestMigrateDryRunExitCodes(t *testing.T) {
	const config = "version: \"2\"\nlinters: { default: none, enable: [errcheck] }\n"
	for name, tc := range map[string]struct {
		code   int
		stderr string
		files  map[string]string
	}{
		"no findings": {0, "", map[string]string{"go.mod": goMod, "m.go": "package m\n", ".golangci.yml": config}},
		"only for an exclusion": {1, "", map[string]string{"go.mod": goMod, "m.go": "package m\n\nfunc mustNot() error { return nil }\n\nfunc F() { mustNot() }\n",
			".golangci.yml": "version: \"2\"\nlinters: { default: none, enable: [errcheck], exclusions: { rules: [{ source: mustNot, linters: [errcheck] }] } }\n"}},
		"does not compile":       {1, "", map[string]string{"go.mod": goMod, "m.go": "package m\n\nvar x int = \"\"\n", ".golangci.yml": config}},
		"not a v2 configuration": {2, "version", map[string]string{"go.mod": goMod, "m.go": "package m\n", ".golangci.yml": "linters: {}\n"}},
		"no module":              {2, "main module", map[string]string{"m.go": "package m\n", ".golangci.yml": config}},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, tc.files)
			code, stdout, stderr := run("migrate", "golangci-lint", "--dry-run")
			if code != tc.code || !strings.Contains(stderr, tc.stderr) {
				t.Errorf("exit %d, want %d; stdout %q, stderr %q", code, tc.code, stdout, stderr)
			}
			if _, err := os.Stat("golyze.yaml"); err == nil {
				t.Error("golyze.yaml was written")
			}
		})
	}
}

// Without a check, migrate still writes what it converted, and says so.
func TestMigrateCodeItCannotLint(t *testing.T) {
	module(t, map[string]string{".golangci.yml": "version: \"2\"\n"})
	code, _, stderr := run("migrate", "golangci-lint")
	if code != 2 || !strings.Contains(stderr, "could not lint the code") || !strings.Contains(stderr, "Wrote golyze.yaml.") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat("golyze.yaml"); err != nil {
		t.Error(err)
	}
}

func TestRunDenyWarnings(t *testing.T) {
	for _, tc := range []struct {
		level      string
		code, deny int
	}{
		{level: "warning", code: 0, deny: 1},
		{level: "shadow", code: 0, deny: 0},
	} {
		module(t, map[string]string{
			"go.mod":      goMod,
			"golyze.yaml": "rules:\n  errcheck/unchecked-error: " + tc.level + "\n",
			"n.go":        "package m\n\nimport \"os\"\n\nfunc F() {\n\tos.Remove(\"x\")\n}\n",
		})
		for _, format := range []string{"text", "json"} {
			args := []string{"run", "--format", format, "--no-cache"}
			code, stdout, stderr := run(args...)
			deny, denied, deniedErr := run(append(args, "--deny-warnings")...)
			if code != tc.code || deny != tc.deny {
				t.Errorf("%s %s: exit %d and %d with --deny-warnings, want %d and %d; stderr %q %q", tc.level, format, code, deny, tc.code, tc.deny, stderr, deniedErr)
			}
			// Only the json format shows shadow findings.
			shown := tc.level == "warning" || format == "json"
			if denied != stdout || strings.Contains(stdout, "errcheck/unchecked-error") != shown {
				t.Errorf("%s %s: stdout %q, with --deny-warnings %q", tc.level, format, stdout, denied)
			}
		}
	}
}

// Trying a rule at shadow changes only the json output, and one at warning takes
// no line from an error.
func TestRunWithAnotherRuleOnTheLine(t *testing.T) {
	const on = "rules:\n  gosec/G304: error\n  golyze/foreign-suppression: warning\n  golyze/unused-suppression: error\n"
	module(t, map[string]string{
		"go.mod": goMod,
		"a.go":   "package m\n\nimport \"os\"\n\nfunc F(p string) { os.Open(p) }\n\nfunc G(p string) {\n\tos.Remove(p) //nolint:errcheck\n\tprintln() //golyze:ignore errcheck/unchecked-error\n}\n",
	})
	alone := map[string]string{}
	for _, level := range []string{"off", "shadow", "warning"} {
		put(t, map[string]string{"golyze.yaml": on + "  errcheck/unchecked-error: " + level + "\n"})
		for _, format := range []string{"text"} {
			code, stdout, stderr := run("run", "--format", format)
			if level == "off" {
				alone[format] = stdout
			}
			if code != 1 || !strings.Contains(stdout, "a.go:5:20: ") || strings.Contains(stdout, "a.go:5:27: ") || level == "shadow" && stdout != alone[format] {
				t.Errorf("%s %s: exit %d, stdout %q, stderr %q, with the rule off %q", level, format, code, stdout, stderr, alone[format])
			}
		}
	}
	put(t, map[string]string{"golyze.yaml": on + "  errcheck/unchecked-error: shadow\n"})
	_, stdout, _ := run("run", "--format", "json")
	if strings.Count(stdout, `"shadow"`) != 2 || strings.Count(stdout, `"gosec/G304"`) != 1 {
		t.Errorf("json: %s", stdout)
	}
}

// What go cannot load ends the run with the code of wrong usage, and the
// message says why.
func TestRunCannotLoad(t *testing.T) {
	for name, tc := range map[string]struct {
		target, stderr string
		files          map[string]string
	}{
		"no go.mod":                    {"./x", "go.mod file not found", map[string]string{"x/x.go": "package x\n"}},
		"a go.mod that does not parse": {"./...", "errors parsing go.mod", map[string]string{"go.mod": "modul m\n", "m.go": "package m\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, tc.files)
			code, stdout, stderr := run("run", tc.target)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}
