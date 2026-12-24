package linters

import (
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/mgechev/revive/lint"
)

// What a rule says about a wrong argument in golyze.yaml has no Go type.
func TestReviveArgumentErrorsHaveNoGoTypes(t *testing.T) {
	// The messages also quote the argument, as in "got map[max:1]".
	goType := regexp.MustCompile(`(got |of type |\()<nil>|map\[(string\]|interface)|\[\](interface|string)|int64|float64|uinteger|time\.Time`)
	values := []any{nil, int64(1), 1.5, true, "x", []any{int64(1)}, map[string]any{"a": int64(1)},
		// What YAML gives for keys that are no strings, a date and a number
		// beyond int64.
		map[any]any{1: "a"}, time.Time{}, uint64(1 << 63)}
	var args [][]any
	for _, v := range values {
		args = append(args, []any{v})
		// The keys that rules check the values of.
		for _, k := range []string{"allowRegex", "allowStrs", "ignoreFuncs", "max", "maxLitCount", "skipCommentsLines", "skipConventionNameCheck", "userDefinedBadNames"} {
			args = append(args, []any{map[string]any{k: v}})
		}
	}
	all := All()
	revive := all[slices.IndexFunc(all, func(l *Linter) bool { return l.Name == "revive" })]
	t.Cleanup(revive.Forget)
	failed := 0
	for _, c := range revive.Checks {
		if slices.Contains(reviveDirectives, c.Name) {
			continue
		}
		for _, a := range args {
			revive.Forget()
			_, err := reviveRules(&lint.Config{Rules: lint.RulesConfig{c.Name: {Arguments: a}}}, []string{c.Name})
			if err == nil {
				continue
			}
			failed++
			if goType.MatchString(err.Error()) {
				t.Errorf("%s: %v", c.Name, err)
			}
		}
	}
	if failed == 0 {
		t.Error("no rule rejected an argument")
	}
}

// What golyze.yaml says is quoted as written.
func TestReviveWordsKeepsValues(t *testing.T) {
	const msg = `invalid argument "int64" for rule enforce-switch-style`
	if got := reviveWords(msg); got != msg {
		t.Errorf("got %s", got)
	}
}
