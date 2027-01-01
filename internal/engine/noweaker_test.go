package engine

import (
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// A Go rule only has to have other code to be another one.
const (
	oneRule     = "package rules\n"
	anotherRule = "package rules // another\n"
)

// applied reads a configuration in dir with the Go rule that its directory has.
func applied(t *testing.T, dir, file string) Applied {
	t.Helper()
	c, err := config.Load(filepath.Join(dir, file), Presets)
	if err != nil {
		t.Fatal(err)
	}
	return Applied{Config: c, Rules: NewRuleReader()}
}

func TestNoWeaker(t *testing.T) {
	const above = "rules:\n  govet/assign: error\n  govet/unusedresult: { level: warning, options: { funcs: [fmt.Sprint] } }\n"
	const extends = "extends: [../.golyze.yaml]\n"
	const globs = above + "overrides:\n  - files: [gen/**, pay/x/**]\n    rules: { govet/assign: off }\nignores: [old/**]\n"
	const withLocal = above + "  local/noexit: error\n"
	const withShadow = above + "  local/noexit: shadow\n"
	for _, tc := range []struct {
		name       string
		above, now string
		want       bool
	}{
		{"nothing else", above, extends, true},
		{"more", above, extends + "rules: { govet/shadow: error, govet/unusedresult: { level: error, options: { funcs: [fmt.Sprint] } } }\n", true},
		{"with overrides and ignores above", globs, extends, true},
		{"a rule off", above, extends + "rules: { govet/assign: off }\n", false},
		{"a lower level", above, extends + "rules: { govet/assign: warning }\n", false},
		{"an override", above, extends + "overrides: [{ files: [x/**], rules: { govet/assign: off } }]\n", false},
		{"an override like one above", globs, extends + "overrides: [{ files: [gen/**], rules: { govet/assign: off } }]\n", false},
		{"ignores", above, extends + "ignores: [x/**]\n", false},
		{"ignores like those above", globs, extends + "ignores: [old/**]\n", false},
		{"no options", above, extends + "rules: { govet/unusedresult: error }\n", false},
		{"other options", above, extends + "rules: { govet/unusedresult: { level: error, options: { funcs: [] } } }\n", false},
		{"other options in some files", above, extends + "overrides: [{ files: [x/**], rules: { govet/unusedresult: error } }]\n", false},
		{"build tags", above, extends + "builds: { default: { tags: [x] } }\n", false},
		{"with a Go rule", withLocal, extends, true},
		{"a premise", withLocal, extends + "rules: { local/noexit: { level: error, premise: { go: \"<1.99\" } } }\n", false},
		{"a Go rule raised from shadow", withShadow, extends + "rules: { local/noexit: error }\n", true},
		{"a Go rule raised from shadow in some files", withShadow, extends + "overrides: [{ files: [x/**], rules: { local/noexit: error } }]\n", true},
		{"a Go rule raised from shadow and off in some files", withShadow, extends + "rules: { local/noexit: error }\noverrides: [{ files: [x/**], rules: { local/noexit: off } }]\n", false},
		{"a Go rule raised from shadow with a premise", withShadow, extends + "rules: { local/noexit: { level: error, premise: { go: \"<1.99\" } } }\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{
				".golyze.yaml": tc.above, "pay/.golyze.yaml": tc.now,
				".golyze/rules/go.mod": "module example.com/rules\n", ".golyze/rules/rules.go": oneRule,
			})
			if got := applied(t, dir, "pay/.golyze.yaml").NoWeaker(applied(t, dir, ".golyze.yaml")); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// The code moves from svc to api.
func TestNoWeakerForMovedFiles(t *testing.T) {
	const strict = "rules:\n  govet/shadow: error\n  govet/unusedresult: { level: error, options: { funcs: [fmt.Sprint] } }\n"
	const inSomeFiles = "rules:\n  govet/unusedresult: error\noverrides:\n  - files: [a.go]\n    rules: { govet/unusedresult: { level: error, options: { funcs: [fmt.Sprint] } } }\n"
	const withLocal = strict + "  local/noexit: error\n"
	const withShadow = strict + "  local/noexit: shadow\n"
	for _, tc := range []struct {
		name     string
		was, now string
		rule     string // in api
		files    []string
		want     bool
	}{
		{"the same", strict, strict, oneRule, []string{"a.go"}, true},
		{"by extending the old one", strict, "extends: [../svc/.golyze.yaml]\n", oneRule, []string{"a.go"}, true},
		{"a rule less", strict, "rules:\n  govet/unusedresult: { level: error, options: { funcs: [fmt.Sprint] } }\n", oneRule, []string{"a.go"}, false},
		{"ignored now", strict, strict + "ignores: [a.go]\n", oneRule, []string{"a.go"}, false},
		{"ignored before", strict + "ignores: [a.go]\n", "rules: {}\n", oneRule, []string{"a.go"}, true},
		{"build tags", strict, strict + "builds: { default: { tags: [x] } }\n", oneRule, []string{"a.go"}, false},
		{"other options", strict, "rules:\n  govet/shadow: error\n  govet/unusedresult: { level: error, options: { funcs: [fmt.Sprintf] } }\n", oneRule, []string{"a.go"}, false},
		{"other options for one of the files", inSomeFiles, "rules:\n  govet/unusedresult: error\n", oneRule, []string{"b.go", "a.go"}, false},
		{"other options for none of the files", inSomeFiles, "rules:\n  govet/unusedresult: error\n", oneRule, []string{"b.go"}, true},
		{"the same Go rule", withLocal, withLocal, oneRule, []string{"a.go"}, true},
		{"another Go rule of the name", withLocal, withLocal, anotherRule, []string{"a.go"}, false},
		{"another Go rule of the name, raised from shadow", withShadow, withLocal, anotherRule, []string{"a.go"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{
				"svc/.golyze.yaml": tc.was, "svc/.golyze/rules/go.mod": "module example.com/rules\n", "svc/.golyze/rules/rules.go": oneRule,
				"api/.golyze.yaml": tc.now, "api/.golyze/rules/go.mod": "module example.com/rules\n", "api/.golyze/rules/rules.go": tc.rule,
			})
			var files []MovedFile
			for _, name := range tc.files {
				files = append(files, MovedFile{Name: filepath.Join(dir, "api", name), Was: filepath.Join(dir, "svc", name)})
			}
			if got := applied(t, dir, "api/.golyze.yaml").NoWeakerFor(files, applied(t, dir, "svc/.golyze.yaml")); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
