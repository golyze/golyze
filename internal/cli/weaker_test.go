package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// weakerLines returns what golyze run --new lists, and fails the test when
// anything else ends the run with another exit code than 0.
func weakerLines(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, args...)...)
	if code != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	return strings.ReplaceAll(strings.Join(weakerLine.FindAllString(stdout, -1), ""), "weaker: ", "")
}

func TestWeaker(t *testing.T) {
	textFormat(t)
	const base = "rules:\n  govet/assign: error\n  govet/shadow: warning\n  local/noexit: error\n"
	const plain = "rules:\n  govet/assign: error\n  govet/shadow: warning\n"
	const preset = "extends: [\"golyze:recommended\"]\n"
	const toolsMod = "module example.com/tools\n\ngo 1.26\n\ntoolchain go1.27.4\n"
	const payMod = "module example.com/pay\n\ngo 1.26\n\ntoolchain go1.27.4\n"
	files := map[string]string{
		"go.mod": goMod, "a.go": "package m\n", "pay/a.go": "package pay\n", "user/a.go": "package user\n",
		".golyze.yaml": base, rulesFile: noExit,
	}
	for _, tc := range []struct {
		name     string
		was, now map[string]string // "" removes a file
		want     string
	}{
		{"nothing", nil, map[string]string{"a.go": "package m\n\nvar A = 1\n"}, ""},
		{"a level", nil, map[string]string{".golyze.yaml": strings.Replace(base, "assign: error", "assign: off", 1)}, ".golyze.yaml:2: govet/assign went from error to off\n"},
		{"a level that is gone", nil, map[string]string{".golyze.yaml": strings.Replace(base, "  govet/shadow: warning\n", "", 1)}, ".golyze.yaml:1: govet/shadow went from warning to off\n"},
		{"a higher level", nil, map[string]string{".golyze.yaml": strings.Replace(base, "shadow: warning", "shadow: error", 1)}, ""},
		{
			"an override", nil, map[string]string{".golyze.yaml": base + "overrides:\n  - files: [\"pay/**\", \"user/**\"]\n    rules:\n      govet/assign: off\n"},
			".golyze.yaml:8: govet/assign went from error to off in pay/**, user/**\n",
		},
		{"ignores", nil, map[string]string{".golyze.yaml": base + "ignores:\n  - user/**\n"}, ".golyze.yaml:6: user/** is ignored\n"},
		{"an ignore directive", nil, map[string]string{"go.mod": goMod + "\nignore ./user\n"}, "go.mod:5: ./user is ignored\n"},
		{"a lower go line", map[string]string{"go.mod": strings.Replace(goMod, "go 1.25", "go 1.26", 1)}, nil, ""},
		{
			"a file that is extended", map[string]string{".golyze.yaml": "extends: [./base.yaml]\n", "base.yaml": plain, "pay/.golyze.yaml": "extends: [../base.yaml]\n"},
			map[string]string{"base.yaml": strings.Replace(plain, "assign: error", "assign: warning", 1)}, "base.yaml:2: govet/assign went from error to warning\n",
		},
		{
			"an override and ignores in a file that directories extend", map[string]string{"pay/.golyze.yaml": "extends: [../.golyze.yaml]\n", "pay/sub/.golyze.yaml": "extends: [../../.golyze.yaml]\n", "pay/sub/s.go": "package sub\n"},
			map[string]string{".golyze.yaml": base + "overrides:\n  - files: [\"**/gen/**\"]\n    rules:\n      govet/assign: off\nignores: [user/**]\n"},
			".golyze.yaml:8: govet/assign went from error to off in **/gen/**\n.golyze.yaml:9: user/** is ignored\n",
		},
		{
			"an override in a file of another directory that is extended", map[string]string{".golyze.yaml": "extends: [./shared/base.yaml]\n", "shared/base.yaml": plain, "pay/.golyze.yaml": "extends: [../shared/base.yaml]\n"},
			map[string]string{"shared/base.yaml": plain + "overrides:\n  - files: [\"**/gen/**\"]\n    rules:\n      govet/assign: off\n"},
			"shared/base.yaml:7: govet/assign went from error to off in **/gen/**\n",
		},
		{
			"weaker only below a configuration that extends", map[string]string{".golyze.yaml": "extends: [./base.yaml]\noverrides:\n  - files: [\"**/gen/**\"]\n    rules: {govet/assign: error}\n", "base.yaml": plain, "pay/.golyze.yaml": "extends: [../base.yaml]\n"},
			map[string]string{"base.yaml": plain + "overrides:\n  - files: [\"**/gen/**\"]\n    rules:\n      govet/assign: off\n"},
			"base.yaml:7: govet/assign went from error to off in **/gen/**\n",
		},
		{
			"weaker by another amount below", map[string]string{"pay/.golyze.yaml": "extends: [../.golyze.yaml]\nrules: {govet/assign: warning}\n"},
			map[string]string{".golyze.yaml": base + "overrides:\n  - files: [\"**/gen/**\"]\n    rules:\n      govet/assign: off\n"},
			".golyze.yaml:8: govet/assign went from error to off in **/gen/**\n.golyze.yaml:8: govet/assign went from warning to off in **/gen/**\n",
		},
		{
			"a glob of another directory than the line", map[string]string{".golyze.yaml": base + "overrides:\n  - files: [\"x/**\"]\n    rules: {govet/assign: error}\n", "pay/.golyze.yaml": "extends: [../.golyze.yaml]\nrules: {govet/assign: warning}\n"},
			map[string]string{".golyze.yaml": strings.Replace(base, "assign: error", "assign: warning", 1)},
			".golyze.yaml:2: govet/assign went from error to warning\n.golyze.yaml:2: govet/assign went from error to warning in x/**\npay/.golyze.yaml:2: govet/assign went from error to warning in x/** from ..\n",
		},
		{
			"a file that is not extended any more", map[string]string{".golyze.yaml": "extends: [./base.yaml]\nrules:\n  govet/nilfunc: error\n", "base.yaml": plain},
			map[string]string{".golyze.yaml": "rules:\n  govet/nilfunc: warning\n  govet/assign: warning\n"},
			".golyze.yaml:1: ./base.yaml is no longer extended: 1 rule is off\n.golyze.yaml:2: govet/nilfunc went from error to warning\n.golyze.yaml:3: govet/assign went from error to warning\n",
		},
		{
			"a file replaced by its rules", map[string]string{".golyze.yaml": "extends: [./base.yaml]\n", "base.yaml": plain},
			map[string]string{".golyze.yaml": plain, "base.yaml": ""}, "",
		},
		{"a configuration below", nil, map[string]string{"pay/.golyze.yaml": plain}, "pay/.golyze.yaml:1: pay has a configuration of its own: .golyze.yaml does not apply there\n"},
		{"a configuration that is gone", map[string]string{"pay/.golyze.yaml": plain}, map[string]string{"pay/.golyze.yaml": ""}, "pay/.golyze.yaml:1: this configuration is gone\n"},
		{
			"a configuration that is gone where go looks at nothing", map[string]string{"go.mod": goMod + "\nignore ./gen\n", "gen/.golyze.yaml": plain, "gen/g.go": "package gen\n"},
			map[string]string{"gen/.golyze.yaml": ""}, "",
		},
		{
			"a configuration that is gone over only what go looks at nothing of", map[string]string{"go.mod": goMod + "\nignore ./pay/gen\n", "pay/.golyze.yaml": plain, "pay/gen/g.go": "package gen\n"},
			map[string]string{"pay/.golyze.yaml": "", "pay/a.go": ""}, "",
		},
		{
			"a directory that go.mod no longer ignores", map[string]string{"go.mod": goMod + "\nignore ./gen\n", "gen/.golyze.yaml": plain, "gen/g.go": "package gen\n"},
			map[string]string{"go.mod": goMod}, "",
		},
		{
			"a level where go looks at nothing", map[string]string{"go.mod": goMod + "\nignore ./gen\n", "gen/.golyze.yaml": plain, "gen/g.go": "package gen\n"},
			map[string]string{"gen/.golyze.yaml": strings.Replace(plain, "assign: error", "assign: off", 1)}, "",
		},
		{
			"a configuration that is gone above another module", map[string]string{"pay/.golyze.yaml": plain, "pay/sub/go.mod": "module example.com/sub\n\ngo 1.27\n", "pay/sub/s.go": "package sub\n"},
			map[string]string{"pay/.golyze.yaml": "", "pay/a.go": ""}, "pay/.golyze.yaml:1: this configuration is gone\n",
		},
		{"a directory that is gone", map[string]string{"pay/.golyze.yaml": plain}, map[string]string{"pay/.golyze.yaml": "", "pay/a.go": ""}, ""},
		{
			"a directory that moved", map[string]string{"pay/.golyze.yaml": plain},
			map[string]string{"pay/.golyze.yaml": "", "pay/a.go": "", "paid/.golyze.yaml": plain, "paid/a.go": "package pay\n"}, "",
		},
		{
			"a directory that moved with what it extends", map[string]string{".golyze.yaml": plain + "overrides:\n  - files: [\"x/**\"]\n    rules: {govet/assign: error}\n", "pay/.golyze.yaml": "extends: [../.golyze.yaml]\n"},
			map[string]string{"pay/.golyze.yaml": "", "pay/a.go": "", "x/y/.golyze.yaml": "extends: [../../.golyze.yaml]\n", "x/y/a.go": "package pay\n"}, "",
		},
		{
			"a directory renamed without its configuration", map[string]string{"pay/.golyze.yaml": plain},
			map[string]string{"pay/.golyze.yaml": "", "pay/a.go": "", "paid/a.go": "package pay\n"}, "pay/.golyze.yaml:1: this configuration is gone\n",
		},
		{
			"a directory renamed with the packages below it", map[string]string{"pay/.golyze.yaml": plain, "pay/a.go": "", "pay/sub/s.go": "package sub\n"},
			map[string]string{"pay/.golyze.yaml": "", "pay/sub/s.go": "", "paid/.golyze.yaml": plain, "paid/sub/s.go": "package sub\n"}, "",
		},
		{
			"a directory renamed with the packages below it, without its configuration", map[string]string{"pay/.golyze.yaml": plain, "pay/a.go": "", "pay/sub/s.go": "package sub\n"},
			map[string]string{"pay/.golyze.yaml": "", "pay/sub/s.go": "", "paid/sub/s.go": "package sub\n"}, "pay/.golyze.yaml:1: this configuration is gone\n",
		},
		{
			"a package made a module with a go.mod that git takes for a renamed one", map[string]string{"tools/go.mod": toolsMod, "tools/t.go": "package tools\n"},
			map[string]string{"tools/go.mod": "", "tools/t.go": "", "pay/go.mod": payMod, "pay/a.go": "package pay\n\nfunc P() {}\n"},
			"pay/go.mod:1: pay is a module of its own: a run in this module does not check it\n",
		},
		{
			"a module moved over a package that is gone", map[string]string{"tools/go.mod": toolsMod, "tools/t.go": "package tools\n\nfunc T() {}\n"},
			map[string]string{"tools/go.mod": "", "tools/t.go": "", "pay/a.go": "", "pay/go.mod": payMod, "pay/t.go": "package tools\n\nfunc T() {}\n"},
			"pay/go.mod:1: pay is a module of its own: a run in this module does not check it\n",
		},
		{
			"a file moved into a module that moved", map[string]string{"tools/go.mod": toolsMod, "tools/t.go": "package tools\n\nfunc T() {}\n"},
			map[string]string{"tools/go.mod": "", "tools/t.go": "", "util/go.mod": toolsMod, "util/t.go": "package tools\n\nfunc T() {}\n", "user/a.go": "", "util/a.go": "package user\n"},
			"util/go.mod:1: util is a module of its own: a run in this module does not check it\n",
		},
		{
			"a module that moved", map[string]string{"tools/go.mod": toolsMod, "tools/t.go": "package tools\n\nfunc T() {}\n"},
			map[string]string{"tools/go.mod": "", "tools/t.go": "", "util/go.mod": toolsMod, "util/t.go": "package tools\n\nfunc T() {}\n"}, "",
		},
		{"the first configuration", map[string]string{".golyze.yaml": ""}, map[string]string{".golyze.yaml": base}, ""},
		{"a module below", nil, map[string]string{"user/go.mod": "module example.com/user\n\ngo 1.27\n"}, "user/go.mod:1: user is a module of its own: a run in this module does not check it\n"},
		{"a module in testdata", nil, map[string]string{"testdata/x/go.mod": "module example.com/x\n\ngo 1.27\n"}, ""},
		{"a module where go.mod ignores", map[string]string{"go.mod": goMod + "\nignore ./gen\n"}, map[string]string{"gen/x/go.mod": "module example.com/x\n\ngo 1.27\n"}, ""},
		{"what a rule detects", nil, map[string]string{rulesFile: weakerExit}, ".golyze/rules/go.mod:1: the code of the Go rules changed: check that no older rule detects less\n"},
		{
			"what a rule at shadow detects", map[string]string{".golyze.yaml": strings.Replace(base, "exit: error", "exit: shadow", 1)},
			map[string]string{rulesFile: weakerExit}, "",
		},
		{
			"a premise", nil, map[string]string{".golyze.yaml": strings.Replace(base, "exit: error", "exit: {level: error, premise: {go: \"<1.99\"}}", 1)},
			".golyze.yaml:4: local/noexit detects something else than before\n",
		},
		{"a rule with another name", nil, map[string]string{rulesFile: strings.Replace(noExit, `"noexit"`, `"exits"`, 1), ".golyze.yaml": strings.Replace(base, "noexit", "exits", 1)}, ""},
		{
			"a preset", map[string]string{".golyze.yaml": preset}, map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA4006: error\n"},
			".golyze.yaml:1: golyze:recommended is no longer extended: ",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository(t, files)
			if tc.was != nil {
				changeTo(t, tc.was)
				commitAll(t)
			}
			changeTo(t, tc.now)
			got := weakerLines(t)
			if strings.HasSuffix(tc.want, ": ") {
				if line, ok := strings.CutPrefix(got, tc.want); !ok || !strings.HasSuffix(line, " rules are off\n") {
					t.Errorf("got %q", got)
				}
			} else if got != tc.want {
				t.Errorf("got\n%swant\n%s", got, tc.want)
			}
			top, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(top, link); err != nil {
				t.Skip(err)
			}
			t.Chdir(link)
			if through := weakerLines(t); through != got {
				t.Errorf("through a symbolic link: got\n%swant\n%s", through, got)
			}
		})
	}
}

// Code that moves out from under a configuration is checked less, although no
// configuration changed.
func TestWeakerForMovedCode(t *testing.T) {
	textFormat(t)
	const root = "rules:\n  govet/assign: error\n"
	const strict = "extends: [../.golyze.yaml]\nrules:\n  govet/shadow: warning\n"
	const api = "package api\n\n// A does nothing yet.\nfunc A() {}\n\n// B does nothing either.\nfunc B() {}\n"
	const rewritten = "package api\n\nimport \"os\"\n\nvar name = os.Args[0]\n\nfunc A() { println(name, name, name) }\n"
	const inAPI = "svc/.golyze.yaml:1: svc/api moved to api: govet/shadow went from warning to off\n"
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	files := map[string]string{"go.mod": goMod, ".golyze.yaml": root, "svc/.golyze.yaml": strict, "svc/api/a.go": api, "svc/s.go": "package svc\n"}
	for _, tc := range []struct {
		name     string
		was, now map[string]string // "" removes a file
		want     string
	}{
		{"a package", nil, map[string]string{"svc/api/a.go": "", "api/a.go": api}, inAPI},
		{"a package that git does not take for renamed", nil, map[string]string{"svc/api/a.go": "", "api/a.go": rewritten}, inAPI},
		{"a package whose files have other names too", nil, map[string]string{"svc/api/a.go": "", "api/new.go": rewritten}, inAPI},
		{"another package of the name", nil, map[string]string{"svc/api/a.go": "", "api/a.go": "package api\n\nimport \"os\"\n\nfunc Other() { println(os.Args[0]) }\n"}, ""},
		{
			"two packages of the name", nil,
			map[string]string{"svc/api/a.go": "", "x/api/a.go": rewritten, "y/api/a.go": rewritten}, "",
		},
		{"a package that is gone", nil, map[string]string{"svc/api/a.go": ""}, ""},
		{"a copy", nil, map[string]string{"api/a.go": api}, ""},
		{"into the package that was there", map[string]string{"api/b.go": "package api\n"}, map[string]string{"svc/api/a.go": "", "api/a.go": api}, inAPI},
		{"below the same configuration", nil, map[string]string{"svc/api/a.go": "", "svc/v2/api/a.go": api}, ""},
		{"to where the rules are the same", map[string]string{"lib/.golyze.yaml": strict}, map[string]string{"svc/api/a.go": "", "lib/api/a.go": api}, ""},
		{"to stricter rules", map[string]string{"api/a.go": api, "svc/api/a.go": ""}, map[string]string{"api/a.go": "", "svc/api/a.go": api}, ""},
		{
			"to a lower level", map[string]string{"lib/.golyze.yaml": "rules:\n  govet/assign: warning\n  govet/shadow: shadow\n"},
			map[string]string{"svc/api/a.go": "", "lib/api/a.go": api},
			"svc/.golyze.yaml:1: svc/api moved to lib/api: govet/assign went from error to warning, govet/shadow went from warning to shadow\n",
		},
		{
			"to another place of an override", map[string]string{".golyze.yaml": root + "overrides:\n  - files: [old/**]\n    rules: {govet/assign: off}\n", "api/a.go": api, "svc/api/a.go": ""},
			map[string]string{"api/a.go": "", "old/api/a.go": api}, ".golyze.yaml:1: api moved to old/api: govet/assign went from error to off\n",
		},
		{
			"to where files are ignored", map[string]string{".golyze.yaml": root + "ignores: [old/**]\n", "api/a.go": api, "svc/api/a.go": ""},
			map[string]string{"api/a.go": "", "old/api/a.go": api}, ".golyze.yaml:1: api moved to old/api: govet/assign went from error to off\n",
		},
		{"to where no run looks", nil, map[string]string{"svc/api/a.go": "", "testdata/api/a.go": api}, ""},
		{"from where no run looked", map[string]string{"svc/testdata/api/a.go": api, "svc/api/a.go": ""}, map[string]string{"svc/testdata/api/a.go": "", "api/a.go": api}, ""},
		{"a generated file", map[string]string{"svc/api/a.go": "// Code generated by x. DO NOT EDIT.\n\n" + api}, map[string]string{"svc/api/a.go": "", "api/a.go": "// Code generated by x. DO NOT EDIT.\n\n" + api}, ""},
		{
			"several packages", map[string]string{"svc/web/w.go": "package web\n\nfunc W() {}\n\nfunc X() {}\n"},
			map[string]string{"svc/api/a.go": "", "api/a.go": api, "svc/web/w.go": "", "web/w.go": "package web\n\nfunc W() {}\n\nfunc X() {}\n"},
			"svc/.golyze.yaml:1: svc/api moved to api and 1 other package moved too: govet/shadow went from warning to off\n",
		},
		// What the change did to a configuration has a line already, or needs none.
		{
			"with its configuration", map[string]string{"svc/s.go": ""},
			map[string]string{"svc/.golyze.yaml": "", "svc/api/a.go": "", "lib/.golyze.yaml": strict, "lib/api/a.go": api}, "",
		},
		{
			"and its configuration is gone", map[string]string{"svc/s.go": ""},
			map[string]string{"svc/.golyze.yaml": "", "svc/api/a.go": "", "api/a.go": api}, "svc/.golyze.yaml:1: this configuration is gone\n",
		},
		{
			"and the level was lowered", nil,
			map[string]string{"svc/.golyze.yaml": strings.Replace(strict, "warning", "off", 1), "svc/api/a.go": "", "api/a.go": api}, "svc/.golyze.yaml:3: govet/shadow went from warning to off\n",
		},
		{
			"and the level was raised", nil,
			map[string]string{"svc/.golyze.yaml": strings.Replace(strict, "warning", "error", 1) + "  govet/nilfunc: error\n", "svc/api/a.go": "", "api/a.go": api}, inAPI,
		},
		{
			"to where the level was lowered", map[string]string{"lib/.golyze.yaml": strict, "lib/l.go": "package lib\n"},
			map[string]string{"lib/.golyze.yaml": "extends: [../.golyze.yaml]\n", "svc/api/a.go": "", "lib/api/a.go": api}, "lib/.golyze.yaml:1: govet/shadow went from warning to off\n",
		},
		{
			"to a new configuration", nil, map[string]string{"svc/api/a.go": "", "api/a.go": api, "api/.golyze.yaml": "extends: [../.golyze.yaml]\n"},
			"api/.golyze.yaml:1: api has a configuration of its own: .golyze.yaml does not apply there\n" + inAPI,
		},
		{
			"from the configuration above to a new one", map[string]string{"api/a.go": api, "svc/api/a.go": ""},
			map[string]string{"api/a.go": "", "web/api/a.go": api, "web/.golyze.yaml": "rules: {}\n"},
			"web/.golyze.yaml:1: web has a configuration of its own: .golyze.yaml does not apply there\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository(t, files)
			if tc.was != nil {
				changeTo(t, tc.was)
				commitAll(t)
			}
			changeTo(t, tc.now)
			if got := weakerLines(t); got != tc.want {
				t.Errorf("got\n%swant\n%s", got, tc.want)
			}
		})
	}

	// A module leaves the configuration that several modules share. Without one, the
	// default applies, which has neither rule.
	module := map[string]string{
		"services/.golyze.yaml": "rules:\n  govet/shadow: error\n  govet/nilness: error\n  govet/lostcancel: warning\n  govet/fieldalignment: error\n",
		"services/a/go.mod":     mod("a"), "services/a/a.go": strings.Replace(api, "package api", "package a", 1), "services/a/x/x.go": strings.Replace(api, "package api", "package x", 1),
	}
	moved := map[string]string{}
	for name, text := range module {
		if strings.HasPrefix(name, "services/a/") {
			moved[name], moved[strings.Replace(name, "services", "apps", 1)] = "", text
		}
	}
	repository(t, module)
	changeTo(t, moved)
	t.Chdir("apps/a")
	if got, want := weakerLines(t), "../../services/.golyze.yaml:1: services/a moved to apps/a: 4 rules are off\n"; got != want {
		t.Errorf("a module: got\n%swant\n%s", got, want)
	}
}

// A new configuration that extends the one above it needs a line only when golyze cannot
// tell that it checks as much.
func TestWeakerForANewConfiguration(t *testing.T) {
	textFormat(t)
	const line = "pay/.golyze.yaml:1: pay has a configuration of its own: .golyze.yaml does not apply there\n"
	const above = "rules:\n  govet/assign: error\n  govet/unusedresult: { level: warning, options: { funcs: [fmt.Sprint] } }\n"
	const extends = "extends: [../.golyze.yaml]\n"
	const globs = above + "overrides:\n  - files: [gen/**, pay/x/**]\n    rules: { govet/assign: off }\nignores: [old/**]\n"
	const withLocal = above + "  local/noexit: error\n"
	const withShadow = above + "  local/noexit: shadow\n"
	for _, tc := range []struct {
		name  string
		above string
		now   map[string]string // beside pay/a.go
		want  string
	}{
		{"nothing else", above, map[string]string{"pay/.golyze.yaml": extends}, ""},
		{"more", above, map[string]string{"pay/.golyze.yaml": extends + "rules: { govet/shadow: error, govet/unusedresult: { level: error, options: { funcs: [fmt.Sprint] } } }\n"}, ""},
		{"with overrides and ignores above", globs, map[string]string{"pay/.golyze.yaml": extends}, ""},
		{"through another file", above, map[string]string{"pay/.golyze.yaml": "extends: [./base.yaml]\n", "pay/base.yaml": extends}, ""},
		{"and the one above is lowered", above, map[string]string{"pay/.golyze.yaml": extends, ".golyze.yaml": strings.Replace(above, "assign: error", "assign: off", 1)}, ".golyze.yaml:2: govet/assign went from error to off\n"},
		{"without extends", above, map[string]string{"pay/.golyze.yaml": above}, line},
		{"a rule off", above, map[string]string{"pay/.golyze.yaml": extends + "rules: { govet/assign: off }\n"}, line},
		{"a lower level", above, map[string]string{"pay/.golyze.yaml": extends + "rules: { govet/assign: warning }\n"}, line},
		{"a lower level in another file", above, map[string]string{"pay/.golyze.yaml": "extends: [./base.yaml]\n", "pay/base.yaml": extends + "rules: { govet/assign: warning }\n"}, line},
		{"an override", above, map[string]string{"pay/.golyze.yaml": extends + "overrides: [{ files: [x/**], rules: { govet/assign: off } }]\n"}, line},
		{"an override like one above", globs, map[string]string{"pay/.golyze.yaml": extends + "overrides: [{ files: [gen/**], rules: { govet/assign: off } }]\n"}, line},
		{"ignores", above, map[string]string{"pay/.golyze.yaml": extends + "ignores: [x/**]\n"}, line},
		{"ignores like those above", globs, map[string]string{"pay/.golyze.yaml": extends + "ignores: [old/**]\n"}, line},
		{"no options", above, map[string]string{"pay/.golyze.yaml": extends + "rules: { govet/unusedresult: error }\n"}, line},
		{"other options", above, map[string]string{"pay/.golyze.yaml": extends + "rules: { govet/unusedresult: { level: error, options: { funcs: [] } } }\n"}, line},
		{"other options in some files", above, map[string]string{"pay/.golyze.yaml": extends + "overrides: [{ files: [x/**], rules: { govet/unusedresult: error } }]\n"}, line},
		{"with a Go rule", withLocal, map[string]string{"pay/.golyze.yaml": extends}, ""},
		{"with a Go rule beside it", withLocal, map[string]string{"pay/.golyze.yaml": extends + "rules: { local/noenv: error }\n", "pay/" + rulesFile: strings.Replace(noExit, `"noexit"`, `"noenv"`, 1)}, ""},
		{"a premise", withLocal, map[string]string{"pay/.golyze.yaml": extends + "rules: { local/noexit: { level: error, premise: { go: \"<1.99\" } } }\n"}, line},
		{"a Go rule raised from shadow", withShadow, map[string]string{"pay/.golyze.yaml": extends + "rules: { local/noexit: error }\n"}, ""},
		{"a Go rule raised from shadow in some files", withShadow, map[string]string{"pay/.golyze.yaml": extends + "overrides: [{ files: [x/**], rules: { local/noexit: error } }]\n"}, ""},
		{"a Go rule raised from shadow and off in some files", withShadow, map[string]string{"pay/.golyze.yaml": extends + "rules: { local/noexit: error }\noverrides: [{ files: [x/**], rules: { local/noexit: off } }]\n"}, line},
		{"a Go rule raised from shadow with a premise", withShadow, map[string]string{"pay/.golyze.yaml": extends + "rules: { local/noexit: { level: error, premise: { go: \"<1.99\" } } }\n"}, line},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", "pay/a.go": "package pay\n", ".golyze.yaml": tc.above, rulesFile: noExit})
			changeTo(t, tc.now)
			if got := weakerLines(t); got != tc.want {
				t.Errorf("got\n%swant\n%s", got, tc.want)
			}
		})
	}
}

// Only a module that the configuration above applies to nothing else in can get other
// build tags, as one run has one build.
func TestWeakerForANewConfigurationOfAModule(t *testing.T) {
	textFormat(t)
	const extends = "extends: [../.golyze.yaml]\n"
	for text, want := range map[string]string{
		extends: "",
		extends + "builds: { default: { tags: [x] } }\n": ".golyze.yaml:1: this module has a configuration of its own: ../.golyze.yaml does not apply there\n",
	} {
		repository(t, map[string]string{"sub/go.mod": goMod, "sub/a.go": "package m\n", ".golyze.yaml": "rules:\n  govet/assign: error\n"})
		put(t, map[string]string{"sub/.golyze.yaml": text})
		t.Chdir("sub")
		if got := weakerLines(t); got != want {
			t.Errorf("%q: got\n%swant\n%s", text, got, want)
		}
	}
}

// The configuration that moved code had counts too: the new one can replace it with less
// than it had, although it is stricter than the one above.
func TestWeakerForANewConfigurationOfMovedCode(t *testing.T) {
	textFormat(t)
	const line = "api/.golyze.yaml:1: api has a configuration of its own: .golyze.yaml does not apply there\n"
	const api = "package api\n\n// A does nothing yet.\nfunc A() {}\n\n// B does nothing either.\nfunc B() {}\n"
	const strict = "extends: [../.golyze.yaml]\nrules:\n  govet/shadow: error\n  govet/unusedresult: { level: error, options: { funcs: [fmt.Sprint] } }\n"
	const withLocal = strict + "  local/noexit: error\n"
	files := map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/assign: error\n", "svc/.golyze.yaml": strict, "svc/api/a.go": api, "svc/s.go": "package svc\n"}
	for _, tc := range []struct {
		name     string
		was, now map[string]string // beside the move
		want     string
	}{
		{"the same", nil, map[string]string{"api/.golyze.yaml": strict}, ""},
		{"by extending the old one", nil, map[string]string{"api/.golyze.yaml": "extends: [../svc/.golyze.yaml]\n"}, ""},
		{
			"a rule less", nil, map[string]string{"api/.golyze.yaml": strings.Replace(strict, "  govet/shadow: error\n", "", 1)},
			line + "svc/.golyze.yaml:1: svc/api moved to api: govet/shadow went from error to off\n",
		},
		{"other options", nil, map[string]string{"api/.golyze.yaml": strings.Replace(strict, "fmt.Sprint", "fmt.Sprintf", 1)}, line},
		{"other options for one of the files", map[string]string{"svc/api/b.go": "package api\n"}, map[string]string{"api/.golyze.yaml": strings.Replace(strict, "fmt.Sprint", "fmt.Sprintf", 1)}, line},
		{
			"options that a glob above gave the old place",
			map[string]string{"svc/.golyze.yaml": "", ".golyze.yaml": "rules:\n  govet/unusedresult: error\noverrides:\n  - files: [svc/**]\n    rules: { govet/unusedresult: { level: error, options: { funcs: [fmt.Sprint] } } }\n"},
			map[string]string{"api/.golyze.yaml": "extends: [../.golyze.yaml]\n"}, line,
		},
		{"generated code", map[string]string{"svc/api/a.go": "// Code generated by x. DO NOT EDIT.\n\n" + api}, map[string]string{"api/a.go": "// Code generated by x. DO NOT EDIT.\n\n" + api, "api/.golyze.yaml": "extends: [../.golyze.yaml]\n"}, ""},
		{
			"the same Go rule", map[string]string{"svc/.golyze.yaml": withLocal, "svc/" + rulesFile: noExit},
			map[string]string{"api/.golyze.yaml": withLocal, "api/" + rulesFile: noExit}, "",
		},
		{
			"another Go rule of the name", map[string]string{"svc/.golyze.yaml": withLocal, "svc/" + rulesFile: noExit},
			map[string]string{"api/.golyze.yaml": withLocal, "api/" + rulesFile: weakerExit}, line,
		},
		{
			"another Go rule of the name, raised from shadow", map[string]string{"svc/.golyze.yaml": strict + "  local/noexit: shadow\n", "svc/" + rulesFile: noExit},
			map[string]string{"api/.golyze.yaml": withLocal, "api/" + rulesFile: weakerExit}, line,
		},
		{
			"options that the one above has differently", map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: { level: error, options: { funcs: [fmt.Sprintf] } }\n"},
			map[string]string{"api/.golyze.yaml": strict}, line,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository(t, files)
			if tc.was != nil {
				changeTo(t, tc.was)
				commitAll(t)
			}
			changeTo(t, map[string]string{"svc/api/a.go": "", "api/a.go": api})
			changeTo(t, tc.now)
			if got := weakerLines(t); got != tc.want {
				t.Errorf("got\n%swant\n%s", got, tc.want)
			}
		})
	}
}

// changeTo writes files and removes those without a text.
func changeTo(t *testing.T, files map[string]string) {
	t.Helper()
	files = maps.Clone(files)
	for name, text := range files {
		if text == "" {
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			delete(files, name)
		}
	}
	put(t, files)
}

// Targets and --rules do not narrow the list, and JSON has it too.
func TestWeakerInJSON(t *testing.T) {
	textFormat(t)
	repository(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", "pay/a.go": "package pay\n", ".golyze.yaml": "rules:\n  govet/assign: error\n  govet/nilfunc: error\n"})
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/assign: warning\n  govet/nilfunc: error\nignores: [x/**]\n"})
	if got := weakerLines(t, "--rules", "govet/nilfunc", "./pay"); strings.Count(got, "\n") != 2 {
		t.Errorf("got %q", got)
	}
	_, stdout, stderr := run("run", "--new=HEAD", "--format", "json")
	var out struct{ Weaker []report.Weaker }
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("%v: %s", err, stderr)
	}
	if len(out.Weaker) != 2 || out.Weaker[0].Rule != "govet/assign" || out.Weaker[0].Pos.Line != 2 || out.Weaker[1].Rule != "" || out.Weaker[1].Text != "x/** is ignored" {
		t.Errorf("got %+v", out.Weaker)
	}
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/assign: error\n  govet/nilfunc: error\n"})
	if _, stdout, _ := run("run", "--new=HEAD", "--format", "json"); strings.Contains(stdout, "Weaker") {
		t.Errorf("without anything: %s", stdout)
	}
}

// A configuration above the module applies to what the run checks there.
func TestWeakerAboveTheModule(t *testing.T) {
	repository(t, map[string]string{"sub/go.mod": goMod, "sub/a.go": "package m\n", ".golyze.yaml": "rules:\n  govet/assign: error\n"})
	if err := os.Remove(".golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	if got, want := weakerLines(t), "../.golyze.yaml:1: this configuration is gone\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A link above the module can have a name that the repository has too. What is
// above the module in the repository is not above the link.
func TestWeakerThroughALinkNamedAsInTheRepository(t *testing.T) {
	textFormat(t)
	repository(t, map[string]string{"services/api/go.mod": goMod, "services/api/a.go": "package m\n", ".golyze.yaml": "rules:\n  govet/assign: error\n"})
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/assign: warning\n"})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "services")
	if err := os.Symlink(filepath.Join(top, "services"), link); err != nil {
		t.Skip(err)
	}
	t.Chdir(filepath.Join(link, "api"))
	if got, want := weakerLines(t), ".golyze.yaml:2: govet/assign went from error to warning\n"; !strings.HasSuffix(got, want) || strings.Count(got, "\n") != 1 {
		t.Errorf("got %q, want the line %q", got, want)
	}
}

// A configuration that golyze cannot read lists nothing, with the reason.
func TestWeakerThanABrokenConfiguration(t *testing.T) {
	textFormat(t)
	repository(t, map[string]string{"go.mod": goMod, "a.go": "package m\n", ".golyze.yaml": "rules:\n  govet/asign: error\n  - x\n"})
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/assign: error\n"})
	code, stdout, stderr := run("run", "--new=HEAD")
	if code != 0 || strings.Contains(stdout, "weaker:") || !strings.Contains(stderr, "cannot tell what makes golyze check less than at HEAD") || strings.Contains(stderr, "golyze-configs") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A lower go line turns off the rules that need a newer Go. Those of the repository
// among them are not out of date.
func TestWeakerGoLine(t *testing.T) {
	textFormat(t)
	mod := func(v string) string { return "module example.com/m\n\ngo " + v + "\n" }
	const premised = "rules:\n  modernize/errorsastype: error\n  modernize/waitgroupgo: error\n  local/noexit: { level: error, premise: { go: \">=1.25\" } }\n"
	repository(t, map[string]string{"go.mod": mod("1.26"), "a.go": "package m\n", ".golyze.yaml": premised, rulesFile: noExit})
	for _, tc := range []struct{ now, want string }{
		{"1.26.3", ""},
		{"1.27", ""},
		{"1.25", "go.mod:3: go went from 1.26 to 1.25: 1 rule is off\n"},
		{"1.24", "go.mod:3: go went from 1.26 to 1.24: 3 rules are off\n"},
	} {
		put(t, map[string]string{"go.mod": mod(tc.now)})
		if got := weakerLines(t); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.now, got, tc.want)
		}
		if _, _, stderr := run("run", "--new=HEAD"); strings.Contains(stderr, "needed") {
			t.Errorf("%s: %s", tc.now, stderr)
		}
	}
	if _, _, stderr := run("run"); !strings.Contains(stderr, "local/noexit is no longer needed") {
		t.Errorf("without --new: %s", stderr)
	}
	commitAll(t)
	if _, _, stderr := run("run", "--new=HEAD"); !strings.Contains(stderr, "local/noexit is no longer needed") {
		t.Errorf("not in the change: %s", stderr)
	}

	put(t, map[string]string{"go.mod": mod("1.26"), ".golyze.yaml": "rules:\n  govet/assign: error\n  modernize/any: shadow\n"})
	commitAll(t)
	put(t, map[string]string{"go.mod": mod("1.17")})
	if got := weakerLines(t); got != "" {
		t.Errorf("no rule turned off: %q", got)
	}
}

func TestWeakerRequirement(t *testing.T) {
	textFormat(t)
	mod := func(require string) string {
		if require != "" {
			require = "\nrequire (\n\texample.com/a v1.0.0\n\texample.com/lib " + require + "\n)\n"
		}
		return "module example.com/m\n\ngo 1.26\n" + require + "\nreplace (\n\texample.com/lib => ./lib\n\texample.com/a => ./a\n)\n"
	}
	premised := func(level, premise string) string {
		return "rules:\n  local/noexit: { level: " + level + ", premise: { " + premise + " } }\n"
	}
	const (
		from12 = "require: { example.com/lib: \">=v1.2.0\" }"
		until2 = "require: { example.com/lib: \"<v1.9.0\" }"
		any    = "require: { example.com/lib: \"\" }"
		gone   = "go.mod:1: example.com/lib v1.5.0 is no longer required: 1 rule is off\n"
	)
	repository(t, map[string]string{
		"go.mod": mod("v1.5.0"), "a.go": "package m\n", rulesFile: noExit,
		"lib/go.mod": "module example.com/lib\n\ngo 1.26\n", "a/go.mod": "module example.com/a\n\ngo 1.26\n",
	})
	for i, tc := range []struct {
		name, level, premise, now, want string
		needed                          bool // no message that the rule is not
	}{
		{"lower and still in the range", "error", from12, "v1.4.0", "", true},
		{"lowered below the range", "error", from12, "v1.1.0", "go.mod:7: example.com/lib went from v1.5.0 to v1.1.0: 1 rule is off\n", true},
		{"a rule at shadow", "shadow", from12, "v1.1.0", "", true},
		{"raised above the range", "error", until2, "v1.9.0", "", false},
		{"dropped", "warning", from12, "", gone, false},
		{"dropped, for any version", "error", any, "", gone, false},
	} {
		put(t, map[string]string{"go.mod": mod("v1.5.0"), "case": fmt.Sprint(i), ".golyze.yaml": premised(tc.level, tc.premise)})
		commitAll(t)
		put(t, map[string]string{"go.mod": mod(tc.now)})
		if got := weakerLines(t); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if _, _, stderr := run("run", "--new=HEAD"); strings.Contains(stderr, "no longer needed") == tc.needed {
			t.Errorf("%s: %s", tc.name, stderr)
		}
	}
}
