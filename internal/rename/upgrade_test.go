package rename

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/gone"
)

// withTable adds to what golyze has in its table, since no option changed so far.
func withTable(t *testing.T) {
	t.Helper()
	was := gone.All
	t.Cleanup(func() { gone.All = was })
	gone.All.Rules = maps.Clone(gone.All.Rules)
	gone.All.Rules["errcheck/first"] = gone.Fate{Now: "errcheck/unchecked-error"}
	gone.All.Rules["errcheck/second"] = gone.Fate{Now: "errcheck/unchecked-error"}
	gone.All.Options = map[string]map[string]gone.Fate{"errcheck/unchecked-error": {
		"exclude": {Now: "exclude-functions"},
		"blank":   {Instead: "nothing does that"},
	}}
}

// summary writes what changed as line, old name and new name, with * for a new name
// that was there, and ! for one with another value.
func summary(changes []Change) string {
	var out []string
	for _, c := range changes {
		mark := ""
		if c.Differs {
			mark = "!"
		} else if c.Taken {
			mark = "*"
		}
		out = append(out, strings.TrimSpace(fmt.Sprintf("%d %s %s%s", c.Line, c.Old, c.Now, mark)))
	}
	return strings.Join(out, ", ")
}

func TestUpgradeConfig(t *testing.T) {
	withTable(t)
	for name, tc := range map[string]struct{ in, want, changes string }{
		"rules and overrides": {
			"# top\nrules:\n  vet/printf: error # why\n\n  'nolintlint/directive': off\n  \"vet/shadow\":   { level: warning }\noverrides:\n  - files: [\"a\"]\n    rules:\n      nolintlint/directive:\n        level: error\n        # one\n        options:\n          allow-unused: true\n\n      # next\n      vetshadow/shadow: off\n",
			"# top\nrules:\n  govet/printf: error # why\n\n  \"govet/shadow\":   { level: warning }\noverrides:\n  - files: [\"a\"]\n    rules:\n\n      # next\n      govet/shadow: off\n",
			"3 vet/printf govet/printf, 5 nolintlint/directive, 6 vet/shadow govet/shadow, 10 nolintlint/directive, 17 vetshadow/shadow govet/shadow",
		},
		"presets": {
			"extends:\n  - golyze:recommended\n  - golyze:nolintlint # comments\n  - 'golyze:vet/all'\nrules: {}\n",
			"extends:\n  - golyze:recommended\n  - 'golyze:govet/all'\nrules: {}\n",
			"3 golyze:nolintlint, 4 golyze:vet/all golyze:govet/all",
		},
		"presets in brackets": {
			"extends: [golyze:nolintlint, \"golyze:recommended\", golyze:gosimple, golyze:stylecheck]\n",
			"extends: [\"golyze:recommended\", golyze:staticcheck]\n",
			"1 golyze:nolintlint, 1 golyze:gosimple golyze:staticcheck*, 1 golyze:stylecheck golyze:staticcheck",
		},
		"the last one of a list": {"extends: [golyze:recommended, golyze:nolintlint]\n", "extends: [golyze:recommended]\n", "1 golyze:nolintlint"},
		"the only one of a list": {"extends:\n  - golyze:nolintlint\nignores: [a]\n", "extends: []\nignores: [a]\n", "2 golyze:nolintlint"},
		"a list without indent":  {"extends:\n- golyze:nolintlint\n- golyze:recommended\n", "extends:\n- golyze:recommended\n", "2 golyze:nolintlint"},
		"a preset after its new name": {
			"extends: [golyze:govet, ./a.yaml, golyze:vet]\n", "extends: [golyze:govet, ./a.yaml, golyze:govet]\n", "1 golyze:vet golyze:govet",
		},
		"a preset before its new name": {"extends: [golyze:vet, ./a.yaml, golyze:govet]\n", "extends: [./a.yaml, golyze:govet]\n", "1 golyze:vet golyze:govet*"},
		"the only rule":                {"rules:\n  nolintlint/directive: off\n", "rules: {}\n", "2 nolintlint/directive"},
		"the only rule below a comment": {
			"rules: # ours\n  # why\n  nolintlint/directive: off\nignores: [a]\n", "rules: # ours\n  # why\n  {}\nignores: [a]\n", "3 nolintlint/directive",
		},
		"in braces": {
			"rules: {nolintlint/directive: {level: error, options: {a: \"},\", b: ']'}}, vet/printf: off}\n", "rules: {govet/printf: off}\n", "1 nolintlint/directive, 1 vet/printf govet/printf",
		},
		"in braces on lines": {
			"rules: {\n  vet/printf: off,\n  nolintlint/directive: off, # a, b\n  govet/nilness: off,\n}\n", "rules: {\n  govet/printf: off,\n  govet/nilness: off,\n}\n", "2 vet/printf govet/printf, 3 nolintlint/directive",
		},
		"the only one in braces": {"rules: { nolintlint/directive: off }\n", "rules: {  }\n", "1 nolintlint/directive"},
		"the new ID is there": {
			"rules:\n  vet/printf: error\n  govet/printf: error\n  govet/shadow: off\n  vet/shadow:\n    level: warning\n    options: {strict: true}\n  vet/nilness: {level: warning}\n  govet/nilness: warning\n",
			"rules:\n  govet/printf: error\n  govet/shadow: off\n  govet/nilness: warning\n",
			"2 vet/printf govet/printf*, 5 vet/shadow govet/shadow!, 8 vet/nilness govet/nilness*",
		},
		"two that become one": {
			"rules:\n  errcheck/first: warning\n  errcheck/second: error\n", "rules:\n  errcheck/unchecked-error: warning\n", "2 errcheck/first errcheck/unchecked-error, 3 errcheck/second errcheck/unchecked-error!",
		},
		"options": {
			"rules:\n  errcheck/first:\n    level: error\n    options:\n      exclude: [a]\n      blank: true\noverrides:\n  - files: [b]\n    rules: {errcheck/unchecked-error: {level: error, options: {blank: true, exclude: [c], exclude-functions: [d]}}}\n",
			"rules:\n  errcheck/unchecked-error:\n    level: error\n    options:\n      exclude-functions: [a]\noverrides:\n  - files: [b]\n    rules: {errcheck/unchecked-error: {level: error, options: {exclude-functions: [d]}}}\n",
			"2 errcheck/first errcheck/unchecked-error, 5 exclude exclude-functions, 6 blank, 9 blank, 9 exclude exclude-functions!",
		},
		"the option of another rule": {"rules:\n  govet/printf: {level: error, options: {blank: true}}\n", "", ""},
		"a merged mapping":           {"rules: &r\n  vet/printf: error\n  nolintlint/directive: off\noverrides:\n  - files: [a]\n    rules: *r\n", "rules: &r\n  govet/printf: error\noverrides:\n  - files: [a]\n    rules: *r\n", "2 vet/printf govet/printf, 3 nolintlint/directive"},
		"carriage returns":           {"rules:\r\n  nolintlint/directive: off\r\n  vet/printf: off\r\n", "rules:\r\n  govet/printf: off\r\n", "2 nolintlint/directive, 3 vet/printf govet/printf"},
		"no line end":                {"rules:\n  vet/printf: off\n  nolintlint/directive: off", "rules:\n  govet/printf: off\n", "2 vet/printf govet/printf, 3 nolintlint/directive"},
		"text of several lines": {
			"rules:\n  nolintlint/directive:\n    level: error\n    options:\n      a: |\n        # no comment\n\n        x\n  vet/printf: off\n", "rules:\n  govet/printf: off\n", "2 nolintlint/directive, 9 vet/printf govet/printf",
		},
		"only in a comment":        {"# vet/printf\nrules:\n  govet/printf: off\n", "", ""},
		"what is wrong and has no": {"rules: [\n", "", ""},
		"empty":                    {"", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, changes, err := UpgradeConfig([]byte(tc.in), gone.Rule)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if tc.changes == "" {
				want = tc.in
			}
			if string(got) != want || summary(changes) != tc.changes {
				t.Errorf("got %q\nwant %q\nchanges %q\nwant %q", got, want, summary(changes), tc.changes)
			}
			if again, more, err := UpgradeConfig(got, gone.Rule); err != nil || string(again) != string(got) || len(more) > 0 {
				t.Errorf("a second time: %q, %v, %v", again, more, err)
			}
		})
	}
}

func TestUpgradeConfigGivesUp(t *testing.T) {
	for in, want := range map[string]string{
		"rules:\n  nolintlint/directive: &l off\n  vet/printf: *l\n":     "line 2: golyze cannot remove nolintlint/directive without changing something else: remove it there",
		"rules:\n  ? nolintlint/directive\n  : off\n  vet/printf: off\n": "line 2: golyze cannot remove nolintlint/directive",
		"ignores: [&p vet/printf]\nrules: {*p : off}\n":                  "line 2 names vet/printf by an alias: write the name there",
		"rules: [\n# vet/printf":                                         "yaml:",
		"rules:\n  !!str vet/printf: error\n":                            "line 2: golyze cannot rename vet/printf",
	} {
		if got, _, err := UpgradeConfig([]byte(in), gone.Rule); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %q, %v, want an error with %q", in, got, err, want)
		}
	}
}

func TestUpgradeComments(t *testing.T) {
	for name, tc := range map[string]struct{ in, want, changes, gone string }{
		"renamed":          {"package m\n\n//golyze:ignore vet/printf,errcheck/a why it is\nvar A int\n", "package m\n\n//golyze:ignore govet/printf,errcheck/a why it is\nvar A int\n", "3 vet/printf govet/printf", ""},
		"removed":          {"package m\n\nvar A int //golyze:ignore errcheck/a,nolintlint/directive why\n", "package m\n\nvar A int //golyze:ignore errcheck/a why\n", "3 nolintlint/directive", ""},
		"the whole line":   {"package m\n\nvar B int\n\n//golyze:ignore nolintlint/directive of old tools\n\nvar A int\n", "package m\n\nvar B int\n\nvar A int\n", "5 nolintlint/directive", "//golyze:ignore nolintlint/directive of old tools"},
		"behind code":      {"package m\n\nvar A int //golyze:ignore nolintlint/directive\n", "package m\n\nvar A int\n", "3 nolintlint/directive", "//golyze:ignore nolintlint/directive"},
		"the whole file":   {"//golyze:ignore-file nolintlint/directive\n\npackage m\n", "package m\n", "1 nolintlint/directive", "//golyze:ignore-file nolintlint/directive"},
		"both IDs":         {"package m\n\n//golyze:ignore vet/printf,govet/printf,vetshadow/printf a\nvar A int\n", "package m\n\n//golyze:ignore govet/printf a\nvar A int\n", "3 vet/printf govet/printf*, 3 vetshadow/printf govet/printf*", ""},
		"does not parse":   {"package m\n\nfunc {\n//golyze:ignore vet/printf\n", "package m\n\nfunc {\n//golyze:ignore govet/printf\n", "4 vet/printf govet/printf", ""},
		"not in a string":  {"package m\n\nvar A = `\n//golyze:ignore vet/printf\n`\n", "", "", ""},
		"with a mistake":   {"package m\n\n//golyze:ignore vet/printf,,errcheck/a\nvar A int\n", "", "", ""},
		"not formatted":    {"package m\n\n\nvar A   int\n\n//golyze:ignore nolintlint/directive\n\nvar B int\n", "package m\n\n\nvar A   int\n\n\nvar B int\n", "6 nolintlint/directive", "//golyze:ignore nolintlint/directive"},
		"carriage returns": {"package m\r\n\r\nvar A int //golyze:ignore nolintlint/directive\r\n//golyze:ignore vet/printf a\r\nvar B int\r\n", "package m\r\n\r\nvar A int\r\n//golyze:ignore govet/printf a\r\nvar B int\r\n", "3 nolintlint/directive, 4 vet/printf govet/printf", "//golyze:ignore nolintlint/directive"},
	} {
		t.Run(name, func(t *testing.T) {
			got, changes := UpgradeComments([]byte(tc.in), gone.Rule)
			want := tc.want
			if tc.changes == "" {
				want = tc.in
			}
			if string(got) != want || summary(changes) != tc.changes {
				t.Errorf("got %q\nwant %q\nchanges %q\nwant %q", got, want, summary(changes), tc.changes)
			}
			comment := ""
			for _, c := range changes {
				comment += c.Comment
			}
			if comment != tc.gone {
				t.Errorf("the comment %q went, want %q", comment, tc.gone)
			}
			lines := func(b []byte) int { return slices.Index(strings.Split(string(b)+"\n\x00", "\n"), "\x00") }
			if kept := UpgradeLines([]byte(tc.in), gone.Rule); lines(kept) != lines([]byte(tc.in)) {
				t.Errorf("UpgradeLines moved a line: %q", kept)
			}
		})
	}
}
