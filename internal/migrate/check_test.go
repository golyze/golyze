package migrate_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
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
	res, err := migrate.Check(g, migrate.Options{ConfigDir: dir, OutDir: dir}, func(l migrate.Lint) (*engine.Result, error) {
		cfg, err := config.Parse(out, l.YAML, engine.Presets)
		if err != nil {
			return nil, err
		}
		return engine.Run(engine.Options{Dir: dir, Config: cfg, HonorForeign: l.HonorForeign, Overlay: l.Overlay})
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
	res, err := migrate.Check(g, migrate.Options{}, func(migrate.Lint) (*engine.Result, error) { return nil, failure })
	if err != nil || res.LintErr != failure || res.Lint != nil || string(res.YAML) != string(want.YAML) {
		t.Errorf("%v, LintErr %v, Lint %v", err, res.LintErr, res.Lint)
	}
}

// What nolintlint asks of //nolint comments becomes golyze's rules about its own.
func TestNolintlint(t *testing.T) {
	const cfg = "linters:\n  default: none\n  enable: [errcheck, nolintlint]\n  settings: { nolintlint: %s }\n  exclusions: %s\n"
	for _, test := range []struct {
		settings, exclusions string
		want                 []string
		notes                int
	}{
		{"{ allow-unused: false, require-specific: true }", "{}", []string{"main.go:3 golyze/unused-suppression", "main.go:5 golyze/unused-suppression"}, 0},
		{"{ allow-unused: true }", "{}", nil, 0},
		{"{ allow-unused: true, require-explanation: true, allow-no-explanation: [errcheck] }", "{}", []string{"main.go:5 golyze/suppression-reason"}, 1},
		{"{ allow-no-explanation: [] }", "{ rules: [{ path: main, linters: [nolintlint] }] }", nil, 0},
	} {
		res, _ := check(t, map[string]string{
			".golangci.yml": fmt.Sprintf(cfg, test.settings, test.exclusions),
			"main.go":       "package m\n\nfunc a() {} //nolint:errcheck // nothing\n\nfunc b() {} //nolint:errcheck\n",
		})
		if open, other := places(res); !slices.Equal(slices.Concat(open, other), test.want) || len(res.Settings) != test.notes {
			t.Errorf("%s, %s: findings %q and %q, notes %+v", test.settings, test.exclusions, open, other, res.Settings)
		}
		if strings.Contains(string(res.YAML), "nolintlint") {
			t.Errorf("nolintlint in\n%s", res.YAML)
		}
	}
}

// The rule about the comments of other tools is an error once none is left, also
// in the files that this build does not have.
func TestForeignSuppressionLevel(t *testing.T) {
	const (
		cfg      = "linters:\n  default: none\n  enable: [errcheck, staticcheck]\n  exclusions: { paths: [skipped/] }\n"
		migrated = "package m\n\nimport \"os\"\n\nfunc a() { os.Remove(\"a\") } //nolint:errcheck\n"
	)
	for name, tc := range map[string]struct {
		files map[string]string
		left  int
		first string
		other string // the level of the finding below a golyze.yaml with an entry of its own
	}{
		"none": {files: map[string]string{"skipped/a.go": "package skipped //nolint\n", "testdata/a.go": "package a //nolint\n", "vendor/x/a.go": "package a //nolint\n",
			"gen.go": "// Code generated by x. DO NOT EDIT.\n\npackage m //nolint\n"}},
		"a module with its own":          {files: map[string]string{"nested/go.mod": "module other\n", "nested/golyze.yaml": "", "nested/a.go": "package nested //nolint\n"}},
		"another module":                 {files: map[string]string{"nested/go.mod": "module other\n", "nested/a.go": "package nested //nolint\n"}, left: 1, first: "a.go:1"},
		"below a golyze.yaml of its own": {files: map[string]string{"sub/golyze.yaml": "rules: { errcheck/unchecked-error: error }\n", "sub/a.go": "package sub\n\nvar a int //nolint:staticcheck\n"}},
		"below one that extends":         {files: map[string]string{"sub/golyze.yaml": "extends: [../golyze.yaml]\n", "sub/a.go": "package sub\n\nvar a int //nolint:staticcheck\n"}, left: 1, first: "a.go:3"},
		"below one with its own level": {files: map[string]string{"sub/golyze.yaml": "extends: [../golyze.yaml]\nrules: { golyze/foreign-suppression: { level: warning, options: { allow: [nolint] } } }\n",
			"sub/a.go": "package sub\n\nvar a int //nolint:staticcheck\n"}},
		"below one that reports them": {files: map[string]string{"sub/golyze.yaml": "rules: { golyze/foreign-suppression: { level: warning, options: { allow: [nosec] } } }\n",
			"sub/a.go": "package sub\n\nvar a int //nolint:staticcheck\n\nvar b int // #nosec\n"}, other: "warning"},
		"below one that turns it off": {files: map[string]string{"sub/golyze.yaml": "extends: [../golyze.yaml]\nrules: { golyze/foreign-suppression: off }\n",
			"sub/a.go": "package sub\n\nvar a int //nolint:staticcheck\n"}},
		"a tag of gosec below": {files: map[string]string{
			"sub/golyze.yaml": "extends: [../golyze.yaml]\noverrides:\n  - files: [a.go]\n    rules: { gosec/G304: { level: error, options: { config: { global: { \"#nosec\": \"#ours\" } } } } }\n",
			"sub/a.go":        "package sub\n\nvar a int // #ours\n", "sub/b.go": "package sub\n\nvar b int // #ours\n"}, left: 1, first: "a.go:3"},
		"left here":     {files: map[string]string{"b.go": "package m\n\nvar b int //nolint:staticcheck\n"}, left: 1, first: "b.go:3"},
		"another OS":    {files: map[string]string{"b_plan9.go": "package m\n\nvar b int // #nosec\n"}, left: 1, first: "b_plan9.go:3"},
		"a tag":         {files: map[string]string{"b.go": "//go:build never\n\npackage m\n\n//lint:ignore SA1019 why\nvar b int\n"}, left: 1, first: "b.go:5"},
		"does not load": {files: map[string]string{"b.go": "//go:build never\n\npackage m\n\nvar b int //nolint\n\nfunc {\n"}, left: 1, first: "b.go:5"},
	} {
		t.Run(name, func(t *testing.T) {
			files := maps.Clone(tc.files)
			files[".golangci.yml"], files["main.go"] = cfg, migrated
			res, on := check(t, files)
			want := config.Error
			if tc.left > 0 {
				want = config.Warning
			}
			if got := on[linters.ForeignSuppression].Level; got != want || res.LeftComments.Count != tc.left {
				t.Errorf("level %s, want %s; %+v left", got, want, res.LeftComments)
			}
			if at := res.LeftComments.First; tc.left > 0 && fmt.Sprintf("%s:%d", filepath.Base(at.Filename), at.Line) != tc.first {
				t.Errorf("first at %v, want %s", at, tc.first)
			}
			var other []string
			for _, is := range res.Lint.Issues {
				if is.Rule != linters.ForeignSuppression || is.Level != want.String() {
					other = append(other, is.Level)
				}
			}
			// This build does not have all that are left.
			if strings.Join(other, " ") != tc.other || len(res.Lint.Issues)-len(other) > tc.left {
				t.Errorf("findings %+v, want the levels %s and %q", res.Lint.Issues, want, tc.other)
			}
		})
	}
}

// The configuration of a repository can be migrated for one module in it. The
// comments in the others are not this golyze.yaml's.
func TestForeignSuppressionLevelOfInnerModule(t *testing.T) {
	const old = "package m\n\nvar a int //nolint\n"
	for name, tc := range map[string]struct {
		files map[string]string
		out   string
		same  bool // sub is no module of its own
		left  int
		// The golyze.yaml has another name; the directory is a symbolic link.
		renamed, link bool
	}{
		"left in the outer module":    {files: map[string]string{"a.go": old, "sub/a.go": "package m\n"}, out: "sub"},
		"left in the module":          {files: map[string]string{"a.go": "package m\n", "sub/a.go": old}, out: "sub", left: 1},
		"a module that reads another": {files: map[string]string{"sub/a.go": "package m\n", "tools/golyze.yaml": "", "tools/x/go.mod": "module x\n", "tools/x/a.go": old}, out: "."},
		"another, but with --config":  {files: map[string]string{"sub/a.go": "package m\n", "tools/golyze.yaml": "", "tools/a.go": old}, out: ".", renamed: true, left: 1},
		"through a symbolic link":     {files: map[string]string{"sub/a.go": old}, out: ".", link: true, left: 1},
		"outside in the same module":  {files: map[string]string{"go.mod": "module example.com/m\n", "a.go": old, "sub/a.go": "package m\n"}, out: "sub", same: true},
		"above the module":            {files: map[string]string{"sub/a.go": old}, out: ".", left: 1},
		"somewhere else":              {files: map[string]string{"a.go": "package m\n", "sub/a.go": old}, out: "../elsewhere", left: 1},
	} {
		for _, loads := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, loads %v", name, loads), func(t *testing.T) {
				dir := t.TempDir()
				out := filepath.Join(dir, tc.out)
				files := maps.Clone(tc.files)
				if !tc.same {
					files["sub/go.mod"] = "module example.com/m/sub\n"
				}
				if tc.out == "sub" {
					files["go.mod"] = "module example.com/m\n"
				}
				for name, content := range files {
					p := filepath.Join(dir, filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if tc.link {
					link := filepath.Join(t.TempDir(), "link")
					if err := os.Symlink(dir, link); err != nil {
						t.Skip(err)
					}
					dir, out = link, link
				}
				g, err := migrate.Parse([]byte("version: \"2\"\n"))
				if err != nil {
					t.Fatal(err)
				}
				sub := filepath.Join(dir, "sub")
				res, err := migrate.Check(g, migrate.Options{ConfigDir: dir, OutDir: out, Renamed: tc.renamed, LintDir: sub, KeepComments: true}, func(l migrate.Lint) (*engine.Result, error) {
					if !loads {
						return nil, errors.New("no")
					}
					cfg, err := config.Parse(filepath.Join(out, "golyze.yaml"), l.YAML, engine.Presets)
					if err != nil {
						return nil, err
					}
					return engine.Run(engine.Options{Dir: sub, Config: cfg, HonorForeign: l.HonorForeign, Overlay: l.Overlay})
				})
				if err != nil {
					t.Fatal(err)
				}
				if res.LeftComments.Count != tc.left {
					t.Errorf("%+v left, want %d", res.LeftComments, tc.left)
				}
			})
		}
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
