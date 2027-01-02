package worker

import (
	"runtime"
	"strings"

	"github.com/golyze/golyze/internal/load"
)

// goSettings are the settings of the go command by name, as env and the go env -w file
// have them. A default is missing.
type goSettings map[string]string

func settingsOf(env []string) goSettings {
	set := goSettings{}
	file, _ := load.UserSettings("")
	for line := range strings.Lines(file) {
		if name, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "="); ok {
			set[name] = value
		}
	}
	// To go, an empty variable is none.
	for name, value := range variables(env) {
		if value != "" {
			set[name] = value
		}
	}
	return set
}

// variables is env by name. As for a process, the last one of a name counts.
func variables(env []string) map[string]string {
	set := map[string]string{}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		set[name] = value
	}
	return set
}

// buildSettings are the settings that decide what a build on this machine makes of the
// same files. The go line and the directory of the Go have their own parts in the key,
// and golyze sets GOOS, GOARCH, GOFLAGS and GOWORK itself.
var buildSettings = []string{
	// The level of the processor, such as GOAMD64 or GOPPC64 (also for ppc64le).
	"GO" + strings.ToUpper(strings.TrimSuffix(runtime.GOARCH, "le")),
	"GOEXPERIMENT", "GOFIPS140",
	"CGO_ENABLED", "CC", "CXX", "FC", "AR", "PKG_CONFIG", "GO_EXTLINK_ENABLED",
	"CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_FFLAGS", "CGO_LDFLAGS",
}

// ofBuild returns those of buildSettings that are set. It asks no go command, which
// takes half as long as a run without changes. So a default that is written out looks
// like another setting, and contentOf then finds that the binary is the same.
func (s goSettings) ofBuild() map[string]string {
	set := map[string]string{}
	for _, name := range buildSettings {
		if value := s[name]; value != "" {
			set[name] = value
		}
	}
	return set
}
