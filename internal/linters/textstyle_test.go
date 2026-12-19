package linters

import "testing"

func TestTextStyleMessagePrefixes(t *testing.T) {
	for _, name := range []string{"godot", "godox", "misspell", "whitespace", "dupword", "nakedret", "nlreturn",
		"wsl", "wsl_v5", "asciicheck", "bidichk", "gocheckcompilerdirectives", "gochecknoinits", "gochecknoglobals",
		"goheader", "dogsled", "decorder"} {
		l := Get(name)
		if l == nil {
			t.Fatalf("%s not registered", name)
		}
		for _, c := range l.Checks {
			if got := c.Text("msg"); got != "msg" {
				t.Errorf("%s: message is %q, want it unprefixed", c.ID(), got)
			}
		}
	}
}

func TestTextStyleOptions(t *testing.T) {
	cases := []struct {
		linter, check string
		opts          map[string]any
		wantErr       bool
	}{
		{"dogsled", "blank-identifiers", map[string]any{"max-blank-identifiers": 3}, false},
		{"dogsled", "blank-identifiers", map[string]any{"nope": 3}, true},
		{"nakedret", "naked-return", map[string]any{"max-func-lines": 5}, false},
		{"nlreturn", "missing-newline", map[string]any{"block-size": 2}, false},
		{"nlreturn", "missing-newline", map[string]any{"block-size": 0}, false},
		{"whitespace", "unnecessary-newline", map[string]any{"multi-if": true}, false},
		{"dupword", "duplicate-word", map[string]any{"keywords": []any{"the"}, "comments-only": true}, false},
		{"bidichk", "bidirectional-unicode", map[string]any{"left-to-right-override": true}, false},
		{"misspell", "misspelling", map[string]any{"locale": "US", "extra-words": []any{map[string]any{"typo": "abc", "correction": "xyz"}}}, false},
		{"wsl_v5", "whitespace", map[string]any{"default": "none", "enable": []any{"if"}}, false},
		{"wsl", "whitespace", map[string]any{"strict-append": false}, false},
		{"decorder", "dec-order", map[string]any{"dec-order": []any{"var", "func"}}, false},
		{"goheader", "header-mismatch", map[string]any{"values": map[string]any{"const": map[string]any{"A": "b"}}}, false},
		{"godot", "comment-period", map[string]any{"scope": "all"}, false},
		{"godox", "todo-comment", map[string]any{"keywords": []any{"NOTE"}}, false},
	}
	for _, tc := range cases {
		err := Get(tc.linter).Configure(map[string]map[string]any{tc.check: tc.opts})
		if (err != nil) != tc.wantErr {
			t.Errorf("%s/%s %v: err = %v", tc.linter, tc.check, tc.opts, err)
		}
	}
	// restore defaults for other tests in the package
	_ = Get("godot").Configure(map[string]map[string]any{"comment-period": {"scope": "declarations"}})
	_ = Get("godox").Configure(map[string]map[string]any{"todo-comment": {"keywords": []any{}}})
}
