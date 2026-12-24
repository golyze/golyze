package cli

import "testing"

// A .godoclint.yaml can be written for another version of godoclint. The rules
// it names that golyze's does not know are left out, and the rest counts.
func TestGodoclintFileWithAnUnknownRule(t *testing.T) {
	module(t, map[string]string{
		"go.mod":          goMod,
		"golyze.yaml":     "extends: [golyze:godoclint]\n",
		".godoclint.yaml": "default: none\nenable: [another-rule, pkg-doc]\n",
		"p.go":            "// Wrong start.\npackage p\n\n// Wrong start, too, but start-with-name is off.\nfunc F() {}\n",
	})
	const want = "p.go:1:1: package godoc should start with \"Package p \" (godoclint/pkg-doc)\n"
	if got := golyze(t, ".", "run", "--no-cache", "--format", "text", "./..."); got != want {
		t.Errorf("golyze printed\n%s\nwant\n%s", got, want)
	}
}

// godoclint reports only below the directory of the run, and uses only the
// files from there.
func TestCachedGodoclintFromAnotherDirectory(t *testing.T) {
	module(t, map[string]string{
		"go.mod":         goMod,
		"golyze.yaml":    "rules:\n  godoclint/start-with-name: error\n  errcheck/unchecked-error: error\n",
		"sub/a.go":       "package sub\n\n// Bad start.\nfunc F() {}\n",
		"other/dir/o.go": "package dir\n\nimport \"os\"\n\n// Bad start.\nfunc F() { os.Remove(\"\") }\n",
	})
	for _, dir := range []string{"other", ".", "sub", "other/dir"} {
		cached := golyze(t, dir, "run", "--format", "text", "example.com/m/...")
		if fresh := golyze(t, dir, "run", "--no-cache", "--format", "text", "example.com/m/..."); cached != fresh {
			t.Errorf("in %s, golyze printed\n%s\nwant\n%s", dir, cached, fresh)
		}
	}
}
