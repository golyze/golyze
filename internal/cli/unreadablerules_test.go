package cli

import (
	"maps"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestUnreadableRuleDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("the mode of a directory keeps nobody out")
	}
	const pattern = "message: Do not call println.\nhint: Use slog.\npattern: println($*_)\n"
	patternRule := map[string]string{".golyze/rules/r.yaml": pattern}
	goRule := map[string]string{".golyze/rules/go.mod": "module example.com/rules\n\ngo 1.27\n", ".golyze/rules/r.go": "package rules\n"}
	for _, tc := range []struct {
		name  string
		rules map[string]string
		dir   string
		mode  os.FileMode
		args  []string
	}{
		{name: "run", rules: patternRule, dir: ".golyze/rules"},
		{name: "run below an unreadable .golyze", rules: patternRule, dir: ".golyze"},
		{name: "run without search permission", rules: patternRule, dir: ".golyze/rules", mode: 0o444},
		{name: "run without read permission", rules: patternRule, dir: ".golyze/rules", mode: 0o111},
		{name: "run with Go rules", rules: goRule, dir: ".golyze/rules"},
		{name: "run with Go rules below an unreadable .golyze", rules: goRule, dir: ".golyze"},
		{name: "run with Go rules without search permission", rules: goRule, dir: ".golyze/rules", mode: 0o444},
		{name: "rule test", rules: patternRule, dir: ".golyze/rules", args: []string{"rule", "test"}},
		{name: "explain", rules: patternRule, dir: ".golyze/rules", args: []string{"explain", "local/r"}},
		{name: "rule new", rules: patternRule, dir: ".golyze/rules", args: []string{"rule", "new", "r"}},
		{name: "rule new without read permission", rules: patternRule, dir: ".golyze/rules", mode: 0o333, args: []string{"rule", "new", "r"}},
		{name: "rule new with Go rules without search permission", rules: goRule, dir: ".golyze/rules", mode: 0o444, args: []string{"rule", "new", "r"}},
		{name: "rule rename", rules: patternRule, dir: ".golyze/rules", args: []string{"rule", "rename", "local/r", "local/s"}},
		{name: "rule rename without read permission", rules: patternRule, dir: ".golyze/rules", mode: 0o111, args: []string{"rule", "rename", "local/r", "local/s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.27\n",
				"a.go":        "package a\n",
				"golyze.yaml": "rules:\n  local/r: error\n",
			}
			maps.Copy(files, tc.rules)
			module(t, files)
			git(t, "init", "-q")
			fi, err := os.Stat(tc.dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(tc.dir, tc.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(tc.dir, fi.Mode()) })
			args := tc.args
			if args == nil {
				args = []string{"run", "./..."}
			}
			code, stdout, stderr := run(args...)
			if code != 2 || !strings.Contains(stderr, ".golyze/rules") || !strings.Contains(stderr, "permission denied") || strings.Contains(stderr, "unknown rule") {
				t.Errorf("exit %d\n%s%s", code, stdout, stderr)
			}
		})
	}
}
