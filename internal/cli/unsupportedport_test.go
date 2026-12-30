package cli

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// go list takes any GOOS and GOARCH, so a run for a misspelled one would pass
// without the files of the system that was meant.
func TestUnsupportedPort(t *testing.T) {
	changedRepo(t)
	const file = "lib/s_windows.go"
	put(t, map[string]string{file: relHead + remove("Old", "a")})
	commitAll(t)
	put(t, map[string]string{file: relHead + remove("New", "a")})
	saved := filepath.Join(t.TempDir(), "env")
	put(t, map[string]string{saved: "GOOS=windwos\n"})

	for _, tc := range []struct{ name, goos, goarch, goenv, pair string }{
		{name: "a misspelled system", goos: "windwos", pair: "windwos/" + runtime.GOARCH},
		{name: "a misspelled architecture", goarch: "amd46", pair: runtime.GOOS + "/amd46"},
		{name: "two names that go has, but not together", goos: "windows", goarch: "mips", pair: "windows/mips"},
		{name: "the file of go env -w", goenv: saved, pair: "windwos/" + runtime.GOARCH},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOS", tc.goos)
			t.Setenv("GOARCH", tc.goarch)
			if tc.goenv != "" {
				t.Setenv("GOENV", tc.goenv)
			}
			want := "golyze: unsupported GOOS/GOARCH pair " + tc.pair + "\n"
			for _, command := range []string{"run", "run", "run ./lib", "run " + file, "run --new=HEAD", "baseline", "baseline update"} {
				if code, stdout, stderr := run(strings.Fields(command)...); code != 2 || stdout != "" || !strings.HasPrefix(stderr, want) {
					t.Errorf("golyze %s: exit %d, want 2 and %q\n%s%s", command, code, want, stdout, stderr)
				}
			}
		})
	}

	// Ports that golyze's own lister leaves to go list, one of them only with cgo.
	for _, port := range []string{"ios/arm64", "android/arm64", "js/wasm", "plan9/386", "windows/386"} {
		goos, goarch, _ := strings.Cut(port, "/")
		t.Setenv("GOOS", goos)
		t.Setenv("GOARCH", goarch)
		code, stdout, stderr := run("run", "./lib")
		if found := strings.Contains(stdout, file); code == 2 || found != (goos == "windows") {
			t.Errorf("%s: exit %d, finding in %s: %v\n%s%s", port, code, file, found, stdout, stderr)
		}
	}
}

func TestLSPUnsupportedPort(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": guarded, "a/a.go": "package a\n"})
	t.Setenv("GOOS", "windwos")
	dir := workingDir(t)
	e := startEditor(t, "", true, dir)
	e.opens(filepath.Join(dir, "a", "a.go"), "package a\n")
	e.settle()
	said := slices.Concat(e.messages, e.logged)
	if !slices.ContainsFunc(said, func(m string) bool { return strings.Contains(m, "unsupported GOOS/GOARCH pair windwos/") }) {
		t.Errorf("the editor hears only %q", said)
	}
	e.quit()
}
