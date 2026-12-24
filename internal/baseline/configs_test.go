package baseline

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

func TestConfigFile(t *testing.T) {
	for entry, want := range map[string]string{
		"golyze.yaml":                          "golyze.yaml",
		"../golyze.yaml:l/c":                   "../golyze.yaml",
		"golyze.yaml:l/c in **":                "golyze.yaml",
		"golyze.yaml:l/c in a:b !c:d from sub": "golyze.yaml",
		"golyze.yaml:ignores a:b":              "golyze.yaml",
		"golyze.yaml:F:l/c":                    "",
		".:A:l/c":                              "",
		".:@golyze.yaml:l/c":                   "",
		"p [test]:(*T).M:l/c":                  "",
	} {
		file, ok := ConfigFile(entry)
		if ok != (want != "") || ok && file != want {
			t.Errorf("%s: %q, %t, want %q", entry, file, ok, want)
		}
	}
}

func TestConfigurationsThatCannotBeRead(t *testing.T) {
	for text, want := range map[string]string{
		"summaries:\n  /golyze.yaml: {}\n":                                                   "no path of a configuration",
		"summaries:\n  a/../golyze.yaml: {}\n":                                               "no path of a configuration",
		"summaries:\n  \"a:b/golyze.yaml\": {}\n":                                            "no path of a configuration",
		"summaries:\n  golyze.yaml:\n    rules:\n      errcheck: error\n":                    "no rule ID",
		"summaries:\n  golyze.yaml:\n    rules:\n      l/c: errors\n":                        "errors",
		"summaries:\n  golyze.yaml:\n    rule: {}\n":                                         "rule",
		"config:\n  \"golyze.yaml:l/c\": error\n":                                            "want off, shadow, warning",
		"config:\n  \"golyze.yaml:l/c\": 1\n":                                                "want off, shadow, warning",
		"config:\n  \"golyze.yaml:l/c\": warn\n":                                             "did you mean warning?",
		"config:\n  \"golyze.yaml:ignores a\": off\n":                                        "want ignored",
		"config:\n  golyze.yaml: off\n":                                                      "want removed",
		"config:\n  \".:A:l/c\": off\n":                                                      "no entry of a configuration",
		"config:\n  \"golyze.yaml:l/c\": off\n  \"golyze.yaml:l/c\": warning\n":              "already",
		"summaries:\n  golyze.yaml: {}\nsummaries:\n  golyze.yaml:\n    ignores: [\"**\"]\n": "already",
	} {
		root := tree(t, map[string]string{"approvals/1.yaml": text})
		if _, err := Load(root); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "1.yaml") {
			t.Errorf("%s: error %v, want one with %q", text, err, want)
		}
	}
	for name, text := range map[string]string{
		"config/summary.yaml":    "violations:\n  \".:A:l/c\": 1\n",
		"baseline/snapshot.yaml": "summaries:\n  golyze.yaml: {}\n",
	} {
		if _, err := Load(tree(t, map[string]string{name: text})); err == nil {
			t.Errorf("%s: no error for a section of another file", name)
		}
	}
	// Only the approvals and the summary are the record.
	r := loadRecord(t, tree(t, map[string]string{"config/other.yaml": "summaries:\n  golyze.yaml: {}\n", "feedback/1.yaml": "summaries:\n  golyze.yaml: {}\n"}))
	if !r.Empty() || len(r.Summarized()) != 0 {
		t.Errorf("the record has %v", r.Summarized())
	}
}

const strict = "summaries:\n  golyze.yaml:\n    rules:\n      l/a: error\n      l/b: error\n"

// configured is a configuration in golyze.yaml with these rules.
func configured(rules map[string]config.Level) *config.Config {
	c := &config.Config{Rules: map[string]config.Rule{}}
	for id, l := range rules {
		c.Rules[id] = config.Rule{Level: l}
	}
	return c
}

func every(string) bool { return true }

func entriesOfChanges(changes []ConfigChange) []string {
	var out []string
	for _, c := range changes {
		out = append(out, c.Entry)
	}
	return out
}

func TestCompactConfigurations(t *testing.T) {
	none := func(Entry, bool) bool { return false }
	for _, tc := range []struct {
		name  string
		files map[string]string
		now   *config.Config
		// summary is what the summary has then, without its comment, "" for no
		// file, and left the changes that nobody approved.
		summary string
		left    []string
	}{
		{"nothing recorded", map[string]string{"approvals/1.yaml": "violations:\n  \".:A:l/a\": 1\n"}, configured(map[string]config.Level{"l/a": config.Error}), "", nil},
		{"an approval of no summary", map[string]string{"approvals/1.yaml": "config:\n  \"golyze.yaml:l/a\": off\n"}, configured(map[string]config.Level{"l/b": config.Error}), "", nil},
		{"the first", map[string]string{"approvals/1.yaml": strict}, configured(map[string]config.Level{"l/a": config.Error, "l/b": config.Error}), strict, nil},
		{
			"stricter", map[string]string{"config/summary.yaml": strict}, configured(map[string]config.Level{"l/a": config.Error, "l/b": config.Error, "l/c": config.Warning}),
			strict + "      l/c: warning\n", nil,
		},
		{"weaker", map[string]string{"config/summary.yaml": strict}, configured(map[string]config.Level{"l/a": config.Error}), strict, []string{"golyze.yaml:l/b"}},
		{
			"weaker and approved", map[string]string{"config/summary.yaml": strict, "approvals/1.yaml": "config:\n  \"golyze.yaml:l/b\": warning\n"}, configured(map[string]config.Level{"l/a": config.Error, "l/b": config.Warning}),
			strings.Replace(strict, "l/b: error", "l/b: warning", 1), nil,
		},
		{
			"approved, but strict again", map[string]string{"config/summary.yaml": strict, "approvals/1.yaml": "config:\n  \"golyze.yaml:l/b\": off\n"}, configured(map[string]config.Level{"l/a": config.Error, "l/b": config.Error}),
			strict, nil,
		},
		{"gone", map[string]string{"config/summary.yaml": strict}, nil, strict, []string{"golyze.yaml"}},
		{
			"gone with an approval of a level", map[string]string{"config/summary.yaml": strict, "approvals/1.yaml": "config:\n  \"golyze.yaml:l/b\": warning\n"}, nil,
			"config:\n  \"golyze.yaml:l/b\": \"warning\"\n" + strict, []string{"golyze.yaml"},
		},
		{"gone and approved", map[string]string{"config/summary.yaml": strict, "approvals/1.yaml": "config:\n  golyze.yaml: removed\n"}, nil, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, tc.files)
			c, err := loadRecord(t, root).Compact(Counts{}, none, Configs{Read: readsOnly(tc.now), Known: every}, noRules)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Write(); err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimPrefix(committed(t, root)["config/summary.yaml"], summaryComment); got != tc.summary {
				t.Errorf("the summary is\n%swant\n%s", got, tc.summary)
			}
			if left := entriesOfChanges(c.Weaker); !slices.Equal(left, tc.left) {
				t.Errorf("left %q, want %q", left, tc.left)
			}
			for name := range committed(t, root) {
				if strings.HasPrefix(name, "approvals/") && name != "approvals/README.md" {
					t.Errorf("%s is left", name)
				}
			}
			once := committed(t, root)
			again, err := loadRecord(t, root).Compact(Counts{}, none, Configs{Read: readsOnly(tc.now), Known: every}, noRules)
			if err != nil {
				t.Fatal(err)
			}
			if err := again.Write(); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(once, committed(t, root)) || again.Changes() {
				t.Errorf("again: files %v, want %v", committed(t, root), once)
			}
		})
	}
}

func TestApproveConfig(t *testing.T) {
	root := tree(t, map[string]string{"config/summary.yaml": strict})
	weak := configured(map[string]config.Level{"l/a": config.Error})
	changes := func(file string, now *config.Config) []ConfigChange {
		return loadRecord(t, root).ConfigChanges(file, now, every)
	}
	for _, tc := range []struct {
		file string
		now  *config.Config
	}{{"golyze.yaml", weak}, {"sub/golyze.yaml", weak}, {"golyze.yaml", nil}} {
		found := changes(tc.file, tc.now)
		if len(found) != 1 {
			t.Fatalf("%s: %q", tc.file, entriesOfChanges(found))
		}
		if _, err := ApproveConfig(root, found[0], nil, tc.file+":1", "because: \"it\" is\nso"); err != nil {
			t.Fatal(err)
		}
		if left := changes(tc.file, tc.now); len(left) != 0 {
			t.Errorf("%s: approved, but left %q", tc.file, entriesOfChanges(left))
		}
	}
	if got := loadRecord(t, root).LevelOf("golyze.yaml", "l/b"); got != config.Off {
		t.Errorf("l/b is at %s in the record", got)
	}
}

func TestMoveKeepsConfigurations(t *testing.T) {
	root := tree(t, map[string]string{"config/summary.yaml": strict, "baseline/a/snapshot.yaml": "violations:\n  \"a:F:l/c\": 1\n"})
	if err := os.Mkdir(filepath.Join(root, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b", "b.go"), []byte("package b\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadRecord(t, root).Move(entryOf(t, "a:F:l/c"), entryOf(t, "b:F:l/c")); err != nil {
		t.Fatal(err)
	}
	if r := loadRecord(t, root); committed(t, root)["config/summary.yaml"] != strict || !slices.Equal(r.Summarized(), []string{"golyze.yaml"}) {
		t.Errorf("the record has %q", r.Summarized())
	}
}

func TestSummaryIsNoLink(t *testing.T) {
	root := tree(t, map[string]string{"config/x": strict})
	if err := os.Symlink("x", filepath.Join(root, dirName, configDir, summaryName)); err != nil {
		t.Skip(err)
	}
	if _, err := Load(root); err == nil {
		t.Error("no error for a summary that is a link")
	}
}
