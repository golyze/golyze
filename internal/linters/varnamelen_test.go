package linters

import (
	"maps"
	"testing"
)

func TestMigrateVarnamelenLimits(t *testing.T) {
	for name, tc := range map[string]struct{ settings, want map[string]any }{
		"zero distance":    {map[string]any{"max-distance": 0}, map[string]any{}},
		"zero length":      {map[string]any{"min-name-length": 0, "max-distance": 1}, map[string]any{"max-distance": 1}},
		"negative":         {map[string]any{"max-distance": -1, "min-name-length": -1}, map[string]any{}},
		"as written":       {map[string]any{"max-distance": 1, "min-name-length": 2}, map[string]any{"max-distance": 1, "min-name-length": 2}},
		"another setting":  {map[string]any{"max-distance": 0, "check-return": true}, map[string]any{"check-return": true}},
		"without settings": {nil, map[string]any{}},
	} {
		checks, unknown, err := Get("varnamelen").FromGolangci(tc.settings)
		if err != nil || len(unknown) > 0 {
			t.Fatalf("%s: unknown settings %v, error %v", name, unknown, err)
		}
		if got, on := checks["short-variable-name"]; !on || !maps.Equal(got, tc.want) {
			t.Errorf("%s: got the options %v (on: %t), want %v", name, got, on, tc.want)
		}
	}
}
