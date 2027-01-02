package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func presets(name string) (map[string]Rule, error) {
	if name == Recommended {
		return map[string]Rule{"a/x": {Level: Error}, "a/y": {Level: Error}}, nil
	}
	return nil, os.ErrNotExist
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadComposition(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "base.yaml", "extends: [golyze:recommended]\nrules:\n  a/y: warning\nignores: [\"gen/**\"]\n")
	p := write(t, dir, "sub/.golyze.yaml", `extends: [../base.yaml]
rules:
  a/x: off
  a/z:
    level: shadow
    options: {max: 3}
overrides:
  - files: ["**/*_test.go", "!skip_test.go"]
    rules:
      a/x: error
`)
	c, err := Load(p, presets)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Rules["a/y"].Level; got != Warning {
		t.Errorf("a/y = %v, want warning from the extended file", got)
	}
	if got := c.Rules["a/z"].Options["max"]; got != 3 {
		t.Errorf("a/z options = %v", got)
	}
	sub := filepath.Join(dir, "sub")
	if got := c.LevelFor("a/x", filepath.Join(sub, "pkg/x_test.go")); got != Error {
		t.Errorf("override: a/x in a test file = %v, want error", got)
	}
	if got := c.LevelFor("a/x", filepath.Join(sub, "skip_test.go")); got != Off {
		t.Errorf("negated glob: a/x = %v, want off", got)
	}
	if got := c.LevelFor("a/x", filepath.Join(sub, "x.go")); got != Off {
		t.Errorf("a/x in a plain file = %v, want off", got)
	}
	// Ignores resolve against the file that sets them, here base.yaml.
	if c.Ignored(filepath.Join(sub, "gen/x.go")) || !c.Ignored(filepath.Join(dir, "gen/x.go")) {
		t.Errorf("gen/x.go should be ignored next to base.yaml only")
	}
	if got := strings.Join(c.Enabled(), ","); got != "a/x,a/y,a/z" {
		t.Errorf("Enabled = %s", got)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"level":   "rules:\n  a/x: loud\n",
		"key":     "rulez: {}\n",
		"extends": "extends: [github.com/acme/cfg@v1]\n",
		"files":   "overrides:\n  - rules: {a/x: off}\n",
		"itself":  "extends: [./itself.yaml]\n",
	} {
		p := write(t, dir, name+".yaml", body)
		if _, err := Load(p, presets); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestBuildTagsReplaceThoseExtended(t *testing.T) {
	t.Setenv("GOFLAGS", "-mod=mod") // no tags, and go need not be asked
	dir := t.TempDir()
	write(t, dir, "base.yaml", "builds: { default: { tags: [e2e] } }\n")
	for own, want := range map[string]string{
		"": "e2e",
		"builds: { default: { tags: [slow] } }\n": "slow",
		"builds: { default: {} }\n":               "",
	} {
		c, err := Load(write(t, dir, ".golyze.yaml", "extends: [./base.yaml]\n"+own), presets)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(c.BuildTags(), ","); got != want {
			t.Errorf("%q: tags %q, want %q", own, got, want)
		}
	}
}

func TestOffIsAString(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, ".golyze.yaml", "rules:\n  a/x: off\n")
	c, err := Load(p, presets)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := c.Rules["a/x"]; !ok || r.Level != Off {
		t.Errorf("unquoted off: %+v %v", r, ok)
	}
}

func TestGlob(t *testing.T) {
	for _, tc := range []struct {
		glob, path string
		want       bool
	}{
		{"**/*_test.go", "a_test.go", true},
		{"**/*_test.go", "x/y/a_test.go", true},
		{"internal/gen/**", "internal/gen/a/b.go", true},
		{"internal/gen/**", "internal/genx/b.go", false},
		{"*.go", "x/a.go", false},
		{"x/?.go", "x/a.go", true},
		{"x/?id?.go", "x/[id].go", true},
		{"product/*/{module,client}/**/*", "product/a/module/x.go", true},
		{"product/*/{module,client}/**/*", "product/a/client/b/x.go", true},
		{"product/*/{module,client}/**/*", "product/a/server/x.go", false},
		{"internal/{gen,*.go}", "internal/gen/x/a.go", true},
		{"internal/{gen,*.go}", "internal/a.go", true},
		{"internal/{gen,*.go}", "internal/x/a.go", false},
		{"{./a,b/}", "a/x.go", true},
		{"{./a,b/}", "b/x.go", true},
		{"{,x/}a{,_{linux,darwin}}.go", "a.go", true},
		{"{,x/}a{,_{linux,darwin}}.go", "x/a_darwin.go", true},
		{"{,x/}a{,_{linux,darwin}}.go", "a_.go", false},
		{"a,b.go", "a,b.go", true},
		{"日本.go", "日本.go", true},
		{"日本/**", "日本/a.go", true},
		{"**/café.go", "x/café.go", true},
		{"?本.go", "日本.go", true},
		{"*本.go", "日本.go", true},
		{"日本.go", "日木.go", false},
		{"./a/**", "a/b.go", true},
		{"./b.go", "b.go", true},
		{"./b.go", "a/b.go", false},
		{"a", "a/b/c.go", true},
		{"a", "ab/c.go", false},
		{"a/", "a/b.go", true},
		{"**/gen", "x/gen/b.go", true},
		{"**/gen", "x/gen.go", false},
		{"a/*", "a/b/c.go", false},
		{"a/*/", "a/b/c.go", true},
		{".", "a/b.go", true},
		{"./", "a/b.go", true},
		{"", "a.go", false},
		{"a//b/**", "a/b/c.go", true},
		{"a/./b/*.go", "a/b/c.go", true},
		{"a/x/../b/**", "a/b/c.go", true},
		{"a/*/../b/**", "a/b/c.go", true},
		{"a/**/", "a/b.go", true},
		{"a/**/", "a/b/c.go", true},
		{"a/**/", "b.go", false},
		{"a/..", "b.go", true},
		{"gen**/*.go", "generic.go", false},
		{"gen**/*.go", "gen/a.go", true},
		{"gen**/*.go", "generated/a/b.go", true},
		{"a/b**/c.go", "a/bc.go", false},
		{"a/b**/c.go", "a/b/c.go", true},
		{"a/b**/c.go", "a/bx/y/c.go", true},
		{"{,gen}**/a.go", "gena.go", false},
		{"{,gen}**/a.go", "a.go", true},
		{"****/a.go", "ba.go", false},
		{"**gen/a.go", "x/mygen/a.go", true},
		{"gen**", "generated/a/b.go", true},
		{"**.go", "a/b.go", true},
	} {
		gs, err := CompileGlobs([]string{tc.glob})
		if err != nil {
			t.Fatal(err)
		}
		if got := matchAny(gs, relPath{path: tc.path}); got != tc.want {
			t.Errorf("%s ~ %s = %v, want %v", tc.glob, tc.path, got, tc.want)
		}
	}
}

func TestIgnoresTests(t *testing.T) {
	for _, tc := range []struct {
		ignores []string
		want    bool
	}{
		{nil, false},
		{[]string{"**/*_test.go"}, true},
		{[]string{"./**/*_test.go"}, true},
		{[]string{"**//./*_test.go"}, true},
		{[]string{"**/*test**"}, false},
		{[]string{"{gen/**,**/*_test.go}"}, true},
		{[]string{"**/*_test.go", "!{e2e,pkg}/**"}, false},
		{[]string{"*_test.go"}, false},
		{[]string{"x_test.go"}, false},
		{[]string{"**/*_test.go", "!e2e/**"}, false},
		{[]string{"**", "!pkg/**"}, false},
		{[]string{"**", "!pkg/**", "**/*_test.go"}, true},
	} {
		globs, err := CompileGlobs(tc.ignores)
		if err != nil {
			t.Fatal(err)
		}
		if got := (&Config{Ignores: globs}).IgnoresTests("."); got != tc.want {
			t.Errorf("%q: %v, want %v", tc.ignores, got, tc.want)
		}
	}
}

// A rule ID can be written as an alias of an earlier key.
func TestAliasKeyLine(t *testing.T) {
	p := write(t, t.TempDir(), ".golyze.yaml", "rules: {&e a/x: error}\noverrides:\n  - files: [a.go]\n    rules:\n      *e : off\n")
	c, err := Load(p, presets)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := c.RuleFor("a/x", filepath.Join(c.Dir, "a.go")); r.Line != 5 || r.Level != Off {
		t.Errorf("%+v", r)
	}
}

// The value of a rule can hold an alias of what is written elsewhere in the file.
func TestAliasInValue(t *testing.T) {
	const base = "rules:\n  a/x: &v { &k level: &l error, options: &o { max: &n 3, names: [a] }, fix: &f suggestion }\n"
	for name, value := range map[string]string{
		"written out":           "{ level: error, options: { max: 3, names: [a] }, fix: suggestion }",
		"options":               "{ level: error, options: *o, fix: suggestion }",
		"every part":            "{ *k : *l, options: { max: *n, names: [a] }, fix: *f }",
		"merged":                "{ <<: *v }",
		"merged, own key first": "{ level: error, <<: *v }",
		"a list of merged":      "{ <<: [{ level: error }, *v] }",
		"merged into options":   "{ level: error, options: { <<: *o, max: 3 }, fix: suggestion }",
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Load(write(t, t.TempDir(), ".golyze.yaml", base+"  a/y: "+value+"\n"), presets)
			if err != nil {
				t.Fatal(err)
			}
			want, got := c.Rules["a/x"], c.Rules["a/y"]
			want.Line = 3
			if !reflect.DeepEqual(got, want) || got.Level != Error || got.Fix != FixSuggestion || got.Options["max"] != 3 {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
	// An override that changes only the level.
	for _, value := range []string{"{ level: warning, options: *o }", "{ <<: *v, level: warning }"} {
		p := write(t, t.TempDir(), ".golyze.yaml", base+"overrides:\n  - files: [a.go]\n    rules:\n      a/x: "+value+"\n")
		c, err := Load(p, presets)
		if err != nil {
			t.Fatal(err)
		}
		if r, _ := c.RuleFor("a/x", filepath.Join(c.Dir, "a.go")); r.Level != Warning || r.Options["max"] != 3 || r.Line != 6 {
			t.Errorf("%s: %+v", value, r)
		}
		if r, _ := c.RuleFor("a/x", filepath.Join(c.Dir, "b.go")); r.Level != Error {
			t.Errorf("%s: %+v outside the override", value, r)
		}
	}
}

func TestLines(t *testing.T) {
	p := write(t, t.TempDir(), ".golyze.yaml", `rules:
  a/x: &e error
  a/y:
    level: warning
    options: {max: 3}
  a/z: *e
  <<: {a/merged: warning}
overrides:
  - files: ["a.go"]
    rules: {a/x: off}
ignores:
  - gen/**
  - "!gen/keep.go"
  - other/**
`)
	c, err := Load(p, presets)
	if err != nil {
		t.Fatal(err)
	}
	for id, line := range map[string]int{"a/x": 2, "a/y": 3, "a/z": 6, "a/merged": 7} {
		if got := c.Rules[id].Line; got != line {
			t.Errorf("%s: line %d, want %d", id, got, line)
		}
	}
	if r, o := c.RuleFor("a/x", filepath.Join(c.Dir, "a.go")); o == nil || r.Line != 10 || r.Level != Off {
		t.Errorf("override: %+v, %v", r, o)
	}
	if g, ok := c.IgnoredBy(filepath.Join(c.Dir, "gen", "a.go")); !ok || g.Line != 12 {
		t.Errorf("ignores: %+v, %v", g, ok)
	}
	if _, ok := c.IgnoredBy(filepath.Join(c.Dir, "gen", "keep.go")); ok {
		t.Error("gen/keep.go is ignored")
	}
}

// Decoding drops null items and decodes !!binary keys; the lines follow.
func TestLinesOfNullAndBinary(t *testing.T) {
	p := write(t, t.TempDir(), ".golyze.yaml", `rules:
  !!binary YS94: error
overrides:
  - ~
  - files: [a.go]
    rules:
      a/y: off
ignores:
  - ~
  - gen/**
`)
	cfg, err := Load(p, presets)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Rules["a/x"].Line; got != 2 {
		t.Errorf("a/x: line %d, want 2", got)
	}
	if r, _ := cfg.RuleFor("a/y", filepath.Join(cfg.Dir, "a.go")); r.Line != 7 {
		t.Errorf("a/y: %+v", r)
	}
	if g, ok := cfg.IgnoredBy(filepath.Join(cfg.Dir, "gen", "a.go")); !ok || g.Line != 10 {
		t.Errorf("ignores: %+v", g)
	}
}

func TestUnknownLevelWarn(t *testing.T) {
	_, err := Load(write(t, t.TempDir(), ".golyze.yaml", "rules: {a/x: warn}\n"), nil)
	if err == nil || !strings.HasSuffix(err.Error(), `unknown level "warn" (did you mean warning?)`) {
		t.Errorf("warn: %v", err)
	}
}

// A file that extends names and that cannot be read is reported at the entry
// that names it, in whichever file of the chain that is.
func TestExtendsMissingFile(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	base := write(t, dir, "base.yaml", "extends:\n  - ./missing.yaml\n")
	for name, want := range map[string]string{
		"direct.yaml": "direct.yaml:3",
		"chain.yaml":  "base.yaml:2",
	} {
		body := "extends:\n  - golyze:recommended\n  - ./missing.yaml\n"
		if name == "chain.yaml" {
			body = "extends: [./base.yaml]\n"
		}
		_, err := Load(write(t, dir, name, body), presets)
		prefix := filepath.Join(filepath.Dir(base), want) + ": extends: open "
		if err == nil || !strings.HasPrefix(err.Error(), prefix) || !strings.Contains(err.Error(), filepath.Base(missing)) {
			t.Errorf("%s: got %v, want %s...", name, err, prefix)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v is not fs.ErrNotExist", name, err)
		}
	}
}

func TestSecondDocument(t *testing.T) {
	dir := t.TempDir()
	base := write(t, dir, "base.yaml", "rules:\n  a/x: off\n---\nrules:\n  a/y: off\n")
	for name, body := range map[string]string{
		".golyze.yaml": "rules:\n  a/x: off\n---\nrules:\n  a/y: off\n",
		"empty.yaml":   "---\n---\nrules:\n  a/y: off\n",
		"syntax.yaml":  "rules:\n  a/x: off\n---\n[\n",
		"extends.yaml": "extends: [./base.yaml]\n",
	} {
		p := write(t, dir, name, body)
		at := p
		if name == "extends.yaml" {
			at = base
		}
		if _, err := Load(p, presets); err == nil || !strings.HasPrefix(err.Error(), at+":") {
			t.Errorf("%s: got %v, want an error about %s", name, err, at)
		}
	}
	p := write(t, dir, "trailing.yaml", "rules:\n  a/x: off\n---\n# more\n")
	if _, err := Load(p, presets); err != nil {
		t.Errorf("a marker with only comments after it: %v", err)
	}
}

// An entry of the file for a rule replaces the limit that a preset has for it.
func TestRuleNotInTests(t *testing.T) {
	dir := t.TempDir()
	presets := func(name string) (map[string]Rule, error) {
		return map[string]Rule{"x/one": {Level: Error, Source: name, NotInTests: true}}, nil
	}
	write(t, dir, "base.yaml", "extends: [golyze:a]\n")
	for data, inTests := range map[string]Level{
		"extends: [golyze:a]":                             Off,
		"extends: [./base.yaml]":                          Off,
		"extends: [golyze:a]\nrules: {x/one: warning}":    Warning,
		"extends: [./base.yaml]\nrules: {x/one: warning}": Warning,
		"extends: [golyze:a]\noverrides: [{files: [a/*_test.go], rules: {x/one: warning}}]": Warning,
	} {
		c, err := Parse(filepath.Join(dir, ".golyze.yaml"), []byte(data), presets)
		if err != nil {
			t.Fatal(err)
		}
		if r, _ := c.RuleFor("x/one", filepath.Join(dir, "a", "a_test.go")); r.Level != inTests {
			t.Errorf("%s: %s in tests, want %s", data, r.Level, inTests)
		}
		if r, _ := c.RuleFor("x/one", filepath.Join(dir, "a", "a.go")); r.Level == Off {
			t.Errorf("%s: off outside tests", data)
		}
	}
}
