package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/pathname"
)

func TestUserGo(t *testing.T) {
	dir := pathname.Real(t.TempDir())
	// A go command that says it was asked.
	script := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho asked\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go1", "go2"} {
		script(filepath.Join(dir, name, "bin", "go"))
		if err := os.MkdirAll(filepath.Join(dir, name, "pkg", "tool"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script(filepath.Join(dir, "shims", "go"))
	link := func(to, at string) {
		t.Helper()
		_ = os.Remove(filepath.Join(dir, at))
		if err := os.Symlink(filepath.Join(dir, to), filepath.Join(dir, at)); err != nil {
			t.Skip(err)
		}
	}
	link("go1", "current")
	link("go1/bin/go", "go")
	settings := filepath.Join(dir, "settings")
	t.Setenv("GOENV", settings)
	for _, tc := range []struct{ name, path, settings, env, want string }{
		{"its directory", "go1/bin", "", "", "go1"},
		{"another one", "go2/bin", "", "", "go2"},
		{"a link to the directory", "current/bin", "", "", "go1"},
		{"a link to the command", ".", "", "", "go1"},
		{"GOROOT", "go1/bin", "", "GOROOT=" + dir + "/go2/", "go2"},
		{"the Go of the machine", "go1/bin", "GOPROXY=off\n", "GOTOOLCHAIN=local", "go1"},
		{"a wrapper", "shims", "", "", "asked"},
		{"a toolchain", "go1/bin", "", "GOTOOLCHAIN=go1.27.1", "asked"},
		{"a toolchain, also with GOROOT", "go1/bin", "GOTOOLCHAIN=go1.27.1\n", "GOROOT=" + dir + "/go2", "asked"},
	} {
		if err := os.WriteFile(settings, []byte(tc.settings), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", filepath.Join(dir, tc.path)+":/usr/bin:/bin")
		env := []string{"GOROOT=", "GOTOOLCHAIN=", tc.env}
		if got := strings.TrimPrefix(userGo(env), dir+"/"); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	link("go2", "current")
	t.Setenv("GOENV", "off")
	t.Setenv("PATH", filepath.Join(dir, "current", "bin"))
	if got := userGo([]string{"GOROOT=", "GOTOOLCHAIN="}); got != filepath.Join(dir, "go2") {
		t.Errorf("a link that leads to another Go now: %s", got)
	}
}

// What golyze finds without the go command is what that says.
func TestUserGoIsThatOfGo(t *testing.T) {
	for name, value := range map[string]string{"GOENV": "off", "GOROOT": "", "GOTOOLCHAIN": "local"} {
		t.Setenv(name, value)
	}
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := pathname.Real(gorootOf("go")), pathname.Real(strings.TrimSpace(string(out))); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestAnotherGoGetsABinaryOfItsOwn(t *testing.T) {
	mod := t.TempDir()
	if err := os.WriteFile(filepath.Join(mod, "go.mod"), []byte("module example.com/rules\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keys := func(goroot string) []string {
		t.Helper()
		b := &builder{o: Options{CacheDir: t.TempDir(), RuleDirs: []string{mod}, RuleBuild: BuildAuto, Env: append(os.Environ(), "GOTOOLCHAIN=local", "GOROOT="+goroot)}}
		if err := b.identify(); err != nil {
			t.Fatal(err)
		}
		return b.keys
	}
	first, again, other := keys("/go/a"), keys("/go/a"), keys("/go/b")
	for i := range first {
		if first[i] != again[i] || first[i] == other[i] {
			t.Errorf("the keys %s and %s of one Go, and %s of another", first[i], again[i], other[i])
		}
	}
}
