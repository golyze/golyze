package load

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsFor(t *testing.T) {
	const code = "package p\n\nfunc F() {}\n"
	const usesC = "package p\n\nimport \"C\"\n"
	for _, tc := range []struct {
		name    string
		env     string // beside GOOS=linux, GOARCH=amd64 and CGO_ENABLED=1
		tags    []string
		files   []string // each a name and its text
		want    string
		setTags string // of GOFLAGS
	}{
		{name: "every build", files: []string{"x.go", code}},
		{name: "a system", files: []string{"x_linux.go", code}, want: "GOOS=linux"},
		{name: "several systems", files: []string{"x.go", "//go:build !windows\n\n" + code}, want: "GOOS=linux"},
		{name: "a system in the older form", files: []string{"x.go", "// +build linux\n\n" + code}, want: "GOOS=linux"},
		{name: "an architecture", files: []string{"x_amd64.go", code}, want: "GOARCH=amd64"},
		{name: "assembly", files: []string{"x_amd64.s", "TEXT ·F(SB), $0\n\tRET\n"}, want: "GOARCH=amd64"},
		{name: "both", files: []string{"x_linux_amd64.go", code}, want: "GOOS=linux GOARCH=amd64"},
		{name: "one of two", files: []string{"x.go", "//go:build linux || amd64\n\n" + code}, want: "GOOS=linux"},
		{name: "both in two files", files: []string{"x_linux.go", code, "y_amd64.go", code}, want: "GOOS=linux GOARCH=amd64"},
		{name: "cgo", files: []string{"x.go", usesC}},
		{name: "cgo on a system", files: []string{"x_linux.go", usesC}, want: "GOOS=linux CGO_ENABLED=1"},
		{name: "cgo in another file", files: []string{"x_linux.go", code, "y.go", "//go:build cgo\n\n" + code}, want: "GOOS=linux CGO_ENABLED=1"},
		{name: "no cgo", env: "CGO_ENABLED=0", files: []string{"x.go", "//go:build !cgo\n\n" + code}, want: "CGO_ENABLED=0"},
		{name: "a file without use of cgo", env: "CGO_ENABLED=0", files: []string{"x.go", code}},
		{name: "a tag", env: "GOFLAGS=-tags=a,b", files: []string{"x.go", "//go:build a\n\n" + code}, setTags: "a,b"},
		{name: "a tag and a system", env: "GOFLAGS=-tags=a", files: []string{"x_linux.go", "//go:build a\n\n" + code}, want: "GOOS=linux", setTags: "a"},
		{name: "a tag for other files", env: "GOFLAGS=-tags=a", files: []string{"x.go", code}},
		// It takes the place of those of a configuration.
		{name: "no tags in GOFLAGS", env: "GOFLAGS=-tags=", files: []string{"x.go", "//go:build !a\n\n" + code}, setTags: "none"},
		{name: "a tag of the configuration", tags: []string{"a"}, files: []string{"x.go", "//go:build a\n\n" + code}},
		{name: "a tag that is not set", files: []string{"x.go", "//go:build !a\n\n" + code}},
		{name: "a file of no build", files: []string{"go.mod", "module m\n", "x_windows.go", code}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, value := range map[string]string{"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "1", "GOFLAGS": ""} {
				t.Setenv(name, value)
			}
			if name, value, ok := strings.Cut(tc.env, "="); ok {
				t.Setenv(name, value)
			}
			dir := t.TempDir()
			var files []string
			for i := 0; i < len(tc.files); i += 2 {
				file := filepath.Join(dir, tc.files[i])
				if err := os.WriteFile(file, []byte(tc.files[i+1]), 0o644); err != nil {
					t.Fatal(err)
				}
				files = append(files, file)
			}
			env, tags := SettingsFor(tc.tags, files)
			set := strings.Join(tags, ",")
			if tags != nil && set == "" {
				set = "none"
			}
			if got := strings.Join(env, " "); got != tc.want || set != tc.setTags {
				t.Errorf("%q and the tags %q, want %q and %q", got, set, tc.want, tc.setTags)
			}
		})
	}
}
