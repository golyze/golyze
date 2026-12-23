package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	approvals = "rules:\n  errcheck/unchecked-error: error\n  golyze/new-suppression: error\n"
	ignored   = " //golyze:ignore errcheck/unchecked-error best effort"
	// suppressedA has one suppression, at a.go:6.
	suppressedA = "package m\n\nimport \"os\"\n\nfunc A() {\n\tos.Remove(\"a\")" + ignored + "\n}\n"
	entryA      = ".:A:errcheck/unchecked-error"
)

// approveCommands returns the commands that golyze run prints for the
// suppressions without an approval.
func approveCommands(t *testing.T, args ...string) []string {
	t.Helper()
	_, stdout, stderr := run(append([]string{"run"}, args...)...)
	var out []string
	for line := range strings.Lines(stdout) {
		if strings.HasPrefix(line, "\t      ") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	if len(out) == 0 {
		t.Fatalf("no command in stdout %q, stderr %q", stdout, stderr)
	}
	return out
}

// approved runs golyze approve and returns the file it wrote.
func approved(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := run(append([]string{"approve"}, args...)...)
	path := approval.FindString(stdout)
	if code != 0 || path == "" {
		t.Fatalf("golyze approve %q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func notApproved(t *testing.T, want string, args ...string) {
	t.Helper()
	before := tree(t)
	code, stdout, stderr := run(append([]string{"approve"}, args...)...)
	if code != 2 || stdout != "" || !strings.Contains(stderr, want) || len(tree(t)) != len(before) {
		t.Errorf("golyze approve %q: exit %d, stdout %q, stderr %q, want %q", args, code, stdout, stderr, want)
	}
}

// wantFindings is wantRun without the lines of the hints.
func wantFindings(t *testing.T, what string, code int, want string, args ...string) {
	t.Helper()
	for range 2 { // the second answers from the cache
		got, stdout, stderr := run(append([]string{"run"}, args...)...)
		if out := findingLines(stdout); got != code || out != want {
			t.Errorf("%s: golyze run %s: exit %d, want %d\n%swant\n%sstderr: %s", what, strings.Join(args, " "), got, code, out, want, stderr)
		}
	}
}

// findingLines returns the lines of an output but those of the hints.
func findingLines(stdout string) string {
	var out strings.Builder
	for line := range strings.Lines(message.ReplaceAllString(stdout, "$1 $2")) {
		if !strings.HasPrefix(line, "\t") {
			out.WriteString(line)
		}
	}
	return out.String()
}

func TestApprove(t *testing.T) {
	textFormat(t)
	const src = "package db\n\nimport \"os\"\n\ntype Client struct{}\n\nfunc (c *Client) Close() {\n\t//golyze:ignore errcheck/unchecked-error it's `best` effort, $HOME\n\tos.Remove(\"a\")\n}\n"
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "internal/db/client.go": src})
	const at, entry = "internal/db/client.go:8", "internal/db:(*Client).Close:errcheck/unchecked-error"
	const command = "golyze approve '" + entry + "' --reason 'it'\\''s `best` effort, $HOME'"
	const next = "fix the code; if it cannot be fixed, ask the user, and after they agree run:"
	const text = "this suppression is not approved"
	code, stdout, stderr := run("run")
	if want := at + ":18: " + text + " (golyze/new-suppression)\n\tnext: " + next + "\n\t      " + command + "\n"; code != 1 || stdout != want {
		t.Errorf("text: exit %d, stdout\n%swant\n%sstderr %q", code, stdout, want, stderr)
	}
	code, stdout, stderr = run("run", "--format", "agent")
	if want := at + ":18: golyze/new-suppression: " + text + "; next: " + next + " " + command + "\n"; code != 1 || stdout != want {
		t.Errorf("agent: exit %d, stdout\n%swant\n%sstderr %q", code, stdout, want, stderr)
	}
	_, stdout, _ = run("run", "--format", "json")
	var out struct {
		Issues []struct{ Rule, Level, Hint string }
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || len(out.Issues) != 1 || out.Issues[0].Rule != "golyze/new-suppression" || out.Issues[0].Level != "error" || out.Issues[0].Hint != next+"\n"+command {
		t.Errorf("json: %v, %q", err, stdout)
	}

	// The command also works in another directory of the module.
	t.Chdir("internal")
	inDir := approveCommands(t)
	if !slices.Equal(inDir, []string{command}) {
		t.Errorf("in internal: %q, want %q", inDir, command)
	}
	notApproved(t, "matches no packages", "db:(*Client).Close:errcheck/unchecked-error", "--reason", "x")
	t.Chdir("..")
	if code, stdout, stderr = paste(t, command); code != 0 || !strings.HasPrefix(stdout, "approved "+entry+" in .golyze/approvals/") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	data, err := os.ReadFile(approval.FindString(stdout))
	if err != nil {
		t.Fatal(err)
	}
	if want := "suppressions:\n  \"" + entry + "\": 1\nat: \"" + at + "\"\nreason: \"it's `best` effort, $HOME\"\n"; !strings.HasSuffix(string(data), want) {
		t.Errorf("approval:\n%swant\n%s", data, want)
	}
	wantFindings(t, "approved", 0, "")
	notApproved(t, "nothing to approve", entry, "--reason", "again")
}

func TestApproveRefuses(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "a.go": removeA, "bad/b.go": "package bad\n\nfunc (\n"})
	notApproved(t, "--reason", entryA)
	notApproved(t, "--reason", entryA, "--reason", " \n")
	notApproved(t, "is no entry", "A", "--reason", "x")
	notApproved(t, "usage: golyze approve", "--reason", "x")
	// A violation is not a suppression.
	notApproved(t, "there is no suppression of errcheck/unchecked-error in A", entryA, "--reason", "x")
	notApproved(t, "there is no suppression", ".:A:golyze/new-suppression", "--reason", "x")
	notApproved(t, "syntax error", "bad:F:errcheck/unchecked-error", "--reason", "x")
	notApproved(t, "", "../other:F:errcheck/unchecked-error", "--reason", "x")
	notApproved(t, "", "nosuch:F:errcheck/unchecked-error", "--reason", "x")
	if err := os.RemoveAll("bad"); err != nil {
		t.Fatal(err)
	}
	record(t, 0, "recorded 2 findings in FILE\n")
	put(t, map[string]string{"a.go": suppressedA})
	wantFindings(t, "a recorded violation allows no suppression", 1, "a.go:6 golyze/new-suppression\n", ".")
}

func TestNewSuppressionCounts(t *testing.T) {
	textFormat(t)
	two := strings.Replace(suppressedA, "\n}", "\n\tos.Remove(\"b\")"+ignored+"\n}", 1)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "a.go": two})
	if commands := approveCommands(t); len(commands) != 2 || commands[0] != commands[1] {
		t.Errorf("commands %q", commands)
	}
	code, stdout, stderr := run("approve", entryA, "--reason", "best effort")
	if code != 0 || !strings.HasSuffix(stdout, "\n1 more suppression of this entry is not approved yet\n") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	data, _ := os.ReadFile(approval.FindString(stdout))
	if !strings.Contains(string(data), "at: \"a.go:6\"\n") {
		t.Errorf("first approval:\n%s", data)
	}
	if code, stdout, _ := run("run"); code != 1 || strings.Count(stdout, ": 1 of the 2 suppressions of errcheck/unchecked-error in A is not approved (golyze/new-suppression)\n") != 2 {
		t.Errorf("one approved: exit %d, stdout %q", code, stdout)
	}
	if text := approved(t, entryA, "--reason", "best effort"); !strings.Contains(text, "at: \"one of a.go:6, a.go:7\"\n") {
		t.Errorf("second approval:\n%s", text)
	}
	wantFindings(t, "both approved", 0, "")
	if code, _, stderr := run("baseline", "compact"); code != 0 {
		t.Error(stderr)
	}
	three := strings.Replace(two, "\n}", "\n\tos.Remove(\"c\")"+ignored+"\n}", 1)
	put(t, map[string]string{"a.go": three})
	if text := approved(t, entryA, "--reason", "third"); !strings.Contains(text, "at: \"one of a.go:6, a.go:7, a.go:8\"\n") {
		t.Errorf("approval after compact:\n%s", text)
	}

	// Two rules in a comment are two suppressions, and so is a repeated one.
	put(t, map[string]string{"a.go": two + "\nfunc B() {\n\tos.Remove(\"b\") //golyze:ignore errcheck/unchecked-error,gosec/G104 x\n}\n"})
	wantFindings(t, "two rules", 1, "a.go:11 golyze/new-suppression\na.go:11 golyze/new-suppression\n")
}

// Approvals are files of their own, so two branches conflict neither in them nor
// in the number that they add up to.
func TestApprovalsOfTwoBranches(t *testing.T) {
	textFormat(t)
	ownGit(t)
	lines := []string{"package m\n\nimport \"os\"\n\nfunc A() {", "\tos.Remove(\"a\")", "\t_ = 1\n\t_ = 2\n\t_ = 3\n\t_ = 4", "\tos.Remove(\"b\")", "}\n"}
	with := func(first, second string) string {
		l := slices.Clone(lines)
		l[1] += first
		l[3] += second
		return strings.Join(l, "\n")
	}
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  golyze/new-suppression: error\n", "a.go": with("", "")})
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	for branch, src := range map[string]string{"one": with(ignored, ""), "two": with("", ignored)} {
		git(t, "switch", "-q", "-c", branch, "main")
		put(t, map[string]string{"a.go": src})
		approved(t, entryA, "--reason", "the same words")
		wantFindings(t, branch, 0, "")
		commitAll(t)
	}
	git(t, "switch", "-q", "one")
	git(t, "merge", "-q", "--no-edit", "two")
	if data, _ := os.ReadFile("a.go"); string(data) != with(ignored, ignored) {
		t.Fatalf("merged:\n%s", data)
	}
	wantFindings(t, "merged", 0, "")
	git(t, "rm", "-q", "-r", ".golyze")
	wantFindings(t, "without the approvals", 1, "a.go:6 golyze/new-suppression\na.go:11 golyze/new-suppression\n")
}

func TestBaselineRecordsSuppressions(t *testing.T) {
	textFormat(t)
	const whole = "//golyze:ignore-file errcheck/unchecked-error x\npackage m\n\nimport \"os\"\n\nfunc W() {\n\tos.Remove(\"w\")\n}\n"
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "a.go": suppressedA + "\nfunc B() {\n\tos.Remove(\"b\")\n}\n", "w.go": whole})
	const leftOut = "left out 2 suppressions without an approval (golyze/new-suppression)\n"
	record(t, 0, "recorded 1 finding in FILE\n"+leftOut)
	record(t, 0, next+leftOut)
	record(t, 0, "recorded 2 suppressions in FILE\n", "--rules", "golyze/new-suppression")
	record(t, 0, "nothing to record: no finding at the error or warn level and no suppression is outside the baseline\n", "--rules", "golyze/new-suppression")
	record(t, 0, next)
	wantFindings(t, "recorded", 0, "0 findings (1 in the baseline not shown)\n")

	// One more in the same declaration, and in the same file.
	put(t, map[string]string{"a.go": suppressedA + "\nfunc B() {\n\tos.Remove(\"b\")" + ignored + "\n}\n"})
	wantFindings(t, "one more", 1, "a.go:10 golyze/new-suppression\n")
	put(t, map[string]string{"golyze.yaml": "rules:\n  golyze/new-suppression: off\n"})
	record(t, 0, "nothing to record: no finding at the error or warn level and no suppression is outside the baseline\nleft out 3 suppressions where golyze/new-suppression is off\n", "--rules", "golyze/new-suppression")
	record(t, 0, next)
	wantFindings(t, "off", 0, "")
}

func TestNewSuppressionForAFile(t *testing.T) {
	textFormat(t)
	const body = "package m\n\nimport \"os\"\n\nfunc W() {\n\tos.Remove(\"w\")\n}\n"
	const comment = "//golyze:ignore-file errcheck/unchecked-error x\n"
	// The comment for the import is not one for the file, though both are outside
	// every declaration.
	onImport := strings.Replace(body, "import \"os\"", "import \"os\" //golyze:ignore errcheck/unchecked-error x", 1)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "w.go": onImport})
	approved(t, ".:@w.go:errcheck/unchecked-error", "--reason", "x")
	wantFindings(t, "on the import", 1, "w.go:6 errcheck/unchecked-error\n")
	put(t, map[string]string{"w.go": comment + body})
	wantFindings(t, "for the file", 1, "w.go:1 golyze/new-suppression\n")
	const entry = ".:package@w.go:errcheck/unchecked-error"
	if got, want := approveCommands(t), "golyze approve '"+entry+"' --reason 'x'"; !slices.Equal(got, []string{want}) {
		t.Errorf("commands %q, want %q", got, want)
	}
	if code, stdout, stderr := run("baseline", "move", ".:@w.go:errcheck/unchecked-error", entry); code != 2 || stdout != "" {
		t.Errorf("move: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	approved(t, entry, "--reason", "x")
	wantFindings(t, "approved", 0, "")
	put(t, map[string]string{"v.go": comment + strings.ReplaceAll(body, "W()", "V()")})
	wantFindings(t, "another file", 1, "v.go:1 golyze/new-suppression\n")
}

func TestCompactLowersSuppressions(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "a.go": suppressedA, "b.go": "package m\n"})
	approved(t, entryA, "--reason", "x")
	if code, stdout, stderr := run("baseline", "compact"); code != 0 || stdout != "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before, and 1 suppression, 0 fewer\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "compacted", 0, "")
	const none = "package m\n"
	put(t, map[string]string{"a.go": none, "b.go": suppressedA})
	wantFindings(t, "in another file of the package", 0, "")
	put(t, map[string]string{"b.go": none})
	wantFindings(t, "removed", 0, "")
	put(t, map[string]string{"b.go": suppressedA})
	wantFindings(t, "added again before compact", 0, "")
	put(t, map[string]string{"b.go": none})
	if code, stdout, stderr := run("baseline", "compact"); code != 0 || !strings.HasSuffix(stdout, " and 0 suppressions, 1 fewer\n") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{"b.go": suppressedA})
	wantFindings(t, "added again", 1, "b.go:6 golyze/new-suppression\n")

	// With the rule off, compact counts them all the same.
	approved(t, entryA, "--reason", "x")
	put(t, map[string]string{"golyze.yaml": "rules:\n  golyze/new-suppression: off\n"})
	for range 2 {
		if code, _, stderr := run("baseline", "compact"); code != 0 {
			t.Error(stderr)
		}
	}
	put(t, map[string]string{"golyze.yaml": approvals})
	wantFindings(t, "compacted while off", 0, "")
}

func TestMoveSuppressions(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "a.go": suppressedA})
	approved(t, entryA, "--reason", "x")
	put(t, map[string]string{"a.go": strings.Replace(suppressedA, "A()", "Renamed()", 1)})
	const now = ".:Renamed:errcheck/unchecked-error"
	const command = "golyze baseline move '" + entryA + "' '" + now + "'"
	wantFindings(t, "renamed", 1, "a.go:6 golyze/new-suppression\nA is gone from .. If it is Renamed now, run: "+command+"\n")
	code, stdout, stderr := paste(t, command)
	if code != 0 || !strings.HasPrefix(stdout, "moved 1 suppression to "+now+" in ") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "moved", 0, "")
}

// A guard that an agent could turn against itself would be none.
func TestNewSuppressionCannotBeHidden(t *testing.T) {
	textFormat(t)
	// Each has one suppression on line 6 without an approval.
	for name, files := range map[string]map[string]string{
		"a comment":            {"a.go": strings.Replace(suppressedA, "errcheck/unchecked-error", "errcheck/unchecked-error,golyze/new-suppression", 1)},
		"a comment for a file": {"a.go": "//golyze:ignore-file golyze/new-suppression x\n" + strings.Replace(suppressedA, "\n\n", "\n", 1)},
		"feedback":             {"a.go": suppressedA, ".golyze/feedback/1.yaml": "suppressions:\n  \"" + entryA + "\": 1\n"},
		"a violation":          {"a.go": suppressedA, ".golyze/approvals/1.yaml": "violations:\n  \"" + entryA + "\": 9\n  \".:A:golyze/new-suppression\": 9\n"},
		"an approval of it":    {"a.go": suppressedA, ".golyze/approvals/1.yaml": "suppressions:\n  \".:A:golyze/new-suppression\": 9\n"},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals})
			put(t, files)
			if code, stdout, stderr := run("run"); code != 1 || !strings.Contains(stdout, "(golyze/new-suppression)\n") && !strings.Contains(stdout, "golyze/new-suppression cannot be suppressed") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}

// Of the findings of other rules on a line, one is shown, whatever its level.
func TestNewSuppressionBesideAnotherFinding(t *testing.T) {
	textFormat(t)
	for _, level := range []string{"warn", "shadow"} {
		module(t, map[string]string{
			"go.mod": goMod, "a.go": strings.Replace(suppressedA, "errcheck/unchecked-error", "gosec/G104", 1),
			"golyze.yaml": "rules:\n  errcheck/unchecked-error: " + level + "\n  golyze/new-suppression: error\n",
		})
		code, stdout, stderr := run("run")
		if code != 1 || !strings.Contains(stdout, "(golyze/new-suppression)\n") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", level, code, stdout, stderr)
		}
	}
}

func TestNewSuppressionInNestedConfigurations(t *testing.T) {
	textFormat(t)
	in := func(pkg string) string { return strings.Replace(suppressedA, "package m", "package "+pkg, 1) }
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "on/a.go": in("on"), "off/a.go": in("off"), "off/golyze.yaml": "extends: [../golyze.yaml]\nrules:\n  golyze/new-suppression: off\n"})
	wantFindings(t, "one on", 1, "on/a.go:6 golyze/new-suppression\n")
	put(t, map[string]string{"golyze.yaml": "rules:\n  golyze/new-suppression: off\n", "off/golyze.yaml": approvals})
	wantFindings(t, "the other on", 1, "off/a.go:6 golyze/new-suppression\n")
	record(t, 0, "recorded 1 suppression in FILE\nleft out 1 suppression where golyze/new-suppression is off\n", "--rules", "golyze/new-suppression")
	wantFindings(t, "recorded", 0, "")
	// It can be approved where the rule is off, for a configuration that has it on.
	put(t, map[string]string{"ci.yaml": approvals})
	commands := approveCommands(t, "--config", "ci.yaml")
	if want := "golyze approve 'on:A:errcheck/unchecked-error' --config 'ci.yaml' --reason 'best effort'"; !slices.Equal(commands, []string{want}) {
		t.Fatalf("commands %q, want %q", commands, want)
	}
	if code, stdout, stderr := paste(t, commands[0]); code != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "approved for the other configuration", 0, "", "--config", "ci.yaml")
}

func TestRunChangedReportsNewSuppressions(t *testing.T) {
	changedRepo(t)
	textFormat(t)
	withComment := strings.Replace(oldViolation, "(\"a\")", "(\"a\")"+ignored, 1)
	put(t, map[string]string{"golyze.yaml": approvals})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": withComment})
	since := func(what string, code int, contains string, want ...string) {
		t.Helper()
		got, stdout, stderr := run("run", "--changed=HEAD")
		n := strings.Count(stdout, "(golyze/new-suppression)\n")
		if got != code || !strings.Contains(stdout, contains) || len(want) != n {
			t.Errorf("%s: exit %d, want %d and %q\n%s%s", what, got, code, contains, stdout, stderr)
		}
		for _, w := range want {
			if !strings.Contains(stdout, w+":") {
				t.Errorf("%s: no finding at %s:\n%s", what, w, stdout)
			}
		}
	}
	const listed = "new suppression: lib/lib.go:6"
	since("not approved", 1, listed, "lib/lib.go:6")
	put(t, map[string]string{"golyze.yaml": "rules:\n  golyze/new-suppression: off\n"})
	since("off", 0, listed)
	put(t, map[string]string{"golyze.yaml": approvals})
	const entry = "lib:Old:errcheck/unchecked-error"
	approved(t, entry, "--reason", "x")
	since("approved", 0, listed)
	git(t, "rm", "-q", "-r", "--cached", "--ignore-unmatch", ".golyze")
	if err := os.Rename(".golyze", filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatal(err)
	}
	commitAll(t)

	// The one that is there now was there before, whoever approved it.
	since("nothing changed", 0, "0 new")
	work, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(work, link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(link)
	put(t, map[string]string{"lib/other.go": "package lib\n"})
	since("another file, through a link", 0, "0 new")
	t.Chdir(work)
	put(t, map[string]string{"lib/lib.go": "package lib\n\n// A line above it.\n" + strings.TrimPrefix(withComment, "package lib\n")})
	since("moved down", 0, "0 new")
	put(t, map[string]string{"lib/lib.go": strings.Replace(withComment, "Old()", "Renamed()", 1)})
	since("renamed", 0, "0 new")
	more := strings.Replace(withComment, ignored+"\n", ignored+"\n\tos.Remove(\"b\")"+ignored+"\n", 1)
	put(t, map[string]string{"lib/lib.go": more})
	since("one more", 1, "new suppression: lib/lib.go:7", "lib/lib.go:7")

	// An approval that the change adds is for what it adds, not for the old one.
	approved(t, entry, "--reason", "x")
	since("one approved", 0, "0 new")
	put(t, map[string]string{"lib/lib.go": strings.Replace(more, "func Load() {}", "func Load() {\n\tos.Remove(\"c\")"+ignored+"\n}", 1)})
	since("another function", 1, "lib/lib.go:11", "lib/lib.go:11")
}

// The files of two builds can declare the same function. Each build alone would
// find no more than what was approved for the other.
func TestNewSuppressionInTheFileOfAnotherBuild(t *testing.T) {
	changedRepo(t)
	textFormat(t)
	in := func(constraint string) string {
		return "//go:build " + constraint + "\n\n" + strings.Replace(suppressedA, "package m", "package open", 1)
	}
	plain := func(src string) string { return strings.Replace(src, ignored, "", 1) }
	put(t, map[string]string{"golyze.yaml": approvals, "open/a.go": in("!x"), "open/b.go": plain(in("x"))})
	const entry = "open:A:errcheck/unchecked-error"
	approved(t, entry, "--reason", "best effort")
	commitAll(t)
	const old = "lib/lib.go:6 errcheck/unchecked-error\n"
	wantFindings(t, "one approved", 1, old)

	put(t, map[string]string{"open/b.go": in("x")})
	const both = "open/a.go:8 golyze/new-suppression\nopen/b.go:8 golyze/new-suppression\n"
	for _, flags := range []string{"", "-tags=x"} {
		t.Setenv("GOFLAGS", flags)
		wantFindings(t, "one more with GOFLAGS="+flags, 1, old+both)
		if code, stdout, stderr := run("run", "--changed=HEAD"); code != 1 || strings.Count(stdout, "(golyze/new-suppression)\n") != 1 || !strings.Contains(stdout, "open/b.go:8:") {
			t.Errorf("GOFLAGS=%s: exit %d, stdout %q, stderr %q", flags, code, stdout, stderr)
		}
	}
	if text := approved(t, entry, "--reason", "best effort"); !strings.Contains(text, "at: \"one of open/a.go:8, open/b.go:8\"\n") {
		t.Errorf("approval:\n%s", text)
	}
	for _, flags := range []string{"", "-tags=x"} {
		t.Setenv("GOFLAGS", flags)
		wantFindings(t, "both approved with GOFLAGS="+flags, 1, old)
	}
}

func TestApprovalNamesTheCommentWithItsReason(t *testing.T) {
	textFormat(t)
	const line = "\tos.Remove(\"a\") //golyze:ignore errcheck/unchecked-error "
	src := func(lines ...string) string {
		return "package m\n\nimport \"os\"\n\nfunc A() {\n" + strings.Join(lines, "\n") + "\n}\n"
	}
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": approvals, "a.go": src(line+"one", line+"two")})
	want := func(reason, at string) {
		t.Helper()
		if text := approved(t, entryA, "--reason", reason); !strings.Contains(text, "at: \""+at+"\"\n") {
			t.Errorf("approval of %q, want %s:\n%s", reason, at, text)
		}
	}
	want("two", "a.go:7")
	want("another wording", "one of a.go:6, a.go:7")
	// The new one has the line that an approval names.
	put(t, map[string]string{"a.go": src(line+"zero", line+"one", line+"two")})
	want("zero", "a.go:6")
	put(t, map[string]string{"b.go": strings.Replace(src(line+"one", line+"two"), "A()", "B()", 1)})
	if text := approved(t, ".:B:errcheck/unchecked-error", "--reason", "neither"); !strings.Contains(text, "at: \"one of b.go:6, b.go:7\"\n") {
		t.Errorf("approval:\n%s", text)
	}
}

// What another build has is there before the change too, also when only the
// change makes a function of this build share its name.
func TestRunChangedWithTheFilesOfOtherBuilds(t *testing.T) {
	changedRepo(t)
	textFormat(t)
	in := func(constraint, name string) string {
		return "//go:build " + constraint + "\n\n" + strings.NewReplacer("package m", "package open", "A()", name+"()").Replace(suppressedA)
	}
	put(t, map[string]string{"golyze.yaml": approvals, "open/a.go": in("!x", "A"), "open/b.go": in("x", "B")})
	commitAll(t)
	put(t, map[string]string{"open/a.go": in("!x", "B")})
	if code, stdout, stderr := run("run", "--changed=HEAD"); code != 0 || !strings.Contains(stdout, "0 new since HEAD") {
		t.Errorf("renamed: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	more := strings.Replace(in("x", "B"), "\n}", "\n\tos.Remove(\"b\")"+ignored+"\n}", 1)
	put(t, map[string]string{"open/b.go": more})
	if code, stdout, stderr := run("run", "--changed=HEAD"); code != 1 || strings.Count(stdout, "(golyze/new-suppression)\n") != 1 || !strings.Contains(stdout, "open/b.go:9:") {
		t.Errorf("one more: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	whole := func(constraint string) string {
		return "//golyze:ignore-file errcheck/unchecked-error r\n\n" + strings.Replace(in(constraint, "W"), ignored, "", 1)
	}
	put(t, map[string]string{"open/w.go": whole("x")})
	commitAll(t)
	put(t, map[string]string{"open/w.go": whole("!x")})
	if code, stdout, stderr := run("run", "--changed=HEAD"); code != 0 || !strings.Contains(stdout, "0 new since HEAD") {
		t.Errorf("into the build: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if err := os.Remove("open/w.go"); err != nil {
		t.Fatal(err)
	}
	// A comment with a mistake suppresses nothing, and counts in no build.
	put(t, map[string]string{"open/a.go": in("!x", "A"), "open/b.go": strings.Replace(in("x", "A"), "unchecked-error best", "unchecked-error,errcheck/nosuch best", 1)})
	approved(t, "open:A:errcheck/unchecked-error", "--reason", "x")
	wantFindings(t, "a mistake in another build", 0, "", "./open")
}
