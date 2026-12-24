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
