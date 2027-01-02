// Package scheduled holds what the scheduled checks of the repository share.
// A check writes a Report, a job that does nothing else turns it into issues
// (Sync). CI of pull requests warns when the last run of a scheduled workflow
// failed, or when one stopped running (LastRun).
//
// The package and its commands import only the standard library, so the job that
// may write issues runs no code of the linters.
package scheduled

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Report is what a check found. Sync makes the issues of the check match it.
type Report struct {
	// Check names the check. Each check has issues of its own.
	Check string
	// Subject is what the check looks at, in the plural.
	Subject string
	// Issues are what needs one.
	Issues []Issue
	// Keep are keys that the check did not look at: their issues stay as they are.
	Keep []string `json:",omitempty"`
	// Failed are keys that could not be checked, or not completely. An issue of
	// its own lists them, and theirs stay as they are unless Issues has them.
	Failed []Failure `json:",omitempty"`
	// Advice ends the sentence "If the error stays, ..." of that issue. The
	// default is for a check of other projects.
	Advice string `json:",omitempty"`
}

// Issue is one that has to be open.
type Issue struct {
	// Key identifies the issue in later runs of the check.
	Key   string
	Title string
	Body  string
	// Findings, when not empty, names the Findings that Sync writes in place of
	// FindingsMark in Body. Another job may have produced them.
	Findings string `json:",omitempty"`
}

// FindingsMark is the line of Issue.Body, with nothing else on it, that Sync
// replaces.
const FindingsMark = "<!-- findings -->"

// Failure is something that a check could not look at.
type Failure struct{ Key, Error string }

// unchecked is the key of the issue that lists Report.Failed.
const unchecked = "unchecked"

var checkName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// ReadReport reads the file that Report.Write wrote.
func ReadReport(name string) (*Report, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	r := &Report{}
	if err := json.Unmarshal(data, r); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return r, r.validate()
}

// Write writes the report to a file.
func (r *Report) Write(name string) error {
	if err := r.validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(data, '\n'), 0o644)
}

func (r *Report) validate() error {
	if !checkName.MatchString(r.Check) || r.Subject == "" {
		return fmt.Errorf("the report has the check %q and the subject %q: want a name in lower case and a text", r.Check, r.Subject)
	}
	var seen map[string]bool
	add := func(key string) error {
		if key == "" || strings.ContainsAny(key, " \t\r\n<>") || seen[key] {
			return fmt.Errorf("the report of %s has the key %q, which is empty, reserved, not one word, or there twice", r.Check, key)
		}
		seen[key] = true
		return nil
	}
	seen = map[string]bool{unchecked: true}
	for _, i := range r.Issues {
		if i.Title == "" || i.Body == "" {
			return fmt.Errorf("the issue %q of %s has no title or no body", i.Key, r.Check)
		}
		if i.Findings != "" && !slices.Contains(strings.Split(i.Body, "\n"), FindingsMark) {
			return fmt.Errorf("the issue %q of %s names findings, and no line of its body is FindingsMark", i.Key, r.Check)
		}
		if err := add(i.Key); err != nil {
			return err
		}
	}
	for _, key := range r.Keep {
		if err := add(key); err != nil {
			return err
		}
	}
	seen = map[string]bool{unchecked: true}
	for _, f := range r.Failed {
		if err := add(f.Key); err != nil {
			return err
		}
	}
	return nil
}

// Code makes text from another project a Markdown code span on one line, in
// which GitHub reads no mention, link, reference or HTML. It cuts a text that no
// name or message needs, so that one line cannot fill an issue.
func Code(text string) string {
	text = Shorten(strings.Join(strings.Fields(text), " "), 1000)
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("`", longest+1)
	if longest == 0 && text != "" {
		return fence + text + fence
	}
	return fence + " " + text + " " + fence
}

// CodeBlock makes text from another project a Markdown code block, for which the
// same goes as for Code. It cuts nothing, so the caller limits the text.
func CodeBlock(language, text string) string {
	// Before the fence is chosen: without the \r, two backticks and one are three.
	text = strings.ReplaceAll(text, "\r", "")
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + language + "\n" + strings.TrimRight(text, "\n") + "\n" + fence
}

// Shorten cuts text to at most n runes.
func Shorten(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "..."
	}
	return text
}
