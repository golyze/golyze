package migrate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
)

// TestConvertLoads converts settings that select sub-checks or rename
// options and checks golyze accepts the result.
func TestConvertLoads(t *testing.T) {
	src := `
version: "2"
run:
  tests: false
  build-tags: [integration]
linters:
  default: standard
  enable: [modernize, testifylint, mnd, errorlint, perfsprint, gosec, thelper, spancheck, wsl_v5, notalinter]
  disable: [unused]
  settings:
    govet:
      enable-all: true
      disable: [fieldalignment, shadow]
    staticcheck:
      checks: ["all", "-ST1000", "-QF*"]
    modernize:
      disable: [omitzero]
    testifylint:
      enable-all: true
      disable: [float-compare, go-require]
      formatter:
        require-f-funcs: true
    mnd:
      checks: [argument, case]
      ignored-numbers: ["0666"]
    errorlint:
      asserts: false
      errorf-multi: false
    perfsprint:
      strconcat: false
    gosec:
      excludes: [G104]
      severity: medium
    thelper:
      test:
        begin: false
    spancheck:
      checks: [end, set-status]
    wsl_v5:
      allow-first-in-block: true
  exclusions:
    presets: [std-error-handling]
    rules:
      - path: _test\.go
        linters: [errcheck]
formatters:
  enable: [gofmt]
`
	g, err := migrate.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	res, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "golyze.yaml")
	if err := os.WriteFile(path, res.YAML, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, engine.Presets)
	if err != nil {
		t.Fatalf("%v\n%s", err, res.YAML)
	}
	checks, err := engine.Checks(cfg)
	if err != nil {
		t.Fatalf("%v\n%s", err, res.YAML)
	}
	ids := map[string]bool{}
	for _, c := range checks {
		ids[c.ID()] = true
	}
	for id, want := range map[string]bool{
		"govet/shadow": false, "govet/nilness": true, "govet/printf": true, "govet/sqlrowserr": false,
		"staticcheck/ST1000": false, "staticcheck/SA1000": true, "staticcheck/ST1003": true,
		"unused/unused-identifier": false,
		"modernize/omitzero":       false, "modernize/minmax": true,
		"testifylint/float-compare": false, "testifylint/suite-thelper": true, "testifylint/formatter": true,
		"mnd/argument": true, "mnd/assign": false,
		"errorlint/asserts": false, "errorlint/errorf": true,
		"gosec/G104": false, "gosec/G101": true,
		"thelper/t_begin": false, "thelper/t_first": true,
		"spancheck/set-status": true, "spancheck/record-error": false,
	} {
		if ids[id] != want {
			t.Errorf("%s enabled = %v, want %v", id, ids[id], want)
		}
	}
	report := strings.Join(notes(res, false), "\n")
	for _, want := range []string{"linter notalinter", "gofmt"} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if !strings.Contains(string(res.YAML), "integration") || !strings.Contains(string(res.YAML), "**/*_test.go") {
		t.Errorf("build tags or test ignore missing:\n%s", res.YAML)
	}
}

// TestConvertGocriticRevive checks the selection and options of gocritic
// and revive survive conversion.
func TestConvertGocriticRevive(t *testing.T) {
	src := `
version: "2"
linters:
  default: none
  enable: [gocritic, revive]
  settings:
    gocritic:
      enabled-tags: [performance]
      disabled-checks: [appendCombine, captLocal]
      settings:
        hugeParam:
          sizeThreshold: 100
    revive:
      confidence: 0.5
      enable-default-rules: true
      rules:
        - name: argument-limit
          arguments: [3]
        - name: exported
          disabled: true
        - name: line-length-limit
          arguments: [120]
          severity: error
      directives:
        - name: specify-disable-reason
          severity: error
`
	g, err := migrate.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	res, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "golyze.yaml")
	if err := os.WriteFile(path, res.YAML, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, engine.Presets)
	if err != nil {
		t.Fatalf("%v\n%s", err, res.YAML)
	}
	checks, err := engine.Checks(cfg)
	if err != nil {
		t.Fatalf("%v\n%s", err, res.YAML)
	}
	ids := map[string]bool{}
	for _, c := range checks {
		ids[c.ID()] = true
	}
	for id, want := range map[string]bool{
		"gocritic/appendAssign": true, "gocritic/hugeParam": true, "gocritic/rangeValCopy": true,
		"gocritic/appendCombine": false, "gocritic/captLocal": false, "gocritic/importShadow": false,
		"revive/argument-limit": true, "revive/line-length-limit": true, "revive/var-naming": true,
		"revive/exported": false, "revive/cyclomatic": false,
		"revive/specify-disable-reason": true, "revive/specify-disable-rule": false,
	} {
		if ids[id] != want {
			t.Errorf("%s enabled = %v, want %v\n%s", id, ids[id], want, res.YAML)
		}
	}
}

// TestConvertFiles covers what needs the configuration's files: golangci-lint's
// path placeholders and the files only lax mode treats as generated.
func TestConvertFiles(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":            "module example.com/m\n",
		"sub/strict.go":     "// Code generated by x. DO NOT EDIT.\n\npackage sub\n",
		"sub/lax.go":        "// Generated. DO NOT EDIT.\n\npackage sub\n",
		"sub/after.go":      "package sub\n\n// do not edit\n",
		"sub/plain.go":      "// Copyright.\n\npackage sub\n",
		"sub/inbody.go":     "package sub\n\nfunc f() {\n\t// do not edit\n}\n",
		"sub/vendor/v.go":   "// DO NOT EDIT\n\npackage v\n",
		"sub/testdata/t.go": "// DO NOT EDIT\n\npackage t\n",
		"sub/deep/d.go":     "/* autogenerated file */\n\npackage deep\n",
	}
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := `
version: "2"
run:
  relative-path-mode: gomod
linters:
  default: none
  enable: [gocritic]
  settings:
    gocritic:
      enabled-checks: [ruleguard]
      settings:
        ruleguard:
          rules: "${config-path}/rules/a.go,${base-path}/b.go"
  exclusions:
    generated: lax
    rules:
      - path: x\.go
        linters: revive
issues:
  fix: true
`
	g, err := migrate.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Linters.Exclusions.Rules[0].Linters; len(got) != 1 || got[0] != "revive" {
		t.Errorf("exclusion rule linters = %q, want [revive]", got)
	}
	res, err := migrate.Convert(g, migrate.Options{ConfigDir: filepath.Join(root, "sub"), OutDir: root})
	if err != nil {
		t.Fatal(err)
	}
	y := string(res.YAML)
	for _, want := range []string{
		"rules: sub/rules/a.go,b.go",
		"ignores:\n  - sub/after.go\n  - sub/deep/d.go\n  - sub/lax.go\nrules:",
	} {
		if !strings.Contains(y, want) {
			t.Errorf("golyze.yaml lacks %q:\n%s", want, y)
		}
	}
	if !strings.Contains(strings.Join(notes(res, false), "\n"), "issues.fix: golyze fixes only when asked; run `golyze run --fix` ") {
		t.Errorf("report does not mention issues.fix: %q", notes(res, false))
	}
}

// TestConvertDropsUnknownKeys checks that keys golangci-lint ignores, which
// golyze would reject, are dropped and reported: one inside a list entry and
// the settings of a linter that takes none.
func TestConvertDropsUnknownKeys(t *testing.T) {
	g, err := migrate.Parse([]byte(`
version: "2"
linters:
  default: none
  enable: [forbidigo, ineffassign]
  settings:
    forbidigo:
      forbid:
        - pattern: ^fmt\.Println$
          message: use the logger
    ineffassign:
      no-such-setting: true
`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "golyze.yaml")
	if err := os.WriteFile(path, res.YAML, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, engine.Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Checks(cfg); err != nil {
		t.Fatalf("golyze rejects the result: %v\n%s", err, res.YAML)
	}
	report := strings.Join(notes(res, false), "\n")
	for _, want := range []string{`forbidigo: "message"`, `ineffassign: "no-such-setting"`} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %s: %q", want, notes(res, false))
		}
	}
	if !strings.Contains(string(res.YAML), `pattern: ^fmt\.Println$`) {
		t.Errorf("the pattern was dropped:\n%s", res.YAML)
	}
}

func TestConvertOlderLinterNames(t *testing.T) {
	g, err := migrate.Parse([]byte(`version: "2"
linters:
  default: standard
  enable: [stylecheck, vet, gosimple]
  disable: [vetshadow]
  settings:
    stylecheck:
      checks: [ST1000]
`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := migrate.Convert(g, migrate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "golyze.yaml")
	if err := os.WriteFile(path, res.YAML, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, engine.Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Checks(cfg); err != nil {
		t.Fatalf("golyze rejects the result: %v\n%s", err, res.YAML)
	}
	for _, id := range []string{"staticcheck/S1000", "staticcheck/SA1000", "govet/printf"} {
		if _, ok := cfg.Rules[id]; !ok {
			t.Errorf("%s is missing:\n%s", id, res.YAML)
		}
	}
	report := strings.Join(notes(res, false), "\n")
	for _, want := range []string{"linters.disable: vetshadow", "linters.settings.stylecheck"} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
}

// TestConvertPathsForAnotherDirectory checks that a path which golangci-lint
// reads from where it runs still names the same file.
func TestConvertPathsForAnotherDirectory(t *testing.T) {
	g, err := migrate.Parse([]byte(`version: "2"
linters:
  default: none
  enable: [gocritic, goheader]
  settings:
    goheader:
      template-path: header.txt
    gocritic:
      enabled-checks: [ruleguard]
      settings:
        ruleguard:
          rules: "rules/*.go, ${config-path}/a.go, /abs/b.go"
`))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for out, want := range map[string][]string{
		root:                       {"template-path: header.txt", "rules/*.go, a.go, /abs/b.go"},
		filepath.Join(root, "sub"): {"template-path: ../header.txt", "../rules/*.go,../a.go,/abs/b.go"},
	} {
		res, err := migrate.Convert(g, migrate.Options{ConfigDir: root, LintDir: root, OutDir: out})
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range want {
			if !strings.Contains(string(res.YAML), line) {
				t.Errorf("%s lacks %q:\n%s", out, line, res.YAML)
			}
		}
	}
}
