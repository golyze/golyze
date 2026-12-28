package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// noteLeftOut says below each finding about a name that does not exist which file
// that the build leaves out declares it, and below the first one for each tag how to
// set it. next returns that for all tags of the build. It reports whether it named a
// tag, and reads nothing when no name is missing.
func noteLeftOut(issues []report.Issue, tags []string, rel func(string) string, next func(tags []string) string) bool {
	names := map[int]load.Missing{}
	var missing []load.Missing
	for i, is := range issues {
		if is.Undefined == "" {
			continue
		}
		parts := strings.Split(is.Undefined, "\x00")
		if len(parts) != 4 {
			continue
		}
		m := load.Missing{Dir: parts[0], Package: parts[1], Type: parts[2], Name: parts[3]}
		// The test files of another package declare nothing for this one.
		file := is.Written().Filename
		m.Tests = strings.HasSuffix(file, "_test.go") && filepath.Dir(file) == m.Dir
		names[i] = m
		missing = append(missing, m)
	}
	if len(missing) == 0 {
		return false
	}
	found := load.FindOutside(tags, missing)
	said := map[string]bool{}
	for i := range issues {
		o, ok := found[names[i]]
		if !ok {
			continue
		}
		var why []string
		if o.ByName {
			why = append(why, "its file name")
		}
		if o.Constraint != "" {
			why = append(why, o.Constraint)
		}
		leaves := "leaves"
		if len(why) > 1 {
			leaves = "leave"
		}
		more := ""
		switch {
		case o.More == 1:
			more = "; 1 other file declares it too"
		case o.More > 1:
			more = fmt.Sprintf("; %d other files declare it too", o.More)
		}
		issues[i].AddNote(fmt.Sprintf("%s declares %s, but %s %s it out of this build%s", rel(o.File), names[i].Name, strings.Join(why, " and "), leaves, more))
		if len(o.Tags) == 0 {
			continue
		}
		if line := next(o.Tags); !said[line] {
			said[line] = true
			issues[i].AddNote("next: " + line)
		}
	}
	return len(said) > 0
}

// tagsForRun returns how to have the runs of res build with these tags.
func tagsForRun(res *engine.Result, rel func(string) string) func(tags []string) string {
	return func(tags []string) string {
		once := "run golyze with " + goFlagsSetting(tags)
		// A -tags in GOFLAGS counts in place of builds. A new .golyze.yaml with only
		// builds would turn off the rules that apply without one.
		if len(res.Configs) == 0 || load.GoFlagsSetTags() {
			return once
		}
		in := rel(res.Configs[0])
		if len(res.Configs) > 1 {
			in = "each .golyze.yaml of the run"
		}
		return fmt.Sprintf("set `builds: { %s }` in %s, or %s", defaultBuild(tags), in, once)
	}
}

// goFlagsSetting is what goes before a command that is to build with these tags. The
// other flags of GOFLAGS stay.
func goFlagsSetting(tags []string) string {
	value := load.GoFlagsWithTags(tags)
	if strings.ContainsAny(value, " \"'$`\\") {
		value = baseline.ShellQuote(value)
	}
	return "GOFLAGS=" + value
}

// defaultBuild is the entry for these tags in the builds of a .golyze.yaml.
func defaultBuild(tags []string) string {
	return "default: { tags: [" + strings.Join(tags, ", ") + "] }"
}
