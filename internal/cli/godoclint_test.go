package cli

import (
	"os"
	"path/filepath"
	"testing"
)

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

// A link that leads nowhere is a file once there is one at its end, which no
// directory of the module shows.
func TestCachedGodoclintFileBehindALink(t *testing.T) {
	module(t, map[string]string{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  godoclint/start-with-name: error\n  errcheck/unchecked-error: error\n",
		"p.go":        "package p\n\nimport \"os\"\n\n// Bad start.\nfunc F() { os.Remove(\"\") }\n",
	})
	outside := t.TempDir()
	target := filepath.Join(outside, "missing", "config.yaml")
	if err := os.Symlink(target, filepath.Join(outside, "link.yaml")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(outside, "link.yaml"), ".godoclint.yaml"); err != nil {
		t.Fatal(err)
	}
	const undocumented, unchecked = "p.go:5:1: godoc should start with symbol name (\"F\") (godoclint/start-with-name)\n", "p.go:6:21: Error return value of `os.Remove` is not checked (errcheck/unchecked-error)\n"
	want := func(what, want string) {
		t.Helper()
		if got := golyze(t, ".", "run", "--format", "text", "./..."); got != want {
			t.Errorf("%s: golyze printed\n%s\nwant\n%s", what, got, want)
		}
	}
	want("without the file", undocumented+unchecked)
	if err := os.Mkdir(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	want("with its directory", undocumented+unchecked)
	if err := os.WriteFile(target, []byte("default: none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want("with the file", unchecked)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	want("without it again", undocumented+unchecked)
}

// The system takes ".." in a link from the directory that the links before it
// lead to, which is not the parent in the path as written.
func TestCachedGodoclintFileBehindALinkBelowALink(t *testing.T) {
	for _, tc := range []struct {
		name, from, to, target string
		links                  map[string]string
	}{
		{name: "the directory of the run", from: "link", to: "../outside.yaml", target: "deep/er/outside.yaml",
			links: map[string]string{"link": "deep/er/real"}},
		{name: "a directory in the target", from: "deep/er/real", to: "sub/../outside.yaml", target: "deep/outside.yaml",
			links: map[string]string{"deep/er/real/sub": "../../else"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module(t, map[string]string{
				"deep/er/real/go.mod":      goMod,
				"deep/er/real/golyze.yaml": "rules:\n  godoclint/start-with-name: error\n  errcheck/unchecked-error: error\n",
				"deep/er/real/p.go":        "package p\n\nimport \"os\"\n\n// Bad start.\nfunc F() { os.Remove(\"\") }\n",
				"deep/else/keep":           "",
			})
			top, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			tc.links["deep/er/real/.godoclint.yaml"] = tc.to
			for name, to := range tc.links {
				if err := os.Symlink(filepath.FromSlash(to), filepath.FromSlash(name)); err != nil {
					t.Skip(err)
				}
			}
			t.Chdir(filepath.Join(top, filepath.FromSlash(tc.from)))
			const undocumented, unchecked = "p.go:5:1: godoc should start with symbol name (\"F\") (godoclint/start-with-name)\n", "p.go:6:21: Error return value of `os.Remove` is not checked (errcheck/unchecked-error)\n"
			want := func(what, want string) {
				t.Helper()
				if got := golyze(t, ".", "run", "--format", "text", "./..."); got != want {
					t.Errorf("%s: golyze printed\n%s\nwant\n%s", what, got, want)
				}
			}
			want("without the file", undocumented+unchecked)
			target := filepath.Join(top, filepath.FromSlash(tc.target))
			if err := os.WriteFile(target, []byte("default: none\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			want("with the file", unchecked)
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			want("without it again", undocumented+unchecked)
		})
	}
}
