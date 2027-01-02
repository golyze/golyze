package cli

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/report"
)

const (
	assignRule = "rules:\n  govet/assign: error\n"
	checksMore = "this change makes golyze check more, which shows "
	uncovered  = "the baseline no longer covers "
)

// anyIn is code with a finding of modernize/any, and selfIn with one of govet/assign.
func anyIn(name string) string { return "\nfunc " + name + "(x interface{}) {}\n" }

func selfIn(name string) string {
	return "\nfunc " + name + "(x int) int {\n\tx = x\n\treturn x\n}\n"
}

// inOld is what follows the reason in a line about old findings, with "" for no command.
func inOld(findings, rules, command string) string {
	them, theyAre := "them", "they are"
	if strings.HasPrefix(findings, "1 ") {
		them, theyAre = "it", "it is"
	}
	until := command + " records " + them
	if command == "" {
		until = theyAre + " fixed or recorded"
	}
	return findings + " in code from before this change (" + rules + "); golyze run fails on " + them + " until " + until + "\n"
}

// inOldElsewhere is inOld when golyze baseline update compares with another commit.
func inOldElsewhere(findings, rules string) string {
	them := "them"
	if strings.HasPrefix(findings, "1 ") {
		them = "it"
	}
	return strings.TrimSuffix(inOld(findings, rules, ""), "\n") + "; " + baseline.RecordsWhenSame(them) + "\n"
}

// runErrors returns the number of findings that golyze run fails on.
func runErrors(t *testing.T, args ...string) int {
	t.Helper()
	code, stdout, stderr := run(append([]string{"run", "--format", "json"}, args...)...)
	var out struct{ Issues []report.Issue }
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("exit %d: %v\n%s%s", code, err, stdout, stderr)
	}
	n := 0
	for _, is := range out.Issues {
		if is.Level == "error" {
			n++
		}
	}
	return n
}

// toldSince returns the number of old findings in the lines of golyze run --new.
func toldSince(t *testing.T, rev string, args ...string) int {
	t.Helper()
	code, stdout, stderr := run(append([]string{"run", "--new=" + rev, "--format", "json"}, args...)...)
	var out report.Changes
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("exit %d: %v\n%s%s", code, err, stdout, stderr)
	}
	var rules []report.RuleCount
	for _, l := range out.RaisedGo {
		rules = append(rules, l.Rules...)
	}
	for _, l := range out.IntoBuild {
		rules = append(rules, l.Rules...)
	}
	for _, l := range out.Unrecorded {
		rules = append(rules, l.Rules...)
	}
	n := 0
	for _, r := range rules {
		n += r.Count
	}
	return n
}

// The lines have as many findings as golyze run reports more than before the change, and
// the command that they name ends them.
func TestRunNewCountsWhatGolyzeRunReportsSinceTheChange(t *testing.T) {
	const update = "golyze baseline update"
	for _, test := range []struct {
		name          string
		before, after map[string]string
		record        bool // before the change
		removed       []string
		args          []string
		want          string
	}{
		{
			name:   "a rule turned on without a record",
			before: map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n" + anyIn("F") + selfIn("G")},
			after:  map[string]string{".golyze.yaml": assignRule + "  modernize/any: error\n"},
			want:   checksMore + inOld("1 finding", "modernize/any 1", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "from warning to error",
			before: map[string]string{".golyze.yaml": "rules:\n  modernize/any: warning\n", "m.go": "package m\n" + anyIn("F")},
			after:  map[string]string{".golyze.yaml": anyRule},
			want:   checksMore + inOld("1 finding", "modernize/any 1", update) + oneExisting,
		},
		{
			name:   "in some files",
			before: map[string]string{".golyze.yaml": anyRule + "overrides:\n  - files: [\"a/**\"]\n    rules: { modernize/any: off }\n", "a/a.go": "package a\n" + anyIn("F"), "m.go": "package m\n" + anyIn("F")},
			after:  map[string]string{".golyze.yaml": anyRule},
			want:   checksMore + inOld("1 finding", "modernize/any 1", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "in files that were ignored",
			before: map[string]string{".golyze.yaml": "ignores: [\"a/**\"]\n" + anyRule, "a/a.go": "package a\n" + anyIn("F"), "m.go": "package m\n" + anyIn("F")},
			after:  map[string]string{".golyze.yaml": anyRule},
			want:   checksMore + inOld("1 finding", "modernize/any 1", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "with another option",
			before: map[string]string{".golyze.yaml": "rules:\n  govet/shadow: { level: error, options: { ignore-names: [err] } }\n", "m.go": "package m\n\nfunc F(f func() error) (err error) {\n\tn := 1\n\tif err := f(); err != nil {\n\t\tn := 2\n\t\t_ = n\n\t}\n\t_ = n\n\treturn err\n}\n"},
			after:  map[string]string{".golyze.yaml": "rules:\n  govet/shadow: error\n"},
			want:   checksMore + inOld("1 finding", "govet/shadow 1", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "in what the configuration extends",
			before: map[string]string{"shared.yaml": assignRule, ".golyze.yaml": "extends: [./shared.yaml]\n", "m.go": "package m\n" + anyIn("F")},
			after:  map[string]string{"shared.yaml": anyRule},
			want:   checksMore + inOld("1 finding", "modernize/any 1", update) + oneExisting,
		},
		{
			name:   "in the file of --config",
			before: map[string]string{"ci.yaml": assignRule, "m.go": "package m\n" + anyIn("F") + selfIn("G")},
			after:  map[string]string{"ci.yaml": assignRule + "  modernize/any: error\n"},
			args:   []string{"--config", "ci.yaml"},
			want:   checksMore + inOld("1 finding", "modernize/any 1", update+" --config ci.yaml") + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "in the targets",
			before: map[string]string{".golyze.yaml": assignRule, "a/a.go": "package a\n" + anyIn("F") + anyIn("G"), "m.go": "package m\n" + anyIn("F")},
			after:  map[string]string{".golyze.yaml": anyRule},
			args:   []string{"./a"},
			want:   checksMore + inOld("2 findings", "modernize/any 2", update+" ./a") + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "of the named rules",
			before: map[string]string{".golyze.yaml": "rules: {}\n", "m.go": "package m\n" + anyIn("F") + selfIn("G")},
			after:  map[string]string{".golyze.yaml": anyRule + "  govet/assign: error\n"},
			args:   []string{"--rules", "govet/assign"},
			want:   checksMore + inOld("1 finding", "govet/assign 1", update+" --rules govet/assign") + oneExisting,
		},
		{
			name:   "beside code that moved",
			before: map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n" + anyIn("F") + selfIn("G"), "n.go": "package m\n"},
			after:  map[string]string{".golyze.yaml": assignRule + "  modernize/any: error\n", "m.go": "package m\n", "n.go": "package m\n" + selfIn("G") + anyIn("F")},
			want:   checksMore + inOld("1 finding", "modernize/any 1", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "beside a raised go line",
			before: map[string]string{"go.mod": withGo("1.21"), ".golyze.yaml": "rules:\n  modernize/forvar: error\n", "m.go": copies + anyIn("F")},
			after:  map[string]string{"go.mod": withGo("1.24"), ".golyze.yaml": "rules:\n  modernize/forvar: error\n  modernize/any: error\n"},
			want: "go.mod:3: go went from 1.21 to 1.24, which shows " + inOld("1 finding", "modernize/forvar 1", update) +
				checksMore + inOld("1 finding", "modernize/any 1", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "beside a file that came into the build",
			before: map[string]string{".golyze.yaml": assignRule, "i.go": "//go:build e2e\n\npackage m\n" + anyIn("F") + selfIn("G"), "m.go": "package m\n" + anyIn("H")},
			after:  map[string]string{".golyze.yaml": buildsOf("e2e") + anyRule + "  govet/assign: error\n"},
			want: "i.go came into the build, which shows " + strings.TrimSuffix(inOld("2 findings", "govet/assign 1, modernize/any 1", update), "\n") + ", and go test can fail on them too\n" +
				checksMore + inOld("1 finding", "modernize/any 1", update) + "0 new since HEAD (3 existing not shown)\n",
		},
		{
			name:   "with other tags",
			before: map[string]string{".golyze.yaml": callerRules, "m.go": "package m\n\nimport \"example.com/m/p\"\n\nfunc G() { p.F() }\n", "p/s.go": "//go:build !e2e\n\npackage p\n\nfunc F() {}\n", "p/t.go": "//go:build e2e\n\npackage p\n\n// Deprecated: use nothing.\nfunc F() {}\n"},
			after:  map[string]string{".golyze.yaml": buildsOf("e2e") + callerRules},
			want:   checksMore + inOld("1 finding", "staticcheck/SA1019 1", update) + oneExisting,
		},
		{
			name:   "without the record",
			before: map[string]string{".golyze.yaml": assignRule, "a/a.go": "package a\n" + selfIn("F"), "m.go": "package m\n" + selfIn("F")}, record: true,
			removed: []string{".golyze/baseline/govet/assign.yaml"},
			want:    uncovered + inOld("2 findings", "govet/assign 2", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "with a lower number",
			before: map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n\nfunc F(x, y int) int {\n\tx = x\n\ty = y\n\treturn x + y\n}\n"}, record: true,
			after: map[string]string{".golyze/baseline/govet/assign.yaml": "\".:F@m.go\": 1\n"},
			want:  uncovered + inOld("2 findings", "govet/assign 2", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "after a rename",
			before: map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n" + selfIn("Old") + selfIn("Other")}, record: true,
			after: map[string]string{"m.go": "package m\n" + selfIn("New") + selfIn("Other")},
			want:  uncovered + inOld("1 finding", "govet/assign 1", update) + "1 recorded finding is gone; run: golyze baseline update\n0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "after a file was renamed, as a warning",
			before: map[string]string{".golyze.yaml": "rules:\n  govet/assign: warning\n", "m.go": "package m\n" + selfIn("F")}, record: true,
			after: map[string]string{"n.go": "package m\n" + selfIn("F")}, removed: []string{"m.go"},
			want: uncovered + strings.Replace(inOld("1 finding", "govet/assign 1", update), "fails on", "lists", 1) + "1 recorded finding is gone; run: golyze baseline update\n" + oneExisting,
		},
		{
			name:   "with a rule turned on and the record gone",
			before: map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n" + anyIn("F") + selfIn("G")}, record: true,
			after: map[string]string{".golyze.yaml": assignRule + "  modernize/any: error\n"}, removed: []string{".golyze/baseline/govet/assign.yaml"},
			want: checksMore + inOld("1 finding", "modernize/any 1", update) + uncovered + inOld("1 finding", "govet/assign 1", update) + "0 new since HEAD (2 existing not shown)\n",
		},
		{
			name:   "nothing that golyze run reported before",
			before: map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n" + selfIn("F")},
			after:  map[string]string{".golyze.yaml": assignRule + "  modernize/any: error\n", "m.go": "package m\n" + selfIn("Renamed")},
			want:   oneExisting,
		},
		{
			name:   "nothing at shadow",
			before: map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n" + anyIn("F")},
			after:  map[string]string{".golyze.yaml": "rules:\n  modernize/any: shadow\n"},
			want:   noneExisting,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{"go.mod": withGo("1.27")}
			maps.Copy(files, test.before)
			repository(t, files)
			if test.record {
				if code, stdout, stderr := run("baseline", "update"); code != 0 {
					t.Fatalf("exit %d: %s%s", code, stdout, stderr)
				}
				commitAll(t)
			}
			// The command of the others is that of these cases, and golyze run does not fail
			// on what a line only lists.
			compares := (test.record || len(test.args) > 0) && !strings.Contains(test.want, " lists ")
			before := 0
			if compares {
				before = runErrors(t, test.args...)
			}
			put(t, test.after)
			removed(t, test.removed...)
			wantSinceHeadAll(t, test.want, test.args...)
			if !compares {
				return
			}
			// The second comparison has the results of the first in the cache.
			if told, now := toldSince(t, "HEAD", test.args...), runErrors(t, test.args...); told != now-before {
				t.Errorf("the lines have %d findings; golyze run fails on %d, and on %d before the change", told, now, before)
			}
			if code, stdout, stderr := run(append([]string{"baseline", "update", "--base", "HEAD"}, test.args...)...); code != 0 {
				t.Fatalf("exit %d: %s%s", code, stdout, stderr)
			}
			if told := toldSince(t, "HEAD", test.args...); told != 0 {
				t.Errorf("%d findings after the update", told)
			}
		})
	}
}

// A directory that gets a go.mod of its own leaves its findings in the record of the module
// above, which no run in the new module lints or reads.
func TestRunNewInADirectoryThatBecameAModule(t *testing.T) {
	const update = "golyze baseline update"
	for name, tc := range map[string]struct {
		more   map[string]string // of the change, from the root
		record bool
		want   string
	}{
		"recorded":          {record: true, want: uncovered + inOld("1 finding", "govet/assign 1", update)},
		"beside a new rule": {record: true, more: map[string]string{".golyze.yaml": assignRule + "  modernize/any: error\n"}, want: checksMore + inOld("1 finding", "modernize/any 1", update) + uncovered + inOld("1 finding", "govet/assign 1", update)},
		"not recorded":      {},
	} {
		t.Run(name, func(t *testing.T) {
			repository(t, map[string]string{
				"go.mod": withGo("1.27"), ".golyze.yaml": assignRule,
				"m.go": "package m\n" + selfIn("F"), "sub/s.go": "package sub\n" + selfIn("G") + anyIn("H"),
			})
			if tc.record {
				recordAll(t)
			}
			put(t, map[string]string{"sub/go.mod": "module example.com/m/sub\n\ngo 1.27\n"})
			put(t, tc.more)
			t.Chdir("sub")
			code, stdout, stderr := run("run", "--new=HEAD")
			if code != 0 || !strings.HasPrefix(stdout, tc.want) || tc.want == "" && strings.Contains(stdout, "before this change") {
				t.Fatalf("exit %d\n%s%swant\n%s", code, stdout, stderr, tc.want)
			}
			if tc.want == "" {
				return
			}
			if told, now := toldSince(t, "HEAD"), runErrors(t); told != now {
				t.Errorf("the lines have %d findings; golyze run fails on %d", told, now)
			}
			follow(t, update+" --base=HEAD")
			if told, now := toldSince(t, "HEAD"), runErrors(t); told != 0 || now != 0 {
				t.Errorf("after the update, the lines have %d findings; golyze run fails on %d", told, now)
			}
		})
	}
}

// wantSinceHeadAll compares what golyze run --new=HEAD prints, but for the lines that say
// what makes golyze check less, and wants it to pass.
func wantSinceHeadAll(t *testing.T, want string, args ...string) {
	t.Helper()
	wantQuiet(t, withoutNote, 0, want, append([]string{"run", "--new=HEAD"}, args...)...)
}

// A rule of the repository that finds more is checksMore too, and one with a new ID is not.
func TestRunNewAfterARuleOfTheRepositoryChanged(t *testing.T) {
	const code = "package m\n\nimport \"errors\"\n\nfunc F() error { return errors.New(\"x\") }\n\nfunc G() { println() }\n"
	repository(t, map[string]string{
		"go.mod": goMod, "m.go": code, rulesFile: noCalls("r", "errors.New"), ".golyze.yaml": "rules:\n  local/r: error\n",
	})
	put(t, map[string]string{rulesFile: noCalls("r", "println")})
	wantSinceHeadAll(t, checksMore+inOld("1 finding", "local/r 1", "golyze baseline update")+oneExisting)
	put(t, map[string]string{rulesFile: noCalls("s", "errors.New")})
	if code, stdout, stderr := run("rule", "rename", "local/r", "local/s"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, stdout, stderr)
	}
	wantSinceHeadAll(t, oneExisting)
}

// Before, the rule was off there.
func TestRunNewWithARequirementThatMeetsAPremise(t *testing.T) {
	mod := func(version string) string {
		return goMod + "\nrequire example.com/dep " + version + "\n\nreplace example.com/dep => ./dep\n"
	}
	repository(t, map[string]string{
		"go.mod": mod("v1.0.0"), "dep/go.mod": "module example.com/dep\n\ngo 1.25\n", "m.go": exits, rulesFile: noExit,
		".golyze.yaml": "rules:\n  local/noexit: { level: error, premise: { require: { example.com/dep: \">=v1.1.0\" } } }\n",
	})
	put(t, map[string]string{"go.mod": mod("v1.2.0")})
	wantSinceHeadAll(t, checksMore+inOld("1 finding", "local/noexit 1", "golyze baseline update")+oneExisting)
}

// What only the commits of the reference did is not of the branch.
func TestRunNewOnABranchBehindDoesNotBlameItForTheRecord(t *testing.T) {
	const both = assignRule + "  modernize/any: error\n"
	code := "package m\n" + selfIn("F") + anyIn("G")
	for _, test := range []struct {
		name           string
		start          map[string]string
		record         bool // of the start
		main           map[string]string
		recordMain     bool
		branch         map[string]string
		removed        []string
		want, unwanted string
	}{
		{name: "the reference recorded", start: map[string]string{".golyze.yaml": both}, recordMain: true, unwanted: uncovered},
		{name: "the reference turned a rule off", start: map[string]string{".golyze.yaml": both}, main: map[string]string{".golyze.yaml": assignRule}, unwanted: checksMore},
		{name: "both edited the configuration", start: map[string]string{".golyze.yaml": both}, main: map[string]string{".golyze.yaml": assignRule}, branch: map[string]string{".golyze.yaml": both + "  modernize/forvar: error\n"}, unwanted: checksMore},
		{name: "the branch turned a rule on", start: map[string]string{".golyze.yaml": assignRule}, main: map[string]string{"n.go": "package m\n"}, branch: map[string]string{".golyze.yaml": both}, want: checksMore + "1 finding"},
		{name: "the branch lost the record", start: map[string]string{".golyze.yaml": both}, record: true, main: map[string]string{"n.go": "package m\n"}, removed: []string{".golyze/baseline/govet/assign.yaml"}, want: uncovered + "1 finding"},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": goMod, "m.go": code})
			update := func() {
				if code, stdout, stderr := run("baseline", "update"); code != 0 {
					t.Fatalf("exit %d: %s%s", code, stdout, stderr)
				}
			}
			put(t, test.start)
			if test.record {
				update()
			}
			commitAll(t)
			git(t, "checkout", "-q", "-b", "branch")
			put(t, map[string]string{"b.go": "package m\n"})
			put(t, test.branch)
			removed(t, test.removed...)
			commitAll(t)
			git(t, "checkout", "-q", "main")
			put(t, test.main)
			if test.recordMain {
				update()
			}
			commitAll(t)
			git(t, "checkout", "-q", "branch")
			code, stdout, stderr := run("run", "--new=main")
			if code != 0 || !strings.Contains(stdout, test.want) || test.unwanted != "" && strings.Contains(stdout, test.unwanted) {
				t.Errorf("exit %d, want %q and not %q:\n%s%s", code, test.want, test.unwanted, stdout, stderr)
			}
		})
	}
}

// Findings in the files that git ignores have a line of their own.
func TestRunNewDoesNotCountAnIgnoredFileTwice(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, ".gitignore": "gen.go\n", ".golyze.yaml": assignRule, "m.go": "package m\n"})
	put(t, map[string]string{"gen.go": "package m\n" + anyIn("F"), ".golyze.yaml": anyRule})
	_, stdout, _ := run("run", "--new=HEAD")
	if strings.Contains(stdout, checksMore) || !strings.Contains(stdout, "not compared: gen.go") {
		t.Errorf("got:\n%s", stdout)
	}
}

func TestRunNewNamesTheModuleOfAnUnrecordedFinding(t *testing.T) {
	repository(t, map[string]string{
		"go.work": workspaceOf("./a", "./b"), ".golyze.yaml": assignRule,
		"a/go.mod": "module example.com/a\n\ngo 1.25\n", "a/a.go": "package a\n" + anyIn("F"),
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": "package b\n" + anyIn("F"),
	})
	git(t, "mv", "a", "c")
	put(t, map[string]string{"go.work": workspaceOf("./c", "./b"), ".golyze.yaml": anyRule})
	wantSinceHeadAll(t, checksMore+inOld("1 finding", "modernize/any 1", "(cd 'b' && golyze baseline update)")+
		checksMore+inOld("1 finding", "modernize/any 1", "(cd 'c' && golyze baseline update)")+"0 new since HEAD (2 existing not shown)\n")
	if _, err := os.Stat(".golyze"); err == nil {
		t.Error("golyze wrote to the repository")
	}
}
