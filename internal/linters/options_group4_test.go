package linters

import "testing"

func TestGroup4Configure(t *testing.T) {
	ok := map[string]map[string]map[string]any{
		"bodyclose":    {"unclosed-body": {"check-consumption": true}},
		"errchkjson":   {"unchecked-json-error": {"check-error-free-encoding": true, "report-no-exported": true}},
		"nilnil":       {"nil-nil-return": {"only-two": false, "detect-opposite": true, "checked-types": []any{"ptr"}}},
		"makezero":     {"non-zero-length-append": {"always": true}},
		"rowserrcheck": {"unchecked-rows-err": {"packages": []any{"github.com/jmoiron/sqlx"}}},
		"wrapcheck":    {"unwrapped-error": {"report-internal-errors": true, "ignore-sigs": []any{".Errorf("}}},
		"errorlint": {
			"errorf":     {"errorf-multi": false},
			"comparison": {"allowed-errors": []any{map[string]any{"err": "io.EOF", "fun": "os.Open"}}},
		},
	}
	for name, opts := range ok {
		if err := configure(t, Get(name), opts); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]map[string]map[string]any{
		"bodyclose": {"unclosed-body": {"nope": true}},
		"errorlint": {"errorf": {"allowed-errors": []any{}}},
		"nilnil":    {"nil-nil-return": {"only-two": "yes"}},
	}
	for name, opts := range bad {
		if err := configure(t, Get(name), opts); err == nil {
			t.Errorf("%s: want an error for %v", name, opts)
		}
	}
}
