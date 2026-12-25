package linters

import (
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	reviveConfig "github.com/mgechev/revive/config"
	"github.com/mgechev/revive/lint"
)

func TestReviveDefaults(t *testing.T) {
	want := map[string]bool{}
	for _, r := range reviveConfig.DefaultRules() {
		want[r.Name()] = true
	}
	for _, c := range Get("revive").Checks {
		if c.Default != want[c.Name] {
			t.Errorf("revive/%s: Default = %v, want %v", c.Name, c.Default, want[c.Name])
		}
		delete(want, c.Name)
	}
	if len(want) > 0 {
		t.Errorf("default rules without a check: %v", want)
	}
}

func TestReviveOptions(t *testing.T) {
	l := Get("revive")
	err := configure(t, l, map[string]map[string]any{
		"argument-limit": {"arguments": []any{3, map[string]any{"n": 2}}, "confidence": 0.5},
		"exported":       {"exclude": []any{"foo.go"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := reviveOpts["argument-limit"]
	if want := []any{int64(3), map[string]any{"n": int64(2)}}; !reflect.DeepEqual(s.arguments, want) {
		t.Errorf("arguments = %#v, want %#v", s.arguments, want)
	}
	if s.confidence != 0.5 || !reflect.DeepEqual(reviveOpts["exported"].exclude, []string{"foo.go"}) {
		t.Errorf("options not applied: %+v %+v", s, reviveOpts["exported"])
	}
	if err := configure(t, l, map[string]map[string]any{"exported": {"nope": 1}}); err == nil {
		t.Error("unknown option accepted")
	}
	if err := configure(t, l, map[string]map[string]any{"specify-disable-reason": {"arguments": []any{}}}); err == nil {
		t.Error("arguments accepted on a directive")
	}
}

// TestReviveRulesConfigureOnce lints while other packages ask for the same
// rule: a rule configured again in the meantime briefly has its default
// arguments, which -race reports and which let unused-parameter report
// names its allowRegex allows.
func TestReviveRulesConfigureOnce(t *testing.T) {
	l := Get("revive")
	if err := configure(t, l, map[string]map[string]any{
		"unused-parameter": {"arguments": []any{map[string]any{"allowRegex": "^_"}}},
	}); err != nil {
		t.Fatal(err)
	}
	rc := lint.RuleConfig{Arguments: reviveOpts["unused-parameter"].arguments}
	if err := rc.Initialize(); err != nil {
		t.Fatal(err)
	}
	conf := &lint.Config{Rules: lint.RulesConfig{"unused-parameter": rc}}
	reviveConfig.Normalize(conf)
	names := []string{"unused-parameter"}

	src := []byte("package p\n\nfunc f(_m int) {}\n")
	read := func(string) ([]byte, error) { return src, nil }
	var wg sync.WaitGroup
	var failures atomic.Int32
	for range 8 {
		wg.Go(func() {
			for range 50 {
				rules, err := reviveRules(conf, names)
				if err != nil {
					t.Error(err)
					return
				}
				linter := lint.New(read, 0)
				ch, err := linter.Lint([][]string{{"p.go"}}, rules, *conf)
				if err != nil {
					t.Error(err)
					return
				}
				for range ch {
					failures.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if n := failures.Load(); n > 0 {
		t.Errorf("unused-parameter reported _m %d times; allowRegex ^_ allows it", n)
	}
}

// TestReviveMissingBody lints functions that are implemented elsewhere with every
// rule. A panic in revive's goroutines ends the process.
func TestReviveMissingBody(t *testing.T) {
	src := []byte(`package p

type t struct{ n int }

func (x t) a()

func (x t) SetN(n int)

func (x *t) String() string

func f(b bool, s string) (n int, err error)

func TestMain(m int)

func (x t) b() {}
`)
	for _, c := range Get("revive").Checks {
		if slices.Contains(reviveDirectives, c.Name) {
			continue
		}
		conf := &lint.Config{Rules: lint.RulesConfig{c.Name: {}}}
		reviveConfig.Normalize(conf)
		rules, err := reviveRules(conf, []string{c.Name})
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		linter := lint.New(func(string) ([]byte, error) { return src, nil }, 0)
		ch, err := linter.Lint([][]string{{"p.go"}}, rules, *conf)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		var lines []int
		for f := range ch {
			lines = append(lines, f.Position.Start.Line)
		}
		if c.Name == "unused-receiver" && !slices.Equal(lines, []int{15}) {
			t.Errorf("%s: findings in lines %v, want one in line 15", c.Name, lines)
		}
	}
}
