package upstream

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/scheduled"
)

const contributing = "https://github.com/golyze/golyze/blob/main/CONTRIBUTING.md"

// maxListed is the number of files or items that one list of an issue names.
const maxListed = 150

// issue describes the upstream to the person or agent that updates the copy.
// Everything that comes from upstream goes through scheduled.Code.
func (u *upstreamState) issue() scheduled.Issue {
	code := scheduled.Code
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	copies := "the copy of " + u.Copies[0]
	if len(u.Copies) > 1 {
		copies = "the copies of " + u.Module
	}
	var ids []string
	for _, name := range slices.Sorted(maps.Keys(u.Vulnerabilities)) {
		for _, v := range u.Vulnerabilities[name] {
			if !slices.Contains(ids, v.ID) {
				ids = append(ids, v.ID)
			}
		}
	}
	title := fmt.Sprintf("Update %s to %s", copies, revision(u.Latest.Version))
	if len(ids) > 0 {
		title = fmt.Sprintf("Known vulnerability in %s: %s", copies, scheduled.Shorten(strings.Join(ids, ", "), 100))
	}

	for _, name := range u.Copies {
		c := u.records.Copies[name]
		at := path.Join(CopiesDir, name)
		if c.Reviewed == nil {
			line("- `%s` is a copy of %s %s.", at, code(u.Module), code(c.Version))
		} else {
			line("- `%s` is a copy of %s %s. The changes up to %s do not matter for it, says `%s`: %s", at, code(u.Module), code(c.Version), code(c.Reviewed.Version), CopiesFile, c.Reviewed.Reason)
		}
	}
	if u.Latest.Version != "" {
		what := "release"
		if u.Latest.Untagged() {
			what = "commit"
		}
		more := ""
		if u.URL != "" {
			more = fmt.Sprintf(" [Everything that changed upstream](%s)", u.URL)
		}
		line("- The latest %s is %s, from %s.%s", what, code(strings.TrimSpace(u.Latest.Module.Module+" "+u.Latest.Version)), u.Latest.Time.UTC().Format(time.DateOnly), more)
	}
	if u.Imported != "" {
		stays := "each copy stays at its version above"
		if len(u.Copies) == 1 {
			stays = "the copy stays at " + code(u.oldest())
		}
		line("- golyze also imports the module itself, at %s. Renovate updates that import separately, in a pull request that does not touch the copy: %s until it is updated by hand.", code(u.Imported), stays)
	}
	if len(u.Linters) > 0 {
		line("- Linters of golyze that use it: %s", code(strings.Join(u.Linters, ", ")))
	}
	if u.Incomplete {
		line("\n**A part of the check failed**, so this list may lack something. The issue about copies that could not be checked has the error.")
	}

	if u.vulnerable() {
		line("\n## Known vulnerabilities\n")
		for _, name := range slices.Sorted(maps.Keys(u.Vulnerabilities)) {
			for _, v := range u.Vulnerabilities[name] {
				fixed := "no version fixes it yet"
				if len(v.Fixed) > 0 {
					fixed = "fixed in " + code(strings.Join(v.Fixed, ", "))
				}
				also := ""
				if len(v.Aliases) > 0 {
					also = " (" + code(strings.Join(v.Aliases, ", ")) + ")"
				}
				line("- `%s` has %s%s, %s: %s", path.Join(CopiesDir, name), vulnerabilityLink(v.ID), also, fixed, code(scheduled.Shorten(v.Summary, 300)))
			}
		}
	}

	for _, name := range u.Copies {
		u.files(line, name)
	}
	if len(u.Added) > 0 && u.changed() {
		line("\n## New files next to copied ones\n")
		list(line, u.Added, func(f string) string { return code(f) })
	}
	if len(u.NewItems)+len(u.OldItems) > 0 {
		line("\n## Rules and options\n\nBetween %s and %s:\n", code(u.ItemsFrom), code(u.Latest.Version))
		list(line, u.NewItems, func(i Item) string {
			text := fmt.Sprintf("New: %s, in %s", code(string(i)), code(u.ItemsAt[i]))
			if p := u.records.Options[u.Module].covered(i); p != "" {
				text += fmt.Sprintf(". golyze needs no change: `%s` has %s", OptionsFile, code(string(p)))
			}
			return text
		})
		list(line, u.OldItems, func(i Item) string { return "Removed: " + code(string(i)) })
	}

	if u.changed() {
		line("\n## Findings\n")
		if why := u.incomparable(); why != "" {
			line("**The findings could not be compared**, so they may differ: %s.", why)
		} else {
			line("golangci-lint ran %s with every rule on, once with %s and once with %s of the module.\n\n%s",
				code(strings.Join(u.Linters, ", ")), code(u.oldest()), code(u.Latest.Version), scheduled.FindingsMark)
		}
	}
	u.done(line)
	return scheduled.Issue{Key: u.Module, Title: title, Body: strings.TrimSpace(b.String())}
}

// files lists the changed files of a copy, those that golyze changed too first.
func (u *upstreamState) files(line func(string, ...any), name string) {
	var both, rest []FileChange
	for _, f := range u.Files[name] {
		if slices.ContainsFunc(slices.Collect(maps.Values(f.In)), func(change string) bool { return change != "" }) {
			both = append(both, f)
		} else {
			rest = append(rest, f)
		}
	}
	if len(both)+len(rest) == 0 {
		return
	}
	line("\n## Changed files that `%s` has\n\nBetween %s and %s, %d changed.", path.Join(CopiesDir, name),
		scheduled.Code(u.records.Copies[name].Since().Version), scheduled.Code(u.Latest.Version), len(both)+len(rest))
	describe := func(f FileChange) string {
		text := scheduled.Code(f.Path)
		if f.Removed {
			text += " (removed)"
		}
		for _, in := range slices.Sorted(maps.Keys(f.In)) {
			if in != path.Join(CopiesDir, name, f.Path) {
				text += fmt.Sprintf(", in `%s`", in)
			}
			if change := f.In[in]; change != "" {
				text += ": " + change
			}
		}
		return text
	}
	if len(both) > 0 {
		line("\ngolyze changed these too, and its change has to be made again:\n")
		list(line, both, describe)
	}
	if len(rest) > 0 {
		if len(both) > 0 {
			line("\nThe others are as they are upstream:")
		}
		line("")
		list(line, rest, describe)
	}
}

func list[T any](line func(string, ...any), items []T, describe func(T) string) {
	for _, i := range items[:min(len(items), maxListed)] {
		line("- %s", describe(i))
	}
	if len(items) > maxListed {
		line("- %d more", len(items)-maxListed)
	}
}

// done says what closes the issue.
func (u *upstreamState) done(line func(string, ...any)) {
	line("\n## When it is done\n")
	if u.changed() {
		line("One of these, for each copy above:\n")
		line("- **The copy is updated** to %s, as [CONTRIBUTING.md](%s#record-a-copy) says. `go test ./internal/upstream` names the records that the update needs.", scheduled.Code(u.Latest.Version), contributing)
		line("- **The changes do not matter for the copy**, and its entry in `%s` says why:\n", CopiesFile)
		line("  ```yaml\n  reviewed:\n    version: %s\n    reason: <why golyze does not need them>\n  ```", u.Latest.Version)
	}
	if u.vulnerable() {
		line("\nFor each vulnerability, also when the changes were reviewed: the copy is updated to a version that fixes it, or its entry in `%s` says why it does not matter:\n", CopiesFile)
		id := ""
		for _, v := range u.Vulnerabilities {
			id = min(v[0].ID, id)
			if id == "" {
				id = v[0].ID
			}
		}
		line("```yaml\nvulnerabilities:\n  %s: <why it does not matter for the copy>\n```", id)
	}
}

func vulnerabilityLink(id string) string {
	return fmt.Sprintf("[%s](https://osv.dev/vulnerability/%s)", id, id)
}

var (
	githubRepo = regexp.MustCompile(`^https://github\.com/[\w.-]+/[\w.-]+$`)
	gitRef     = regexp.MustCompile(`^[\w./-]+$`)
)

// compareURL returns the page that shows what changed, if GitHub has it.
func compareURL(from, to Source) string {
	repo := strings.TrimSuffix(from.Origin.URL, ".git")
	if from.Origin.URL != to.Origin.URL || !githubRepo.MatchString(repo) {
		return ""
	}
	ref := func(s Source) string {
		if tag, ok := strings.CutPrefix(s.Origin.Ref, "refs/tags/"); ok {
			return tag
		}
		return s.Origin.Hash
	}
	if !gitRef.MatchString(ref(from)) || !gitRef.MatchString(ref(to)) {
		return ""
	}
	return fmt.Sprintf("%s/compare/%s...%s", repo, ref(from), ref(to))
}
