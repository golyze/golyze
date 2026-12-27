package cli

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A rule can import a package of the repository that it checks, which the files
// of the rules do not show to have changed.
func TestWeakerWithAPackageThatARuleImports(t *testing.T) {
	const names = "package banned\n\nvar Names = []string{\"os.Exit\"}\n"
	const none = "package banned\n\nvar Names []string\n"
	const config = "rules:\n  local/noexit: error\n"
	const line = ".golyze/rules/go.mod:1: the code of the Go rules changed: check that no older rule detects less\n"
	rules := strings.Replace(noExit, "package rules\n", "package rules\n\nimport _ \"example.com/m/banned\"\n", 1)
	rulesMod := "module example.com/rules\n\ngo 1.27\n\nrequire (\n\texample.com/m v0.0.0\n\tgolang.org/x/tools v0.54.0\n)\n\nreplace example.com/m => ../..\n"
	for _, tc := range []struct {
		name  string
		files map[string]string // beside the usual ones
		links map[string]string // by the link
		now   map[string]string
		want  string
		// The directory of the rules moves to tools/rules, behind a link.
		linkedRules bool
	}{
		{name: "changed", now: map[string]string{"banned/banned.go": none}, want: line},
		{name: "a new file", now: map[string]string{"banned/init.go": "package banned\n\nfunc init() { Names = nil }\n"}, want: line},
		{name: "unchanged", now: map[string]string{".golyze.yaml": "# the rules\n" + config}},
		{
			name:  "a test beside a file that git ignores",
			files: map[string]string{".gitignore": "gen.go\n", "banned/gen.go": "package banned\n\nvar Gen = 1\n"},
			now:   map[string]string{"banned/a_test.go": "package banned\n"},
		},
		{
			name:  "a linked package",
			files: map[string]string{"impl/banned.go": names, "banned/banned.go": ""},
			links: map[string]string{"banned": "impl"},
			now:   map[string]string{"impl/banned.go": none},
			want:  line,
		},
		{
			name:  "a linked file",
			files: map[string]string{"impl/names.txt": names, "banned/banned.go": ""},
			links: map[string]string{"banned/banned.go": "../impl/names.txt"},
			now:   map[string]string{"impl/names.txt": none},
			want:  line,
		},
		{name: "linked rules", linkedRules: true, now: map[string]string{"tools/rules/rules.go": weakerExit}, want: line},
		{name: "a package of linked rules", linkedRules: true, now: map[string]string{"banned/banned.go": none}, want: line},
		{name: "linked rules unchanged", linkedRules: true, now: map[string]string{".golyze.yaml": "# the rules\n" + config}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod": goMod, "a.go": "package m\n", ".golyze.yaml": config, "banned/banned.go": names,
				rulesFile: rules, ".golyze/rules/go.mod": rulesMod, ".golyze/rules/go.sum": string(goSum),
			}
			for name, text := range tc.files {
				if files[name] = text; text == "" {
					delete(files, name)
				}
			}
			repository(t, files)
			if tc.linkedRules {
				if err := os.Mkdir("tools", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(".golyze/rules", "tools/rules"); err != nil {
					t.Fatal(err)
				}
				tc.links = map[string]string{".golyze/rules": "../tools/rules"}
			}
			if tc.links != nil {
				link(t, tc.links)
				commitAll(t)
			}
			put(t, tc.now)
			if got := weakerLines(t); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// What a linked file says can change while git has the link as it was.
func TestWeakerThroughALinkedConfiguration(t *testing.T) {
	const on = "rules:\n  govet/assign: error\n"
	const off = "rules:\n  govet/assign: off\n"
	for _, tc := range []struct {
		name     string
		files    map[string]string
		links    map[string]string
		absolute bool
		want     string
	}{
		{name: ".golyze.yaml", links: map[string]string{".golyze.yaml": "conf/shared.yaml"}, want: ".golyze.yaml:2"},
		{
			name:  "an extended file",
			files: map[string]string{".golyze.yaml": "extends: [./conf/link.yaml]\n"},
			links: map[string]string{"conf/link.yaml": "shared.yaml"},
			want:  "conf/link.yaml:2",
		},
		{name: "a link to a link", links: map[string]string{".golyze.yaml": "conf/mid.yaml", "conf/mid.yaml": "shared.yaml"}, want: ".golyze.yaml:2"},
		{name: "through a linked directory", links: map[string]string{"cfg": "conf", ".golyze.yaml": "cfg/shared.yaml"}, want: ".golyze.yaml:2"},
		{name: "an absolute link", links: map[string]string{".golyze.yaml": "conf/shared.yaml"}, absolute: true, want: ".golyze.yaml:2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"go.mod": goMod, "a.go": "package m\n", "conf/shared.yaml": on}
			maps.Copy(files, tc.files)
			repository(t, files)
			if tc.absolute {
				top, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				for name, to := range tc.links {
					tc.links[name] = filepath.Join(top, to)
				}
			}
			link(t, tc.links)
			commitAll(t)
			put(t, map[string]string{"conf/shared.yaml": off})
			if got, want := weakerLines(t), tc.want+": govet/assign went from error to off\n"; got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// link makes the links, and skips the test where there are none.
func link(t *testing.T, links map[string]string) {
	t.Helper()
	for name, to := range links {
		if err := os.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.FromSlash(to), name); err != nil {
			t.Skip(err)
		}
	}
}
