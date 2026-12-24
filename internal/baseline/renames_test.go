package baseline

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/gone"
)

func TestRenames(t *testing.T) {
	r := loadRecord(t, tree(t, map[string]string{
		"baseline/snapshot.yaml":   "violations:\n  \".:A:local/a\": 2\n  \".:A:local/c\": 1\n",
		"baseline/p/snapshot.yaml": "suppressions:\n  \"p:A:local/a\": 1\n",
		"config/summary.yaml":      "config:\n  \"golyze.yaml:local/a in x\": warning\nsummaries:\n  golyze.yaml:\n    rules: {local/a: error}\n    overrides:\n      - files: [y]\n        rules: {local/a: shadow}\nrules:\n  \"local/a\": \"" + hashA + "\"\n  \"golyze.yaml:local/a premise\": \"" + hashB + "\"\n",
		"approvals/1.yaml":         "renames:\n  \"golyze.yaml:local/b\": \"local/c\"\n  \"local/b\": \"local/c\"\n",
		"approvals/2.yaml":         "renames:\n  \"golyze.yaml:local/a\": \"local/b\"\n  \"local/a\": \"local/b\"\n",
		// Another branch renamed it too, and one had recorded more.
		"approvals/3.yaml": "renames:\n  \"golyze.yaml:local/a\": \"local/b\"\n  \"local/a\": \"local/b\"\n",
		"approvals/4.yaml": "violations:\n  \".:B:local/a\": 1\n  \".:A:local/b\": -1\n",
	}))
	if got, want := r.Violations, (map[Entry]int{entryOf(t, ".:A:local/c"): 2, entryOf(t, ".:B:local/c"): 1}); !maps.Equal(got, want) {
		t.Errorf("violations %v, want %v", got, want)
	}
	if got := r.Suppressions[entryOf(t, "p:A:local/c")]; got != 1 || len(r.Suppressions) != 1 {
		t.Errorf("suppressions %v", r.Suppressions)
	}
	if got := r.LevelOf("golyze.yaml", "local/c"); got != config.Error || r.LevelOf("golyze.yaml", "local/a") != config.Off {
		t.Errorf("the level is %v", got)
	}
	if got := r.summaries["golyze.yaml"][0].Overrides[0].Rules; !maps.Equal(got, map[string]config.Level{"local/c": config.Shadow}) {
		t.Errorf("the override has %v", got)
	}
	if level, ok := r.acceptedFor("golyze.yaml")("local/c in x"); !ok || level != config.Warning {
		t.Errorf("accepted %v", r.accepted)
	}
	if !r.AcceptsRule("local/c", hashA) || !r.AcceptsRule("golyze.yaml:local/c premise", hashB) || r.AcceptsRule("local/a", hashA) {
		t.Errorf("the rules are %v", r.rules)
	}
	if got := r.Mentions("local/c"); !slices.Equal(got, []Mention{{}, {File: "golyze.yaml"}, {Dir: "."}, {Dir: "p"}}) {
		t.Errorf("mentions %v", got)
	}
}

func TestScopedRenames(t *testing.T) {
	rs := Renames{"golyze.yaml:local/a": "local/a", "sub/golyze.yaml:local/a": "local/b", "../golyze.yaml:local/x": "local/y", "local/b": "local/c", "ci.yaml:local/a": "local/d"}
	for dir, want := range map[string]string{".": "local/a", "other": "local/a", "sub": "local/c", "sub/deep/er": "local/c", "subs": "local/a", "sub..x": "local/a"} {
		if got := rs.For(dir, "local/a"); got != want {
			t.Errorf("in %s it is %s, want %s", dir, got, want)
		}
	}
	if got := rs.For("a/b", "local/x"); got != "local/y" {
		t.Errorf("above the module it is %s", got)
	}
	for file, want := range map[string]string{"golyze.yaml": "local/a", "sub/golyze.yaml": "local/c", "ci.yaml": "local/d", "gone.yaml": "local/a"} {
		if got := rs.In(file, "local/a"); got != want {
			t.Errorf("in %s it is %s, want %s", file, got, want)
		}
	}
}

// The key of a configuration that is gone cannot make room where the one that applies
// has another rule.
func TestRenamesOfAConfigurationThatIsGone(t *testing.T) {
	for _, tc := range []struct{ gone, mid, want string }{
		{"local/b", "local/b", "local/b"},
		{"local/b", "local/a", ""},
		{"local/a", "local/b", "local/a"},
	} {
		root := tree(t, map[string]string{
			"baseline/mid/third/snapshot.yaml": "violations: {\"mid/third:A:local/a\": 1}\n",
			"approvals/1.yaml":                 "renames: {\"mid/third/golyze.yaml:local/0\": local/1, \"mid/third/golyze.yaml:local/a\": " + tc.gone + ", \"mid/golyze.yaml:local/a\": " + tc.mid + ", local/a: local/b}\n",
		})
		if err := errors.Join(os.Mkdir(filepath.Join(root, "mid"), 0o755), os.WriteFile(filepath.Join(root, "mid", "golyze.yaml"), nil, 0o644)); err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "golyze.yaml is gone, and \"mid/third/golyze.yaml:local/a\" under `renames` in ") {
				t.Errorf("%v: error %v", tc, err)
			}
			continue
		}
		if r := loadRecord(t, root); r.Allowed(entryOf(t, "mid/third:A:"+tc.want)) != 1 {
			t.Errorf("%v: %v", tc, r.Violations)
		}
	}
}

// Each trace that a configuration has of the old ID asks for its key.
func TestUnclearRenames(t *testing.T) {
	for _, text := range []string{
		"summaries: {sub/golyze.yaml: {rules: {local/a: error}}}\n",
		"config: {\"sub/golyze.yaml:local/a\": warning}\n",
		"config: {\"sub/golyze.yaml:local/a in x\": warning}\n",
		"violations: {\"sub/deep:A:local/a\": 1}\n",
		"suppressions: {\"sub:A:local/a\": 1}\n",
	} {
		root := tree(t, map[string]string{"approvals/1.yaml": text, "approvals/2.yaml": "renames: {\"golyze.yaml:local/a\": local/b, local/a: local/b}\n"})
		if err := errors.Join(os.Mkdir(filepath.Join(root, "sub"), 0o755), os.WriteFile(filepath.Join(root, "sub", "golyze.yaml"), nil, 0o644)); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "add \"sub/golyze.yaml:local/a\": \"local/b\" if") {
			t.Errorf("%s: error %v", text, err)
		}
		if _, err := LoadLevels(root); err != nil {
			t.Errorf("%s: for the levels, error %v", text, err)
		}
	}
}

// Only a configuration beside a rule says what its hash is for, golyze.yaml first.
func TestRenamesOfARule(t *testing.T) {
	for _, tc := range []struct {
		rs   Renames
		want string
	}{
		{Renames{"sub/golyze.yaml:local/a": "local/b", "local/a": "local/b"}, "local/a"},
		{Renames{"ci.yaml:local/a": "local/b", "golyze.yaml:local/a": "local/a"}, "local/a"},
		{Renames{"ci.yaml:local/a": "local/b"}, "local/b"},
		{Renames{"golyze.yaml:local/a": "local/b", "golyze.yaml:local/b": "local/c"}, "local/c"},
	} {
		if got := tc.rs.part("local/a"); got != tc.want {
			t.Errorf("%v: %s, want %s", tc.rs, got, tc.want)
		}
	}
}

func TestWrongRenames(t *testing.T) {
	for text, want := range map[string]string{
		"local/a: local/a":                                 "cannot be renamed",
		"local/a: x":                                       "cannot be renamed",
		"x: local/a":                                       "no rule ID to rename",
		"\"/golyze.yaml:local/a\": local/b":                "no rule ID to rename",
		"\":local/a\": local/b":                            "no rule ID to rename",
		"errcheck/unchecked-error: local/a":                "cannot be renamed",
		"local/a: errcheck/unchecked-error":                "cannot be renamed",
		"local/a: \"local/b in x\"":                        "cannot be renamed",
		"local/a: local/b\n  local/b: local/a":             "to another ID and back",
		"golyze.yaml:local/a: local/b\n  local/b: local/a": "to another ID and back",
	} {
		if _, err := Load(tree(t, map[string]string{"approvals/1.yaml": "renames:\n  " + text + "\n"})); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "1.yaml") {
			t.Errorf("%s: error %v, want one with %q", text, err, want)
		}
	}
	if _, err := Load(tree(t, map[string]string{"approvals/1.yaml": "renames: {local/a: local/b}\n", "approvals/2.yaml": "renames: {local/a: local/c}\n"})); err == nil || !strings.Contains(err.Error(), `"local/a" is renamed to both "local/b" and "local/c"`) {
		t.Errorf("two names: error %v", err)
	}
	for _, name := range []string{"baseline/snapshot.yaml", "config/summary.yaml"} {
		if _, err := Load(tree(t, map[string]string{name: "renames: {local/a: local/b}\n"})); err == nil {
			t.Errorf("%s: no error for a section of an approval", name)
		}
	}
}

// The table of golyze says what the built-in rules became, and nothing else does.
func TestRenamesOfBuiltInRules(t *testing.T) {
	was := gone.All
	t.Cleanup(func() { gone.All = was })
	gone.All.Rules = map[string]gone.Fate{
		"errcheck/first": {Now: "errcheck/now"}, "errcheck/second": {Now: "errcheck/now"},
		"errcheck/former": {Instead: "x"}, "errcheck/later": {Instead: "x"},
	}
	for text, ok := range map[string]bool{
		"vet/printf: govet/printf":                 true,
		"errcheck/first: errcheck/second":          true, // which had the ID in between
		"errcheck/former: errcheck/later":          true,
		"errcheck/now: govet/printf":               false,
		"errcheck/now: errcheck/first":             false,
		"errcheck/first: govet/printf":             false,
		"errcheck/former: errcheck/now":            false,
		"errcheck/now: errcheck/former":            false,
		"\"golyze.yaml:vet/printf\": govet/printf": false,
	} {
		if _, err := Load(tree(t, map[string]string{"approvals/1.yaml": "renames:\n  " + text + "\n"})); (err == nil) != ok {
			t.Errorf("%s: error %v", text, err)
		}
	}
	files := map[string]string{
		"baseline/snapshot.yaml": "violations:\n  \".:A:errcheck/first\": 2\n  \".:A:errcheck/second\": 3\n  \".:B:errcheck/first\": 1\n  \".:A:errcheck/former\": 4\nsuppressions:\n  \".:A:errcheck/now\": 1\n  \".:A:errcheck/first\": 1\n",
		"config/summary.yaml":    "config:\n  \"golyze.yaml:errcheck/first\": warning\nsummaries:\n  golyze.yaml:\n    rules: {errcheck/first: warning, errcheck/second: error, errcheck/former: error}\n",
	}
	root := tree(t, files)
	check := func(what string, r *Record) {
		t.Helper()
		if want := (map[Entry]int{entryOf(t, ".:A:errcheck/now"): 3, entryOf(t, ".:B:errcheck/now"): 1, entryOf(t, ".:A:errcheck/former"): 4}); !maps.Equal(r.Violations, want) {
			t.Errorf("%s: violations %v, want %v", what, r.Violations, want)
		}
		if want := (map[Entry]int{entryOf(t, ".:A:errcheck/now"): 1}); !maps.Equal(r.Suppressions, want) {
			t.Errorf("%s: suppressions %v, want %v", what, r.Suppressions, want)
		}
		if got := r.summaries["golyze.yaml"][0].Rules; got["errcheck/now"] != config.Error || len(got) != 2 || r.LevelOf("golyze.yaml", "errcheck/now") != config.Warning {
			t.Errorf("%s: the levels are %v, accepted %v", what, got, r.accepted)
		}
	}
	r := loadRecord(t, root)
	if want := map[string]string{"errcheck/first": "errcheck/now", "errcheck/second": "errcheck/now", "errcheck/former": ""}; !maps.Equal(r.Gone(), want) {
		t.Errorf("gone are %v, want %v", r.Gone(), want)
	}
	path, data, err := r.ApproveRenames(Renames{"errcheck/first": "errcheck/now", "errcheck/second": "errcheck/now"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// So that git keeps one of two branches that both ran golyze migrate.
	if again, _, err := loadRecord(t, root).ApproveRenames(Renames{"errcheck/first": "errcheck/now", "errcheck/second": "errcheck/now"}, nil); err != nil || again != path {
		t.Errorf("the same renames get the files %s and %s, %v", path, again, err)
	}
	r.Upgrade(nil, nil)
	check("upgraded", r)
	files["approvals/"+filepath.Base(path)] = string(data)
	r = loadRecord(t, tree(t, files))
	check("approved", r)
	if want := map[string]string{"errcheck/former": ""}; !maps.Equal(r.Gone(), want) {
		t.Errorf("gone after the approval are %v, want %v", r.Gone(), want)
	}
}

func TestApproveRenames(t *testing.T) {
	root := tree(t, map[string]string{"approvals/1.yaml": "renames: {\"golyze.yaml:local/a\": local/b, local/a: local/b}\n"})
	for _, tc := range []struct {
		renames Renames
		want    string
	}{
		{Renames{"local/a": "local/b"}, ""},
		{Renames{"local/b": "local/c"}, ""},
		{Renames{"local/x": "local/y"}, ""},
		{Renames{"local/b": "local/a"}, "local/a is the old name of local/b: run golyze baseline compact first"},
		{Renames{"local/a": "local/c"}, "local/a is the old name of local/b"},
		{Renames{"local/x": "local/a"}, "local/a is the old name of local/b"},
		{Renames{"local/x": "errcheck/unchecked-error"}, "cannot be renamed"},
		{nil, "nothing to rename"},
	} {
		path, data, err := loadRecord(t, root).ApproveRenames(tc.renames, nil)
		if tc.want != "" {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v: %q, error %v, want one with %q", tc.renames, data, err, tc.want)
			}
			continue
		}
		if err != nil || !strings.HasPrefix(path, root) {
			t.Errorf("%v: %s, %v", tc.renames, path, err)
		}
		if doc, err := parse(data); err != nil || !maps.Equal(doc.Renames, tc.renames) {
			t.Errorf("%v: the file has %v, %v", tc.renames, doc.Renames, err)
		}
	}
	// Nothing new can count for the rule that had the ID.
	if _, err := Approve(root, Counts{Violations: map[Entry]int{entryOf(t, ".:A:local/a"): 1}}, nil, nil); err == nil || !strings.Contains(err.Error(), "local/a is the old name of local/b") {
		t.Errorf("error %v", err)
	}
	if _, err := Approve(root, Counts{}, nil, map[string]string{"local/a": hashA}); err == nil || !strings.Contains(err.Error(), "local/a is the old name of local/b") {
		t.Errorf("error %v", err)
	}
	bare := tree(t, map[string]string{"approvals/1.yaml": "renames: {\"../golyze.yaml:local/a\": local/b, local/a: local/b}\n"})
	if _, err := Approve(bare, Counts{}, nil, map[string]string{"local/a": hashA}); err == nil || !strings.Contains(err.Error(), "local/a is the old name of local/b") {
		t.Errorf("no key beside the rule: error %v", err)
	}
	if _, err := Approve(root, Counts{Violations: map[Entry]int{entryOf(t, ".:A:local/b"): 1}}, nil, nil); err != nil {
		t.Error(err)
	}
}

// A compaction folded a rename in, and another branch brought an approval with the old
// ID: it comes on top, but not on top of an approval for the same with the new one.
func TestUpgradeAfterACompaction(t *testing.T) {
	for _, tc := range []struct {
		approvals map[string]string
		want      int
	}{
		{map[string]string{"approvals/1.yaml": "violations: {\".:A:vet/printf\": 2}\n"}, 3},
		{map[string]string{"approvals/1.yaml": "violations: {\".:A:vet/printf\": 2}\n", "approvals/2.yaml": "violations: {\".:A:govet/printf\": 1}\n"}, 3},
		{map[string]string{"approvals/1.yaml": "violations: {\".:A:vet/printf\": 2, \".:A:vetshadow/printf\": 3}\n"}, 4},
	} {
		files := map[string]string{"baseline/snapshot.yaml": "violations:\n  \".:A:govet/printf\": 1\n"}
		maps.Copy(files, tc.approvals)
		r := loadRecord(t, tree(t, files))
		r.Upgrade(nil, nil)
		if got := r.Violations[entryOf(t, ".:A:govet/printf")]; got != tc.want {
			t.Errorf("%v: %d, want %d", tc.approvals, got, tc.want)
		}
	}
}
