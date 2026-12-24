package cli

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const unchecked = "package p\n\nimport \"os\"\n\n// F is.\nfunc F() {\n\tos.Remove(\"x\") //nolint:errcheck\n\tos.Remove(\"y\")\n}\n"

func migratedModule(t *testing.T) {
	t.Helper()
	module(t, map[string]string{
		"go.mod":           goMod,
		"golyze.yaml":      "rules:\n  errcheck/unchecked-error: error\n",
		".golangci.yml":    "version: \"2\"\nlinters:\n  default: none\n  enable: [errcheck]\n",
		"net/n.go":         unchecked,
		"internal/db/d.go": unchecked,
	})
}

// A file that golyze run does not read is all that migrating writes, so what
// golyze run reports stays as it is.
func TestMigrateToAFileThatRunDoesNotRead(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "golyze.yaml")
	for _, tc := range []struct{ name, flag, out string }{
		{"another name", "--output", "new.yaml"},
		{"short flag", "-o", "new.yaml"},
		{"below", "--output", "net/golyze.yaml"},
		{"outside", "--output", outside},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migratedModule(t)
			_, before, _ := run("run")
			want := tree(t)

			code, _, stderr := run("migrate", "golangci-lint", tc.flag, tc.out)
			if code != 0 || !strings.Contains(stderr, "no finding was recorded") || !strings.Contains(stderr, "without --output") || strings.Contains(stderr, "Recorded ") {
				t.Errorf("exit %d, stderr:\n%s", code, stderr)
			}
			got := tree(t)
			if !filepath.IsAbs(tc.out) {
				delete(got, tc.out)
			}
			if !maps.Equal(got, want) {
				t.Errorf("files other than %s changed: %q", tc.out, got)
			}
			// A golyze.yaml below adds what it finds there, and hides nothing.
			code, after, stderr := run("run")
			for _, finding := range strings.SplitAfter(before, "\n") {
				if code != 1 || !strings.Contains(after, finding) {
					t.Fatalf("golyze run: exit %d, stdout:\n%s\nbefore:\n%s\nstderr:\n%s", code, after, before, stderr)
				}
			}
		})
	}
}

// The golyze.yaml that golyze run reads is migrated however it is spelled.
func TestMigrateToTheFileThatRunReads(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  func(dir string) string
		from string
	}{
		{name: "default"},
		{name: "relative", out: func(string) string { return "./golyze.yaml" }},
		{name: "absolute", out: func(dir string) string { return filepath.Join(dir, "golyze.yaml") }},
		{name: "through a symbolic link", out: func(dir string) string {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(dir, link); err != nil {
				t.Skip(err)
			}
			return filepath.Join(link, "golyze.yaml")
		}},
		{name: "above", from: "net", out: func(string) string { return "../golyze.yaml" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migratedModule(t)
			if err := os.Remove("golyze.yaml"); err != nil {
				t.Fatal(err)
			}
			dir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"migrate", "golangci-lint", "--config", filepath.Join(dir, ".golangci.yml")}
			if tc.out != nil {
				args = append(args, "--output", tc.out(dir))
			}
			if tc.from != "" {
				t.Chdir(tc.from)
			}
			code, _, stderr := run(args...)
			if code != 0 || !strings.Contains(stderr, "Recorded ") {
				t.Fatalf("exit %d, stderr:\n%s", code, stderr)
			}
			if src := read(t, filepath.Join(dir, "net/n.go")); !strings.Contains(src, "//golyze:ignore errcheck/unchecked-error") {
				t.Errorf("the comment was not rewritten:\n%s", src)
			}
			if code, stdout, stderr := run("run"); code != 0 {
				t.Errorf("golyze run: exit %d, stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
		})
	}
}

// A golyze.yaml above is not read where another one is closer.
func TestMigrateAboveAnotherConfiguration(t *testing.T) {
	migratedModule(t)
	if err := os.Rename("golyze.yaml", "net/golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	want := tree(t)
	t.Chdir("net")
	code, _, stderr := run("migrate", "golangci-lint", "--config", "../.golangci.yml", "--output", "../golyze.yaml")
	if code != 0 || !strings.Contains(stderr, "move golyze.yaml away") || !strings.Contains(stderr, "--config '../.golangci.yml'") {
		t.Errorf("exit %d, stderr:\n%s", code, stderr)
	}
	t.Chdir("..")
	got := tree(t)
	delete(got, "golyze.yaml")
	if !maps.Equal(got, want) {
		t.Errorf("other files changed: %q", got)
	}
}

func TestMigrateDryRunToAnotherFile(t *testing.T) {
	migratedModule(t)
	want := tree(t)
	code, stdout, stderr := run("migrate", "golangci-lint", "--dry-run", "--output", "new.yaml")
	if code != 1 || !strings.Contains(stdout, "no finding would be recorded") || strings.Contains(stdout, "Would rewrite") || strings.Contains(stdout, "Migrating records") {
		t.Errorf("exit %d, stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !maps.Equal(tree(t), want) {
		t.Error("files changed")
	}
}
