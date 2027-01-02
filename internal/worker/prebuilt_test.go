package worker

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
	"golang.org/x/mod/modfile"
)

// oldGo is a release of the same minor version as golyze's Go, for a user who has
// not updated yet.
const oldGo = "go1.27.0"

// forked is a module of golyze that few of golyze's packages import, since a build
// with another one compiles them again.
const forked = "github.com/ldez/exptostd"

// ruleModuleCase is a module of Go rules that can come out differently when golyze is
// built from the packages of a release.
type ruleModuleCase struct {
	name    string
	imports string // of the package a, whose rule reports what the expression is
	expr    string
	decl    string
	files   map[string]string
	gomod   string // added to go.mod
	want    string // in the output of both builds
	cgo     bool   // golyze is compiled with cgo
	fails   bool   // the rules do not build
}

func prebuiltCases(goroot, fork string) []ruleModuleCase {
	return []ruleModuleCase{
		{
			name: "file next to the source", imports: `"os"; "path/filepath"; "runtime"`, expr: "read()",
			decl:  `func read() string { _, f, _, _ := runtime.Caller(0); b, err := os.ReadFile(filepath.Join(filepath.Dir(f), "list.txt")); if err != nil { return "no list" }; return string(b) }`,
			files: map[string]string{"a/list.txt": "the list"}, want: "the list (local/a)",
		},
		{name: "GOROOT", imports: `"go/build"; "runtime"`, expr: `runtime.GOROOT() + " " + build.Default.GOROOT`, want: goroot + " " + goroot},
		{
			name: "source importer", imports: `"go/importer"; "go/token"`, expr: "load()",
			decl: `func load() string { p, err := importer.ForCompiler(token.NewFileSet(), "source", nil).Import("sort"); if err != nil { return err.Error() }; return "loaded " + p.Path() }`,
			want: "loaded sort",
		},
		{
			name: "cgo with a stub", cgo: true, imports: `"example.com/m/rules/c"`, expr: "c.Which",
			files: map[string]string{
				"c/cgo.go":  "package c\n\n// #define N 1\nimport \"C\"\n\nvar Which = map[bool]string{true: \"with cgo\"}[C.N == 1]\n",
				"c/stub.go": "//go:build !cgo\n\npackage c\n\nvar Which = \"without cgo\"\n",
			},
		},
		{
			name: "build tag cgo", cgo: true, imports: `"example.com/m/rules/c"`, expr: "c.Which",
			files: map[string]string{
				"c/on.go":  "//go:build cgo\n\npackage c\n\nconst Which = \"tag on\"\n",
				"c/off.go": "//go:build !cgo\n\npackage c\n\nconst Which = \"tag off\"\n",
			},
		},
		{
			name: "embedded file", imports: `_ "embed"`, expr: "list", decl: "//go:embed d/list.txt\nvar list string",
			files: map[string]string{"a/d/list.txt": "an embedded list"}, want: "an embedded list",
		},
		{
			name: "assembly", imports: `"example.com/m/rules/s"`, expr: `map[int64]string{3: "added"}[s.Add(1, 2)]`,
			files: map[string]string{
				"s/s.go":       "package s\n\nfunc Add(a, b int64) int64\n",
				"s/s_amd64.s":  "#include \"textflag.h\"\n\nTEXT ·Add(SB), NOSPLIT, $0-24\n\tMOVQ a+0(FP), AX\n\tADDQ b+8(FP), AX\n\tMOVQ AX, ret+16(FP)\n\tRET\n",
				"s/s_arm64.s":  "#include \"textflag.h\"\n\nTEXT ·Add(SB), NOSPLIT, $0-24\n\tMOVD a+0(FP), R0\n\tMOVD b+8(FP), R1\n\tADD R1, R0\n\tMOVD R0, ret+16(FP)\n\tRET\n",
				"s/generic.go": "//go:build !amd64 && !arm64\n\npackage s\n",
			}, want: "added (local/a)",
		},
		{
			name: "replaced module of golyze", imports: quote(forked), expr: "exptostd.NewAnalyzer().Doc",
			gomod: "\nrequire " + forked + " v0.0.0\n\nreplace " + forked + " => " + quote(fork) + "\n", want: "the fork (local/a)",
		},
		{
			name: "import cycle", imports: `"example.com/m/rules/b"`, expr: "b.S",
			files: map[string]string{"b/b.go": "package b\n\nimport _ \"example.com/m/rules/a\"\n\nconst S = \"s\"\n"},
			want:  "import cycle not allowed", fails: true,
		},
		{name: "compile error", imports: `_ "os"`, expr: "missing", want: "undefined: missing", fails: true},
	}
}

func (c ruleModuleCase) write(t *testing.T, tools, sum string) string {
	t.Helper()
	// The names in the output have no symbolic links.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod":                 "module example.com/m\n\ngo 1.26\n",
		".golyze.yaml":           "rules:\n  local/a: error\n",
		"main.go":                "package main\n\nfunc main() {}\n",
		".golyze/rules/go.mod":   "module example.com/m/rules\n\ngo 1.26\n\nrequire golang.org/x/tools " + tools + "\n" + c.gomod,
		".golyze/rules/go.sum":   sum,
		".golyze/rules/rules.go": "package rules\n\nimport (\n\t\"golang.org/x/tools/go/analysis\"\n\n\t\"example.com/m/rules/a\"\n)\n\nvar Analyzers = []*analysis.Analyzer{a.Analyzer}\n",
		".golyze/rules/a/a.go": fmt.Sprintf(`package a

import (%s; "golang.org/x/tools/go/analysis")

%s

var Analyzer = &analysis.Analyzer{Name: "a", Doc: "a", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Name.Pos(), "%%s", %s)
	return nil, nil
}}
`, c.imports, c.decl, c.expr),
	}
	for name, content := range c.files {
		files[".golyze/rules/"+name] = content
	}
	for name, content := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

var versionRule = ruleModuleCase{imports: `"runtime"`, expr: "runtime.Version()"}

// testPrebuilt compares what rules report from the golyze of a release that is
// compiled as a whole with what they report from one that starts from the packages
// of the release in dist.
func testPrebuilt(t *testing.T, src, dist, bin, version string, env []string) {
	mf, err := readMod(src)
	if err != nil {
		t.Fatal(err)
	}
	tools := required(t, mf, "golang.org/x/tools")
	sum, err := os.ReadFile(filepath.Join(src, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	downloads := t.TempDir()
	archive := filepath.Join(downloads, version, ArchiveName(runtime.GOOS, runtime.GOARCH))
	if err := os.Mkdir(filepath.Dir(archive), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dist, filepath.Base(archive)), archive); err != nil {
		t.Fatal(err)
	}
	fork := filepath.Join(t.TempDir(), "fork")
	if err := os.CopyFS(fork, os.DirFS(strings.TrimSpace(command(t, src, nil, "go", "list", "-m", "-f", "{{.Dir}}", forked)))); err != nil {
		t.Fatal(err)
	}
	patched := filepath.Join(fork, "exptostd.go")
	source, err := os.ReadFile(patched)
	if err != nil {
		t.Fatal(err)
	}
	doc := regexp.MustCompile(`(?m)^(\s*Doc:\s*)".*",$`)
	if len(doc.FindAll(source, -1)) != 1 {
		t.Fatal("the documentation of the analyzer is not where the test patches it")
	}
	if err := os.WriteFile(patched, doc.ReplaceAll(source, []byte(`${1}"the fork",`)), 0o644); err != nil {
		t.Fatal(err)
	}

	goroot := strings.TrimSpace(command(t, src, nil, "go", "env", "GOROOT"))

	runWith := func(t *testing.T, args []string, dir, cacheDir string, more ...string) (out string, code int, info Info) {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"run"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(append(slices.Clip(env), "GOLYZE_CACHE="+cacheDir, urlEnv+"=file://"+filepath.ToSlash(downloads)), more...)
		b, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		out = cachetest.Untimed(string(b))
		infos, _ := filepath.Glob(filepath.Join(cacheDir, "worker", "*", infoFile))
		if len(infos) == 1 {
			data, err := os.ReadFile(infos[0])
			if err == nil {
				err = json.Unmarshal(data, &info)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		return out, cmd.ProcessState.ExitCode(), info
	}
	run := func(t *testing.T, dir, cacheDir string, more ...string) (out string, code int, info Info) {
		t.Helper()
		return runWith(t, []string{"-format", "text"}, dir, cacheDir, more...)
	}
	// The archive is unpacked once. Each case has a cache of its own otherwise.
	objects := t.TempDir()
	cacheDir := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(objects, "objects"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(objects, "objects"), filepath.Join(dir, "objects")); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	const inFull = "golyze: compiled all of golyze "

	// The second case with cgo finds what the first has compiled.
	var cgo sync.Mutex
	for _, c := range prebuiltCases(goroot, fork) {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.cgo {
				cgo.Lock()
				defer cgo.Unlock()
			}
			dir := c.write(t, tools, string(sum))
			full, fullCode, _ := run(t, dir, cacheDir(t), buildEnv+"=full")
			wantCode := 1
			if c.fails {
				wantCode = 2
			}
			if fullCode != wantCode || !strings.Contains(full, c.want) {
				t.Fatalf("exit code %d, want %d and %q:\n%s", fullCode, wantCode, c.want, full)
			}
			got, code, info := run(t, dir, cacheDir(t), buildEnv+"=prebuilt")
			if got != full || code != fullCode {
				t.Errorf("exit code %d:\n%s\nthe full build: %d\n%s", code, got, fullCode, full)
			}
			if c.fails {
				return
			}
			if len(info.Compiled) == 0 {
				t.Errorf("golyze was compiled as a whole")
			}
			if c.gomod != "" || c.cgo {
				return // more than the rules is compiled
			}
			for _, path := range info.Compiled {
				if path != "golyze.local/worker" && !strings.HasPrefix(path, "example.com/") {
					t.Errorf("%s was compiled: the archive does not have it, or release/build.sh has other flags than PrebuiltFlags", path)
				}
			}
		})
	}

	// The cases above are small. These are the rules that golyze's own lint has, and
	// published analyzers with facts and SSA, on all of golyze.
	for _, tt := range []struct {
		name, config string
		build        string
		linters      []string // that find something here, so that there is something to compare
		wantCode     int
	}{
		{"golyze's own lint", ".golyze.yaml", BuildAuto, nil, 0},
		{"published analyzers", "bench/published/.golyze.yaml", BuildPrebuilt, []string{"errcheck", "exhaustive", "noctx", "paralleltest"}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := []string{"--format", "json", "--config", filepath.Join(src, filepath.FromSlash(tt.config)), "./..."}
			full, fullCode, _ := runWith(t, args, src, cacheDir(t), buildEnv+"=full")
			if fullCode != tt.wantCode {
				t.Fatalf("exit code %d, want %d:\n%s", fullCode, tt.wantCode, full)
			}
			for _, l := range tt.linters {
				if !strings.Contains(full, `"local/`+l+`"`) {
					t.Errorf("local/%s finds nothing", l)
				}
			}
			got, code, info := runWith(t, args, src, cacheDir(t), buildEnv+"="+tt.build, "GOCACHE="+t.TempDir())
			// Without this, a build that falls back would compare golyze with itself.
			if len(info.Compiled) == 0 {
				t.Errorf("golyze was compiled as a whole")
			}
			if code != fullCode {
				t.Errorf("exit code %d, and %d with the full build", code, fullCode)
			}
			if got != full {
				t.Errorf("the findings differ from those of the full build:\n%s", firstDifference(got, full))
			}
		})
	}

	// Not parallel, so it ends before the parallel cases start: "other settings" leaves a
	// full build for the settings that this has to be the first to build for.
	t.Run("auto", func(t *testing.T) {
		c := versionRule
		c.want = "error: " + runtime.Version()
		dir := c.write(t, tools, string(sum))
		// Later ones are compared with what the first wants.
		check := func(t *testing.T, cache, why string, more ...string) {
			t.Helper()
			out, code, info := run(t, dir, cache, more...)
			if code != 1 || !strings.Contains(out, c.want) || strings.Contains(out, inFull) {
				t.Errorf("exit code %d, want only %q:\n%s", code, c.want, out)
			}
			if why == "" && (len(info.Compiled) == 0 || info.InFull != "") {
				t.Errorf("golyze was compiled as a whole: %s", info.InFull)
			}
			if why != "" && (info.Compiled != nil || !strings.Contains(info.InFull, why)) {
				t.Errorf("%d packages were compiled besides those of the release, and the reason is %q, want %q", len(info.Compiled), info.InFull, why)
			}
		}
		edit := func(t *testing.T) {
			t.Helper()
			file := filepath.Join(dir, ".golyze", "rules", "a", "a.go")
			data, err := os.ReadFile(file)
			if err == nil {
				err = os.WriteFile(file, append(data, "\n// Edited.\n"...), 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		empty := t.TempDir()
		check(t, cacheDir(t), "", "GOCACHE="+empty)
		// That left nothing there which would make the next build a full one.
		edit(t)
		check(t, cacheDir(t), "", "GOCACHE="+empty)

		// TestReleasedGolyze left a full build in the cache of the go command.
		const compiled = "has most packages already"
		check(t, cacheDir(t), compiled)
		edit(t)
		check(t, cacheDir(t), compiled)
		check(t, t.TempDir(), compiled) // without the archive

		check(t, cacheDir(t), "GOEXPERIMENT", "GOEXPERIMENT=nogreenteagc")
	})
	t.Run("file next to the source in another checkout", func(t *testing.T) {
		t.Parallel()
		// Both start from one build cache of the go command.
		c := prebuiltCases(goroot, fork)[0]
		for _, list := range []string{"the first list", "the second list"} {
			c.files = map[string]string{"a/list.txt": list}
			out, code, _ := run(t, c.write(t, tools, string(sum)), cacheDir(t), buildEnv+"=prebuilt")
			if code != 1 || !strings.Contains(out, list+" (local/a)") {
				t.Errorf("exit code %d, want %q:\n%s", code, list, out)
			}
		}
	})
	t.Run("another checkout", func(t *testing.T) {
		t.Parallel()
		c := versionRule
		cache := cacheDir(t)
		first, _, _ := run(t, c.write(t, tools, string(sum)), cache, buildEnv+"=prebuilt")
		// auto takes what is there before it asks which build is faster.
		second, code, _ := run(t, c.write(t, tools, string(sum)), cache)
		if want := runtime.Version() + " (local/a)"; code != 1 || second != first || !strings.Contains(second, want) {
			t.Errorf("exit code %d, want %q:\n%s\nthe first checkout:\n%s", code, want, second, first)
		}
		bins, _ := filepath.Glob(filepath.Join(cache, "worker", "*", binFile))
		taken := slices.DeleteFunc(slices.Clone(bins), func(bin string) bool { return InfoOf(bin).Origin == nil })
		if len(bins) != 2 || len(taken) != 1 || len(InfoOf(taken[0]).Compiled) == 0 {
			t.Errorf("%d of %d binaries were taken from the other checkout:", len(taken), len(bins))
			for _, bin := range bins {
				t.Errorf("%s", InfoOf(bin).Build())
			}
		}
	})
	t.Run("other settings", func(t *testing.T) {
		t.Parallel()
		out, code, info := run(t, versionRule.write(t, tools, string(sum)), t.TempDir(), buildEnv+"=prebuilt", "GOEXPERIMENT=nogreenteagc")
		if code != 1 || info.Compiled != nil || !strings.HasPrefix(out, inFull) || !strings.Contains(out, "GOEXPERIMENT=nogreenteagc") {
			t.Errorf("exit code %d, compiled %q:\n%s", code, info.Compiled, out)
		}
	})
	t.Run("older Go", func(t *testing.T) {
		t.Parallel()
		if runtime.Version() == oldGo {
			t.Skip("golyze is built with it")
		}
		old := strings.TrimSpace(command(t, os.TempDir(), append(os.Environ(), "GOTOOLCHAIN="+oldGo, "GOWORK=off"), "go", "env", "GOROOT"))
		user := []string{buildEnv + "=prebuilt", "GOTOOLCHAIN=local", "GOROOT=", "PATH=" + filepath.Join(old, "bin") + string(filepath.ListSeparator) + os.Getenv("PATH")}
		out, code, _ := run(t, versionRule.write(t, tools, string(sum)), cacheDir(t), user...)
		// The documentation says so.
		if want := runtime.Version() + " (local/a)"; code != 1 || !strings.Contains(out, want) || strings.Contains(out, inFull) {
			t.Errorf("exit code %d, want %q:\n%s", code, want, out)
		}
		out, code, _ = run(t, prebuiltCases(old, fork)[1].write(t, tools, string(sum)), cacheDir(t), user...)
		if want := old + " " + old + " (local/a)"; code != 1 || !strings.Contains(out, want) {
			t.Errorf("exit code %d, want %q:\n%s", code, want, out)
		}
	})
	t.Run("Go too old for golyze", func(t *testing.T) {
		t.Parallel()
		const tooOldGo = "go1.26.0"
		old := strings.TrimSpace(command(t, os.TempDir(), append(os.Environ(), "GOTOOLCHAIN="+tooOldGo, "GOWORK=off"), "go", "env", "GOROOT"))
		user := []string{"GOTOOLCHAIN=local", "GOROOT=", "PATH=" + filepath.Join(old, "bin") + string(filepath.ListSeparator) + os.Getenv("PATH")}
		// The module cache has golyze's source already, which its Go cannot build.
		dir := versionRule.write(t, tools, string(sum))
		out, code, _ := run(t, dir, cacheDir(t), append(user, buildEnv+"=prebuilt")...)
		if want := runtime.Version() + " (local/a)"; code != 1 || !strings.Contains(out, want) || strings.Contains(out, inFull) {
			t.Errorf("exit code %d, want %q:\n%s", code, want, out)
		}
		out, code, _ = run(t, dir, cacheDir(t), user...)
		if code != 2 || !strings.Contains(out, "golyze needs Go ") || strings.Contains(out, "GOPROXY") {
			t.Errorf("exit code %d:\n%s", code, out)
		}
	})
	t.Run("damaged archive", func(t *testing.T) {
		t.Parallel()
		data, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		data[len(data)/2] ^= 1
		damaged := t.TempDir()
		file := filepath.Join(damaged, version, filepath.Base(archive))
		if err := errors.Join(os.Mkdir(filepath.Dir(file), 0o755), os.WriteFile(file, data, 0o644)); err != nil {
			t.Fatal(err)
		}
		out, code, info := run(t, versionRule.write(t, tools, string(sum)), t.TempDir(), buildEnv+"=prebuilt", urlEnv+"=file://"+filepath.ToSlash(damaged))
		if code != 1 || info.Compiled != nil || !strings.HasPrefix(out, inFull) || !strings.Contains(out, "has the checksum") || !strings.Contains(out, "(local/a)") {
			t.Errorf("exit code %d, compiled %q:\n%s", code, info.Compiled, out)
		}
	})
}

// firstDifference shows where two outputs in the json format differ, which are too
// long to print and have all findings on one line.
func firstDifference(got, full string) string {
	const finding = `{"FromLinter"`
	a, b := strings.SplitAfter(got, finding), strings.SplitAfter(full, finding)
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	part := func(s []string) string { return strings.Join(s[min(i, len(s)):min(i+3, len(s))], "\n") }
	return fmt.Sprintf("%d findings, and %d with the full build; from number %d on:\n%s\nfull:\n%s", len(a)-1, len(b)-1, i, part(a), part(b))
}

// TestNoPrebuilt has what keeps golyze from building from the packages of a
// release. Build then compiles everything.
func TestNoPrebuilt(t *testing.T) {
	sum := strings.Repeat("0", 64)
	release := Options{Published: Published{Version: "v0.0.1"}, Release: Release{Go: runtime.Version(), Sum: sum}}
	for _, tt := range []struct {
		name    string
		options func(*Options)
		need    string
		want    string
	}{
		{"golyze from source", func(o *Options) { o.Release.Sum = "" }, "1.26", "not from the archive of a release"},
		{"later Go of the user", func(o *Options) { o.Release.Go = "go1.20.1" }, "1.19", "are for go1.20.1, and you have " + runtime.Version()},
		{"later Go of the rules", func(*Options) {}, "1.99.1", "the rules need go 1.99.1"},
		{"Go that cannot be downloaded", func(o *Options) {
			o.Release.Go = strings.Join(strings.SplitN(runtime.Version(), ".", 3)[:2], ".") + ".999"
			// The first that fails is the one named.
			hangs := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
			t.Cleanup(hangs.Close)
			t.Setenv(urlEnv, hangs.URL)
		}, "1.26", ".999, which built this release, cannot be used"},
		{"other settings", func(o *Options) { o.Env = []string{"GOEXPERIMENT=nogreenteagc"} }, "1.26", "you have GOEXPERIMENT=nogreenteagc"},
		{"no archive", func(*Options) {}, "1.26", "no such file"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(urlEnv, "file://"+filepath.ToSlash(t.TempDir()))
			o := release
			o.CacheDir = t.TempDir()
			tt.options(&o)
			env := append(append(os.Environ(), "GOPROXY=off"), o.Env...)
			p, err := fitting(o, tt.need, env)
			if err == nil {
				if err = p.fetch(o, env); err == nil {
					p.close()
				}
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error with %q", err, tt.want)
			}
		})
	}
}

// TestAutoKeepsGo has the choices of a Go for which auto downloads none.
func TestAutoKeepsGo(t *testing.T) {
	other := strings.Join(strings.SplitN(runtime.Version(), ".", 3)[:2], ".") + ".999"
	o := Options{Published: Published{Version: "v0.0.1"}, Release: Release{Go: other, Sum: strings.Repeat("0", 64)}}
	for _, tt := range []struct {
		build, toolchain string
		fits             bool
	}{
		{BuildAuto, "auto", true},
		{BuildAuto, runtime.Version() + "+auto", true},
		{BuildAuto, "local", false},
		{BuildAuto, runtime.Version(), false},
		{BuildPrebuilt, "local", true},
	} {
		o.RuleBuild = tt.build
		_, err := fitting(o, "1.26", append(os.Environ(), "GOTOOLCHAIN="+tt.toolchain))
		if (err == nil) != tt.fits || err != nil && !strings.Contains(err.Error(), "GOTOOLCHAIN="+tt.toolchain) {
			t.Errorf("%s with GOTOOLCHAIN=%s: %v", tt.build, tt.toolchain, err)
		}
	}
}

// TestSlowDownload has servers that golyze must not wait for.
func TestSlowDownload(t *testing.T) {
	wait := patience{all: 20 * time.Second, connect: 5 * time.Second, answer: 200 * time.Millisecond, after: 200 * time.Millisecond}
	content := bytes.Repeat([]byte("x"), 1<<20)
	sum := fmt.Sprintf("%x", sha256.Sum256(content))
	for _, tt := range []struct {
		name  string
		serve func(w http.ResponseWriter, stop <-chan struct{})
		want  string // empty where the download ends
	}{
		{"no answer", func(_ http.ResponseWriter, stop <-chan struct{}) { <-stop }, "timeout awaiting response headers"},
		{"slow line", func(w http.ResponseWriter, stop <-chan struct{}) {
			_, _ = w.Write(content[:1000])
			_ = http.NewResponseController(w).Flush()
			<-stop
		}, "it would take longer than 20s: 1000 of 1048576 bytes"},
		{"fast enough", func(w http.ResponseWriter, _ <-chan struct{}) {
			_, _ = w.Write(content[:len(content)/2])
			_ = http.NewResponseController(w).Flush()
			time.Sleep(2 * wait.after)
			_, _ = w.Write(content[len(content)/2:])
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stop := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(content)))
				tt.serve(w, stop)
			}))
			defer server.Close()
			defer close(stop)
			err := fetch(t.Context(), server.URL, filepath.Join(t.TempDir(), "archive"), sum, wait)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// TestFailedDownload checks that auto does not try again after each edit of a rule
// what has just failed.
func TestFailedDownload(t *testing.T) {
	t.Setenv(urlEnv, "file://"+filepath.ToSlash(t.TempDir()))
	o := Options{CacheDir: t.TempDir(), RuleBuild: BuildAuto, Published: Published{Version: "v0.0.1"}, Release: Release{Go: runtime.Version(), Sum: strings.Repeat("0", 64)}}
	p := &prebuilt{toolchain: o.Release.Go}
	dir := t.TempDir() // without a module, which is another error
	golyze := &modfile.File{Module: &modfile.Module{}}
	p.current = true
	const lately = "could not be had"
	if err := p.worth(o, dir, golyze, os.Environ(), nil); err == nil || strings.Contains(err.Error(), lately) {
		t.Errorf("before any download: %v", err)
	}
	if err := p.fetch(o, os.Environ()); err == nil {
		t.Fatal("there is an archive")
	}
	if err := p.worth(o, dir, golyze, os.Environ(), nil); err == nil || !strings.Contains(err.Error(), lately) {
		t.Errorf("after a download that failed: %v", err)
	}
	long := time.Now().Add(-2 * failedFor)
	if err := os.Chtimes(objectsEntry(o)+failedSuffix, long, long); err != nil {
		t.Fatal(err)
	}
	if err := p.worth(o, dir, golyze, os.Environ(), nil); err == nil || strings.Contains(err.Error(), lately) {
		t.Errorf("long after a download that failed: %v", err)
	}
}

func TestRulesFault(t *testing.T) {
	own := []string{"example.com/m/rules"}
	for said, want := range map[string]bool{
		"# example.com/m/rules/a\na/a.go:9:2: undefined: missing\n":                                true,
		"# example.com/m/rules\nx\n# example.com/m/rules/a\nx\n":                                   true,
		"# example.com/m/rules\nx\n# golang.org/x/tools/go/ssa\nx\n":                               false,
		"# golyze.local/worker\n./main.go:14:50: undefined: rules0.Analyzers\n":                    false,
		"package golyze.local/worker\n\timports example.com/m/rules/a: import cycle not allowed\n": false,
		"": false,
	} {
		if got := rulesFault(said, own); got != want {
			t.Errorf("%q: got %v", said, got)
		}
	}
}

func TestRuleBuild(t *testing.T) {
	for value, want := range map[string]string{"": BuildAuto, "auto": BuildAuto, "full": BuildFull, "prebuilt": BuildPrebuilt} {
		t.Setenv(buildEnv, value)
		if got, err := RuleBuild(); err != nil || got != want {
			t.Errorf("%q: got %q, %v", value, got, err)
		}
	}
	t.Setenv(buildEnv, "fast")
	if _, err := RuleBuild(); err == nil || !strings.Contains(err.Error(), buildEnv+` is "fast": set it to auto, prebuilt or full`) {
		t.Errorf("got %v", err)
	}
}
