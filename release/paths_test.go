package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/uncached"
)

func TestMain(m *testing.M) { os.Exit(uncached.Run(m)) }

const workflow = ".github/workflows/release.yaml"

// releasePaths reads the input paths of golyze/release-action.
func releasePaths(t *testing.T) []string {
	text, err := os.ReadFile("../" + workflow)
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Jobs map[string]struct {
			Steps []struct {
				Uses string
				With map[string]string
			}
		}
	}
	if err := yaml.Unmarshal(text, &w); err != nil {
		t.Fatal(err)
	}
	for _, step := range w.Jobs["release"].Steps {
		if strings.HasPrefix(step.Uses, "golyze/release-action@") {
			return strings.Fields(step.With["paths"])
		}
	}
	t.Fatalf("the job release of %s does not use golyze/release-action", workflow)
	return nil
}

func output(t *testing.T, dir, name string, args ...string) []string {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return strings.Fields(string(out))
}

// A package that golyze does not link would call for a release that brings
// users nothing, and one that is excluded by mistake would never be released.
func TestReleasePaths(t *testing.T) {
	releases := map[string]bool{
		"go.mod": true, "go.sum": true, "skills/golyze/SKILL.md": true,
		"internal/a_test.go": false, "internal/testdata/a.go": false, "internal/a/testdata/b/c.go": false,
		"bench/a.go": false, "docs/a.md": false, "release/a.go": false, "site/a.ts": false, "README.md": false, "VERSION": false,
	}
	linked := output(t, "..", "go", "list", "-deps", "./cmd/golyze")
	for _, pkg := range output(t, "..", "go", "list", "-f", "{{if .GoFiles}}{{.ImportPath}}{{end}}", "./cmd/...", "./golyzemain/...", "./internal/...") {
		releases[strings.TrimPrefix(pkg, "github.com/golyze/golyze/")+"/a.go"] = slices.Contains(linked, pkg)
	}

	repo := t.TempDir()
	output(t, repo, "git", "init", "--quiet")
	for name := range releases {
		file := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	selected := output(t, repo, "git", append([]string{"ls-files", "--others", "--"}, releasePaths(t)...)...)
	for name, want := range releases {
		switch got := slices.Contains(selected, name); {
		case want && !got:
			t.Errorf("a change of %s reaches users: paths in %s must include it", name, workflow)
		case got && !want:
			t.Errorf("a change of %s does not reach users: paths in %s must exclude it", name, workflow)
		}
	}
}
