package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/schematest"
)

func printedSchema(t *testing.T) []byte {
	t.Helper()
	code, stdout, stderr := run("config", "schema")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	return []byte(stdout)
}

// loadRejects says why golyze rejects a golyze.yaml, or nil.
func loadRejects(t *testing.T, dir, content string) error {
	t.Helper()
	path := filepath.Join(dir, "golyze.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path, engine.Presets)
	if err != nil {
		return err
	}
	_, err = engine.Checks(c)
	return err
}

// asJSON is v as decoding its JSON gives it back.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The rules and options come from the linters, so that a new one cannot be
// left out.
func TestConfigSchemaLists(t *testing.T) {
	var schema struct {
		Properties struct {
			Extends struct {
				Items struct {
					AnyOf []struct{ Enum []string }
				}
			}
		}
		Definitions struct {
			Rules struct {
				Properties map[string]struct {
					Description string
					AnyOf       []struct {
						Properties map[string]struct {
							Properties map[string]struct {
								Default any
							}
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(printedSchema(t), &schema); err != nil {
		t.Fatal(err)
	}
	listed := schema.Definitions.Rules.Properties
	presets := schema.Properties.Extends.Items.AnyOf[0].Enum
	want := 0
	for _, l := range linters.All() {
		if l.Name == "local" {
			continue
		}
		for _, preset := range []string{"golyze:" + l.Name, "golyze:" + l.Name + "/all"} {
			if !slices.Contains(presets, preset) {
				t.Errorf("extends lacks %s", preset)
			} else if _, err := engine.Presets(preset); err != nil {
				t.Error(err)
			}
		}
		for _, c := range l.Checks {
			r, ok := listed[c.ID()]
			if c.AlwaysOn {
				if ok {
					t.Errorf("%s is listed, but golyze.yaml cannot name it", c.ID())
				}
				continue
			}
			want++
			if !ok {
				t.Errorf("%s is not listed", c.ID())
				continue
			}
			if r.Description != c.Doc {
				t.Errorf("%s: description %q, want %q", c.ID(), r.Description, c.Doc)
			}
			properties := r.AnyOf[1].Properties
			if _, ok := properties["fix"]; ok != c.Fixable {
				t.Errorf("%s: fix listed: %t, want %t", c.ID(), ok, c.Fixable)
			}
			options := properties["options"].Properties
			for _, o := range c.Options() {
				got, ok := options[o.Name]
				if !ok {
					t.Errorf("%s: option %s is not listed", c.ID(), o.Name)
					continue
				}
				if a, b := fmt.Sprint(got.Default), fmt.Sprint(asJSON(t, o.Default)); a != b {
					t.Errorf("%s: option %s: default %s, want %s", c.ID(), o.Name, a, b)
				}
			}
			if len(options) != len(c.Options()) {
				t.Errorf("%s: %d options listed, it has %d", c.ID(), len(options), len(c.Options()))
			}
		}
	}
	if len(listed) != want {
		t.Errorf("%d rules listed, golyze has %d", len(listed), want)
	}
}

// Each option is given values of every type. The schema takes what golyze takes
// of the option's type and of texts, and rejects a value of another type that
// golyze rejects. A flag also takes junk such as a list of one number for a
// number, which the schema does not offer.
func TestConfigSchemaOptionTypes(t *testing.T) {
	valid := schematest.Compile(t, printedSchema(t))
	samples := []struct {
		kind  linters.OptionType
		value string
	}{
		{linters.BoolType, "true"},
		{linters.IntType, "3"},
		{linters.FloatType, "1.5"},
		{linters.StringType, "x"},
		{linters.StringType, `""`},
		{linters.StringType, `"true"`},
		{linters.StringType, `"3"`},
		{linters.StringsType, "[x]"},
		{linters.StringsType, "[]"},
		{linters.ListType, "[1]"},
		{linters.ListType, "[{}]"},
		{linters.MapType, "{}"},
		{linters.MapType, "{x: 1}"},
	}
	// An editor can write the default into golyze.yaml.
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			for _, o := range c.Options() {
				def, err := json.Marshal(o.Default)
				if err != nil {
					t.Fatal(err)
				}
				content := fmt.Sprintf("rules:\n  %s:\n    level: error\n    options:\n      %s: %s\n", c.ID(), o.Name, def)
				if err := valid(content); err != nil {
					t.Errorf("%s: %s: the schema rejects the default %s: %v", c.ID(), o.Name, def, err)
				}
			}
		}
	}
	defer func() {
		for _, l := range linters.All() {
			if err := l.Configure(nil); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			for _, o := range c.Options() {
				for _, s := range samples {
					content := fmt.Sprintf("rules:\n  %s:\n    level: error\n    options:\n      %s: %s\n", c.ID(), o.Name, s.value)
					var f struct {
						Rules map[string]struct{ Options map[string]any }
					}
					if err := yaml.Unmarshal([]byte(content), &f); err != nil {
						t.Fatal(err)
					}
					golyze := l.Configure(map[string]map[string]any{c.Name: maps.Clone(f.Rules[c.ID()].Options)})
					schema := valid(content)
					text := s.kind == linters.StringType || s.kind == linters.StringsType
					// A text can be a list separated by commas, whose
					// elements only golyze checks.
					joined := o.Type == linters.StringsType && s.kind == linters.StringType
					switch {
					case golyze == nil && schema != nil && (text || o.Type == s.kind):
						t.Errorf("%s: %s: %s: golyze takes it, the schema does not: %v", c.ID(), o.Name, s.value, schema)
					case golyze != nil && schema == nil && !joined && !sameType(o.Type, s.kind):
						t.Errorf("%s: %s (%s): %s: the schema takes it, golyze does not: %v", c.ID(), o.Name, o.Type, s.value, golyze)
					}
				}
			}
		}
	}
}

// sameType reports whether a sample has the outer type of an option, so that
// golyze can only reject what is inside it.
func sameType(option, sample linters.OptionType) bool {
	list := func(t linters.OptionType) bool { return t == linters.ListType || t == linters.StringsType }
	return option == sample || list(option) && list(sample) || option == linters.FloatType && sample == linters.IntType
}

func TestConfigSchemaRejectsWhatGolyzeDoes(t *testing.T) {
	valid := schematest.Compile(t, printedSchema(t))
	dir := t.TempDir()
	rules := filepath.Join(dir, ".golyze", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rules, "a.yaml"), []byte("message: m\nhint: h\npattern: time.Now()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rule := func(id, value string) string { return "rules:\n  " + id + ": " + value + "\n" }
	for _, content := range []string{
		"",
		"# nothing\n",
		"rules:\nextends:\noverrides:\nignores:\nbuilds:\n",
		"extends: [golyze:recommended, golyze:govet, golyze:revive/all]\n",
		rule("errcheck/unchecked-error", "off"),
		rule("errcheck/unchecked-error", "{level: shadow, options: ~}"),
		"rules:\n  errcheck/unchecked-error:\n    level: shadow\n    options:\n",
		rule("errcheck/unchecked-error", "{level: warning, options: {}}"),
		rule("golyze/foreign-suppression", "{level: warning, options: {allow: [nolint]}}"),
		rule("golyze/suppression-reason", "error"),
		rule("modernize/any", "{level: error, fix: suggestion}"),
		rule("gocritic/hugeParam", "{level: error, options: {SIZETHRESHOLD: 2}}"),
		rule("local/a", "{level: error, premise: {go: <1.22, require: {example.com/m: '>=v1.2.0 <v2', example.com/n: }}}"),
		"overrides:\n  - files: ['**/*_test.go']\n    rules: {errcheck/unchecked-error: off, local/a: error}\n",
		"ignores: ['gen/**']\nbuilds: {default: {tags: [integration]}}\n",
		"rules:\n  errcheck/unchecked-error: &l error\n  govet/printf: *l\n",
		rule("ireturn/returns-interface", "{level: error, options: {allow: error}}"),
		rule("govet/printf", "{level: error, options: {funcs: [a, b]}}"),
		rule("predeclared/shadows-predeclared", "{level: error, options: {ignore: true}}"),
	} {
		if golyze, schema := loadRejects(t, dir, content), valid(content); golyze != nil || schema != nil {
			t.Errorf("%q: golyze: %v, schema: %v, want both to accept it", content, golyze, schema)
		}
	}
	for _, content := range []string{
		"rule: {}\n",
		"extends: golyze:recommended\n",
		"extends: [golyze:nothing]\n",
		"extends: [golyze:vet]\n",
		"extends: [example.com/shared]\n",
		rule("errcheck/nothing", "error"),
		rule("nothing/nothing", "off"),
		rule("errcheck", "error"),
		rule("vet/printf", "error"),
		rule("golyze/invalid-suppression", "off"),
		rule("golyze/typecheck", "off"),
		rule("nolintlint/directive", "off"),
		rule("errcheck/unchecked-error", "on"),
		rule("errcheck/unchecked-error", ""),
		rule("errcheck/unchecked-error", "{}"),
		rule("errcheck/unchecked-error", "{level: error, severity: high}"),
		rule("errcheck/unchecked-error", "{level: error, options: {nothing: 1}}"),
		rule("errcheck/unchecked-error", "{level: error, options: {exclude-functions: fmt.Println}}"),
		rule("errcheck/unchecked-error", "{level: error, fix: safe}"),
		rule("golyze/unused-suppression", "{level: error, options: {allow: [nolint]}}"),
		rule("golyze/foreign-suppression", "{level: error, options: {allow: nolint}}"),
		rule("modernize/any", "{level: error, fix: always}"),
		rule("modernize/any", "{level: error, fix: }"),
		rule("errcheck/unchecked-error", "{level: error, premise: {go: <1.22}}"),
		rule("local/a", "{level: error, premise: {}}"),
		rule("local/a", "{level: error, premise: }"),
		rule("local/a", "{level: error, premise: {go: 1.22}}"),
		rule("local/a", "{level: error, premise: {require: {}}}"),
		rule("local/a", "{level: error, premise: {tags: x}}"),
		rule("local/a", "{level: error, extra: 1}"),
		"overrides:\n  - rules: {errcheck/unchecked-error: off}\n",
		"overrides:\n  - files: []\n",
		"overrides:\n  - files: [a]\n    ignores: [a]\n",
		"overrides:\n  - files: [a]\n    rules: {local/a: {level: error, premise: {go: <1.22}}}\n",
		"overrides:\n  - files: [a]\n    rules: {errcheck/nothing: off}\n",
		"ignores: gen/**\n",
		"builds: {a: {}, b: {}}\n",
		"builds: {a: {flags: []}}\n",
		rule("ireturn/returns-interface", "{level: error, options: {allow: {error: true}}}"),
		rule("ireturn/returns-interface", "{level: error, options: {allow: 5}}"),
		rule("ireturn/returns-interface", "{level: error, options: {allow: [[error]]}}"),
		rule("govet/printf", "{level: error, options: {funcs: }}"),
		rule("predeclared/shadows-predeclared", "{level: error, options: {ignore: {new: true}}}"),
	} {
		golyze, schema := loadRejects(t, dir, content), valid(content)
		if golyze == nil || schema == nil {
			t.Errorf("%q: golyze: %v, schema: %v, want both to reject it", content, golyze, schema)
		}
	}
}

// migrate writes what golangci-lint's configurations turn into: those of the
// compatibility benchmark, and one that enables every linter.
func TestConfigSchemaTakesMigrations(t *testing.T) {
	valid := schematest.Compile(t, printedSchema(t))
	configs, err := filepath.Glob("../../bench/compat/*/.golangci.y*ml")
	if err != nil || len(configs) == 0 {
		t.Fatal("found no golangci-lint configuration", err)
	}
	every := fstest.MapFS{
		"go.mod":        {Data: []byte("module example.com/m\n\ngo 1.27\n")},
		"m.go":          {Data: []byte("package m\n")},
		".golangci.yml": {Data: []byte("version: \"2\"\nlinters:\n  default: all\n")},
	}
	repositories := map[string]fs.FS{"every-linter": every}
	for _, path := range configs {
		repositories[filepath.Base(filepath.Dir(path))] = os.DirFS(filepath.Dir(path))
	}
	for _, name := range slices.Sorted(maps.Keys(repositories)) {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, repositories[name]); err != nil {
				t.Fatal(err)
			}
			t.Chdir(dir)
			code, stdout, stderr := run("migrate", "golangci-lint", "-o", "-")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			if err := valid(stdout); err != nil {
				t.Errorf("%v\n%s", err, stdout)
			}
		})
	}
}
