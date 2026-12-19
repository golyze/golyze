package linters

import "testing"

func TestG2Configure(t *testing.T) {
	cases := []struct {
		id   string
		opts map[string]any
		ok   bool
	}{
		{"gosec/G101", map[string]any{"severity": "high", "confidence": "medium", "config": map[string]any{"global": map[string]any{"nosec": true}, "G101": map[string]any{"pattern": "x"}}}, true},
		{"gosec/G101", map[string]any{"severity": "bogus"}, false},
		{"gosec/G101", map[string]any{"nope": 1}, false},
		{"depguard/import-not-allowed", map[string]any{"rules": map[string]any{"main": map[string]any{
			"list-mode": "lax", "files": []any{"$all"}, "allow": []any{"$gostd"},
			"deny": []any{map[string]any{"pkg": "math/rand", "desc": "use v2"}}}}}, true},
		{"depguard/import-not-allowed", map[string]any{"rules": map[string]any{"main": map[string]any{"bad": 1}}}, false},
		{"gomodguard/blocked-import", map[string]any{
			"allowed": map[string]any{"modules": []any{"a/b"}},
			"blocked": map[string]any{
				"modules":                  []any{map[string]any{"c/d": map[string]any{"recommendations": []any{"e/f"}, "reason": "r"}}},
				"versions":                 []any{map[string]any{"g/h": map[string]any{"version": "< 1.0", "reason": "r"}}},
				"local-replace-directives": true}}, true},
		{"gomoddirectives/go-mod-directive", map[string]any{"replace-local": true, "toolchain-pattern": "go1\\.2.*"}, true},
		{"gomoddirectives/go-mod-directive", map[string]any{"toolchain-pattern": "("}, false},
		{"importas/import-alias", map[string]any{"no-unaliased": true, "alias": []any{map[string]any{"pkg": "k8s.io/api/core/v1", "alias": "corev1"}}}, true},
		{"importas/import-alias", map[string]any{"alias": []any{map[string]any{"pkg": "", "alias": "x"}}}, false},
		{"promlinter/metric-naming", map[string]any{"strict": true, "disabled-linters": []any{"Help"}}, true},
	}
	for _, c := range cases {
		chk, err := Lookup(c.id)
		if err != nil {
			t.Fatal(err)
		}
		err = chk.Linter.Configure(map[string]map[string]any{chk.Name: c.opts})
		if (err == nil) != c.ok {
			t.Errorf("%s %v: err = %v, want ok=%v", c.id, c.opts, err, c.ok)
		}
	}
	// Leave global state as a plain run would find it.
	depguardState.settings = nil
	gomodguardConfig.Allowed.Modules, gomodguardConfig.Blocked.Modules, gomodguardConfig.Blocked.Versions = nil, nil, nil
	gomodguardConfig.Blocked.LocalReplaceDirectives = false
}
