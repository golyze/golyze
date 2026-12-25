package linters

import "testing"

func TestMigrateGovetNameInBothLists(t *testing.T) {
	both := []any{"shadow", "printf"}
	for name, tc := range map[string]struct {
		settings map[string]any
		on       bool
	}{
		"enable wins":               {map[string]any{"enable": both, "disable": both}, true},
		"with disable-all":          {map[string]any{"disable-all": true, "enable": both, "disable": both}, true},
		"disable wins enable-all":   {map[string]any{"enable-all": true, "enable": both, "disable": both}, false},
		"disable alone, enable-all": {map[string]any{"enable-all": true, "disable": both}, false},
	} {
		// Enough runs to meet both orders of a map, had the lists been in one.
		for range 100 {
			checks, err := Get("govet").Migrate(tc.settings)
			if err != nil {
				t.Fatal(err)
			}
			_, shadow := checks["shadow"]
			_, printf := checks["printf"]
			if shadow != tc.on || printf != tc.on {
				t.Fatalf("%s: shadow on %t, printf on %t, want both %t", name, shadow, printf, tc.on)
			}
		}
	}
}
