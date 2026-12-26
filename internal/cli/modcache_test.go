package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A CI that keeps the module cache with the repository often sets GOPATH alone.
func TestOutcomeLeavesOutTheModuleCache(t *testing.T) {
	const dep = "gopath/pkg/mod/example.com/dep@v1.0.0"
	// A HOME of the test has a build cache of its own by default.
	gocache, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	module(t, map[string]string{
		// Or go starts a process that writes to such a HOME after the test.
		".config/go/telemetry/mode":                     "off",
		"Library/Application Support/go/telemetry/mode": "off",
		"go.mod":        goMod,
		"a.go":          "package m\n",
		dep + "/go.mod": "module example.com/dep\n",
		"sub/go.mod":    "module example.com/sub\n",
		// Where the module cache is without any setting, for a HOME in the module.
		"go/pkg/mod/example.com/dep@v1.0.0/go.mod": "module example.com/dep\n",
	})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	gopath := filepath.Join(top, "gopath")
	modcache := filepath.Join(gopath, "pkg", "mod")
	// What go env -w writes, in a file of the test instead of the user's.
	settings := t.TempDir()
	put(t, map[string]string{
		filepath.Join(settings, "none"):       "",
		filepath.Join(settings, "gopath"):     "GOPATH=" + gopath + "\n",
		filepath.Join(settings, "gomodcache"): "GOMODCACHE=" + modcache + "\n",
	})
	for _, tc := range []struct {
		name, goenv string
		env         map[string]string
		// left are the other modules that the run names.
		left string
	}{
		{"GOMODCACHE", "none", map[string]string{"GOMODCACHE": modcache}, "2 other modules (go/pkg/mod/example.com/dep@v1.0.0, sub)"},
		{"GOPATH", "none", map[string]string{"GOPATH": gopath}, "2 other modules (go/pkg/mod/example.com/dep@v1.0.0, sub)"},
		{"go env -w GOPATH", "gopath", nil, "2 other modules (go/pkg/mod/example.com/dep@v1.0.0, sub)"},
		{"go env -w GOMODCACHE", "gomodcache", nil, "2 other modules (go/pkg/mod/example.com/dep@v1.0.0, sub)"},
		{"HOME alone", "none", map[string]string{"HOME": top}, "2 other modules (" + dep + ", sub)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOCACHE", strings.TrimSpace(string(gocache)))
			t.Setenv("GOENV", filepath.Join(settings, tc.goenv))
			t.Setenv("GOPATH", tc.env["GOPATH"])
			t.Setenv("GOMODCACHE", tc.env["GOMODCACHE"])
			if home := tc.env["HOME"]; home != "" {
				t.Setenv("HOME", home)
			}
			wantOutcome(t, 0, "golyze: pass: 0 findings in 1 package; not linted: "+tc.left)
		})
	}
}
