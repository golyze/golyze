package migrate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wadackel/golt/internal/config"
	"github.com/wadackel/golt/internal/engine"
	"github.com/wadackel/golt/internal/migrate"
)

// TestConvertLoads converts settings that select sub-checks or rename
// options and checks golt accepts the result.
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
	res, err := migrate.Convert(g)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "golt.yaml")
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
		"govet/shadow": false, "govet/nilness": true, "govet/printf": true,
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
	report := strings.Join(res.Report, "\n")
	for _, want := range []string{"linter notalinter", "std-error-handling", "gofmt", `path "_test\\.go"`} {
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
	res, err := migrate.Convert(g)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "golt.yaml")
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
