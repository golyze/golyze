package load

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOtherBuilds(t *testing.T) {
	for name, value := range map[string]string{"GOOS": "darwin", "GOARCH": "arm64", "CGO_ENABLED": "1", "GOFLAGS": ""} {
		t.Setenv(name, value)
	}
	const code = "package p\n\nfunc F() {}\n"
	const asm = "#include \"textflag.h\"\n\n// F is empty.\nTEXT ·F(SB), NOSPLIT, $0-0\n\tRET\n"
	for _, tc := range []struct{ name, text, want string }{
		{"x_linux.go", code, "GOOS=linux"},
		{"x_unix.go", "//go:build !unix\n\n" + code, "GOOS=windows"},
		{"x_linux_amd64.go", code, "GOOS=linux GOARCH=amd64"},
		{"x_amd64.go", code, "GOARCH=amd64"},
		{"x_aix.go", code, "GOOS=aix GOARCH=ppc64"},
		{"x_js.go", code, "GOOS=js GOARCH=wasm"},
		{"nocgo.go", "//go:build !cgo\n\n" + code, "CGO_ENABLED=0"},
		{"cgo_linux.go", "//go:build cgo\n\n" + code, "GOOS=linux CGO_ENABLED=1"},
		{"tagged.go", "//go:build a && b\n\n" + code, "tags a,b"},
		{"either.go", "//go:build linux || a\n\n" + code, "tags a"},
		{"both.go", "//go:build linux && a\n\n" + code, "GOOS=linux tags a"},
		{"old.go", "// +build linux\n\n" + code, "GOOS=linux"},
		// No build has these, or nothing is in them.
		{"script.go", "//go:build ignore\n\n" + code, ""},
		{"go120.go", "//go:build !go1.21\n\n" + code, ""},
		{"tools.go", "//go:build tools\n\npackage p\n\nimport _ \"fmt\"\n", ""},
		{"doc_linux.go", "// Package p is empty.\npackage p\n", ""},

		// The directory has all_linux.go and tag.go besides.
		{"x_amd64.s", asm, "GOOS=linux GOARCH=amd64"},
		{"x.s", asm, "tags a"},
		{"x_s390x.s", asm, "GOOS=linux GOARCH=s390x"},
		{"x_windows.s", asm, "GOOS=windows tags a"},
		{"tagged.s", "// F is one.\n\n//go:build b\n\n" + asm, "tags b,a"},
		{"old.s", "// +build amd64\n\n" + asm, "GOOS=linux GOARCH=amd64"},
		{"x_sparc64.s", asm, ""},
		{"script.s", "//go:build ignore\n\n" + asm, ""},
		{"empty_amd64.s", "// So that a function can have no body. TEXT is none.\n#include \"textflag.h\"\n", ""},
	} {
		dir := t.TempDir()
		file := filepath.Join(dir, tc.name)
		files := map[string]string{file: tc.text}
		if strings.HasSuffix(tc.name, ".s") {
			files[filepath.Join(dir, "all_linux.go")] = code
			files[filepath.Join(dir, "tag.go")] = "//go:build a && !linux\n\n" + code
		}
		for name, text := range files {
			if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		got := ""
		for _, b := range OtherBuilds(nil, []string{file, filepath.Join(t.TempDir(), "gone.go")}) {
			got = strings.Join(b.Env, " ")
			if len(b.Tags) > 0 {
				got = strings.TrimSpace(got + " tags " + strings.Join(b.Tags, ","))
			}
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
