package worker

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// TestBuildSettingsAreInTheKey changes one setting of the go command at a time, in the
// environment and with go env -w.
func TestBuildSettingsAreInTheKey(t *testing.T) {
	mod, file := t.TempDir(), filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(filepath.Join(mod, "go.mod"), []byte("module example.com/rules\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", file)
	keys := func(text string, env ...string) []string {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		b := &builder{o: Options{CacheDir: t.TempDir(), RuleDirs: []string{mod}, RuleBuild: BuildAuto, Env: append([]string{"PATH=" + os.Getenv("PATH"), "GOROOT=/go"}, env...)}}
		if err := b.identify(); err != nil {
			t.Fatal(err)
		}
		return b.keys
	}
	// Both are of the binaries that will do: none of them may be that of another setting.
	differ := func(a, b []string) bool {
		return !slices.ContainsFunc(a, func(key string) bool { return slices.Contains(b, key) })
	}
	plain := keys("")
	for _, name := range buildSettings {
		inEnv, inFile := keys("", name+"=x"), keys(name+"=x\n")
		if !differ(inEnv, plain) {
			t.Errorf("%s in the environment leaves the key as it is", name)
		}
		if !slices.Equal(inFile, inEnv) {
			t.Errorf("%s of go env -w is not the same as in the environment", name)
		}
		if got := keys(name+"=y\n", name+"=x"); !slices.Equal(got, inEnv) {
			t.Errorf("%s of go env -w wins over the environment", name)
		}
		if got := keys(name+"=y\n"+name+"=x\n", name+"="); !slices.Equal(got, inEnv) {
			t.Errorf("%s: an empty variable hides the last line of go env -w", name)
		}
	}
	for name := range otherSettings {
		if name == "GOROOT" || name == "GOTOOLCHAIN" {
			continue // userGo
		}
		if got := keys("", name+"=x"); !slices.Equal(got, plain) {
			t.Errorf("%s changes the key", name)
		}
	}
}

// otherSettings are those of go env that are not in buildSettings, and why.
var otherSettings = func() map[string]string {
	why := map[string]string{}
	for reason, names := range map[string][]string{
		"userGo is in the key":       {"GOROOT", "GOTOOLCHAIN", "GOTOOLDIR", "GOVERSION"},
		"golyze sets it":             {"GOOS", "GOARCH", "GOFLAGS", "GOWORK"},
		"follows from the others":    {"GOEXE", "GOGCCFLAGS", "GOHOSTARCH", "GOHOSTOS", "GOMOD"},
		"only where files are":       {"GOBIN", "GOCACHE", "GOCACHEPROG", "GOENV", "GOMODCACHE", "GOPATH", "GOTMPDIR"},
		"only how modules are had":   {"GOAUTH", "GOINSECURE", "GONOPROXY", "GONOSUMDB", "GOPRIVATE", "GOPROXY", "GOSUMDB", "GOVCS"},
		"not for what go build does": {"GCCGO", "GO111MODULE", "GODEBUG", "GOPACKAGESDRIVER", "GOTELEMETRY", "GOTELEMETRYDIR"},
	} {
		for _, name := range names {
			why[name] = reason
		}
	}
	return why
}()

// TestEverySettingIsKnown fails for a setting that a new Go has.
func TestEverySettingIsKnown(t *testing.T) {
	cmd := exec.Command("go", "env", "-json")
	// That of another processor is not about this machine.
	cmd.Env = append(os.Environ(), "GOOS=", "GOARCH=")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var env map[string]string
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if otherSettings[name] == "" && !slices.Contains(buildSettings, name) {
			t.Errorf("go env has %s: add it to buildSettings when it can change what go build makes of the same files, and to otherSettings when not", name)
		}
	}
}
