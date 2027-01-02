package cli

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

const (
	printfRecord = ".golyze/baseline/govet/printf.yaml"
	fixedPrintf  = "package m\n\nimport \"fmt\"\n\nfunc G() { fmt.Printf(\"%s\", \"x\") }\n"
	oneRecorded  = "recorded: govet/printf: 1 more existing finding\n"
	isNew        = "i.go:5 govet/printf\n"
	oneNew       = "1 new since HEAD (0 existing not shown)\n"
)

var shortCommit = regexp.MustCompile(`\b[0-9a-f]{12}\b`)

// backIn is the line about one finding that is back.
func backIn(place string) string {
	return "1 finding is not new (" + place + "): the change brings back code that COMMIT had with this finding in the baseline, until COMMIT changed it\n"
}

// fixedRepo has a finding in i.go with its entry in the baseline, and a commit that fixed
// it and took the entry out.
func fixedRepo(t *testing.T) {
	t.Helper()
	repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": printfRules, "m.go": "package m\n", "i.go": wrongPrintf, printfRecord: "\".:G@i.go\": 1\n"})
	fixIt(t)
}

func fixIt(t *testing.T) {
	t.Helper()
	put(t, map[string]string{"i.go": fixedPrintf})
	removed(t, ".golyze/baseline")
	commitAll(t)
}

func revert(t *testing.T, rev string) {
	t.Helper()
	git(t, "revert", "--no-commit", rev)
}

func wantBack(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	wantQuiet(t, placesAtCommit, code, want, append([]string{"run", "--new=HEAD"}, args...)...)
}

func placesAtCommit(stdout string) string {
	return shortCommit.ReplaceAllString(places(stdout), "COMMIT")
}

// Code that comes back together with its entry in the baseline is not new when the branch
// had both. An entry in the change alone is no excuse for a violation.
func TestRunNewWithCodeThatTheChangeBringsBack(t *testing.T) {
	again := func(code string) string { return "\nfunc H() { fmt.Printf(\"%d\", \"" + code + "\") }\n" }
	back := backIn("i.go:5")
	for _, test := range []struct {
		name string
		do   func(t *testing.T)
		code int
		want string
	}{
		{"a revert", func(t *testing.T) { revert(t, "HEAD") }, 0, back + oneRecorded + oneExisting},
		{"without the entry", func(t *testing.T) { put(t, map[string]string{"i.go": wrongPrintf}) }, 1, isNew + oneNew},
		{"after other commits", func(t *testing.T) {
			put(t, map[string]string{"m.go": "package m // edited\n"})
			commitAll(t)
			revert(t, "HEAD~1")
		}, 0, back + oneRecorded + oneExisting},
		{"a revert of the revert of a revert", func(t *testing.T) {
			for range 2 {
				revert(t, "HEAD")
				commitAll(t)
			}
			revert(t, "HEAD")
		}, 0, back + oneRecorded + oneExisting},
		{"with a new violation that has an entry", func(t *testing.T) {
			revert(t, "HEAD")
			put(t, map[string]string{"i.go": wrongPrintf + again("y"), printfRecord: "\".:G@i.go\": 1\n\".:H@i.go\": 1\n"})
		}, 1, "i.go:7 govet/printf\n" + back + strings.Replace(oneRecorded, "1 more existing finding", "2 more existing findings", 1) + "1 new since HEAD (1 existing not shown)\n"},
		{"with a second violation in the same function", func(t *testing.T) {
			put(t, map[string]string{"i.go": strings.Replace(wrongPrintf, "{ ", "{ fmt.Printf(\"%d\", \"y\"); ", 1), printfRecord: "\".:G@i.go\": 2\n"})
		}, 1, "i.go:5 govet/printf\ni.go:5 govet/printf\n" + strings.Replace(oneRecorded, "1 more existing finding", "2 more existing findings", 1) + "2 new since HEAD (0 existing not shown)\n"},
		{"another violation for the old entry", func(t *testing.T) {
			put(t, map[string]string{"i.go": strings.Replace(wrongPrintf, "\"x\"", "\"y\"", 1), printfRecord: "\".:G@i.go\": 1\n"})
		}, 1, isNew + oneRecorded + oneNew},
		{"a fix that left the entry", func(t *testing.T) {
			revert(t, "HEAD")
			commitAll(t)
			put(t, map[string]string{"i.go": fixedPrintf})
			commitAll(t)
			put(t, map[string]string{"i.go": wrongPrintf})
		}, 0, back + oneExisting},
		{"a declaration edited since", func(t *testing.T) {
			put(t, map[string]string{"i.go": strings.Replace(wrongPrintf, "func G() {", "func G() { println();", 1), printfRecord: "\".:G@i.go\": 1\n"})
		}, 1, isNew + oneRecorded + oneNew},
		{"a file renamed since", func(t *testing.T) {
			git(t, "mv", "i.go", "j.go")
			commitAll(t)
			put(t, map[string]string{"j.go": wrongPrintf, printfRecord: "\".:G@j.go\": 1\n"})
		}, 1, "j.go:5 govet/printf\n" + oneRecorded + oneNew},
		{"code that only a commit in a merged branch had", func(t *testing.T) {
			git(t, "checkout", "-q", "-b", "topic")
			put(t, map[string]string{"s.go": strings.Replace(wrongPrintf, "G()", "S()", 1), printfRecord: "\".:S@s.go\": 1\n"})
			commitAll(t)
			git(t, "rm", "-q", "s.go", printfRecord)
			commitAll(t)
			git(t, "checkout", "-q", "main")
			git(t, "merge", "-q", "--no-ff", "-m", "merge", "topic")
			put(t, map[string]string{"s.go": strings.Replace(wrongPrintf, "G()", "S()", 1), printfRecord: "\".:S@s.go\": 1\n"})
		}, 1, "s.go:5 govet/printf\n" + oneRecorded + oneNew},
		{"code that a commit of a rebased branch had", func(t *testing.T) {
			put(t, map[string]string{"s.go": strings.Replace(wrongPrintf, "G()", "S()", 1), printfRecord: "\".:S@s.go\": 1\n"})
			commitAll(t)
			git(t, "rm", "-q", "s.go", printfRecord)
			commitAll(t)
			revert(t, "HEAD")
		}, 0, backIn("s.go:5") + oneRecorded + oneExisting},
		{"a fix that was merged, where git log shows merges in another form", func(t *testing.T) {
			git(t, "config", "log.diffMerges", "dense-combined")
			put(t, map[string]string{"s.go": strings.Replace(wrongPrintf, "G()", "S()", 1), printfRecord: "\".:S@s.go\": 1\n"})
			commitAll(t)
			git(t, "checkout", "-q", "-b", "topic")
			git(t, "rm", "-q", "s.go", printfRecord)
			commitAll(t)
			git(t, "checkout", "-q", "main")
			git(t, "merge", "-q", "--no-ff", "-m", "merge", "topic")
			git(t, "revert", "--no-commit", "-m", "1", "HEAD")
		}, 0, backIn("s.go:5") + oneRecorded + oneExisting},
		{"the merge commit of a pull request", func(t *testing.T) {
			git(t, "checkout", "-q", "-b", "topic")
			revert(t, "HEAD")
			commitAll(t)
			git(t, "checkout", "-q", "--detach", "main")
			git(t, "merge", "-q", "--no-ff", "-m", "merge", "topic")
		}, 0, back + oneRecorded + strings.Replace(oneExisting, "HEAD", "main", 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixedRepo(t)
			test.do(t)
			var args []string
			if strings.Contains(test.want, "since main") {
				args = append(args, "--new=main")
			}
			wantBack(t, test.code, test.want, args...)
		})
	}
}

// The rule can have another level and other options since the fix.
func TestRunNewWithCodeThatComesBackToOtherOptions(t *testing.T) {
	fixedRepo(t)
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/printf: { level: warning, options: { funcs: [example.com/m.Logf] } }\n"})
	commitAll(t)
	revert(t, "HEAD~1")
	wantBack(t, 0, backIn("i.go:5")+oneRecorded+oneExisting)
	// With them, the code has more findings than the entry is for.
	const calls = "package m\n\nimport \"fmt\"\n\nfunc G() { Logf(\"%d\", \"y\"); fmt.Printf(\"%d\", \"x\") }\n"
	put(t, map[string]string{"i.go": calls, "logf.go": "package m\n\nfunc Logf(string, ...any) {}\n"})
	commitAll(t)
	put(t, map[string]string{"i.go": fixedPrintf})
	commitAll(t)
	put(t, map[string]string{"i.go": calls})
	wantBack(t, 0, "i.go:5 govet/printf\ni.go:5 govet/printf\n"+strings.Replace(oneNew, "1 new", "2 new", 1))
}

// A comment at the end of a line in a group belongs to the name on that line, whose text
// alone has to be as it was.
func TestRunNewWithACommentThatComesBackInAGroup(t *testing.T) {
	const record = ".golyze/baseline/golyze/foreign-suppression.yaml"
	group := func(user, password, token string) string {
		return "package m\n\nconst (\n\tUser = \"u\"" + user + "\n\tPassword = \"p\"" + password + "\n\tToken = \"t\"" + token + "\n)\n"
	}
	const comment = " //nolint"
	repository(t, map[string]string{
		"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  golyze/foreign-suppression: error\n",
		"i.go": group("", comment, ""), record: "\".:Password@i.go\": 1\n",
	})
	put(t, map[string]string{"i.go": group("", "", "")})
	removed(t, ".golyze/baseline")
	commitAll(t)
	// Another line of the group is edited after the fix.
	edited := func(text string) string { return strings.Replace(text, "\"u\"", "\"user\"", 1) }
	put(t, map[string]string{"i.go": edited(group("", "", ""))})
	commitAll(t)
	put(t, map[string]string{"i.go": edited(group("", comment, "")), record: "\".:Password@i.go\": 1\n"})
	const recorded = "recorded: golyze/foreign-suppression: 1 more existing finding\n"
	wantBack(t, 0, backIn("i.go:5")+recorded+oneExisting)
	if code, stdout, stderr := run("baseline", "update", "--base", "HEAD"); code != 0 || read(t, record) != "\".:Password@i.go\": 1\n" {
		t.Errorf("exit %d, %s%s", code, stdout, stderr)
	}
	// The history has none on the line of Token.
	put(t, map[string]string{"i.go": edited(group("", "", comment)), record: "\".:Token@i.go\": 1\n"})
	wantBack(t, 1, "i.go:6 golyze/foreign-suppression\n"+recorded+oneNew)
}

// A rename of the rule in the same change makes no difference, also for a comment with its
// ID in the declaration, nor does a fix that never lowered the baseline.
func TestRunNewWithCodeThatComesBackWithARename(t *testing.T) {
	const (
		code   = "package m\n\nimport \"os\"\n\nfunc A() {\n\t//golyze:ignore local/noexit the end\n\tos.Exit(1)\n\tos.Exit(2)\n}\n"
		record = ".golyze/baseline/local/noexit.yaml"
		entry  = "\".:A@a.go\": 1\n"
	)
	for name, lowered := range map[string]bool{"the entry was left": false, "the entry was taken out": true} {
		t.Run(name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": goMod, ".golyze.yaml": guarded + "rules:\n  local/noexit: error\n", rulesFile: noExit, "a.go": code, record: entry})
			put(t, map[string]string{"a.go": "package m\n\nfunc A() {}\n"})
			if lowered {
				removed(t, record)
			}
			commitAll(t)
			put(t, map[string]string{"a.go": code, record: entry})
			want := firstLines(t, "run", "--new=HEAD")
			if !strings.Contains(want, "1 finding is not new (a.go:8)") || strings.Contains(want, "a.go:8 local/noexit") {
				t.Fatalf("without a rename: %s", want)
			}
			renames(t)
			if got := firstLines(t, "run", "--new=HEAD"); got != strings.ReplaceAll(want, "noexit", "noquit") {
				t.Errorf("with a rename:\n%swithout\n%s", got, want)
			}
			// Another violation in the room of the entry is new, whatever the rule is called.
			put(t, map[string]string{"a.go": strings.Replace(read(t, "a.go"), "Exit(2)", "Exit(3)", 1)})
			if got := firstLines(t, "run", "--new=HEAD"); !strings.Contains(got, "a.go:8 local/noquit\n") {
				t.Errorf("another violation: %s", got)
			}
		})
	}
}

func TestBaselineUpdateAgreesOnCodeThatTheChangeBringsBack(t *testing.T) {
	fixedRepo(t)
	revert(t, "HEAD")
	want := read(t, printfRecord)
	for _, args := range [][]string{{"--base", "HEAD"}, nil} {
		if code, stdout, stderr := run(append([]string{"baseline", "update"}, args...)...); code != 0 || read(t, printfRecord) != want {
			t.Errorf("%v: exit %d, %s%s", args, code, stdout, stderr)
		}
	}
	commitAll(t)
	if code, stdout, stderr := run("baseline", "update", "--base", "HEAD~1"); code != 0 || read(t, printfRecord) != want {
		t.Errorf("committed: exit %d, %s%s", code, stdout, stderr)
	}
}

func TestRunNewNamesTheCommitThatHadTheCode(t *testing.T) {
	fixedRepo(t)
	revert(t, "HEAD")
	_, stdout, _ := run("run", "--new=HEAD", "--format", "json")
	var out struct{ BroughtBack []report.BroughtBack }
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	revs, err := exec.Command("git", "rev-parse", "HEAD~1", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	commits := strings.Fields(string(revs))
	if b := out.BroughtBack; len(b) != 1 || b[0].Commit != commits[0] || b[0].Until != commits[1] || len(b[0].Findings) != 1 || filepath.Base(b[0].Findings[0].Filename) != "i.go" || b[0].Findings[0].Line != 5 {
		t.Errorf("want %v, json: %s", commits, stdout)
	}
	// Targets and --rules narrow the line as they narrow the findings.
	put(t, map[string]string{"a/a.go": "package a\n"})
	for _, args := range [][]string{{"./a"}, {"--rules", "govet/copylocks"}} {
		if _, stdout, _ := run(append([]string{"run", "--new=HEAD"}, args...)...); strings.Contains(stdout, "brings back") {
			t.Errorf("%v: %s", args, stdout)
		}
	}
}

func TestRunNewWithCodeThatComesBackInAWorkspace(t *testing.T) {
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	repository(t, map[string]string{
		"go.work": workspaceOf("./a", "./b"), ".golyze.yaml": printfRules,
		"a/go.mod": mod("a"), "a/a.go": "package m\n", "b/go.mod": mod("b"), "b/i.go": wrongPrintf, "b/" + printfRecord: "\".:G@i.go\": 1\n",
	})
	put(t, map[string]string{"b/i.go": fixedPrintf})
	removed(t, "b/.golyze")
	commitAll(t)
	revert(t, "HEAD")
	wantBack(t, 0, backIn("b/i.go:5")+oneRecorded+oneExisting, "work")
	// The entry of another module is none.
	git(t, "reset", "-q", "--hard")
	put(t, map[string]string{"a/i.go": wrongPrintf, "a/" + printfRecord: "\".:G@i.go\": 1\n"})
	wantBack(t, 1, "a/"+isNew+oneRecorded+oneNew, "work")
}

// Without the history, the run ends as without an entry, and says what is missing.
func TestRunNewWithCodeThatComesBackInAPartOfTheHistory(t *testing.T) {
	fixedRepo(t)
	git(t, "config", "uploadpack.allowFilter", "true")
	origin := workingDir(t)
	for _, flag := range []string{"--depth=1", "--filter=blob:none", "--filter=tree:0"} {
		t.Run(flag, func(t *testing.T) {
			clone := filepath.Join(t.TempDir(), "clone")
			git(t, "clone", "-q", flag, "file://"+filepath.ToSlash(origin), clone)
			t.Chdir(clone)
			put(t, map[string]string{"i.go": wrongPrintf, printfRecord: "\".:G@i.go\": 1\n"})
			code, stdout, stderr := run("run", "--new=HEAD")
			if out := places(stdout); code != 1 || out != isNew+oneRecorded+oneNew || !strings.Contains(stderr, "this clone lacks a part of the history before HEAD") {
				t.Errorf("exit %d, stdout:\n%sstderr:\n%s", code, stdout, stderr)
			}
		})
	}
}
