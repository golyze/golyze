package load

import (
	"bytes"
	"go/ast"
	gobuild "go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// OtherBuild is a build that has a Go file which this one leaves out.
type OtherBuild struct {
	File string
	// Env has the settings of go that differ, such as GOOS=linux.
	Env []string
	// Tags are all tags of the build, when it needs others than this one.
	Tags []string
}

// port is a system that go builds for, with its architectures.
type port struct {
	os     string
	arches []string
}

// ports has the systems, the likeliest to run in CI first. `go tool dist list` has them
// too, but go can have to compile that tool.
var ports = []port{
	{"linux", []string{"amd64", "arm64", "386", "arm", "riscv64", "ppc64le", "ppc64", "s390x", "loong64", "mips", "mipsle", "mips64", "mips64le"}},
	{"darwin", []string{"arm64", "amd64"}},
	{"windows", []string{"amd64", "arm64", "386"}},
	{"freebsd", []string{"amd64", "arm64", "386", "arm"}},
	{"openbsd", []string{"amd64", "arm64", "386", "arm", "ppc64", "riscv64"}},
	{"netbsd", []string{"amd64", "arm64", "386", "arm"}},
	{"dragonfly", []string{"amd64"}},
	{"solaris", []string{"amd64"}},
	{"illumos", []string{"amd64"}},
	{"aix", []string{"ppc64"}},
	{"plan9", []string{"amd64", "386", "arm"}},
	{"android", []string{"arm64", "amd64", "386", "arm"}},
	{"ios", []string{"arm64", "amd64"}},
	{"js", []string{"wasm"}},
	{"wasip1", []string{"wasm"}},
}

// OtherBuilds returns, for each of the files that the build with these tags of the
// configuration leaves out, the one nearest to it that has the file. It passes over a
// file with nothing but imports, such as a tools.go, and one that no build has which
// this go can make, as with the tag ignore or for an older release of go.
func OtherBuilds(tags, files []string) []OtherBuild {
	if len(files) == 0 {
		return nil
	}
	this := fileContext(ReadGoEnv(Options{}), tags)
	var out []OtherBuild
	for _, path := range files {
		if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, _ := parser.ParseFile(token.NewFileSet(), path, src, parser.ParseComments|parser.SkipObjectResolution)
		if f == nil || !slices.ContainsFunc(f.Decls, declares) {
			continue
		}
		if b, ok := otherBuild(this, path, src, f); ok {
			out = append(out, b)
		}
	}
	return out
}

// declares reports whether a declaration is more than an import.
func declares(d ast.Decl) bool {
	g, ok := d.(*ast.GenDecl)
	return !ok || g.Tok != token.IMPORT
}

func otherBuild(this gobuild.Context, path string, src []byte, f *ast.File) (OtherBuild, bool) {
	try := func(ctxt gobuild.Context, withTags bool) (OtherBuild, bool) {
		b := OtherBuild{File: path}
		if !builds(ctxt, filepath.Base(path), src) {
			if withTags {
				b.Tags = tagsFor(ctxt, filepath.Base(path), src, f)
			}
			if len(b.Tags) == 0 {
				return OtherBuild{}, false
			}
		}
		cross := ctxt.GOOS != this.GOOS || ctxt.GOARCH != this.GOARCH
		if ctxt.GOOS != this.GOOS {
			b.Env = append(b.Env, "GOOS="+ctxt.GOOS)
		}
		if ctxt.GOARCH != this.GOARCH {
			b.Env = append(b.Env, "GOARCH="+ctxt.GOARCH)
		}
		// Without a word, go has no cgo for another system.
		switch {
		case ctxt.CgoEnabled && (cross || !this.CgoEnabled):
			b.Env = append(b.Env, "CGO_ENABLED=1")
		case !ctxt.CgoEnabled && !cross && this.CgoEnabled:
			b.Env = append(b.Env, "CGO_ENABLED=0")
		}
		return b, true
	}
	if b, ok := try(this, true); ok {
		return b, true
	}
	toggled := this
	toggled.CgoEnabled = !this.CgoEnabled
	if b, ok := try(toggled, false); ok {
		return b, true
	}
	for _, how := range []struct{ cgo, tags bool }{{false, false}, {true, false}, {false, true}} {
		for _, to := range portsNear(this) {
			to.CgoEnabled = how.cgo
			if b, ok := try(to, how.tags); ok {
				return b, true
			}
		}
	}
	return OtherBuild{}, false
}

// portsNear returns a build for each other port: first those of this system, and of
// each system first the one with this architecture.
func portsNear(this gobuild.Context) []gobuild.Context {
	var same, others []gobuild.Context
	for _, p := range ports {
		arches := slices.Clone(p.arches)
		slices.SortStableFunc(arches, func(a, b string) int {
			switch this.GOARCH {
			case a:
				return -1
			case b:
				return 1
			}
			return 0
		})
		for _, arch := range arches {
			to := this
			to.GOOS, to.GOARCH = p.os, arch
			switch {
			case p.os != this.GOOS:
				others = append(others, to)
			case arch != this.GOARCH:
				same = append(same, to)
			}
		}
	}
	return append(same, others...)
}

// mostTags is the number of tags whose sets tagsFor tries.
const mostTags = 8

// userTags returns the tags to pass with -tags that a file names and ctxt does not
// have, up to mostTags, or none when go cannot read a line of them.
func userTags(ctxt gobuild.Context, f *ast.File) []string {
	var tags []string
	for _, line := range constraintLines(f) {
		x, err := constraint.Parse(line)
		if err != nil {
			return nil
		}
		// Eval asks about every tag, whatever the answers.
		x.Eval(func(tag string) bool {
			if !slices.Contains(tags, tag) && !slices.Contains(ctxt.BuildTags, tag) && isUserTag(tag) {
				tags = append(tags, tag)
			}
			return true
		})
	}
	return tags[:min(len(tags), mostTags)]
}

// tagsFor returns all tags of the build that has a file which ctxt leaves out and that
// differs from it only in the fewest tags more, or nil when tags do not bring it in.
func tagsFor(ctxt gobuild.Context, name string, src []byte, f *ast.File) []string {
	tags := userTags(ctxt, f)
	var out []string
	fewest := mostTags + 1
	for set := uint(1); set < 1<<len(tags); set++ {
		if bits.OnesCount(set) >= fewest {
			continue
		}
		with := ctxt
		with.BuildTags = slices.Clone(ctxt.BuildTags)
		for i, tag := range tags {
			if set&(1<<i) != 0 {
				with.BuildTags = append(with.BuildTags, tag)
			}
		}
		if builds(with, name, src) {
			out, fewest = with.BuildTags, bits.OnesCount(set)
		}
	}
	return out
}

// noConstraint is the text of a file that only its name can leave out.
var noConstraint = []byte("package p\n")

// builds reports whether ctxt takes a file with this name and text. One that go
// cannot read counts, since no constraint is why it is missing.
func builds(ctxt gobuild.Context, name string, text []byte) bool {
	ctxt.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(text)), nil }
	ok, err := ctxt.MatchFile("", name)
	return err != nil || ok
}

// Builds returns a function that reports whether the build with these tags of the
// configuration takes a file with a name and text, going by its constraints and its
// name. A use of cgo does not count.
func Builds(tags []string) func(name string, text []byte) bool {
	ctxt := fileContext(ReadGoEnv(Options{}), tags)
	return func(name string, text []byte) bool { return builds(ctxt, name, text) }
}

// constraintLines returns the //go:build line of a file or, without one, its
// lines of the older form.
func constraintLines(f *ast.File) []string {
	var old []string
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			if constraint.IsGoBuild(c.Text) {
				return []string{c.Text}
			}
			if constraint.IsPlusBuild(c.Text) {
				old = append(old, c.Text)
			}
		}
	}
	return old
}

// isUserTag reports whether a tag is one to pass with -tags, and not one that go
// sets by itself or the tag ignore.
func isUserTag(tag string) bool {
	if slices.Contains([]string{"ignore", "unix", "cgo", "gc", "gccgo", "race", "msan", "asan"}, tag) ||
		strings.HasPrefix(tag, "go1.") || strings.HasPrefix(tag, "goexperiment.") {
		return false
	}
	// go/build does not export its list of systems, but leaves out a file that has
	// another one in its name.
	return builds(gobuild.Context{GOOS: "none", GOARCH: "none", Compiler: "gc"}, "x_"+tag+".go", noConstraint)
}

// GoFlagsWithTags returns GOFLAGS as go has it, with other build tags.
func GoFlagsWithTags(tags []string) string {
	var flags []string
	for _, f := range SplitGoFlags(goFlags()) {
		if _, ok := tagsFlag(f); ok {
			continue
		}
		if strings.ContainsAny(f, " \t") {
			f = `"` + f + `"`
		}
		flags = append(flags, f)
	}
	return strings.Join(append(flags, "-tags="+strings.Join(tags, ",")), " ")
}
