package migrate_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
)

// check migrates the .golangci.yml among files, whose first line it adds, and
// compares it with the exclusions by linting the module of the files. It
// returns the rules that are on in main.go as well.
func check(t *testing.T, files map[string]string) (*migrate.Checked, map[string]config.Rule) {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.com/m\n\ngo 1.27\n"
	files[".golangci.yml"] = "version: \"2\"\n" + strings.TrimPrefix(files[".golangci.yml"], "version: \"2\"\n")
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g, err := migrate.Read(filepath.Join(dir, ".golangci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "golyze.yaml")
	res, err := migrate.Check(g, migrate.Options{ConfigDir: dir, OutDir: dir}, func(yaml []byte, disregard ...string) (*engine.Result, error) {
		cfg, err := config.Parse(out, yaml, engine.Presets)
		if err != nil {
			return nil, err
		}
		return engine.Run(engine.Options{Dir: dir, Config: cfg, Disregard: disregard})
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.LintErr != nil {
		t.Fatal(res.LintErr)
	}
	cfg, err := config.Parse(out, res.YAML, engine.Presets)
	if err != nil {
		t.Fatal(err)
	}
	on := map[string]config.Rule{}
	for _, id := range cfg.IDs() {
		if r, _ := cfg.RuleFor(id, filepath.Join(dir, "main.go")); r.Level != config.Off {
			on[id] = r
		}
	}
	return res, on
}

// places are the findings as "file:line rule".
func places(res *migrate.Checked) (open, other []string) {
	for _, is := range res.Open {
		open = append(open, fmt.Sprintf("%s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule))
	}
	for _, is := range res.Other {
		other = append(other, fmt.Sprintf("%s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule))
	}
	return open, other
}

func exclusion(t *testing.T, res *migrate.Checked, name string) migrate.Exclusion {
	t.Helper()
	i := slices.IndexFunc(res.Exclusions, func(x migrate.Exclusion) bool { return strings.Contains(x.Name, name) })
	if i < 0 {
		t.Fatalf("no exclusion %q in %+v", name, res.Exclusions)
	}
	return res.Exclusions[i]
}

// TestPresetsOfPartOfARule: a preset that hides some messages of a rule turns
// it off only while it has no other finding.
func TestPresetsOfPartOfARule(t *testing.T) {
	for _, tc := range []struct {
		id, linters   string
		hidden, other string // declarations with a finding of either kind
		otherFile     string // or a package for the other one
	}{
		{
			id:      "gosec/G204",
			linters: "enable: [gosec]\n  settings: { gosec: { includes: [G204] } }\n  exclusions: { presets: [common-false-positives] }",
			hidden:  "import (\n\t\"os\"\n\t\"os/exec\"\n)\n\nvar _ = os.Args\n\nfunc a() {\n\tname := os.Args[0]\n\t_ = exec.Command(name)\n}\n",
			other:   "func b() { _ = exec.Command(os.Args[1]) }\n",
		},
		{
			id:      "govet/unsafeptr",
			linters: "enable: [govet]\n  settings: { govet: { disable-all: true, enable: [unsafeptr] } }\n  exclusions: { presets: [legacy] }",
			hidden:  "import (\n\t\"reflect\"\n\t\"unsafe\"\n)\n\nfunc a(p uintptr) unsafe.Pointer { return unsafe.Pointer(p) }\n\nvar _ reflect.Kind\n",
			other:   "func b() *reflect.SliceHeader { return &reflect.SliceHeader{} }\n",
		},
		{
			id:      "revive/exported",
			linters: "enable: [revive]\n  settings: { revive: { rules: [{name: exported}] } }\n  exclusions: { presets: [comments] }",
			hidden:  "func F() {}\n",
			other:   "// A and B.\nvar A, B = 1, 2\n",
		},
		{
			id:        "revive/package-comments",
			linters:   "enable: [revive]\n  settings: { revive: { rules: [{name: package-comments}] } }\n  exclusions: { presets: [comments] }",
			hidden:    "func a() {}\n",
			otherFile: "// Package b has a comment.\n\npackage b\n",
		},
	} {
		t.Run(tc.id, func(t *testing.T) {
			res, on := check(t, map[string]string{
				".golangci.yml": "linters:\n  default: none\n  " + tc.linters + "\n",
				"main.go":       "package m\n\n" + tc.hidden,
			})
			preset := exclusion(t, res, "presets")
			if len(res.Lint.Issues) > 0 || preset.Matched != 1 {
				t.Fatalf("with what the preset hides only: %+v, matched %d", res.Lint.Issues, preset.Matched)
			}
			before := on[tc.id]
			files := map[string]string{
				".golangci.yml": "linters:\n  default: none\n  " + tc.linters + "\n",
				"main.go":       "package m\n\n" + tc.hidden + "\n" + tc.other,
			}
			if tc.otherFile != "" {
				files["b/b.go"] = tc.otherFile
			}
			res, on = check(t, files)
			_, other := places(res)
			if len(other) != 1 || !strings.HasSuffix(other[0], tc.id) {
				t.Errorf("findings no exclusion matches: %q, want one of %s", other, tc.id)
			}
			if _, ok := on[tc.id]; !ok {
				t.Errorf("%s is off", tc.id)
			}
			if strings.Contains(string(res.YAML), "disableChecksOnVariables") {
				t.Errorf("the option still hides it:\n%s", res.YAML)
			}
			if fmt.Sprint(before.Options) == fmt.Sprint(on[tc.id].Options) && tc.id == "revive/exported" {
				t.Errorf("the same options hide it and do not: %v", before.Options)
			}
			notes := exclusion(t, res, "presets").Notes
			if !slices.ContainsFunc(notes, func(n migrate.Note) bool { return !n.Converted && strings.Contains(n.Text, ".go:") }) {
				t.Errorf("no note says why the rule stays: %+v", notes)
			}
		})
	}
}

// A repository that passes golangci-lint with a preset passes golyze too, with
// the names of its own functions in the option.
func TestStdErrorHandlingOfThisCode(t *testing.T) {
	files := map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [errcheck]\n  exclusions: { presets: [std-error-handling] }\n",
		"main.go": `package m

import "os"

type conn struct{}

func (conn) Close() error { return nil }

func a(c conn, f *os.File) {
	defer c.Close()
	defer f.Close()
	os.Stdout.Write(nil)
}
`,
	}
	res, _ := check(t, files)
	if len(res.Lint.Issues) > 0 {
		t.Errorf("findings: %+v", res.Lint.Issues)
	}
	// Write of another file is a finding golangci-lint reports.
	files["main.go"] += "\nfunc b(f *os.File) { f.Write(nil) }\n"
	res, _ = check(t, files)
	open, other := places(res)
	if want := []string{"main.go:12 errcheck/unchecked-error"}; !slices.Equal(open, want) {
		t.Errorf("open: %q, want %q", open, want)
	}
	if want := []string{"main.go:15 errcheck/unchecked-error"}; !slices.Equal(other, want) {
		t.Errorf("other: %q, want %q", other, want)
	}
	// The part of the preset that hides nothing else stays.
	preset := exclusion(t, res, "std-error-handling")
	if !preset.Converted || preset.Matched != 3 || len(preset.Left) != 1 || !strings.Contains(string(res.YAML), "(example.com/m.conn).Close") {
		t.Errorf("converted %v, matched %d, left %d, want one of 3 left and Close excluded in\n%s", preset.Converted, preset.Matched, len(preset.Left), res.YAML)
	}
}

// What texts and sources become, and what the report counts.
func TestCheckExclusions(t *testing.T) {
	res, on := check(t, map[string]string{
		".golangci.yml": `linters:
  default: none
  enable: [errcheck, govet, staticcheck]
  settings:
    govet: { disable-all: true, enable: [shadow] }
    staticcheck: { checks: [SA1019, SA4006] }
  exclusions:
    rules:
      - { text: 'declaration of "err"', linters: [govet] }
      - { text: 'SA1019: .*\.Old', linters: [staticcheck] }
      - { text: 'SA1019: example.com/m/api is deprecated', linters: [staticcheck] }
      - { source: 'mustNot', linters: [errcheck] }
      - { path: api/, linters: [staticcheck] }
      - { text: 'SA4006', linters: [staticcheck] }
`,
		"api/api.go": "// Package api is old.\n//\n// Deprecated: Use new.\npackage api\n\n// Deprecated: Use New.\nfunc Older() {}\n\n// Deprecated: Use New.\nfunc Other() {}\n",
		"main.go": `package m

import "example.com/m/api"

func mustNot() error { return nil }

func should() error { return nil }

func a() (user int, err error) {
	if user, err := 1, error(nil); err == nil {
		_ = user
	}
	mustNot()
	should()
	api.Older()
	api.Other()
	return user, err
}
`,
	})
	open, other := places(res)
	if want := []string{"main.go:3 staticcheck/SA1019", "main.go:13 errcheck/unchecked-error"}; !slices.Equal(open, want) {
		t.Errorf("open: %q, want %q", open, want)
	}
	// The variable err comes second on line 10; user is still reported.
	if want := []string{"main.go:10 govet/shadow", "main.go:14 errcheck/unchecked-error", "main.go:16 staticcheck/SA1019"}; !slices.Equal(other, want) {
		t.Errorf("other: %q, want %q", other, want)
	}
	if got := fmt.Sprint(on["govet/shadow"].Options["ignore-names"]); got != "[err]" {
		t.Errorf("ignore-names: %s", got)
	}
	// The package would also hide Other.
	if got := fmt.Sprint(on["staticcheck/SA1019"].Options["ignore-symbols"]); got != "[example.com/m/api.Older]" {
		t.Errorf("ignore-symbols: %s", got)
	}
	for name, want := range map[string]struct {
		converted     bool
		matched, left int
	}{
		"declaration of":    {true, 1, 0},
		`\\.Old`:            {true, 1, 0},
		"api is deprecated": {false, 1, 1},
		"mustNot":           {false, 1, 1},
		`path "api/"`:       {true, 0, 0},
		"SA4006":            {true, 0, 0},
	} {
		x := exclusion(t, res, name)
		if x.Converted != want.converted || x.Matched != want.matched || len(x.Left) != want.left {
			t.Errorf("%s: converted %v, matched %d, left %d; want %+v", x.Name, x.Converted, x.Matched, len(x.Left), want)
		}
	}
}

// An exclusion applies before golyze keeps one finding per line.
func TestExcludedFindingHidesNoOther(t *testing.T) {
	res, _ := check(t, map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [errcheck, gosec]\n  settings: { gosec: { includes: [G104] } }\n  exclusions: { rules: [{ text: 'Error return value', path: '^main\\.go$', linters: [errcheck] }] }\n",
		"main.go":       "package m\n\nimport \"os\"\n\nfunc a() {\n\tos.Chdir(\"x\")\n}\n",
	})
	if _, other := places(res); !slices.Equal(other, []string{"main.go:6 gosec/G104"}) {
		t.Errorf("findings: %q", other)
	}
}

// A path for the test files keeps golyze from loading them only where nothing
// more is reported without them.
func TestTestFilesStayLoaded(t *testing.T) {
	const cfg = "linters:\n  default: none\n  enable: [unused]\n  exclusions: { paths: ['_test\\.go$'] }\n"
	for used, glob := range map[string]string{"used": "'**/*?_test.go'", "_ = 1 //": "'**/*_test.go'"} {
		res, _ := check(t, map[string]string{
			".golangci.yml": cfg,
			"main.go":       "package m\n\nfunc F() { used() }\n\nfunc used() {}\n" + map[bool]string{true: "\nfunc onlyTests() {}\n"}[used == "used"],
			"main_test.go":  "package m\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { " + map[bool]string{true: "onlyTests()", false: "F()"}[used == "used"] + " }\n\nfunc notUsed() {}\n",
		})
		if len(res.Lint.Issues) > 0 || !strings.Contains(string(res.YAML), glob) {
			t.Errorf("findings %+v, want none, and %s in\n%s", res.Lint.Issues, glob, res.YAML)
		}
	}
}

// An option that changes the message of what is still reported hides nothing
// more (revive's unused-parameter prints its configuration).
func TestOptionThatChangesMessages(t *testing.T) {
	res, on := check(t, map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [revive]\n  settings: { revive: { rules: [{name: unused-parameter}] } }\n  exclusions: { rules: [{ text: \"parameter 'ctx' seems to be unused\", linters: [revive] }] }\n",
		"main.go":       "package m\n\nfunc a(ctx int) {}\n\nfunc b(other int) {}\n",
	})
	if open, other := places(res); len(open) > 0 || !slices.Equal(other, []string{"main.go:5 revive/unused-parameter"}) {
		t.Errorf("open %q, other %q", open, other)
	}
	if len(on["revive/unused-parameter"].Options) == 0 {
		t.Errorf("not converted:\n%s", res.YAML)
	}
}

// Code that cannot be linted leaves the conversion as it is without a check.
func TestCheckWithoutLint(t *testing.T) {
	g, err := migrate.Parse([]byte("version: \"2\"\nlinters: { exclusions: { presets: [legacy] } }\n"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("no module")
	res, err := migrate.Check(g, migrate.Options{}, func([]byte, ...string) (*engine.Result, error) { return nil, failure })
	if err != nil || res.LintErr != failure || res.Lint != nil || string(res.YAML) != string(want.YAML) {
		t.Errorf("%v, LintErr %v, Lint %v", err, res.LintErr, res.Lint)
	}
}

// A //nolint comment for a finding that a preset does not match stays used.
func TestCommentStaysUsed(t *testing.T) {
	const cfg = "linters:\n  default: none\n  enable: [gosec, nolintlint]\n  settings: { gosec: { includes: [G204, G402] }, nolintlint: { allow-unused: false } }\n  exclusions: { presets: [common-false-positives] }\n"
	const tainted = "package m\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nfunc a() {\n\t//nolint:gosec // checked\n\t_ = exec.Command(os.Args[1])\n}\n"
	res, on := check(t, map[string]string{".golangci.yml": cfg, "main.go": tainted})
	if _, ok := on["gosec/G204"]; !ok || len(res.Lint.Issues) > 0 {
		t.Errorf("G204 on: %v, findings %+v", ok, res.Lint.Issues)
	}
	// golangci-lint too calls a comment unused whose finding the preset hides.
	matched := strings.Replace(tainted, "\t//nolint", "\tname := os.Args[1]\n\t//nolint", 1)
	matched = strings.Replace(matched, "Command(os.Args[1])", "Command(name)", 1)
	res, on = check(t, map[string]string{".golangci.yml": cfg, "main.go": matched})
	_, other := places(res)
	if _, ok := on["gosec/G204"]; ok || len(other) != 1 || !strings.HasPrefix(other[0], "main.go:10 nolintlint/") {
		t.Errorf("G204 on: %v, findings %q", ok, other)
	}
}

func TestUnusedCommentWithoutExclusions(t *testing.T) {
	res, _ := check(t, map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [errcheck, nolintlint]\n  settings: { nolintlint: { allow-unused: false } }\n",
		"main.go":       "package m\n\nfunc a() {} //nolint:errcheck // nothing\n",
	})
	if _, other := places(res); !slices.Equal(other, []string{"main.go:3 nolintlint/directive"}) {
		t.Errorf("findings: %q", other)
	}
}

// A path excludes code that does not compile too.
func TestPathOfBrokenCode(t *testing.T) {
	const cfg = "linters:\n  default: none\n  enable: [errcheck]\n  exclusions: { paths: [examples/] }\n"
	broken := map[string]string{
		".golangci.yml":      cfg,
		"main.go":            "package m\n",
		"examples/broken.go": "package examples\n\nvar x int = \"\"\n",
	}
	res, _ := check(t, broken)
	if len(res.Lint.Issues) > 0 || len(res.Broken) > 0 || !strings.Contains(string(res.YAML), "examples/") {
		t.Errorf("findings %+v, broken %q, want none, and the path ignored in\n%s", res.Lint.Issues, res.Broken, res.YAML)
	}
	broken["main.go"] = "package m\n\nvar x int = \"\"\n"
	res, _ = check(t, broken)
	if len(res.Lint.Issues) != 1 || len(res.Broken) != 1 || !strings.HasPrefix(res.Broken[0], "main.go:3: ") {
		t.Errorf("findings %+v, broken %q, want main.go in both", res.Lint.Issues, res.Broken)
	}
}

// An excluded test file that does not compile keeps the package from being
// analyzed.
func TestBrokenTestFile(t *testing.T) {
	res, _ := check(t, map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [errcheck]\n  exclusions: { paths: ['_test\\.go$'] }\n",
		"main.go":       "package m\n\nimport \"os\"\n\nfunc a() { os.Remove(\"x\") }\n",
		"main_test.go":  "package m\n\nvar x int = \"\"\n",
	})
	if len(res.Broken) != 1 || !strings.HasPrefix(res.Broken[0], "main_test.go:3: ") {
		t.Errorf("broken %q, want main_test.go; findings %+v", res.Broken, res.Lint.Issues)
	}
}

// Leaving out the test files must not lose a finding in another file that
// depends on them.
func TestFindingThatNeedsTests(t *testing.T) {
	const body = "(n int) int {\n\tif n > 1 {\n\t\tn = n * 2\n\t}\n\tfor i := 0; i < n; i++ {\n\t\tn = n - i\n\t}\n\treturn n\n}\n"
	res, _ := check(t, map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [dupl]\n  settings: { dupl: { threshold: 20 } }\n  exclusions: { paths: ['_test\\.go$'] }\n",
		"main.go":       "package m\n\nfunc a" + body,
		"main_test.go":  "package m\n\nfunc b" + body,
	})
	if _, other := places(res); !slices.Equal(other, []string{"main.go:1 dupl/duplicate-code"}) || len(res.Lost) > 0 {
		t.Errorf("findings %q, lost %+v, YAML\n%s", other, res.Lost, res.YAML)
	}
}

// With every rule of a linter off, golyze no longer reports its unused
// comments as golangci-lint does, and says so.
func TestLostFinding(t *testing.T) {
	res, _ := check(t, map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [gosec, nolintlint]\n  settings: { gosec: { includes: [G204] }, nolintlint: { allow-unused: false } }\n  exclusions: { presets: [common-false-positives] }\n",
		"main.go":       "package m\n\nfunc a() {} //nolint:gosec // nothing\n",
	})
	if len(res.Lost) != 1 || res.Lost[0].Rule != "nolintlint/directive" {
		t.Errorf("lost: %+v", res.Lost)
	}
}

// A value that is given up after its text was read counts as not converted.
func TestValueGivenUp(t *testing.T) {
	res, _ := check(t, map[string]string{
		".golangci.yml": "linters:\n  default: none\n  enable: [revive]\n  settings: { revive: { rules: [{name: exported}] } }\n  exclusions: { rules: [{ text: 'exported type .* should have comment', linters: [revive] }] }\n",
		"main.go":       "package m\n",
	})
	x := exclusion(t, res, "exported type")
	if x.Converted || len(res.Settings) > 0 || len(x.Notes) != 1 || x.Notes[0].Converted {
		t.Errorf("exclusion %+v, settings %+v, want one note that it was not converted", x, res.Settings)
	}
}
