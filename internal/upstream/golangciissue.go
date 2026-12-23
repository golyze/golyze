package upstream

import (
	"fmt"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/scheduled"
)

// Limits of the issue: a body of 60000 bytes is cut, and the text after the
// changes has to stay.
const (
	maxChanges  = 40000 // bytes of the changes without their diffs
	maxDiffs    = 12000 // bytes of all diffs
	maxDiffLine = 60    // lines of one
)

// issue describes the changes to the person or agent that decides about them.
// Everything that comes from golangci-lint goes through scheduled.Code.
func (s *golangciState) issue() scheduled.Issue {
	code := scheduled.Code
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	pinned := s.records.GolangciLint
	if len(s.Changes) > 0 {
		line("golangci-lint changed something that golyze has too, for the people who migrate from it. golyze does not have to match it: follow each change, or record why not.\n")
	}
	line("- golyze was last reviewed against golangci-lint %s, which `%s` and `bench/corpus.json` pin.", code(pinned.Version), LintersFile)
	at := ""
	if s.Commit != "" {
		at = ", commit " + code(s.Commit)
	}
	more := ""
	if s.URL != "" {
		more = fmt.Sprintf(" [Everything that changed](%s)", s.URL)
	}
	line("- This issue lists what changed since, up to %s on `%s`%s, from %s.%s", code(s.Latest.Version), s.To, at, s.Latest.Time.UTC().Format(time.DateOnly), more)
	if s.Release.Version != "" {
		line("- The latest release is %s, from %s. A configuration can already use what it has; later changes are in no release yet.", code(s.Release.Version), s.Release.Time.UTC().Format(time.DateOnly))
	}
	line("- Left out: formatters, and new versions of the linters, which golyze follows by itself.")
	if s.Incomplete {
		line("\n**A part of the check failed**, so the latest release or a failed build may be missing here. The issue about changes that could not be checked has the error.")
	}

	if s.Broken != "" {
		line("\n## The pinned revision no longer builds\n")
		line("golyze has newer versions of some linters than the pinned golangci-lint, which does not build with them. `bench diff` and `bench compat` cannot compare golyze with it until the pin moves to a revision that does, whether or not anything is listed below.\n")
		line("%s", scheduled.CodeBlock("text", scheduled.Shorten(s.Broken, 2000)))
	}
	if len(s.Changes) > 0 {
		line("\n## Changes")
		s.changes(line)
	}
	s.done(line)
	return scheduled.Issue{Key: golangciKey, Title: "Review what golangci-lint changed", Body: strings.TrimSpace(b.String())}
}

func (s *golangciState) changes(line func(string, ...any)) {
	left, diffs := maxChanges, maxDiffs
	heading := ""
	for i, c := range s.Changes {
		text := fmt.Sprintf("- %s: %s", scheduled.Code(c.Item), c.Text)
		if left -= len(text); left < 0 {
			line("\n%d more changes are left out here. The command in [CONTRIBUTING.md](%s#the-daily-check-of-golangci-lint) lists them.", len(s.Changes)-i, contributing)
			return
		}
		under := "Several linters"
		if len(c.Linters) > 0 {
			under = scheduled.Code(strings.Join(c.Linters, ", "))
		}
		if under != heading {
			heading = under
			line("\n### %s\n", heading)
		}
		line("%s", text)
		if c.Diff == "" {
			continue
		}
		diff, cut := firstLines(c.Diff, maxDiffLine)
		if diffs -= len(diff); diffs < 0 {
			continue
		}
		if cut > 0 {
			diff += fmt.Sprintf("... %d more lines", cut)
		}
		line("\n<details><summary>Difference</summary>\n\n%s\n\n</details>\n", scheduled.CodeBlock("diff", diff))
	}
}

// firstLines returns up to n lines of text, and how many it left out.
func firstLines(text string, n int) (string, int) {
	lines := strings.SplitAfter(strings.TrimRight(text, "\n")+"\n", "\n")
	lines = lines[:len(lines)-1]
	if len(lines) <= n {
		return text, 0
	}
	return strings.Join(lines[:n], ""), len(lines) - n
}

// done says what closes the issue.
func (s *golangciState) done(line func(string, ...any)) {
	code := scheduled.Code
	version, commit := s.Latest.Version, "the commit of that version"
	if s.Commit != "" {
		commit = code(s.Commit)
	}

	line("\n## When it is done\n")
	closes := "when the reviewed revision moves to one that builds"
	if len(s.Changes) > 0 {
		line("Each entry above is settled in one of two ways:\n")
		line("- **golyze follows it**, in the linter, in its options and defaults, or in `golyze migrate golangci-lint`.")
		line("- **A record says why golyze does not follow it**, under the name of the entry in `%s`. It comes back when golangci-lint changes it again.\n", LintersFile)
		line("%s\n", scheduled.CodeBlock("yaml", fmt.Sprintf("golangci-lint:\n  exceptions:\n    %s:\n      version: %s\n      reason: <why golyze does not follow it>", s.Changes[0].Item, version)))
		if s.Broken == "" {
			closes = "when every entry has a record, or when all are settled and the reviewed revision moves"
		} else {
			closes = "when every entry is settled and the reviewed revision moves to one that builds"
		}
	}
	if version == s.records.GolangciLint.Version {
		line("The issue closes by itself %s. golangci-lint has none after the pinned one yet.", closes)
		return
	}
	line("The issue closes by itself %s. The pull request that moves the reviewed revision, `golangci-lint.version` in `%s`, to %s also moves the pin, `rev` of golangci-lint in `bench/corpus.json`, to %s. `go test ./internal/upstream` fails when the two differ.",
		closes, LintersFile, code(version), commit)
}
