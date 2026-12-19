package linters

import (
	"reflect"
	"testing"

	reviveConfig "github.com/mgechev/revive/config"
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
	err := l.Configure(map[string]map[string]any{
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
	if err := l.Configure(map[string]map[string]any{"exported": {"nope": 1}}); err == nil {
		t.Error("unknown option accepted")
	}
	if err := l.Configure(map[string]map[string]any{"specify-disable-reason": {"arguments": []any{}}}); err == nil {
		t.Error("arguments accepted on a directive")
	}
	*reviveOpts["argument-limit"] = reviveSettings{confidence: reviveConfig.DefaultConfidence}
	*reviveOpts["exported"] = reviveSettings{confidence: reviveConfig.DefaultConfidence}
}
