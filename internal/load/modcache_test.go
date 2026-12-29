package load

import (
	"path/filepath"
	"testing"
)

func TestModCacheHolds(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "example.com", "lib@v0.1.0")
	for _, tc := range []struct {
		env, path string
		want      bool
	}{
		{dir, in, true},
		{dir + string(filepath.Separator), in, true},
		{dir, dir, false},
		{dir, dir + "2", false},
		{"", in, false},
	} {
		if got := ModCacheOf(map[string]string{"GOMODCACHE": tc.env}).Holds(tc.path); got != tc.want {
			t.Errorf("%q holds %q: %v", tc.env, tc.path, got)
		}
	}
}
