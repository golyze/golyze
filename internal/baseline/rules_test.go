package baseline

import (
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// noRules is for a repository without rules of its own.
var noRules = Rules{Parts: func(*config.Config) []RulePart { return nil }, Beside: func(*config.Config) []string { return nil }}

const (
	hashA = "aaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbb"
	hashC = "cccccccccccccccc"
)

func TestParseRuleKey(t *testing.T) {
	for key, want := range map[string]struct {
		key RuleKey
		ok  bool
	}{
		"local/no-exit":                       {RuleKey{Name: "no-exit"}, true},
		"local/*.go":                          {RuleKey{}, true},
		"golyze.yaml:local/no-exit premise":   {RuleKey{Name: "no-exit", File: "golyze.yaml"}, true},
		"local/no-exit style":                 {RuleKey{Name: "no-exit", Style: true}, true},
		"golyze.yaml:local/no-exit style":     {RuleKey{Name: "no-exit", File: "golyze.yaml", Style: true}, true},
		"golyze.yaml:local/x premise style":   {},
		"local/*.go style":                    {},
		"a/golyze.yaml:local/x style":         {},
		"errcheck/x style":                    {},
		"local/golyze.yaml":                   {},
		"local/":                              {},
		"local/a b":                           {},
		"local/a/b":                           {},
		"local/**":                            {},
		"local/*.go premise":                  {},
		"golyze.yaml:local/no-exit":           {},
		"golyze.yaml:local/x in *.go premise": {},
		"golyze.yaml:errcheck/x premise":      {},
		"a/golyze.yaml:local/x premise":       {},
		"../golyze.yaml:local/x premise":      {},
		"errcheck/unchecked-error":            {},
		"local:F:local/no-exit":               {},
	} {
		if got, ok := ParseRuleKey(key); ok != want.ok || ok && got != want.key {
			t.Errorf("%q: %+v, %v, want %+v, %v", key, got, ok, want.key, want.ok)
		}
	}
}

// The rule of what needs an approval, for one part of a rule that a configuration
// has at warning or error.
func TestJudge(t *testing.T) {
	const required, shadow = "summaries:\n  golyze.yaml:\n    rules:\n      local/r: warning\n", "summaries:\n  golyze.yaml:\n    rules:\n      local/r: shadow\n"
	rules := func(hash string) string { return "rules:\n  \"local/r\": \"" + hash + "\"\n" }
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  Verdict
	}{
		{"no record has the rule", map[string]string{"config/summary.yaml": strict}, Added},
		{"it was shadow", map[string]string{"config/summary.yaml": shadow}, Added},
		{"it was required, and no hash is there", map[string]string{"config/summary.yaml": required}, Unknown},
		{
			"it was required for some files only",
			map[string]string{"config/summary.yaml": "summaries:\n  golyze.yaml:\n    overrides:\n      - files: [a/**]\n        rules:\n          local/r: error\n"}, Unknown,
		},
		{"as recorded", map[string]string{"config/summary.yaml": required + rules(hashA)}, Accepted},
		{"another hash", map[string]string{"config/summary.yaml": required + rules(hashB)}, Changed},
		{"another hash, and it was shadow", map[string]string{"config/summary.yaml": shadow + rules(hashB)}, Changed},
		{"approved", map[string]string{"config/summary.yaml": required + rules(hashB), "approvals/1.yaml": rules(hashA)}, Accepted},
		{"approved, and changed back", map[string]string{"config/summary.yaml": required + rules(hashA), "approvals/1.yaml": rules(hashB)}, Accepted},
		{"another rule approved", map[string]string{"config/summary.yaml": required, "approvals/1.yaml": "rules:\n  \"local/s\": \"" + hashA + "\"\n"}, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, tc.files)
			r := loadRecord(t, root)
			got, err := RecordsWith(r).Judge(r, "golyze.yaml", []RulePart{{Dir: root, Key: "local/r", Hash: hashA, Rule: "local/r"}})
			if err != nil || len(got) != 1 || got[0].Verdict != tc.want {
				t.Errorf("%v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestWrongRules(t *testing.T) {
	for text, want := range map[string]string{
		"rules:\n  \"errcheck/unchecked-error\": \"" + hashA + "\"\n": "is no rule of this repository",
		"rules:\n  \"local/a\": \"9f2c41d8\"\n":                       "which golyze does not write",
		"rules:\n  \"local/a\": \"AAAAAAAAAAAAAAAA\"\n":               "which golyze does not write",
	} {
		_, err := Load(tree(t, map[string]string{"approvals/1.yaml": text}))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
	if _, err := Load(tree(t, map[string]string{"baseline/a/snapshot.yaml": "rules:\n  \"local/a\": \"" + hashA + "\"\n"})); err == nil {
		t.Error("a snapshot has rules")
	}
}

func TestCompactRules(t *testing.T) {
	const required = "summaries:\n  golyze.yaml:\n    rules:\n      local/r: error\n"
	now := configured(map[string]config.Level{"local/r": config.Error})
	rules := func(hash string) string { return "rules:\n  \"local/r\": \"" + hash + "\"\n" }
	const either = "rules:\n  \"local/r\": [\"" + hashA + "\", \"" + hashB + "\"]\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		hash  string // as it is now
		want  string
		kept  []string
	}{
		{"new", map[string]string{"config/summary.yaml": "summaries:\n  golyze.yaml:\n    rules:\n      local/s: error\n"}, hashA, required + rules(hashA), nil},
		{"approved", map[string]string{"config/summary.yaml": required + rules(hashA), "approvals/1.yaml": rules(hashB)}, hashB, required + rules(hashB), nil},
		{"approved, and changed back", map[string]string{"config/summary.yaml": required + rules(hashA), "approvals/1.yaml": rules(hashB)}, hashA, required + rules(hashA), nil},
		{"changed", map[string]string{"config/summary.yaml": required + rules(hashA)}, hashB, required + rules(hashA), []string{"local/r"}},
		{"approved, and changed again", map[string]string{"config/summary.yaml": required + rules(hashA), "approvals/1.yaml": rules(hashB)}, hashC, required + either, []string{"local/r"}},
		{"one of two that were approved", map[string]string{"config/summary.yaml": required + either}, hashB, required + rules(hashB), nil},
		{"never recorded", map[string]string{"config/summary.yaml": required}, hashA, required, []string{"local/r"}},
		{"gone", map[string]string{"config/summary.yaml": required + rules(hashA)}, "", required + rules(hashA), []string{"local/r"}},
		{"no record of a configuration", map[string]string{"approvals/1.yaml": rules(hashA)}, hashA, rules(hashA), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, tc.files)
			c, err := loadRecord(t, root).Compact(Counts{}, func(Entry, bool) bool { return false }, Configs{Read: readsOnly(now), Known: every}, Rules{
				Beside: func(*config.Config) []string { return nil },
				Parts: func(*config.Config) []RulePart {
					return []RulePart{{Dir: root, Key: "local/r", Hash: tc.hash, Rule: "local/r"}}
				},
				Now: func(string, string) (string, error) { return tc.hash, nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Write(); err != nil {
				t.Fatal(err)
			}
			got := strings.TrimPrefix(committed(t, root)["config/summary.yaml"], summaryComment)
			if tc.name == "new" {
				got = strings.Replace(got, "      local/s: error\n", "", 1)
			}
			if got != tc.want {
				t.Errorf("the summary is\n%swant\n%s", got, tc.want)
			}
			var kept []string
			for _, p := range c.Rules {
				kept = append(kept, p.Key)
			}
			if !slices.Equal(kept, tc.kept) {
				t.Errorf("kept %q, want %q", kept, tc.kept)
			}
		})
	}
}
