package linters

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	glconfig "github.com/godoc-lint/godoc-lint/pkg/config"
	"github.com/godoc-lint/godoc-lint/pkg/model"
)

func TestGodoclintUnknownRules(t *testing.T) {
	for _, tc := range []struct{ name, file, without string }{
		{"enabled", "default: none\nenable: [max-len, another-rule]\n", "default: none\nenable: [max-len]\n"},
		{"the only one enabled", "enable: [another-rule]\n", "enable: []\n"},
		{"disabled", "disable: [another-rule, pkg-doc]\n", "disable: [pkg-doc]\n"},
		{"with its options", "enable: [another-rule]\noptions:\n  another-rule/length: 3\n  max-len/length: 5\n", "options:\n  max-len/length: 5\n"},
		{"with paths", "disable: [another-rule]\ninclude: ['^sub/']\nexclude: ['_test\\.go$']\n", "include: ['^sub/']\nexclude: ['_test\\.go$']\n"},
	} {
		// The file can be in the base directory, or below it.
		for _, at := range []string{".", "sub"} {
			t.Run(tc.name+" in "+at, func(t *testing.T) {
				built := func(src string) (string, model.Config) {
					base := t.TempDir()
					dir := filepath.Join(base, "sub", "pkg")
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(base, at, ".godoclint.yaml"), []byte(src), 0o600); err != nil {
						t.Fatal(err)
					}
					conf, err := newGodoclintConfigs(base, &glconfig.PlainConfig{}).GetConfig(dir)
					if err != nil {
						t.Fatal(err)
					}
					return base, conf
				}
				base, got := built(tc.file)
				wantBase, want := built(tc.without)
				for _, rule := range model.AllRules.List() {
					set := model.RuleSet{}.Add(rule)
					if g, w := got.IsAnyRuleApplicable(set), want.IsAnyRuleApplicable(set); g != w {
						t.Errorf("%s is on: %v, want %v", rule, g, w)
					}
				}
				if !reflect.DeepEqual(got.GetRuleOptions(), want.GetRuleOptions()) {
					t.Errorf("options %+v, want %+v", got.GetRuleOptions(), want.GetRuleOptions())
				}
				for _, path := range []string{"a.go", "sub/a.go", "sub/a_test.go", "sub/sub/a.go", "sub/pkg/a.go", "../a.go"} {
					if g, w := got.IsPathApplicable(filepath.Join(base, path)), want.IsPathApplicable(filepath.Join(wantBase, path)); g != w {
						t.Errorf("%s is applicable: %v, want %v", path, g, w)
					}
				}
				for _, p := range [][2]string{{got.GetCWD(), want.GetCWD()}, {got.GetConfigFilePath(), want.GetConfigFilePath()}} {
					if g, w := strings.TrimPrefix(p[0], base), strings.TrimPrefix(p[1], wantBase); g != w {
						t.Errorf("place %s, want %s", g, w)
					}
				}
			})
		}
	}

	// Everything else that is wrong with a file stays an error.
	for _, src := range []string{
		"enable: [another-rule]\ndefault: some\n",
		"enable: [another-rule]\ninclude: ['(']\n",
		"enable: [another-rule]\nversion: '2.0'\n",
		"enable: another-rule: x\n",
	} {
		base := t.TempDir()
		if err := os.WriteFile(filepath.Join(base, ".godoclint.yaml"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		_, want := glconfig.NewConfigBuilder(base).GetConfig(base)
		if _, err := newGodoclintConfigs(base, nil).GetConfig(base); err == nil || err.Error() != want.Error() {
			t.Errorf("%q: error %v, want %v", src, err, want)
		}
	}
}

// Each name is one that upstream reads, and they count in the same order.
func TestGodoclintNames(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "sub")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Backward(godoclintNames) {
		file := filepath.Join(base, name)
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		conf, err := glconfig.NewConfigBuilder(base).GetConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := conf.GetConfigFilePath(); got != file || godoclintFile(base, dir) != file {
			t.Errorf("upstream uses %s and golyze %s, want %s", got, godoclintFile(base, dir), file)
		}
	}
}
