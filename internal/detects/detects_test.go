package detects

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/premise"
)

const rule = `message: no {name}
hint: do not
pattern: os.Exit($code)
where:
  code: {type: int, text: "1"}
options:
  names: {type: list, default: [a, b]}
examples:
  invalid: ["func f() { os.Exit(1) }"]
`

func TestPattern(t *testing.T) {
	was := Pattern([]byte(rule))
	if len(was) != digits {
		t.Fatalf("%q is no hash", was)
	}
	for _, tc := range []struct {
		name, now string
		same      bool
	}{
		{"nothing", rule, true},
		{"message, hint and examples", "message: x\npattern: os.Exit($code)\nwhere:\n  code: {type: int, text: \"1\"}\noptions:\n  names: {type: list, default: [a, b]}\n", true},
		{"the mark of a style rule", rule + "style: true\n", true},
		{"the order, the layout and a comment", "# why\noptions: {names: {default: [\"a\", 'b'], type: list}}\npattern: \"os.Exit($code)\"\nwhere: {code: {text: '1', type: int}}\n", true},
		{"an anchor", "message: &m x\npattern: os.Exit($code)\nwhere: {code: &c {type: &t int, text: \"1\"}}\noptions: {names: {type: list, default: [a, b]}}\n", true},
		{"the pattern", "pattern: os.Exit(1)\nwhere: {code: {type: int, text: \"1\"}}\noptions: {names: {type: list, default: [a, b]}}\n", false},
		{"a condition", "pattern: os.Exit($code)\nwhere: {code: {type: int, text: \"2\"}}\noptions: {names: {type: list, default: [a, b]}}\n", false},
		{"the kind of a value", "pattern: os.Exit($code)\nwhere: {code: {type: int, text: 1}}\noptions: {names: {type: list, default: [a, b]}}\n", false},
		{"the order of a list", "pattern: os.Exit($code)\nwhere: {code: {type: int, text: \"1\"}}\noptions: {names: {type: list, default: [b, a]}}\n", false},
		{"an option default", "pattern: os.Exit($code)\nwhere: {code: {type: int, text: \"1\"}}\noptions: {names: {type: list, default: [a]}}\n", false},
		{"not-inside", rule + "not-inside: main\n", false},
		{"a premise", rule + "premise: {go: \"<1.22\"}\n", false},
		{"a fix", rule + "fix: panic($code)\n", false},
		{"a fix that is declared safe", rule + "fix-safety: safe\n", false},
		{"a key that golyze does not have yet", rule + "later: x\n", false},
		{"a key that is no string", rule + "1: x\n", false},
		{"a message below a key that counts", "pattern: os.Exit($code)\nwhere: {code: {type: int, text: \"1\"}, message: x}\noptions: {names: {type: list, default: [a, b]}}\n", false},
		{"no YAML", "\t", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if now := Pattern([]byte(tc.now)); (now == was) != tc.same {
				t.Errorf("%s was %s; want the same: %v", now, was, tc.same)
			}
		})
	}
}

// An alias of what it is in, and many of one another, must come to an end.
func TestPatternAliases(t *testing.T) {
	Pattern([]byte("pattern: &a [*a]\n"))
	deep := "a0: &a0 x\n"
	for i := range 40 {
		deep += string(rune('b'+i%20)) + string(rune('a'+i/20)) + ": &a" + itoa(i+1) + " [*a" + itoa(i) + ", *a" + itoa(i) + "]\n"
	}
	Pattern([]byte(deep))
}

func itoa(i int) string { return string(rune('0'+i/10)) + string(rune('0'+i%10)) }

// A part that premise.Parse learns has to be in String, which the hash is of.
func TestPremiseHasEveryKey(t *testing.T) {
	values := map[string]string{"go": `{go: "<1.22"}`, "require": `{require: {example.com/a: ">=v1.2.3"}}`}
	if keys := slices.Sorted(maps.Keys(premise.Schema())); !slices.Equal(keys, slices.Sorted(maps.Keys(values))) {
		t.Fatalf("a premise has the keys %q: add a value for each here", keys)
	}
	seen := map[string]string{}
	for key, text := range values {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			t.Fatal(err)
		}
		p, err := premise.Parse(doc.Content[0])
		if err != nil {
			t.Fatal(err)
		}
		h := Premise(p)
		if h == Premise(&premise.Premise{}) || seen[h] != "" {
			t.Errorf("the hash of a premise does not go by %s", key)
		}
		seen[h] = key
	}
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func rules() map[string]string {
	return map[string]string{
		"rules/go.mod":                 "module example.com/rules\n\ngo 1.27\n\nrequire (\n\tgolang.org/x/tools v0.54.0\n\texample.com/help v0.0.0\n)\n\nreplace example.com/help => ../help\n\nreplace example.com/dep => ../dep\n\nreplace example.com/repo => ..\n",
		"rules/go.sum":                 "a\n",
		"rules/rules.go":               "package rules\n\nimport (\n\t_ \"embed\"\n\t_ \"example.com/help/names\"\n\t_ \"example.com/rules/_hidden\"\n\t_ \"example.com/rules/in\"\n)\n\n//go:embed names.txt testdata\nvar names string\n",
		"rules/names.txt":              "a\n",
		"rules/testdata/more.txt":      "a\n",
		"rules/in/in.go":               "package in\n",
		"rules/_hidden/h.go":           "package hidden\n",
		"rules/rules_plan9.go":         "package rules\n",
		"rules/tagged.go":              "//go:build never\n\npackage rules\n\nimport (\n\t_ \"embed\"\n\t_ \"example.com/help/tagged\"\n)\n\n//go:embed generated/*\nvar generated string\n",
		"rules/rules_test.go":          "package rules\n",
		"rules/no-exit.yaml":           rule,
		"rules/README.md":              "x\n",
		"rules/in/testdata/src/a.go":   "package a\n",
		"rules/.hidden/a.go":           "package a\n",
		"rules/nested/go.mod":          "module example.com/nested\n",
		"rules/nested/a.go":            "package nested\n",
		"help/go.mod":                  "module example.com/help\n",
		"help/names/names.go":          "package names\n",
		"help/names/names_test.go":     "package names\n",
		"help/other/other.go":          "package other\n",
		"help/tagged/tagged.go":        "package tagged\n",
		"dep/go.mod":                   "module example.com/dep\n\ngo 1.24\n",
		"dep/in/in.go":                 "package in\n",
		"go.mod":                       "module example.com/repo\n\ngo 1.24\n",
		"unrelated/unrelated.go":       "package unrelated\n",
		"rules/in/generated_windows.s": "// x\n",
		"rules/c/c.go":                 "package c\n\n// #include \"allow.inc\"\nimport \"C\"\n",
		"rules/c/allow.inc":            "// x\n",
	}
}

func TestReadGoModule(t *testing.T) {
	top := t.TempDir()
	write(t, top, rules())
	was := ReadGoModule(filepath.Join(top, "rules"))
	const more = "\n// x\n"
	for name, counts := range map[string]bool{
		"rules/rules.go":               true,
		"rules/in/in.go":               true,
		"rules/rules_plan9.go":         true,
		"rules/tagged.go":              true,
		"rules/names.txt":              true,
		"rules/testdata/more.txt":      true,
		"rules/_hidden/h.go":           true,
		"rules/in/generated_windows.s": true,
		"rules/c/allow.inc":            true,
		"help/names/names.go":          true,
		"help/tagged/tagged.go":        true,
		"dep/in/in.go":                 true,

		"rules/rules_test.go":        false,
		"rules/go.sum":               false,
		"rules/no-exit.yaml":         false,
		"rules/README.md":            false,
		"rules/in/testdata/src/a.go": false,
		"rules/.hidden/a.go":         false,
		"rules/nested/a.go":          false,
		"help/names/names_test.go":   false,
		"help/other/other.go":        false,
		"unrelated/unrelated.go":     false,
	} {
		write(t, top, map[string]string{name: rules()[name] + more})
		now := ReadGoModule(filepath.Join(top, "rules"))
		if (now.Hash != was.Hash) != counts {
			t.Errorf("%s changed: the hash is another one: %v, want %v", name, now.Hash != was.Hash, counts)
		}
		// Whatever counts has to be known to a run that checks what changed.
		read := slices.ContainsFunc(was.Files, func(f File) bool { return sameFile(f.Path, filepath.Join(top, name)) })
		if counts && !read {
			t.Errorf("%s is not among the files that were read", name)
		}
		write(t, top, map[string]string{name: rules()[name]})
	}
	for name, tc := range map[string]struct {
		files  map[string]string
		counts bool
	}{
		"a new version":                              {map[string]string{"rules/go.mod": strings.NewReplacer("go 1.27", "go 1.28", "v0.54.0", "v0.55.0").Replace(rules()["rules/go.mod"])}, false},
		"an old go line":                             {map[string]string{"rules/go.mod": strings.Replace(rules()["rules/go.mod"], "go 1.27", "go 1.21", 1)}, true},
		"no go line":                                 {map[string]string{"rules/go.mod": strings.Replace(rules()["rules/go.mod"], "go 1.27\n", "", 1)}, true},
		"an old go line in a directory":              {map[string]string{"dep/go.mod": "module example.com/dep\n\ngo 1.21\n"}, true},
		"a replaced module":                          {map[string]string{"rules/go.mod": rules()["rules/go.mod"] + "replace golang.org/x/tools => example.com/fork v1.0.0\n"}, true},
		"a replaced version":                         {map[string]string{"rules/go.mod": rules()["rules/go.mod"] + "replace golang.org/x/tools => golang.org/x/tools v0.53.0\n"}, true},
		"a published version instead of a directory": {map[string]string{"rules/go.mod": rules()["rules/go.mod"] + "replace example.com/help v0.0.0 => example.com/help v0.0.1\n"}, true},
		"a module instead of a directory":            {map[string]string{"rules/go.mod": strings.Replace(rules()["rules/go.mod"], "\nreplace ", "\nreplace example.com/help v0.0.0 => example.com/fork v1.0.0\nreplace ", 1)}, true},
		"a module on the way to a package":           {map[string]string{"help/names/go.mod": "module example.com/help/names\n"}, true},
		"other line ends":                            {map[string]string{"rules/in/in.go": "package in\r\n"}, false},
		"a directory for another":                    {map[string]string{"rules/go.mod": rules()["rules/go.mod"] + "replace golang.org/x/tools => ../tools\n"}, true},
		"a new file":                                 {map[string]string{"rules/new.go": "package rules\n"}, true},
		"a directory for another version":            {map[string]string{"rules/go.mod": rules()["rules/go.mod"] + "replace example.com/help v0.0.0 => ../decoy\n", "decoy/names/names.go": "package names\n\n// x\n"}, true},
		"a new embedded file":                        {map[string]string{"rules/testdata/new.txt": "x\n"}, true},
		"a new test":                                 {map[string]string{"rules/new_test.go": "package rules\n"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			top := t.TempDir()
			write(t, top, rules())
			if again := ReadGoModule(filepath.Join(top, "rules")); again.Hash != was.Hash {
				t.Errorf("%s in another directory was %s", again.Hash, was.Hash)
			}
			write(t, top, tc.files)
			if now := ReadGoModule(filepath.Join(top, "rules")); (now.Hash != was.Hash) != tc.counts {
				t.Errorf("another hash: %v, want %v", now.Hash != was.Hash, tc.counts)
			}
		})
	}
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func TestReadGoModuleInAnyOrder(t *testing.T) {
	hash := func(replaces string) string {
		top := t.TempDir()
		write(t, top, map[string]string{
			"rules/go.mod": "module example.com/rules\n\ngo 1.27\n\n" + replaces,
			"rules/a.go":   "package rules\n",
			"a/go.mod":     "module example.com/a\n\ngo 1.27\n",
			"a/a.go":       "package a\n\nimport _ \"example.com/b/used\"\n",
			"b/go.mod":     "module example.com/b\n\ngo 1.27\n",
			"b/used/b.go":  "package used\n",
			"b/other/b.go": "package other\n",
		})
		return ReadGoModule(filepath.Join(top, "rules")).Hash
	}
	const a, b = "replace example.com/a => ../a\n", "replace example.com/b => ../b\n"
	if x, y := hash(a+b), hash(b+a); x != y {
		t.Errorf("%s and %s", x, y)
	}
}

// A run that takes its answer from a cache looks only at the directories that were
// read.
func TestReadGoModuleNotesDirectoriesOfPatterns(t *testing.T) {
	top := t.TempDir()
	write(t, top, map[string]string{
		"go.mod":               "module example.com/rules\n\ngo 1.27\n",
		"a.go":                 "//go:build never\n\npackage rules\n\nimport _ \"embed\"\n\n//go:embed assets other/*.txt\nvar text string\n",
		"assets/sub/.keep":     "",
		"other/something.json": "",
	})
	m := ReadGoModule(top)
	for _, name := range []string{".", "assets", "assets/sub", "other"} {
		if !slices.ContainsFunc(m.Dirs, func(d Dir) bool { return sameFile(d.Path, filepath.Join(top, name)) }) {
			t.Errorf("%s is not among the directories that were read", name)
		}
	}
}
