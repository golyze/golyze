package load

import (
	"go/ast"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
)

// SettingsFor returns what to set for go, on any system, for its build to have all of
// these files, which this build has: settings such as GOOS=linux, and all tags of the
// build, or nil when none has to be set. There is nothing to set for files that every
// build has. The tags of a configuration are in every build of it.
func SettingsFor(tags, files []string) (env, withTags []string) {
	if len(files) == 0 {
		return nil, nil
	}
	this := fileContext(ReadGoEnv(Options{}), tags)
	var stay settings
	cgo := false
	for _, path := range files {
		name := filepath.Base(path)
		src, err := os.ReadFile(path)
		if err != nil || !builds(this, name, src) {
			continue // such as go.mod
		}
		s := needed(this, name, src)
		stay = settings{stay.os || s.os, stay.arch || s.arch, stay.tags || s.tags}
		toggled := this
		toggled.CgoEnabled = !this.CgoEnabled
		cgo = cgo || leavesOut(toggled, path)
	}
	if stay.os {
		env = append(env, "GOOS="+this.GOOS)
	}
	if stay.arch {
		env = append(env, "GOARCH="+this.GOARCH)
	}
	switch {
	case cgo && !this.CgoEnabled:
		env = append(env, "CGO_ENABLED=0")
	case cgo && len(env) > 0:
		// go turns it off for another system without a word, and else has it on.
		env = append(env, "CGO_ENABLED=1")
	}
	if stay.tags {
		withTags = append([]string{}, this.BuildTags...)
	}
	return env, withTags
}

// settings says which of those of a build stay in another one.
type settings struct{ os, arch, tags bool }

// needed returns the fewest settings of this build that have to stay for another one to
// have a file.
func needed(this gobuild.Context, name string, src []byte) settings {
	sets := [][]string{this.BuildTags}
	if GoFlagsSetTags() {
		sets = append(sets, subsets(tagsIn(name, src))...)
	}
	always := func(stay settings) bool {
		for _, to := range append(portsNear(this), this) {
			if stay.os && to.GOOS != this.GOOS || stay.arch && to.GOARCH != this.GOARCH {
				continue
			}
			for i, tags := range sets {
				if to.BuildTags = tags; (i == 0 || !stay.tags) && !builds(to, name, src) {
					return false
				}
			}
		}
		return true
	}
	for _, tags := range []bool{false, true} {
		for _, stay := range []settings{{}, {os: true}, {arch: true}, {os: true, arch: true}} {
			if stay.tags = tags; always(stay) {
				return stay
			}
		}
	}
	return settings{}
}

// tagsIn returns the tags that a file names.
func tagsIn(name string, src []byte) []string {
	f, _ := parser.ParseFile(token.NewFileSet(), name, src, parser.PackageClauseOnly|parser.ParseComments)
	if f == nil {
		f = &ast.File{}
	}
	return userTags(gobuild.Context{}, constraintLines(f))
}

func subsets(tags []string) [][]string {
	out := [][]string{nil}
	for _, tag := range tags {
		for _, s := range out {
			out = append(out, append([]string{tag}, s...))
		}
	}
	return out
}
