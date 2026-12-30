package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// otherBuilds returns the Go files of some modules of a run that only another build has,
// each with one, and the assembly files that one of the rules reads there. targets are
// those whose files count.
func otherBuilds(res *engine.Result, modules []string, targets *engine.Targets, rules func(string) bool) ([]load.OtherBuild, error) {
	var files []string
	for _, m := range modules {
		excluded, err := res.ExcludedIn(m, targets)
		if err != nil {
			return nil, err
		}
		for _, f := range excluded {
			if ok, err := targets.CoversFile(f); err != nil {
				return nil, err
			} else if ok && (strings.HasSuffix(f, ".go") || report.IsAssembly(f) && targets.ReadsAssembly(f, rules)) {
				files = append(files, f)
			}
		}
	}
	return load.OtherBuilds(res.Tags, files), nil
}

// describeOtherBuilds names the files, or some of many, and what to set to build them,
// the one with most of the files first. The files in first are named before the others.
func describeOtherBuilds(first, others []load.OtherBuild, rel func(string) string) (files, builds string) {
	const most = 3
	setting := func(o load.OtherBuild) string { return buildSetting(o.Env, o.Tags) }
	var settings []string
	number := map[string]int{}
	for _, o := range slices.Concat(first, others) {
		s := setting(o)
		if number[s]++; number[s] == 1 {
			settings = append(settings, s)
		}
	}
	// Of those with as many files, the one for Linux, which is what CI mostly runs.
	other := func(s string) int {
		if strings.HasPrefix(s, "GOOS=linux") {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(settings, func(a, b string) int {
		return cmp.Or(cmp.Compare(number[b], number[a]), cmp.Compare(other(a), other(b)))
	})
	others = slices.SortedStableFunc(slices.Values(others), func(a, b load.OtherBuild) int {
		return cmp.Compare(slices.Index(settings, setting(a)), slices.Index(settings, setting(b)))
	})
	var names []string
	for _, o := range slices.Concat(first, others) {
		names = append(names, rel(o.File))
	}
	files = list(names, "and") + " (excluded by its build constraints)"
	switch {
	case len(names) > most:
		files = fmt.Sprintf("%s, such as %s (excluded by their build constraints)", countFiles(slices.Concat(first, others)), list(names[:most], "and"))
	case len(names) > 1:
		files = list(names, "and") + " (excluded by their build constraints)"
	}
	if len(settings) > most {
		return files, "another setting, such as " + list(settings[:most], "or")
	}
	return files, list(settings, "or")
}

// countFiles says how many Go and assembly files there are.
func countFiles(files []load.OtherBuild) string {
	asm := 0
	for _, o := range files {
		if report.IsAssembly(o.File) {
			asm++
		}
	}
	var kinds []string
	if n := len(files) - asm; n > 0 {
		kinds = append(kinds, count(n, "Go file"))
	}
	if asm > 0 {
		kinds = append(kinds, count(asm, "assembly file"))
	}
	return list(kinds, "and")
}

// list joins words as a sentence does.
func list(words []string, last string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + last + " " + words[len(words)-1]
}

// updateFor returns the golyze baseline update that records these findings of a run with
// tags, with the settings that it needs on another system, such as GOOS=linux.
func updateFor(tags []string, found []report.Issue) string {
	command := baseline.UpdateCommand
	if setting := buildSetting(load.SettingsFor(tags, filesOf(found))); setting != "" {
		command = setting + " " + command
	}
	return command
}

// updatesOfRenamed returns, by module, the updateFor of the findings that may be of
// declarations with another name before.
func updatesOfRenamed(res *engine.Result) map[string]string {
	found := map[string][]report.Issue{}
	for _, g := range res.OfBaseline.Renamed {
		found[g.Module] = append(found[g.Module], res.Issues[g.Issue])
	}
	out := map[string]string{}
	for module, issues := range found {
		out[module] = updateFor(res.Tags, issues)
	}
	return out
}

// buildSetting is what goes before a command for a build with these settings of go and
// tags, which stay as they are when nil.
func buildSetting(env, tags []string) string {
	if tags != nil {
		env = append(slices.Clone(env), goFlagsSetting(tags))
	}
	return strings.Join(env, " ")
}

// goFlagsSetting is what goes before a command that is to build with these tags. The
// other flags of GOFLAGS stay.
func goFlagsSetting(tags []string) string {
	return envSetting("GOFLAGS", load.GoFlagsWithTags(tags))
}

// envSetting sets a variable for the command behind it in a POSIX shell.
func envSetting(name, value string) string {
	if !plainFlag.MatchString(value) {
		value = baseline.ShellQuote(value)
	}
	return name + "=" + value
}
