// Command release keeps the release pull request, and tags what it merged.
//
//	release               run by .github/workflows/release.yaml on main
//	release title TITLE   check the title of a pull request
//
// VERSION is the state it works from: a version without a tag was merged and
// is still to be released. So a run that was skipped or failed is made up for
// by the next one, and the title and branch of the pull request do not matter.
//
// It runs with a token that can write to the repository. It uses git, gh and
// the standard library only; TestImports keeps it so.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	branch      = "release/next" // ci.yaml tests this branch on macOS too
	versionFile = "VERSION"
	workflowDir = ".github/workflows"
)

// shipped are the files that reach users. A commit that changes none of them
// does not call for a release, whatever its type.
var shipped = []string{
	"cmd", "golyzemain", "internal", "go.mod", "go.sum",
	":(exclude)*_test.go", ":(exclude,glob)**/testdata/**",
	":(exclude)internal/cachetest", ":(exclude)internal/crashcheck", ":(exclude)internal/scheduled",
	":(exclude)internal/schematest", ":(exclude)internal/uncached", ":(exclude)internal/upstream",
}

func main() {
	var err error
	switch args := os.Args[1:]; {
	case len(args) == 0:
		err = run()
	case len(args) == 2 && args[0] == "title":
		err = checkTitle(args[1])
	default:
		err = errors.New("usage: release | release title TITLE")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run() error {
	last, err := lastTag("HEAD")
	if err != nil {
		return err
	}
	merged, err := versionAt("HEAD")
	if err != nil {
		return err
	}
	// Also before the next tag: a run may have stopped after the last one.
	isDraft, err := draft(last)
	if err != nil {
		return err
	}
	waiting := false
	if last.less(merged) {
		commit, err := taggable(merged)
		if err != nil {
			return err
		}
		if commit == "" {
			fmt.Printf("%s waits for a commit that passes CI\n", merged)
			waiting = true
		} else {
			if err := tag(last, merged, commit); err != nil {
				return err
			}
			last = merged
			if isDraft, err = draft(last); err != nil {
				return err
			}
		}
	}
	if err := publish(last, isDraft); err != nil {
		return err
	}
	// What is merged while a version waits becomes part of that version.
	if waiting {
		return nil
	}
	changes, err := changesBetween(last, "HEAD")
	if err != nil {
		return err
	}
	return propose(last, changes)
}

// tag tags commit with the version that was merged.
func tag(last, merged version, commit string) error {
	if !slices.Contains(last.successors(), merged) {
		return fmt.Errorf("%s has %s after %s; expected one of %v", versionFile, merged, last, last.successors())
	}
	if _, err := output("git", "push", "origin", commit+":refs/tags/"+merged.String()); err != nil {
		return err
	}
	if _, err := output("git", "tag", "--force", merged.String(), commit); err != nil {
		return err
	}
	fmt.Println("tagged", merged, "at", commit)
	return nil
}

// draft drafts the release of v, a tagged version, unless there is one, and
// reports whether it is still a draft. It follows the tag, so that the notes
// cover what the tag holds even when a run stops between the two.
func draft(v version) (bool, error) {
	if v == (version{}) {
		return false, nil
	}
	isDraft, err := output("gh", "release", "view", v.String(), "--json", "isDraft", "--jq", ".isDraft")
	if err == nil || !strings.Contains(err.Error(), "release not found") {
		return isDraft == "true", err
	}
	previous, err := lastTag(v.String() + "^")
	if err != nil {
		return false, err
	}
	changes, err := changesBetween(previous, v.String())
	if err != nil {
		return false, err
	}
	args := []string{"release", "create", v.String(), "--draft", "--verify-tag", "--title", v.String(), "--generate-notes"}
	if previous != (version{}) {
		args = append(args, "--notes-start-tag", previous.String())
	}
	built, err := goNote(v.String())
	if err != nil {
		return false, err
	}
	args = append(args, "--notes", strings.TrimLeft(breakingNotes(changes)+"\n"+built, "\n"))
	_, err = output("gh", args...)
	return true, err
}

// publish hands every version whose release is still a draft to the workflow
// that publishes. An older one is there when its publication failed. GitHub's
// list can leave out a draft made just before, so last comes on its own.
func publish(last version, isDraft bool) error {
	out, err := output("gh", "api", "--paginate", "repos/{owner}/{repo}/releases", "--jq", ".[] | select(.draft).tag_name")
	if err != nil {
		return err
	}
	released, err := versions("HEAD")
	if err != nil {
		return err
	}
	var tags []string
	if isDraft {
		tags = append(tags, last.String())
	}
	for name := range strings.FieldsSeq(out) {
		if v, ok := parseVersion(strings.TrimPrefix(name, "v")); ok && v != last && slices.Contains(released, v) {
			tags = append(tags, name)
		}
	}
	if len(tags) == 0 {
		return nil
	}
	f, err := os.OpenFile(os.Getenv("GITHUB_OUTPUT"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "tags=%s\n", strings.Join(tags, " "))
	return errors.Join(err, f.Close())
}

// propose brings the release pull request in line with changes: it opens,
// updates or closes it.
func propose(last version, changes []change) error {
	// Not `gh pr list --head`: it takes no owner, and the branch of a fork can
	// have the same name.
	open, err := output("gh", "api", "repos/{owner}/{repo}/pulls?state=open&base=main&head={owner}:"+branch, "--jq", ".[0].number // empty")
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		fmt.Println("no change to release after", last)
		if open != "" {
			_, err = output("gh", "pr", "close", open)
		}
		return err
	}
	next, err := last.next(changes)
	if err != nil {
		return err
	}
	if err := pushVersion(next, open != ""); err != nil {
		return err
	}
	title, body := "chore(release): "+next.String(), description(next, changes)
	if open == "" {
		_, err = output("gh", "pr", "create", "--head", branch, "--title", title, "--body", body)
	} else {
		_, err = output("gh", "pr", "edit", open, "--title", title, "--body", body)
	}
	fmt.Println("proposed", next)
	return err
}

// pushVersion makes the release branch one commit on top of HEAD that sets
// VERSION to next. An open pull request that does so already, and nothing else,
// is left alone.
func pushVersion(next version, open bool) error {
	if _, err := output("git", "fetch", "origin", branch); err == nil && open {
		files, err := output("git", "diff", "--name-only", "HEAD...FETCH_HEAD")
		if err != nil {
			return err
		}
		if now, err := versionAt("FETCH_HEAD"); err == nil && now == next && files == versionFile {
			return nil
		}
	}
	if err := os.WriteFile(versionFile, []byte(strings.TrimPrefix(next.String(), "v")+"\n"), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"switch", "--force-create", branch},
		{"add", versionFile},
		{"commit", "--message", "chore(release): " + next.String()},
		{"push", "--force", "origin", branch},
	} {
		if _, err := output("git", args...); err != nil {
			return err
		}
	}
	return nil
}

type version [3]int

var semver = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

func parseVersion(s string) (version, bool) {
	m := semver.FindStringSubmatch(s)
	if m == nil {
		return version{}, false
	}
	var v version
	for i := range v {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return version{}, false
		}
		v[i] = n
	}
	return v, true
}

func (v version) String() string { return fmt.Sprintf("v%d.%d.%d", v[0], v[1], v[2]) }

func (v version) less(w version) bool { return slices.Compare(v[:], w[:]) < 0 }

// successors are the versions that may follow v. Tags cannot be taken back, so
// a slip in VERSION must not skip any.
func (v version) successors() []version {
	return []version{{v[0], v[1], v[2] + 1}, {v[0], v[1] + 1, 0}, {v[0] + 1, 0, 0}}
}

// next is the version for changes after v. v0.0.x is for trying the release
// itself, so only a person's change of VERSION leaves it.
func (v version) next(changes []change) (version, error) {
	if v[0] > 0 {
		return version{}, fmt.Errorf("how the version goes up after %s is not decided; set %s by hand", v, versionFile)
	}
	minor := slices.ContainsFunc(changes, func(c change) bool { return c.breaking || c.kind == "feat" })
	if minor && v[1] > 0 {
		return v.successors()[1], nil
	}
	return v.successors()[0], nil
}

type change struct {
	kind, subject string
	breaking      bool
}

var (
	header   = regexp.MustCompile(`^([a-z]+)(?:\([^()]+\))?(!)?: \S.*$`)
	breaking = regexp.MustCompile(`(?m)^BREAKING[ -]CHANGE: `)

	releasing = []string{"feat", "fix", "perf", "revert"}
	other     = []string{"build", "chore", "ci", "docs", "refactor", "style", "test"}
)

// parse reads a commit message, and reports false for one that does not
// follow Conventional Commits.
func parse(message string) (change, bool) {
	subject, body, _ := strings.Cut(message, "\n")
	subject = strings.TrimSpace(subject)
	m := header.FindStringSubmatch(subject)
	if m == nil || !slices.Contains(releasing, m[1]) && !slices.Contains(other, m[1]) {
		return change{}, false
	}
	return change{kind: m[1], subject: subject, breaking: m[2] == "!" || breaking.MatchString(body)}, true
}

// checkTitle refuses a pull request title that parse would not understand as
// the commit it becomes: the change would be missing from the next version.
func checkTitle(title string) error {
	if _, ok := parse(title); ok {
		return nil
	}
	return fmt.Errorf(`the title %q does not follow Conventional Commits
Change it to "type: summary" or "type(scope): summary", with "!" before the colon for a breaking change.
These types make a release when golyze itself changes: %s
These do not: %s`, title, strings.Join(releasing, ", "), strings.Join(other, ", "))
}

func breakingNotes(changes []change) string {
	lines := list(changes, func(c change) bool { return c.breaking })
	if lines == "" {
		return ""
	}
	return "## Breaking changes\n\n" + lines
}

// goNote names the Go that builds the commit. Go rules can run on it too, instead
// of the user's (see GOLYZE_RULE_BUILD in docs/cli.md).
func goNote(commit string) (string, error) {
	mod, err := output("git", "show", commit+":go.mod")
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(`(?m)^toolchain go(\S+)$`).FindStringSubmatch(mod)
	if m == nil {
		return "", errors.New("go.mod has no toolchain line")
	}
	return "Built with Go " + m[1] + ".\n", nil
}

// description is the body of the release pull request.
func description(next version, changes []change) string {
	text := "Merging this releases " + next.String() + ", once CI passes on `main`.\n"
	if notes := breakingNotes(changes); notes != "" {
		text += "\n" + notes
	}
	if lines := list(changes, func(c change) bool { return !c.breaking }); lines != "" {
		text += "\n## Changes\n\n" + lines
	}
	return text
}

func list(changes []change, keep func(change) bool) string {
	var lines strings.Builder
	for _, c := range changes {
		if keep(c) {
			lines.WriteString("- " + c.subject + "\n")
		}
	}
	return lines.String()
}

// lastTag is the highest version tag in the history of a commit, or v0.0.0.
func lastTag(commit string) (version, error) {
	var last version
	tagged, err := versions(commit)
	for _, v := range tagged {
		if last.less(v) {
			last = v
		}
	}
	return last, err
}

// versions are those with a tag in the history of a commit.
func versions(commit string) ([]version, error) {
	out, err := output("git", "tag", "--merged", commit, "--list", "v*")
	var tagged []version
	for name := range strings.FieldsSeq(out) {
		if v, ok := parseVersion(strings.TrimPrefix(name, "v")); ok {
			tagged = append(tagged, v)
		}
	}
	return tagged, err
}

// versionAt reads VERSION at a commit, and is v0.0.0 before the first release
// adds the file.
func versionAt(commit string) (version, error) {
	name, err := output("git", "ls-tree", "--name-only", commit, "--", versionFile)
	if err != nil || name == "" {
		return version{}, err
	}
	text, err := output("git", "show", commit+":"+versionFile)
	if err != nil {
		return version{}, err
	}
	v, ok := parseVersion(text)
	if !ok {
		return version{}, fmt.Errorf("%s at %s holds %q; write a version such as 0.1.0", versionFile, commit, text)
	}
	return v, nil
}

// changesBetween reads the commits after last up to a commit that call for a
// release, oldest first. Commits are separated by NUL, which a commit message
// cannot contain.
func changesBetween(last version, commit string) ([]change, error) {
	span := commit
	if last != (version{}) {
		span = last.String() + ".." + commit
	}
	args := []string{"log", "--first-parent", "--reverse", "-z", "--format=%B", span, "--"}
	out, err := output("git", append(args, shipped...)...)
	if err != nil {
		return nil, err
	}
	var changes []change
	for message := range strings.SplitSeq(out, "\x00") {
		if c, ok := parse(message); ok && (c.breaking || slices.Contains(releasing, c.kind)) {
			changes = append(changes, c)
		}
	}
	return changes, nil
}

// taggable is the oldest commit with v in VERSION whose CI passed on main, or
// empty when there is none yet. GitHub refuses a tag from a workflow's token on
// a commit whose workflows differ from those on main, so such a commit is
// passed over for a later one.
func taggable(v version) (string, error) {
	out, err := output("git", "log", "--first-parent", "--format=%H", "--", versionFile)
	if err != nil {
		return "", err
	}
	first := ""
	for commit := range strings.FieldsSeq(out) {
		if got, err := versionAt(commit); err != nil || got != v {
			break
		}
		first = commit
	}
	if first == "" {
		return "", fmt.Errorf("no commit brought %s into %s", v, versionFile)
	}
	later, err := output("git", "rev-list", "--first-parent", "--reverse", first+"..HEAD")
	if err != nil {
		return "", err
	}
	workflows, err := output("git", "rev-parse", "HEAD:"+workflowDir)
	if err != nil {
		return "", err
	}
	for _, commit := range append([]string{first}, strings.Fields(later)...) {
		if got, err := output("git", "rev-parse", commit+":"+workflowDir); err != nil || got != workflows {
			continue
		}
		// A pull request can run CI on the same commit, so only pushes to main count.
		passed, err := output("gh", "api", "--method", "GET", "repos/{owner}/{repo}/actions/workflows/ci.yaml/runs",
			"--raw-field", "head_sha="+commit, "--raw-field", "event=push", "--raw-field", "branch=main",
			"--jq", `any(.workflow_runs[]; .conclusion == "success")`)
		if err != nil {
			return "", err
		}
		if passed == "true" {
			return commit, nil
		}
	}
	return "", nil
}

func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}
