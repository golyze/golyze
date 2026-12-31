package load

import (
	"bytes"
	"cmp"
	"go/ast"
	gobuild "go/build"
	"go/build/constraint"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// OtherBuild is a build that has a Go or assembly file which this one leaves out.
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
// file with nothing but imports, such as a tools.go, assembly without a function, and a
// file that no build has which this go can make, as with the tag ignore or for an older
// release of go.
func OtherBuilds(tags, files []string) []OtherBuild {
	if len(files) == 0 {
		return nil
	}
	this := fileContext(ReadGoEnv(Options{}), tags)
	bare := this
	bare.GOOS, bare.GOARCH, bare.CgoEnabled = runtime.GOOS, runtime.GOARCH, true
	if GoFlagsSetTags() {
		bare.BuildTags = nil
	}
	goFiles := map[string][]excluded{} // by directory
	var out []OtherBuild
	for _, path := range files {
		f, ok := readExcluded(path)
		if !ok {
			continue
		}
		if strings.HasSuffix(path, ".s") {
			comments, function := scanAssembly(f.text)
			if !function {
				continue
			}
			f.constraints = constraintsAmong(comments)
			dir := filepath.Dir(path)
			if _, ok := goFiles[dir]; !ok {
				goFiles[dir] = goFilesIn(dir)
			}
			f.beside = goFiles[dir]
			for _, g := range f.beside {
				f.constraints = append(f.constraints, g.constraints...)
			}
		} else {
			parsed := f.parse(0)
			if parsed == nil || !slices.ContainsFunc(parsed.Decls, declares) {
				continue
			}
			f.constraints = constraintLines(parsed)
		}
		if b, ok := otherBuild(this, bare, f); ok {
			b.File = path
			out = append(out, b)
		}
	}
	return out
}

// BuildsBeside returns a function that finds a build which has a file, among those of
// OtherBuilds for the files that this one leaves out, the one with most of them first.
func BuildsBeside(tags, leftOut []string) func(path string) (OtherBuild, bool) {
	builds := DistinctBuilds(OtherBuilds(tags, leftOut))
	if len(builds) == 0 {
		return func(string) (OtherBuild, bool) { return OtherBuild{}, false }
	}
	this := fileContext(ReadGoEnv(Options{}), tags)
	return func(path string) (OtherBuild, bool) {
		f, ok := readExcluded(path)
		if !ok {
			return OtherBuild{}, false
		}
		for _, b := range builds {
			if f.in(b.on(this)) {
				return b, true
			}
			withCgo := OtherBuild{Env: append(slices.Clone(b.Env), "CGO_ENABLED=1"), Tags: b.Tags}
			if !slices.Contains(b.Env, "CGO_ENABLED=0") && f.in(withCgo.on(this)) {
				return withCgo, true
			}
		}
		return OtherBuild{}, false
	}
}

// on returns the build that these settings make of another one.
func (b OtherBuild) on(ctxt gobuild.Context) gobuild.Context {
	for _, setting := range b.Env {
		// Without a word, go has no cgo for another system. CGO_ENABLED is the last one.
		switch name, value, _ := strings.Cut(setting, "="); name {
		case "GOOS":
			ctxt.GOOS, ctxt.CgoEnabled = value, false
		case "GOARCH":
			ctxt.GOARCH, ctxt.CgoEnabled = value, false
		case "CGO_ENABLED":
			ctxt.CgoEnabled = value == "1"
		}
	}
	if b.Tags != nil {
		ctxt.BuildTags = b.Tags
	}
	return ctxt
}

// DistinctBuilds returns the builds without their files, the one with most of them first.
func DistinctBuilds(of []OtherBuild) []OtherBuild {
	key := func(b OtherBuild) string { return strings.Join(b.Env, " ") + "\x00" + strings.Join(b.Tags, ",") }
	var out []OtherBuild
	number := map[string]int{}
	for _, b := range of {
		if number[key(b)]++; number[key(b)] == 1 {
			out = append(out, OtherBuild{Env: b.Env, Tags: b.Tags})
		}
	}
	// Of those with as many files, the one for Linux, which is what CI mostly runs.
	other := func(b OtherBuild) int {
		if slices.Contains(b.Env, "GOOS=linux") {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b OtherBuild) int {
		return cmp.Or(cmp.Compare(number[key(b)], number[key(a)]), cmp.Compare(other(a), other(b)))
	})
	return out
}

// excluded is a file that a build leaves out.
type excluded struct {
	name string // without its directory
	text []byte
	// usesC says that only a build with cgo has it, whatever its constraints.
	usesC bool
	// constraints are the constraint lines that can name a tag it needs.
	constraints []string
	// beside are the Go files in the directory of assembly. go builds none without one
	// of them.
	beside []excluded
}

func readExcluded(path string) (excluded, bool) {
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return excluded{}, false
	}
	text, err := os.ReadFile(path)
	f := excluded{name: filepath.Base(path), text: text}
	if strings.HasSuffix(path, ".go") && bytes.Contains(text, quotedC) {
		parsed := f.parse(parser.ImportsOnly)
		f.usesC = parsed != nil && usesC(parsed)
	}
	return f, err == nil
}

// goFilesIn returns the files in dir that go takes for Go files.
func goFilesIn(dir string) []excluded {
	entries, _ := os.ReadDir(dir)
	var out []excluded
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		if f, ok := readExcluded(filepath.Join(dir, name)); ok {
			if parsed := f.parse(parser.PackageClauseOnly); parsed != nil {
				f.constraints = constraintLines(parsed)
			}
			out = append(out, f)
		}
	}
	return out
}

func (f *excluded) parse(mode parser.Mode) *ast.File {
	parsed, _ := parser.ParseFile(token.NewFileSet(), f.name, f.text, mode|parser.ParseComments|parser.SkipObjectResolution)
	return parsed
}

// in reports whether a build has the file.
func (f *excluded) in(ctxt gobuild.Context) bool {
	return builds(ctxt, f.name, f.text) && (ctxt.CgoEnabled || !f.usesC) &&
		(f.beside == nil || slices.ContainsFunc(f.beside, func(g excluded) bool { return g.in(ctxt) }))
}

// scanAssembly returns the comments in front of the code of an assembly file, and
// whether it has a function. The tokens of Go are near enough for both.
func scanAssembly(text []byte) (comments []string, function bool) {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(text)), text, func(token.Position, string) {}, scanner.ScanComments)
	for header := true; ; {
		switch _, tok, lit := s.Scan(); {
		case tok == token.EOF:
			return comments, false
		case tok == token.COMMENT:
			if header {
				comments = append(comments, lit)
			}
		case lit == "TEXT":
			return comments, true
		default:
			header = false
		}
	}
}

// declares reports whether a declaration is more than an import.
func declares(d ast.Decl) bool {
	g, ok := d.(*ast.GenDecl)
	return !ok || g.Tok != token.IMPORT
}

// otherBuild returns the build nearest to this one that has a file which this one leaves
// out. bare is the build of a run without settings.
func otherBuild(this, bare gobuild.Context, f excluded) (OtherBuild, bool) {
	if f.in(this) {
		return OtherBuild{}, false // no setting is why it is left out
	}
	try := func(ctxt gobuild.Context, withTags bool) (OtherBuild, bool) {
		if !f.in(ctxt) {
			if !withTags {
				return OtherBuild{}, false
			}
			if ctxt.BuildTags = tagsFor(ctxt, f); len(ctxt.BuildTags) == 0 {
				return OtherBuild{}, false
			}
		}
		b := f.settings(ctxt, this)
		// Whoever set some of this build in front of the command may leave them out next.
		if !f.in(b.on(bare)) {
			b = f.settings(ctxt, this, bare)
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
	elsewhere := func(cgo, withTags bool) (OtherBuild, bool) {
		for _, to := range portsNear(this) {
			to.CgoEnabled = cgo
			if b, ok := try(to, withTags); ok {
				return b, true
			}
		}
		return OtherBuild{}, false
	}
	for _, how := range []struct{ cgo, tags bool }{{false, false}, {true, false}, {false, true}} {
		if b, ok := elsewhere(how.cgo, how.tags); ok {
			return b, true
		}
	}
	if b, ok := try(toggled, true); ok {
		return b, true
	}
	return elsewhere(true, true)
}

// settings returns those of a build that has the file which one of the others does not
// have. That for cgo is there only when the file depends on it.
func (f *excluded) settings(of gobuild.Context, others ...gobuild.Context) OtherBuild {
	var b OtherBuild
	differs := func(from func(gobuild.Context) bool) bool { return slices.ContainsFunc(others, from) }
	if differs(func(o gobuild.Context) bool { return o.GOOS != of.GOOS }) {
		b.Env = append(b.Env, "GOOS="+of.GOOS)
	}
	if differs(func(o gobuild.Context) bool { return o.GOARCH != of.GOARCH }) {
		b.Env = append(b.Env, "GOARCH="+of.GOARCH)
	}
	toggled := of
	toggled.CgoEnabled = !of.CgoEnabled
	if !f.in(toggled) && (len(b.Env) > 0 || differs(func(o gobuild.Context) bool { return o.CgoEnabled != of.CgoEnabled })) {
		value := "0"
		if of.CgoEnabled {
			value = "1"
		}
		b.Env = append(b.Env, "CGO_ENABLED="+value)
	}
	if differs(func(o gobuild.Context) bool { return !slices.Equal(o.BuildTags, of.BuildTags) }) {
		b.Tags = append([]string{}, of.BuildTags...)
	}
	return b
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

// userTags returns the tags to pass with -tags that the constraint lines of a file name
// and ctxt does not have, up to mostTags, or none when go cannot read one of the lines.
func userTags(ctxt gobuild.Context, constraints []string) []string {
	var tags []string
	for _, line := range constraints {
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
func tagsFor(ctxt gobuild.Context, f excluded) []string {
	tags := userTags(ctxt, f.constraints)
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
		if f.in(with) {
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
	var comments []string
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			comments = append(comments, c.Text)
		}
	}
	return constraintsAmong(comments)
}

// constraintsAmong is constraintLines for the comments in front of the code of a file.
func constraintsAmong(comments []string) []string {
	var old []string
	for _, c := range comments {
		if constraint.IsGoBuild(c) {
			return []string{c}
		}
		if constraint.IsPlusBuild(c) {
			old = append(old, c)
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
