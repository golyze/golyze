package worker

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

// TestReleasedGolyze builds a release of this source as release/build.sh does,
// and runs it with Go rules. The module that it downloads comes from a
// directory, since this source is not published yet. testPrebuilt goes on with it.
func TestReleasedGolyze(t *testing.T) {
	if testing.Short() {
		t.Skip("builds golyze twice")
	}
	const version = "v0.0.99"
	src, revision, stamp := releaseSource(t, version)
	platform := runtime.GOOS + "/" + runtime.GOARCH
	command(t, src, nil, filepath.Join(src, "release", "build.sh"), platform)
	bin := filepath.Join(t.TempDir(), "golyze")
	unpack(t, filepath.Join(src, "dist", "golyze_"+runtime.GOOS+"_"+runtime.GOARCH+".tar.gz"), bin)

	proxy := t.TempDir()
	publish(t, proxy, src, modulePath, version)
	mf, err := readMod(src)
	if err != nil {
		t.Fatal(err)
	}
	pseudo := module.PseudoVersion("", "", stamp, revision[:12])
	for _, r := range mf.Replace {
		if modfile.IsDirectoryPath(r.New.Path) {
			publish(t, proxy, filepath.Join(src, r.New.Path), path.Join(modulePath, r.New.Path), pseudo)
		}
	}

	mod := t.TempDir()
	sum, err := os.ReadFile(filepath.Join(src, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/own: error\n  local/inamedparam: error\n",
		// Its go line is not one for the download of golyze's source.
		"tmp/go.mod":           "module example.com/tmp\n\ngo 99.1\n",
		"main.go":              "package main\n\ntype T interface{ M(int) }\n\nfunc main() {}\n",
		"tmp/t/keep":           "",
		".golyze/rules/go.sum": string(sum),
		".golyze/rules/go.mod": fmt.Sprintf("module example.com/m/rules\n\ngo 1.27\n\nrequire (\n\tgithub.com/macabu/inamedparam %s\n\tgolang.org/x/tools %s\n)\n",
			required(t, mf, "github.com/macabu/inamedparam"), required(t, mf, "golang.org/x/tools")),
		".golyze/rules/rules.go": `package rules

import (
	"github.com/macabu/inamedparam"
	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{inamedparam.Analyzer, {Name: "own", Doc: "own", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Name.Pos(), "a rule of the repository")
	return nil, nil
}}}
`,
	} {
		file := filepath.Join(mod, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A build without -trimpath finds only what was compiled from the same directory, so
	// CI has one that stays the same from run to run.
	modcache := os.Getenv("GOLYZE_TEST_MODCACHE")
	if modcache == "" {
		modcache = t.TempDir()
	} else if err := os.Mkdir(modcache, 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GOLYZE_CACHE="+t.TempDir(), "GOMODCACHE="+modcache, "GONOSUMDB="+modulePath, "GOWORK=", "GOFLAGS=", "TMPDIR="+filepath.Join(mod, "tmp", "t"),
		// In GOCACHE, which CI keeps, go has an index of the files of each module in the module
		// cache by its directory alone. That of golyze holds another source in every run.
		"GODEBUG=goindex=0",
		// As where a release cannot be reached. Nobody asked for it, so golyze does not say so.
		urlEnv+"=file://"+filepath.ToSlash(proxy)+"/none")
	// The files in the module cache are read-only.
	t.Cleanup(func() { command(t, mod, env, "go", "clean", "-modcache") })
	golyze := func(goproxy string) (string, int) {
		t.Helper()
		cmd := exec.Command(bin, "run", "-format", "text")
		cmd.Dir, cmd.Env = mod, append(env, "GOPROXY="+goproxy)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return string(out) + cachetest.Untimed(stderr.String()), cmd.ProcessState.ExitCode()
	}

	if out, code := golyze("off"); code != 2 || !strings.Contains(out, "could not download") || !strings.Contains(out, "GOPROXY") {
		t.Fatalf("without a way to download, exit code %d:\n%s", code, out)
	}
	// What this machine has already is not downloaded again.
	have := strings.TrimSpace(command(t, src, nil, "go", "env", "GOMODCACHE"))
	upstream := strings.TrimSpace(command(t, src, nil, "go", "env", "GOPROXY"))
	online := "file://" + filepath.ToSlash(proxy) + ",file://" + filepath.ToSlash(filepath.Join(have, "cache", "download")) + "," + upstream
	first, code := golyze(online)
	if code != 1 || !strings.Contains(first, "(local/own)") || !strings.Contains(first, "(local/inamedparam)") {
		t.Fatalf("exit code %d:\n%s", code, first)
	}
	// A build after an edit has all modules on this machine.
	rules := filepath.Join(mod, ".golyze", "rules", "rules.go")
	source, err := os.ReadFile(rules)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rules, bytes.ReplaceAll(source, []byte("a rule of"), []byte("an edited rule of")), 0o644); err != nil {
		t.Fatal(err)
	}
	first, code = golyze("off")
	if code != 1 || !strings.Contains(first, "an edited rule of") {
		t.Fatalf("after an edit, without the network, exit code %d:\n%s", code, first)
	}
	// With the binary in the cache, neither the network nor the source is needed.
	command(t, mod, env, "go", "clean", "-modcache")
	if out, code := golyze("off"); code != 1 || out != first {
		t.Errorf("the second run differs, exit code %d:\n%s\nwant:\n%s", code, out, first)
	}

	t.Run("prebuilt", func(t *testing.T) {
		testPrebuilt(t, src, filepath.Join(src, "dist"), bin, version, append(env, "GOPROXY="+online))
	})
}

func TestPublishedSource(t *testing.T) {
	const commit = "07adca5dd7b3d777342f1209edad90eb49bbe7ad"
	info := func(path, version, revision, modified string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: path, Version: version}, Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: revision}, {Key: "vcs.time", Value: "2026-12-25T13:02:56+09:00"}, {Key: "vcs.modified", Value: modified},
		}}
	}
	released := Published{Version: "v1.2.3", Nested: "v0.0.0-20261225040256-07adca5dd7b3"}
	for _, tt := range []struct {
		name string
		info *debug.BuildInfo
		want Published
	}{
		{"release", info(modulePath, "v1.2.3", commit, "false"), released},
		{"uncommitted changes", info(modulePath, "v1.2.3+dirty", commit, "true"), Published{}},
		{"no version control", info(modulePath, "(devel)", "", ""), Published{}},
		{"golyze with Go rules", info("golyze.local/worker", "v1.2.3", commit, "false"), Published{}},
	} {
		if got := publishedSource(tt.info); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// TestUnpublishedSource checks the error of a golyze that has no source.
func TestUnpublishedSource(t *testing.T) {
	_, err := Build(Options{CacheDir: t.TempDir(), BuildID: "test"})
	if err == nil || !strings.Contains(err.Error(), "-trimpath") {
		t.Errorf("got %v, want an error that names -trimpath", err)
	}
}

// releaseSource commits this source, changes included, to a repository of its
// own with the tag version.
func releaseSource(t *testing.T, version string) (dir, revision string, stamp time.Time) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	for name := range strings.SplitSeq(strings.Trim(command(t, root, nil, "git", "ls-files", "-z", "-co", "--exclude-standard"), "\x00"), "\x00") {
		from, to := filepath.Join(root, name), filepath.Join(dir, name)
		fi, err := os.Lstat(from)
		if errors.Is(err, os.ErrNotExist) {
			continue // deleted, and not committed yet
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(from)
			if err == nil {
				err = os.Symlink(link, to)
			}
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		data, err := os.ReadFile(from)
		if err == nil {
			err = os.WriteFile(to, data, fi.Mode().Perm())
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		return strings.TrimSpace(command(t, dir, nil, "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...))
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "release")
	git("tag", version)
	stamp, err = time.Parse(time.RFC3339, git("log", "-1", "--format=%cI"))
	if err != nil {
		t.Fatal(err)
	}
	return dir, git("rev-parse", "HEAD"), stamp.UTC()
}

// publish adds the module in dir to a module proxy made of files.
func publish(t *testing.T, proxy, dir, mod, version string) {
	t.Helper()
	var archive bytes.Buffer
	if err := zip.CreateFromDir(&archive, module.Version{Path: mod, Version: version}, dir); err != nil {
		t.Fatal(err)
	}
	gomod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	info := fmt.Sprintf("{\"Version\": %q}", version)
	at := filepath.Join(proxy, filepath.FromSlash(mod), "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		version + ".zip": archive.String(), version + ".mod": string(gomod), version + ".info": info,
	} {
		if err := os.WriteFile(filepath.Join(at, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func required(t *testing.T, mf *modfile.File, mod string) string {
	t.Helper()
	for _, r := range mf.Require {
		if r.Mod.Path == mod {
			return r.Mod.Version
		}
	}
	t.Fatalf("go.mod does not require %s", mod)
	return ""
}

func unpack(t *testing.T, archive, to string) {
	t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if err != nil {
			t.Fatalf("no golyze in %s: %v", archive, err)
		}
		if h.Name != "golyze" {
			continue
		}
		data, err := io.ReadAll(r)
		if err == nil {
			err = os.WriteFile(to, data, 0o755)
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
}

func command(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return string(out)
}
