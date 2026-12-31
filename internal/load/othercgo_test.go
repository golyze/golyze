package load

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Whoever runs golyze again with the settings has to get the file.
func TestOtherBuildsNameSettingsThatHaveTheFile(t *testing.T) {
	const code, usingC = "package p\n\nfunc F() {}\n", "package p\n\nimport \"C\"\n\nfunc F() {}\n"
	for _, tc := range []struct{ env, name, text, want string }{
		{"", "c_aix.go", usingC, "GOOS=aix GOARCH=ppc64 CGO_ENABLED=1"},
		{"", "tagged.go", "//go:build a\n\n" + usingC, "tags a"},
		{"", "both.go", "//go:build windows && a\n\n" + usingC, "GOOS=windows CGO_ENABLED=1 tags a"},
		{"", "nocgo.go", "//go:build windows && !cgo\n\n" + code, "GOOS=windows CGO_ENABLED=0"},
		{"CGO_ENABLED=0", "c.go", usingC, "CGO_ENABLED=1"},
		{"CGO_ENABLED=0", "tagged.go", "//go:build a\n\n" + usingC, "CGO_ENABLED=1 tags a"},
		// The run had a setting that whoever goes by the line may leave out.
		{"GOOS=windows CGO_ENABLED=0", "c_windows.go", usingC, "GOOS=windows CGO_ENABLED=1"},
		{"GOOS=windows CGO_ENABLED=0", "c.go", usingC, "CGO_ENABLED=1"},
		{"GOFLAGS=-tags=a", "x.go", "//go:build windows && a\n\n" + code, "GOOS=windows tags a"},
		{"GOFLAGS=-tags=a", "x_windows.go", code, "GOOS=windows"},
	} {
		t.Run(tc.env+" "+tc.name, func(t *testing.T) {
			goarch := runtime.GOARCH
			if strings.Contains(tc.want, "GOARCH=") {
				goarch = "arm64" // which aix does not have
			}
			for name, value := range map[string]string{"GOOS": runtime.GOOS, "GOARCH": goarch, "CGO_ENABLED": "1", "GOFLAGS": ""} {
				t.Setenv(name, value)
			}
			for setting := range strings.FieldsSeq(tc.env) {
				name, value, _ := strings.Cut(setting, "=")
				t.Setenv(name, value)
			}
			file := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(file, []byte(tc.text), 0o644); err != nil {
				t.Fatal(err)
			}
			builds := OtherBuilds(nil, []string{file})
			if len(builds) != 1 {
				t.Fatalf("%d builds, want 1", len(builds))
			}
			b := builds[0]
			got := strings.Join(b.Env, " ")
			if len(b.Tags) > 0 {
				got = strings.TrimSpace(got + " tags " + strings.Join(b.Tags, ","))
			}
			if got != tc.want {
				t.Errorf("%q, want %q", got, tc.want)
			}
			this := fileContext(ReadGoEnv(Options{}), nil)
			bare := this
			bare.GOOS, bare.GOARCH, bare.CgoEnabled, bare.BuildTags = runtime.GOOS, runtime.GOARCH, true, nil
			if !leavesOut(this, file) || leavesOut(b.on(this), file) || leavesOut(b.on(bare), file) {
				t.Errorf("left out: %t in this build, %t with the settings, %t with them alone", leavesOut(this, file), leavesOut(b.on(this), file), leavesOut(b.on(bare), file))
			}
		})
	}
}

// go has no cgo for another system unless it is set.
func TestBuildsBesideNamesCgo(t *testing.T) {
	for name, value := range map[string]string{"GOOS": runtime.GOOS, "GOARCH": runtime.GOARCH, "CGO_ENABLED": "1", "GOFLAGS": ""} {
		t.Setenv(name, value)
	}
	dir := t.TempDir()
	files := map[string]string{"x_windows.go": "package p\n\nfunc F() {}\n", "x.go": "package p\n", "c.go": "package p\n\nimport \"C\"\n"}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	beside := BuildsBeside(nil, []string{filepath.Join(dir, "x_windows.go")})
	for name, want := range map[string]string{"x.go": "GOOS=windows", "c.go": "GOOS=windows CGO_ENABLED=1"} {
		if b, ok := beside(filepath.Join(dir, name)); !ok || strings.Join(b.Env, " ") != want {
			t.Errorf("%s: %v %v, want %s", name, b.Env, ok, want)
		}
	}
}
