package pattern

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/premise"
)

func TestTemplateIsAWorkingRule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.yaml")
	if err := os.WriteFile(path, Template, 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if errs := NewTester().Test(r); len(errs) > 0 {
		t.Error(errs)
	}
}

// A directory named with characters of a glob has its rules too.
func TestRuleDirWithGlobCharacters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a[b]")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.yaml"), Template, 0o644); err != nil {
		t.Fatal(err)
	}
	rules, err := Load([]string{dir})
	if err != nil || len(rules) != 1 || len(Files([]string{dir})) != 1 {
		t.Errorf("Load: %d rules, %v; Files: %v", len(rules), err, Files([]string{dir}))
	}
}

// A key that rule files learn has to be used or named in the template.
func TestTemplateNamesEveryKey(t *testing.T) {
	keys := map[string]bool{
		// Example and premise.Premise read their keys themselves.
		"code": true, "fixed": true,
	}
	for k := range premise.Schema() {
		keys[k] = true
	}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			walk(t.Elem())
		case reflect.Struct:
			if seen[t] || t == reflect.TypeFor[yaml.Node]() || t == reflect.TypeFor[Example]() {
				return
			}
			seen[t] = true
			for f := range t.Fields() {
				name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
				if name == "" {
					name = strings.ToLower(f.Name)
				}
				keys[name] = true
				walk(f.Type)
			}
		}
	}
	walk(reflect.TypeFor[file]())
	walk(reflect.TypeFor[condFile]())
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if !regexp.MustCompile(`(?m)^\s*(# *)?` + regexp.QuoteMeta(key) + `:`).Match(Template) {
			t.Errorf("template.yaml neither uses nor names the key %q", key)
		}
	}
}
