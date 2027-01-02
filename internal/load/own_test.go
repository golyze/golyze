package load

import (
	"fmt"
	gobuild "go/build"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/tools/txtar"
)

// listEnvs are the configurations every fixture is listed under unless
// its header names others.
var listEnvs = []string{"linux/amd64/0", "linux/amd64/1", "darwin/arm64/1", "windows/amd64/0"}

// TestOwnListerFixtures lists each fixture in testdata/listown with go list
// and with the own lister, and checks the listings match, or that the own
// lister declines where the fixture says it must. Each fixture's comment
// holds lines of the form
//
//	want: same | fallback: <part of the reason>
//	envs: goos/goarch/cgo ...
//	tags: a,b
//	patterns: ./... ./x
//	gowork: on
//	nosum: <what the line of go.sum starts with>
//
// Files under modcache/<path>@<version>/ become that module in a fresh
// module cache, with its hashes added to go.sum.
func TestOwnListerFixtures(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	names, err := filepath.Glob("testdata/listown/*.txtar")
	if err != nil || len(names) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, name := range names {
		t.Run(strings.TrimSuffix(filepath.Base(name), ".txtar"), func(t *testing.T) {
			t.Parallel()
			ar, err := txtar.ParseFile(name)
			if err != nil {
				t.Fatal(err)
			}
			hdr := header(string(ar.Comment))
			dir := realTempDir(t)
			work := filepath.Join(dir, "work")
			if w := hdr["workdir"]; w != "" {
				work = filepath.Join(dir, w)
			}
			modcache := filepath.Join(dir, "modcache")
			if err := writeFixture(work, modcache, ar); err != nil {
				t.Fatal(err)
			}
			envs := listEnvs
			if e := hdr["envs"]; e != "" {
				envs = strings.Fields(e)
			}
			for _, e := range envs {
				if hdr["golist"] == "error" {
					// go list fails too: only the own lister declining is
					// checked.
					_, err := listOwn(fixtureOptions(work, modcache, dir, e, hdr), fixtureEnvMap(work, modcache, dir, e, hdr))
					if _, ok := err.(*unsupported); !ok || !strings.Contains(err.Error(), strings.TrimSpace(strings.TrimPrefix(hdr["want"], "fallback:"))) {
						t.Errorf("%s: own lister: %v, want it to decline: %s", e, err, hdr["want"])
					}
					continue
				}
				d := compareFixture(t, work, modcache, dir, e, hdr)
				want := hdr["want"]
				switch {
				case want == "same":
					if d.Fallback != "" {
						t.Errorf("%s: own lister declined: %s", e, d.Fallback)
					} else if !d.Same() {
						t.Errorf("%s: listings differ:\nmissing %v\nextra %v\n%s\norder %v", e, d.Missing, d.Extra, strings.Join(d.Fields, "\n"), d.Order)
					}
					o := fixtureOptions(work, modcache, dir, e, hdr)
					env := fixtureEnvMap(work, modcache, dir, e, hdr)
					sameWithKnown(t, o, env, &Graph{GoEnv: env, listed: listWith(t, o, env)}, nil)
				case strings.HasPrefix(want, "fallback:"):
					reason := strings.TrimSpace(strings.TrimPrefix(want, "fallback:"))
					if !strings.Contains(d.Fallback, reason) {
						t.Errorf("%s: fallback %q, want one containing %q (listings same: %v)", e, d.Fallback, reason, d.Same())
					}
				default:
					t.Fatalf("bad want line %q", want)
				}
			}
		})
	}
}

func header(comment string) map[string]string {
	h := map[string]string{}
	for line := range strings.SplitSeq(comment, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok {
			h[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return h
}

// realTempDir is a temporary directory without symbolic links in its
// path: go resolves them, and a go.work named through one makes go reject
// the patterns.
func realTempDir(t *testing.T) string {
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func fixtureEnvMap(work, modcache, dir, cfg string, hdr map[string]string) map[string]string {
	env := ReadGoEnv(fixtureOptions(work, modcache, dir, cfg, hdr))
	return env
}

func compareFixture(t *testing.T, work, modcache, dir, cfg string, hdr map[string]string) *ListingDiff {
	t.Helper()
	d, err := CompareListings(fixtureOptions(work, modcache, dir, cfg, hdr))
	if err != nil {
		t.Fatalf("%s: %v", cfg, err)
	}
	return d
}

func fixtureOptions(work, modcache, dir, cfg string, hdr map[string]string) Options {
	parts := strings.Split(cfg, "/")
	env := append(os.Environ(),
		"GOOS="+parts[0], "GOARCH="+parts[1], "CGO_ENABLED="+parts[2],
		"GOFLAGS=", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GO111MODULE=on",
		"GOMODCACHE="+modcache, "GOENV=off",
		"GOEXPERIMENT=", "GOPATH="+filepath.Join(dir, "gopath"))
	if hdr["gowork"] == "on" {
		env = append(env, "GOWORK="+filepath.Join(work, "go.work"))
	} else {
		env = append(env, "GOWORK=off")
	}
	var tags []string
	if s := hdr["tags"]; s != "" {
		tags = strings.Split(s, ",")
	}
	patterns := strings.Fields(hdr["patterns"])
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	return Options{Dir: work, Patterns: patterns, Tests: true, Tags: tags, Env: env}
}

// writeFixture writes the archive's files under work, and its modcache/
// files as extracted modules of a module cache, adding their hashes to
// work/go.sum.
func writeFixture(work, modcache string, ar *txtar.Archive) error {
	mods := map[string]bool{}
	for _, f := range ar.Files {
		target := filepath.Join(work, filepath.FromSlash(f.Name))
		if rest, ok := strings.CutPrefix(f.Name, "modcache/"); ok {
			at := strings.Index(rest, "@")
			slash := strings.Index(rest[at:], "/")
			if at < 0 || slash < 0 {
				return fmt.Errorf("bad module file %s", f.Name)
			}
			mv := rest[:at+slash]
			mods[mv] = true
			path, v, _ := strings.Cut(mv, "@")
			ep, err := module.EscapePath(path)
			if err != nil {
				return err
			}
			ev, err := module.EscapeVersion(v)
			if err != nil {
				return err
			}
			target = filepath.Join(modcache, ep+"@"+ev, filepath.FromSlash(strings.TrimPrefix(rest, mv+"/")))
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, f.Data, 0o644); err != nil {
			return err
		}
	}
	var sums []string
	for _, mv := range slices.Sorted(func(yield func(string) bool) {
		for k := range mods {
			if !yield(k) {
				return
			}
		}
	}) {
		path, v, _ := strings.Cut(mv, "@")
		ep, _ := module.EscapePath(path)
		ev, _ := module.EscapeVersion(v)
		src := filepath.Join(modcache, ep+"@"+ev)
		h, err := dirhash.HashDir(src, mv, dirhash.Hash1)
		if err != nil {
			return err
		}
		dl := filepath.Join(modcache, "cache", "download", ep, "@v")
		if err := os.MkdirAll(dl, 0o755); err != nil {
			return err
		}
		gomod, err := os.ReadFile(filepath.Join(src, "go.mod"))
		if os.IsNotExist(err) {
			gomod = []byte("module " + path + "\n")
		} else if err != nil {
			return err
		}
		mh, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(string(gomod))), nil
		})
		if err != nil {
			return err
		}
		for name, data := range map[string]string{
			ev + ".mod":     string(gomod),
			ev + ".ziphash": h,
			ev + ".info":    fmt.Sprintf(`{"Version":%q}`, v),
		} {
			if err := os.WriteFile(filepath.Join(dl, name), []byte(data), 0o644); err != nil {
				return err
			}
		}
		sums = append(sums, fmt.Sprintf("%s %s %s\n%s %s/go.mod %s\n", path, v, h, path, v, mh))
	}
	if without := header(string(ar.Comment))["nosum"]; without != "" {
		for i := range sums {
			lines := strings.SplitAfter(sums[i], "\n")
			sums[i] = strings.Join(slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, without+" ") }), "")
		}
	}
	if len(sums) > 0 {
		f, err := os.OpenFile(filepath.Join(work, "go.sum"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		if _, err := f.WriteString(strings.Join(sums, "")); err != nil {
			return err
		}
	}
	return nil
}

// TestOwnListerConstraints compares the files the own lister and go list
// select from packages of randomly named files with random build
// constraints, under each configuration.
func TestOwnListerConstraints(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	if testing.Short() {
		t.Skip("lists with go")
	}
	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 7))
			dir := realTempDir(t)
			work := filepath.Join(dir, "work")
			ar := &txtar.Archive{Files: []txtar.File{{Name: "go.mod", Data: []byte("module example.com/c\n\ngo 1.21\n")}}}
			for p := range 6 {
				for i := range 40 {
					name, data := randomFile(r, i)
					ar.Files = append(ar.Files, txtar.File{Name: fmt.Sprintf("p%d/%s", p, name), Data: []byte(data)})
				}
				// Every package keeps one file whatever the constraints.
				ar.Files = append(ar.Files, txtar.File{Name: fmt.Sprintf("p%d/doc.go", p), Data: []byte("package p\n")})
			}
			if err := writeFixture(work, filepath.Join(dir, "modcache"), ar); err != nil {
				t.Fatal(err)
			}
			for _, e := range listEnvs {
				for _, tags := range []string{"", "foo,bar"} {
					d := compareFixture(t, work, filepath.Join(dir, "modcache"), dir, e, map[string]string{"tags": tags})
					if d.Fallback != "" {
						t.Errorf("%s tags %q: own lister declined: %s", e, tags, d.Fallback)
					} else if !d.Same() {
						t.Errorf("%s tags %q: listings differ:\n%s\nmissing %v extra %v", e, tags, strings.Join(d.Fields, "\n"), d.Missing, d.Extra)
					}
				}
			}
		})
	}
}

var (
	constraintTags = []string{"linux", "windows", "darwin", "amd64", "arm64", "unix", "cgo", "gc", "gccgo",
		"go1.1", "go1.21", "go1.99", "foo", "bar", "ignore", "goexperiment.greenteagc", "goexperiment.nope", "android", "ios"}
	nameParts = []string{"", "_linux", "_windows", "_darwin", "_amd64", "_arm64", "_linux_amd64", "_darwin_arm64", "_windows_arm64", "_test", "_linux_test", "_js", "_wasm", "_unix", "_x"}
	// No .c: C files without cgo files are an error go reports.
	extensions = []string{".go", ".go", ".go", ".go", ".s", ".h", ".syso"}
)

func randomExpr(r *rand.Rand, depth int) string {
	if depth == 0 || r.IntN(3) == 0 {
		tag := constraintTags[r.IntN(len(constraintTags))]
		if r.IntN(3) == 0 {
			return "!" + tag
		}
		return tag
	}
	op := " && "
	if r.IntN(2) == 0 {
		op = " || "
	}
	return "(" + randomExpr(r, depth-1) + op + randomExpr(r, depth-1) + ")"
}

// randomFile returns a file name and contents: a Go, assembly, C or
// object file, with a //go:build line, a // +build line, or none.
func randomFile(r *rand.Rand, i int) (string, string) {
	ext := extensions[r.IntN(len(extensions))]
	name := fmt.Sprintf("f%d%s%s", i, nameParts[r.IntN(len(nameParts))], ext)
	var b strings.Builder
	switch r.IntN(4) {
	case 0:
		fmt.Fprintf(&b, "//go:build %s\n\n", randomExpr(r, 2))
	case 1:
		tags := []string{constraintTags[r.IntN(len(constraintTags))], "!" + constraintTags[r.IntN(len(constraintTags))]}
		fmt.Fprintf(&b, "// +build %s\n\n", strings.Join(tags[:1+r.IntN(2)], ","))
	case 2:
		fmt.Fprintf(&b, "// Copyright\n\n//go:build %s\n\n", randomExpr(r, 1))
	}
	switch ext {
	case ".go":
		pkg := "p"
		if strings.HasSuffix(name, "_test.go") && r.IntN(2) == 0 {
			pkg = "p_test"
		}
		fmt.Fprintf(&b, "package %s\n", pkg)
	case ".s":
		b.WriteString("#include \"textflag.h\"\n")
	case ".c", ".h":
		b.WriteString("int x;\n")
	}
	return name, b.String()
}

// A txtar has no such names where the file system does not tell a from A, and no
// permissions.
func TestOwnListerDeclinesDirectory(t *testing.T) {
	for _, tc := range []struct {
		files []string
		want  string // part of the reason, or ""
	}{
		{files: []string{"a.go", "b.go"}},
		{files: []string{"a.go", "A.go"}, want: "case-insensitive file collision"},
		{files: []string{"_cgo_a.go"}, want: "file name _cgo_a.go"},
	} {
		err := checkNames("example.com/m", "/m", &gobuild.Package{GoFiles: tc.files[:1], IgnoredGoFiles: tc.files[1:]}, nil)
		if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.files, err, tc.want)
		}
	}

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("every directory can be read")
	}
	dir := realTempDir(t)
	writeFiles(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "m.go": "package m\n", "sub/s.go": "package sub\n"})
	sub := filepath.Join(dir, "sub")
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	o := Options{Dir: dir, Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=")}
	if all, err := listOwn(o, ReadGoEnv(o)); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("a directory that cannot be read: %d packages, %v", len(all), err)
	}
}

// TestQuickDecline checks that the go.mod check made before go env runs
// declines the fixtures the lister declines for their go line, and no
// fixture the lister lists.
func TestQuickDecline(t *testing.T) {
	names, _ := filepath.Glob("testdata/listown/*.txtar")
	for _, name := range names {
		ar, err := txtar.ParseFile(name)
		if err != nil {
			t.Fatal(err)
		}
		hdr := header(string(ar.Comment))
		dir := realTempDir(t)
		work := filepath.Join(dir, "work")
		if w := hdr["workdir"]; w != "" {
			work = filepath.Join(dir, w)
		}
		if err := writeFixture(work, filepath.Join(dir, "modcache"), ar); err != nil {
			t.Fatal(err)
		}
		o := fixtureOptions(work, filepath.Join(dir, "modcache"), dir, listEnvs[0], hdr)
		got := quickDecline(o)
		want := hdr["want"]
		goLine := strings.Contains(want, "not pruned") || strings.Contains(want, "no go line")
		switch {
		case goLine && got == nil:
			t.Errorf("%s: no quick decline, want %s", name, want)
		case goLine && !strings.Contains(got.Error(), strings.TrimSpace(strings.TrimPrefix(want, "fallback:"))):
			t.Errorf("%s: quick decline %v, want %s", name, got, want)
		case !goLine && got != nil:
			t.Errorf("%s: quick decline %v, want none", name, got)
		}
	}
}
