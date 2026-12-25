package linters

import (
	"slices"
	"strings"
	"testing"

	gocriticlinter "github.com/go-critic/go-critic/linter"
)

// golyze rule demote approves the lower level of these by itself, so a rule about
// correctness or security has no place among them.
func TestStyleRules(t *testing.T) {
	listed := func(id string) bool {
		linter, check, _ := strings.Cut(id, "/")
		return slices.Contains(styleRules[linter], check)
	}
	for linter, checks := range styleRules {
		for i, check := range checks {
			id := linter + "/" + check
			if c, err := Lookup(id); err != nil || !c.Style {
				t.Errorf("%s is listed, but no rule is marked: %v", id, err)
			}
			if slices.Contains(checks[:i], check) {
				t.Errorf("%s is listed twice", id)
			}
		}
	}
	tags := map[string][]string{}
	for _, info := range gocriticlinter.GetCheckersInfo() {
		tags[info.Name] = info.Tags
	}
	for _, e := range embeddedGocritic {
		tags[e.name] = strings.Fields(e.tags)
	}
	for _, l := range All() {
		for _, c := range l.Checks {
			id := c.ID()
			if c.Style != listed(id) {
				t.Errorf("%s: marked %v, listed %v", id, c.Style, listed(id))
			}
			never := false
			switch l.Name {
			case "gosec", "govet", "errcheck", "golyze", "modernize", "perfsprint", "testifylint":
				never = true
			case "staticcheck":
				never = strings.HasPrefix(c.Name, "SA") || strings.HasPrefix(c.Name, "QF")
			case "gocritic":
				never = !slices.Contains(tags[c.Name], gocriticlinter.StyleTag)
			}
			if c.Style && never {
				t.Errorf("%s is marked", id)
			}
		}
	}
	// Each can point at a bug or a leak, runs rules of the user, or guards suppressions.
	for _, id := range []string{
		"staticcheck/S1040", "staticcheck/ST1018", "embeddedstructfieldcheck/forbid-mutex", "gocritic/builtinShadow", "gocritic/importShadow",
		"gocritic/exposedSyncMutex", "gocritic/deferUnlambda", "gocritic/preferFilepathJoin", "gocritic/regexpMust", "gocritic/ruleguard",
		"gocritic/timeExprSimplify", "gocritic/whyNoLint", "gocritic/wrapperFunc", "godox/todo-comment", "revive/epoch-naming", "sloglint/slog-style",
	} {
		if c, err := Lookup(id); err != nil || c.Style {
			t.Errorf("%s: marked, or %v", id, err)
		}
	}
}
