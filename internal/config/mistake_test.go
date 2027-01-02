package config

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var goType = regexp.MustCompile(`struct \{|map\[|\[\]|interface \{|\bconfig\.|\bint64\b|\bfloat64\b|into (string|int|bool)\b`)

// oneEach ends the error for an entry of tags that is not one build tag.
const oneEach = "write each tag as its own entry, without spaces, commas or quotes"

// asBuilds ends the error for a value of builds that is not a mapping.
const asBuilds = ", as in builds: {default: {tags: [integration]}}"

// noClass ends the error for a glob with a bracket.
const noClass = ", but [ab] is not supported: write {a,b}, or ? for such a character in a name"

// keys lists the keys of .golyze.yaml that a t holds, as paths in which "*" is
// a name that the file chooses or an item of a list.
func keys(t reflect.Type, path string) []string {
	var out []string
	switch t.Kind() {
	case reflect.Struct:
		for f := range t.Fields() {
			p := strings.TrimPrefix(path+"."+f.Tag.Get("yaml"), ".")
			out = append(out, p)
			if f.Type != reflect.TypeFor[yaml.Node]() {
				out = append(out, keys(f.Type, p)...)
			}
		}
	case reflect.Map, reflect.Slice:
		if t.Elem().Kind() == reflect.Struct {
			out = append(out, keys(t.Elem(), path+".*")...)
		}
	}
	return out
}

func TestMistakes(t *testing.T) {
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOENV", "off")
	const top = "extends, rules, overrides, ignores or builds"
	// By the key that has the mistake, "" being the file. want follows the
	// name of the file.
	cases := map[string][]struct{ yaml, want string }{
		"": {
			{"a", ":1: want a mapping"},
			{"linters:\n  enable: [a]", `:1: unknown key "linters" (want ` + top + ")"},
			{"? [a]\n: b", ":1: want a string as the key"},
			{"extends: [&k ignores]\n*k : [a]\nignores: [b]", `:3: key "ignores" is written twice`},
			{"~: a\nignores: b", ":2: ignores: want a list of strings"},
		},
		"extends": {
			{"extends: golyze:recommended", ":1: extends: want a list of strings"},
			{"extends: [{a: b}]", ":1: extends: want a string"},
		},
		"rules": {
			{"rules: [a]", ":1: rules: want a mapping"},
			{"rules:\n  ? [a]\n  : error", ":2: rules: want a string as the key"},
			{"rules:\n  <<: {a/x: error}\n  {}: error", ":3: rules: want a string as the key"},
			{"rules:\n  a/x: [error]", ":2: rules: a/x: want a level or a mapping"},
			{"rules:\n  a/x:\n    level: error\n    line-length: 1", `:4: rules: a/x: unknown key "line-length" (want level, options, fix, premise or style; the options of a rule go under options)`},
			{"rules:\n  a/x:\n    <<: {level: error, max: 1}", `:3: rules: a/x: unknown key "max" (want level, options, fix, premise or style; the options of a rule go under options)`},
			{"ignores:\n  - &k max\nrules:\n  a/x: {level: error, *k : 1}", `:4: rules: a/x: unknown key "max" (want level, options, fix, premise or style; the options of a rule go under options)`},
		},
		"rules.*.level": {
			{"rules:\n  a/x:\n    level: error\n    level: off", `:4: rules: a/x: key "level" is written twice`},
			{"rules:\n  a/x:\n    level: [error]", ":3: rules: a/x: level: want a string"}},
		"rules.*.options": {
			{"rules:\n  a/x:\n    level: error\n    options:\n      max: 1\n      max: 2", `:6: rules: a/x: options: key "max" is written twice`},
			{"rules:\n  a/x:\n    options: {o: {~: {? [a] : b}}}", ":3: rules: a/x: options: o: want a string as the key"},
			{"rules:\n  a/x:\n    level: error\n    options: 5", ":4: rules: a/x: options: want a mapping"},
			{"rules:\n  a/x:\n    options:\n      ? {a: b}\n      : c", ":4: rules: a/x: options: want a string as the key"},
			{"rules:\n  a/x:\n    options:\n      o: [{? [a] : b}]", ":4: rules: a/x: options: o: want a string as the key"},
		},
		// These two are read after decoding.
		"rules.*.fix":     {{"rules:\n  a/x: {level: error, fix: [a]}", `:2: rules: a/x: unknown fix "" (want safe or suggestion)`}, {"rules:\n  a/x: {level: &l error, fix: *l}", `:2: rules: a/x: unknown fix "error" (want safe or suggestion)`}},
		"rules.*.style":   {{"rules:\n  a/x: {level: error, style: [a]}", ":2: rules: a/x: style: want true or false"}, {"rules:\n  a/x: {style: true, level: [a]}", ":2: rules: a/x: level: want a string"}},
		"rules.*.premise": {{"rules:\n  a/x: {level: error, premise: [a]}", ":2: rules: a/x: premise: want a mapping"}},
		"overrides": {
			{"overrides: {a: b}", ":1: overrides: want a list of mappings"},
			{"overrides: [a]", ":1: overrides[0]: want a mapping"},
			{"overrides:\n  - {files: [a]}\n  - paths: [a]", `:3: overrides[1]: unknown key "paths" (want files or rules)`},
		},
		"overrides.*.files": {
			{"overrides:\n  - files: a", ":2: overrides[0]: files: want a list of strings"},
			{"overrides:\n  - files: **/*_test.go", `: yaml: line 2: did not find expected alphabetic or numeric character: put quotes around a glob that starts with * or !, as in "**/*_test.go"`},
			// These are read after decoding.
			{"overrides:\n  - files: [a]\n  - files:\n      - a\n      - !a/b.go", `: overrides[1]: line 5: put quotes around the glob, as in "!a/b.go": YAML reads a ! without them as a tag`},
			{"overrides:\n  - files: [a]\n  - files:\n      - a\n      - '{cmd}/**'", `: overrides[1]: line 5: the glob "{cmd}/**" has braces without a comma: write {a,b}, or ? for a brace in a name`},
			{"overrides:\n  - files: ['[ab].go']", `: overrides[0]: line 2: the glob "[ab].go" has a [` + noClass},
			{"overrides:\n  - files:\n      - /a", `: overrides[0]: line 3: the glob "/a" starts with /, but globs are relative to the directory of the configuration file`},
		},
		"overrides.*.rules":           {{"overrides:\n  - rules: a", ":2: overrides[0]: rules: want a mapping"}},
		"overrides.*.rules.*.level":   {{"overrides:\n  - rules:\n      a/x: {level: {}}", ":3: overrides[0]: rules: a/x: level: want a string"}},
		"overrides.*.rules.*.options": {{"overrides:\n  - rules:\n      a/x: {options: a}", ":3: overrides[0]: rules: a/x: options: want a mapping"}},
		"overrides.*.rules.*.fix":     {{"overrides:\n  - files: [a]\n    rules:\n      a/x: {level: error, fix: a}", `:4: rules: a/x: unknown fix "a" (want safe or suggestion)`}},
		"overrides.*.rules.*.style":   {{"overrides:\n  - files: [a]\n    rules:\n      a/x: {level: error, style: 1}", ":4: overrides[0]: rules: a/x: style: want true or false"}},
		"overrides.*.rules.*.premise": {{"overrides:\n  - files: [a]\n    rules:\n      a/x: {level: error, premise: a}", ":4: rules: a/x: premise: want a mapping"}},
		"ignores": {
			{"ignores: a", ":1: ignores: want a list of strings"},
			// These are read after decoding.
			{"ignores:\n  - gen/**\n  - '[gm]*/**'", `: ignores: line 3: the glob "[gm]*/**" has a [` + noClass},
			{"ignores:\n  - '**'\n  - !*.go", `: ignores: line 3: put quotes around the glob, as in "!*.go": YAML reads a ! without them as a tag`},
			{"ignores: [!gen/** ]", `: ignores: line 1: put quotes around the glob, as in "!gen/**": YAML reads a ! without them as a tag`},
			{"x: y\nignores:\n  - **/gen/**", `: yaml: line 3: did not find expected alphabetic or numeric character: put quotes around a glob that starts with * or !, as in "**/gen/**"`},
			{"ignores: ['**', *.pb.go]", `: yaml: line 1: did not find expected alphabetic or numeric character: put quotes around a glob that starts with * or !, as in "*.pb.go"`},
			{"ignores: ['**', !gen/**]", `: yaml: line 1: did not find expected ',' or ']': put quotes around a glob that starts with * or !, as in "!gen/**"`},
			{"ignores: ['**'\nrules: {}", `: yaml: line 2: did not find expected ',' or ']'`},
			{"ignores: ['**', '!{a,b/**']", `: ignores: line 1: the glob "!{a,b/**" has a { without a }; ? stands for a brace in a name`},
			{"ignores: ['a}.go']", `: ignores: line 1: the glob "a}.go" has a } without a {; ? stands for a brace in a name`},
			{"ignores: ['{a,b}}']", `: ignores: line 1: the glob "{a,b}}" has a } without a {; ? stands for a brace in a name`},
			{"ignores: ['a{}']", `: ignores: line 1: the glob "a{}" has braces without a comma: write {a,b}, or ? for a brace in a name`},
			{"ignores: ['{a,{b}}']", `: ignores: line 1: the glob "{a,{b}}" has braces without a comma: write {a,b}, or ? for a brace in a name`},
			{"ignores: ['{a, b}/**']", `: ignores: line 1: the glob "{a, b}/**" has a space beside a comma or a brace, which would be a part of the name`},
			{"ignores: ['{a,!b}/**']", `: ignores: line 1: the glob "{a,!b}/**" has a ! inside braces: write it in front of the glob`},
			{"ignores: ['{a,/b}/**']", `: ignores: line 1: the glob "{a,/b}/**" starts with /, but globs are relative to the directory of the configuration file`},
			{"ignores: ['{a,b}{a,b}{a,b}{a,b}{a,b}{a,b}{a,b}']", `: ignores: line 1: the glob "{a,b}{a,b}{a,b}{a,b}{a,b}{a,b}{a,b}" stands for more than 100 globs`},
			{"ignores: ['api/\\[id\\].go']", `: ignores: line 1: the glob "api/\[id\].go" has a [` + noClass},
		},
		"builds": {
			{"builds: [a]", ":1: builds: want a mapping" + asBuilds},
			{"builds:\n  linux: a", ":2: builds: linux: want a mapping" + asBuilds},
			{"builds: {tags: [integration]}", ":1: builds: tags: want a mapping" + asBuilds},
			// Read after decoding.
			{"builds:\n  default: {}\n  integration: {tags: [integration]}", ":3: builds: integration: builds can have one entry today: keep only default, and run GOFLAGS=-tags=integration golyze run for integration"},
			{"builds:\n  b: {tags: [x, y]}\n  a: {}\n  c: {tags: [z]}", ":3: builds: a: builds can have one entry today: keep only b, and run GOFLAGS=-tags= golyze run for a, GOFLAGS=-tags=z golyze run for c"},
			{"rules:\n  a/x: error\nbuilds:\n  linux: {os: linux}", `:4: builds: linux: unknown key "os" (want tags)`},
			{"x: &a {os: linux}\nbuilds:\n  linux:\n    <<: *a", `:1: unknown key "x" (want ` + top + ")"},
			{"builds:\n  linux:\n    <<: {os: linux}", `:3: builds: linux: unknown key "os" (want tags)`},
		},
		"builds.*.tags": {
			{"builds:\n  linux: {tags: a}", ":2: builds: linux: tags: want a list of strings"},
			{"builds:\n  linux:\n    tags:\n      - {a: b}", ":4: builds: linux: tags: want a string"},
			// Read after decoding.
			{"builds:\n  linux: {tags: [e2e integration]}", `:2: builds: linux: tags: "e2e integration" is not one build tag: ` + oneEach},
			{"builds:\n  linux:\n    tags:\n      - e2e\n      - a,b", `:5: builds: linux: tags: "a,b" is not one build tag: ` + oneEach},
			{"builds:\n  linux: {tags: [\"e2e\\t\"]}", `:2: builds: linux: tags: "e2e\t" is not one build tag: ` + oneEach},
			{"builds:\n  linux: {tags: [\"'e2e'\"]}", `:2: builds: linux: tags: "'e2e'" is not one build tag: ` + oneEach},
		},
	}
	all := keys(reflect.TypeFor[file](), "")
	for _, k := range all {
		if cases[k] == nil {
			t.Errorf("no case for the key %s", k)
		}
	}
	for k, list := range cases {
		if k != "" && !slices.Contains(all, k) {
			t.Errorf("%s is not a key", k)
		}
		for _, c := range list {
			dir := t.TempDir()
			path := write(t, dir, ".golyze.yaml", c.yaml+"\n")
			_, err := Load(path, presets)
			if err == nil {
				t.Errorf("%q: no error", c.yaml)
				continue
			}
			if got, want := err.Error(), path+c.want; got != want {
				t.Errorf("%q:\n got %s\nwant %s", c.yaml, got, want)
			}
			if m := goType.FindString(strings.TrimPrefix(err.Error(), path)); m != "" {
				t.Errorf("%q: Go type %q in %v", c.yaml, m, err)
			}
		}
	}
}

// An alias that contains itself has to end the search for the mistake, and so
// do aliases of aliases.
func TestMistakesWithAliases(t *testing.T) {
	bomb := "a: &a [x, x, x, x, x, x, x, x, x]\n"
	for c := 'b'; c <= 'j'; c++ {
		p := "*" + string(c-1)
		bomb += string(c) + ": &" + string(c) + " [" + strings.Repeat(p+", ", 8) + p + "]\n"
	}
	for _, body := range []string{
		"rules:\n  a/x:\n    options: &o {self: *o}\n",
		"rules:\n  a/x: &v {<<: *v, level: error}\n",
		"rules:\n  a/x: {level: error, premise: &p {go: *p}}\n",
		bomb,
	} {
		if _, err := Load(write(t, t.TempDir(), ".golyze.yaml", body), presets); err == nil {
			t.Errorf("%q: no error", body)
		}
	}
}
