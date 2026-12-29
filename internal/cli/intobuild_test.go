package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// A file that the change brings into the build has its old findings, whatever left it
// out, and those that the change adds are new.
func TestRunNewWithAFileThatCameIntoTheBuild(t *testing.T) {
	const (
		tag      = "//go:build integration\n\n"
		other    = "//go:build !integration\n\n"
		code     = "package m\n\nimport \"fmt\"\n\n"
		old      = "func G() {\n\tfmt.Println(\"a\")\n\tfmt.Printf(\"%d\", \"x\")\n}\n"
		more     = "func G() {\n\tfmt.Println(\"a\")\n\tfmt.Printf(\"%d\", \"x\")\n\tfmt.Printf(\"%d\", \"y\")\n}\n"
		testCode = "package m\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { t.Logf(\"%d\", \"x\") }\n"
		shows    = " came into the build, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until golyze baseline update records it, and go test can fail on it too\n"
		none     = "0 new since HEAD (1 existing not shown)\n"
		one      = "1 new since HEAD (1 existing not shown)\n"
		wrong    = "printf: fmt.Printf format %d has arg \"y\" of wrong type string (govet/printf)\n"
	)
	for _, test := range []struct {
		name          string
		before, after map[string]string
		removed       []string
		tags          string
		code          int
		want          string
	}{
		{name: "without its constraint", before: map[string]string{"i.go": tag + code + old}, after: map[string]string{"i.go": code + old}, want: "i.go" + shows + none},
		{name: "with another name", before: map[string]string{"x_plan9.go": code + old}, after: map[string]string{"x.go": code + old}, removed: []string{"x_plan9.go"}, want: "x.go" + shows + none},
		{name: "with another name and edits", before: map[string]string{"x_plan9.go": code + old}, after: map[string]string{"x.go": code + strings.Replace(old, "\"a\"", "\"b\"", 1)}, removed: []string{"x_plan9.go"}, want: "x.go" + shows + none},
		{name: "with a new one in the same function", before: map[string]string{"i.go": tag + code + old}, after: map[string]string{"i.go": code + more}, code: 1, want: "i.go:8:14: " + wrong + "i.go" + shows + one},
		{name: "with a new one in another function", before: map[string]string{"i.go": tag + code + old}, after: map[string]string{"i.go": code + old + "\nfunc H() { fmt.Printf(\"%d\", \"y\") }\n"}, code: 1, want: "i.go:10:24: " + wrong + "i.go" + shows + one},
		{name: "a test", before: map[string]string{"i_test.go": tag + testCode}, after: map[string]string{"i_test.go": testCode}, want: "i_test.go" + shows + none},
		{name: "in place of a stub", before: map[string]string{"i.go": tag + code + old, "stub.go": other + code + old}, after: map[string]string{"i.go": code + old}, removed: []string{"stub.go"}, want: none},
		{name: "in place of a stub, with a new one", before: map[string]string{"i.go": tag + code + old, "stub.go": other + code + old}, after: map[string]string{"i.go": code + more}, removed: []string{"stub.go"}, code: 1, want: "i.go:8:14: " + wrong + one},
		{name: "for a tag of the run", before: map[string]string{"i.go": "//go:build e2e\n\n" + code + old}, after: map[string]string{"i.go": tag + code + old}, tags: "integration", want: "i.go" + strings.Replace(shows, "until golyze", "until GOFLAGS=-tags=integration golyze", 1) + none},
		{name: "for a tag that the run lacks", before: map[string]string{"i.go": "//go:build e2e\n\n" + code + old}, after: map[string]string{"i.go": tag + code + old}, want: "not checked: i.go (excluded by its build constraints)\n0 new since HEAD (0 existing not shown)\n"},
		{name: "out of the build", before: map[string]string{"i.go": code + old}, after: map[string]string{"i.go": tag + code + old}, want: "not checked: i.go (excluded by its build constraints)\n0 new since HEAD (0 existing not shown)\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.tags != "" {
				t.Setenv("GOFLAGS", "-tags="+test.tags)
			}
			repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  govet/printf: error\n", "m.go": "package m\n"})
			put(t, test.before)
			commitAll(t)
			put(t, test.after)
			removed(t, test.removed...)
			wantRaised(t, test.code, test.want)
			if test.removed != nil { // the copy of the old code is as it was
				wantRaised(t, test.code, test.want)
			}
		})
	}
}

// The code before the change did not have it, although the change left its line alone.
func TestRunNewWithAFindingThatTheChangeCausesInAFileThatCameIntoTheBuild(t *testing.T) {
	const caller = "package c\n\nimport \"example.com/m\"\n\nfunc G() { m.F() }\n"
	repository(t, map[string]string{
		"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
		"m.go": "package m\n\n// F is old.\nfunc F() {}\n", "c/doc.go": "package c\n", "c/c.go": "//go:build integration\n\n" + caller,
	})
	put(t, map[string]string{"m.go": "package m\n\n// F is old.\n//\n// Deprecated: use nothing.\nfunc F() {}\n", "c/c.go": caller})
	wantRaised(t, 1, "c/c.go:5:12: SA1019: example.com/m.F is deprecated: use nothing. (staticcheck/SA1019)\n"+
		"1 finding is in code that this change did not edit (c/c.go:5): fix it if you can; to accept it as an existing finding instead, run this and commit the files that it changes: golyze baseline update\n"+
		"1 new since HEAD (0 existing not shown)\n")
}

func TestBaselineUpdateAgreesOnAFileThatCameIntoTheBuild(t *testing.T) {
	const code = "package m\n\nimport \"os\"\n\nfunc G() {\n\tprintln()\n\tos.Exit(1)\n}\n"
	repository(t, map[string]string{
		"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  local/noexit: error\n", rulesFile: noExit,
		"m.go": "package m\n", "x_plan9.go": code,
	})
	// The declaration is edited, and its old finding still counts as old.
	put(t, map[string]string{"x.go": strings.Replace(code, "println()", "println(1)", 1)})
	removed(t, "x_plan9.go")
	const shows = " came into the build, which shows 1 finding in code from before this change (local/noexit 1); golyze run fails on it until golyze baseline update records it\n"
	wantRaised(t, 0, "x.go"+shows+"0 new since HEAD (1 existing not shown)\n")

	_, stdout, _ := run("run", "--new=HEAD", "--format", "json")
	var out struct{ IntoBuild []report.IntoBuild }
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if b := out.IntoBuild; len(b) != 1 || len(b[0].Files) != 1 || filepath.Base(b[0].Files[0]) != "x.go" || " "+b[0].Text+"\n" != shows || len(b[0].Rules) != 1 || b[0].Rules[0] != (report.RuleCount{Rule: "local/noexit", Count: 1}) {
		t.Errorf("json: %s", stdout)
	}

	if code, _, _ := run("run"); code != 1 {
		t.Errorf("golyze run before the update: exit %d, want 1", code)
	}
	if code, stdout, stderr := run("baseline", "update", "--base", "HEAD"); code != 0 || !strings.Contains(stdout, "local/noexit: 1 more") {
		t.Fatalf("baseline update: exit %d, %s%s", code, stdout, stderr)
	}
	if code, stdout, _ := run("run"); code != 0 {
		t.Errorf("golyze run after the update: exit %d, %s", code, stdout)
	}
	wantRaised(t, 0, "recorded: local/noexit: 1 more existing finding\n0 new since HEAD (1 existing not shown)\n")
}

// Where the old code does not type-check with the file, it is compared as it was.
func TestRunNewWithAFileThatDoesNotFitTheOldCode(t *testing.T) {
	const code = "package m\n\nimport \"fmt\"\n\nfunc %s() { fmt.Printf(\"%%d\", \"x\") }\n"
	of := func(name string) string { return strings.Replace(strings.ReplaceAll(code, "%%", "%"), "%s", name, 1) }
	repository(t, map[string]string{
		"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  govet/printf: error\n",
		"i.go": "//go:build ignore\n\n" + of("G"), "a.go": of("H") + "\nfunc G() {}\n",
	})
	put(t, map[string]string{"i.go": of("G"), "a.go": of("H")})
	wantRaised(t, 1, "i.go:5:24: printf: fmt.Printf format %d has arg \"x\" of wrong type string (govet/printf)\n"+
		"1 finding is in code that this change did not edit (i.go:5): fix it if you can; to accept it as an existing finding instead, run this and commit the files that it changes: golyze baseline update\n"+
		"1 new since HEAD (1 existing not shown)\n")
	if _, err := os.Stat("a.go"); err != nil {
		t.Error(err)
	}
}

// The change keeps the stub that the build had in place of the file, for other builds.
func TestRunNewWithAFileThatCameIntoTheBuildForAStub(t *testing.T) {
	const (
		real  = "package m\n\nimport \"fmt\"\n\nfunc G() {\n\tfmt.Printf(\"%d\", \"x\")\n}\n"
		twice = "package m\n\nimport \"fmt\"\n\nfunc G() {\n\tfmt.Printf(\"%d\", \"x\")\n\tfmt.Printf(\"%d\", \"x\")\n}\n"
		stub  = "package m\n\nfunc G() {}\n"
	)
	when := func(constraint, code string) string { return "//go:build " + constraint + "\n\n" + code }
	here := "s_" + runtime.GOOS + ".go"
	for _, test := range []struct {
		name          string
		before, after map[string]string
		file, stub    string // after the change
		existing      int
	}{
		{"constraints swapped", map[string]string{"a.go": when("e2e", real), "s.go": when("!e2e", stub)}, map[string]string{"a.go": when("!e2e", real), "s.go": when("e2e", stub)}, "a.go", "s.go", 1},
		{"constraints extended", map[string]string{"a.go": when("e2e", real), "s.go": when("!e2e", stub)}, map[string]string{"a.go": when("e2e || !slow", real), "s.go": when("!e2e && slow", stub)}, "a.go", "s.go", 1},
		{"stub ignored", map[string]string{"a.go": when("e2e", real), "s.go": when("!e2e", stub)}, map[string]string{"a.go": real, "s.go": when("ignore", stub)}, "a.go", "s.go", 1},
		{"file renamed", map[string]string{"a_plan9.go": real, "s.go": when("!plan9", stub)}, map[string]string{"a_unix.go": real, "s.go": when("!unix", stub)}, "a_unix.go", "s.go", 1},
		{"stub renamed", map[string]string{"a.go": when("e2e", real), here: stub}, map[string]string{"a.go": real, "s_plan9.go": stub}, "a.go", "s_plan9.go", 1},
		{"a finding in both", map[string]string{"a.go": when("e2e", twice), "s.go": when("!e2e", real)}, map[string]string{"a.go": twice, "s.go": when("e2e", real)}, "a.go", "s.go", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  govet/printf: error\n", "m.go": "package m\n"})
			put(t, test.before)
			commitAll(t)
			for name := range test.before {
				if _, kept := test.after[name]; !kept {
					removed(t, name)
				}
			}
			put(t, test.after)
			wantRaised(t, 0, fmt.Sprintf("%s came into the build, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until golyze baseline update records it, and go test can fail on it too\n"+
				"not checked: %s (excluded by its build constraints)\n0 new since HEAD (%d existing not shown)\n", test.file, test.stub, test.existing))
		})
	}
}

// Of a finding in another file, what the old code had as it was built decides.
func TestRunNewWithAFindingElsewhereAndAFileThatCameIntoTheBuild(t *testing.T) {
	const (
		tag     = "//go:build e2e\n\n"
		other   = "//go:build !e2e\n\n"
		helper  = "package m\n\nfunc helper() int { return 1 }\n"
		calls   = "package m\n\nfunc G() int { return helper() }\n"
		callsNo = "package m\n\nfunc G() int { return 2 }\n"
		logf    = "package m\n\nimport \"fmt\"\n\nfunc Logf(f string, a ...any) { fmt.Printf(f, a...) }\n"
		old     = "package m\n\n// F is old.\n//\n// Deprecated: use nothing.\nfunc F() {}\n"
		unused  = "h.go:3:6: func helper is unused (unused/unused-object)\n"
		record  = "1 finding is in code that this change did not edit (%s): fix it if you can; to accept it as an existing finding instead, run this and commit the files that it changes: golyze baseline update\n"
		one     = "1 new since HEAD (0 existing not shown)\n"
	)
	for _, test := range []struct {
		name          string
		before, after map[string]string
		removed       []string
		code          int
		want          string
	}{
		{name: "still out of the build", before: map[string]string{"a.go": tag + callsNo, "s.go": other + calls, "h.go": helper}, after: map[string]string{"a.go": "//go:build e2e && !slow\n\n" + callsNo}, removed: []string{"s.go"}, code: 1,
			want: unused + fmt.Sprintf(record, "h.go:3") + "not checked: a.go (excluded by its build constraints)\n" + one},
		{name: "only the stub called it", before: map[string]string{"a.go": tag + callsNo, "s.go": other + calls, "h.go": helper}, after: map[string]string{"a.go": callsNo}, removed: []string{"s.go"}, code: 1,
			want: unused + fmt.Sprintf(record, "h.go:3") + one},
		{name: "unused before, too", before: map[string]string{"a.go": tag + calls, "h.go": helper}, after: map[string]string{"a.go": callsNo},
			want: "0 new since HEAD (1 existing not shown)\n"},
		{name: "a caller with a wrong format", before: map[string]string{"a.go": tag + logf, "s.go": other + "package m\n\nfunc Logf(f string, a ...any) {}\n", "c.go": "package m\n\nfunc C() { Logf(\"%d\", \"x\") }\n"}, after: map[string]string{"a.go": logf}, removed: []string{"s.go"}, code: 1,
			want: "c.go:3:18: printf: example.com/m.Logf format %d has arg \"x\" of wrong type string (govet/printf)\n" + fmt.Sprintf(record, "c.go:3") + one},
		{name: "a caller of what the file deprecates", before: map[string]string{"a.go": tag + old, "s.go": other + "package m\n\nfunc F() {}\n", "c/c.go": "package c\n\nimport \"example.com/m\"\n\nfunc C() { m.F() }\n"}, after: map[string]string{"a.go": old}, removed: []string{"s.go"}, code: 1,
			want: "c/c.go:5:12: SA1019: example.com/m.F is deprecated: use nothing. (staticcheck/SA1019)\n" + fmt.Sprintf(record, "c/c.go:5") + one},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  govet/printf: error\n  staticcheck/SA1019: error\n  unused/unused-object: error\n", "m.go": "package m\n"})
			put(t, test.before)
			commitAll(t)
			put(t, test.after)
			removed(t, test.removed...)
			wantRaised(t, test.code, test.want)
		})
	}
}

func TestRunNewWithARaisedGoLineAndAFileThatCameIntoTheBuild(t *testing.T) {
	const real = "package m\n\nfunc G(xs []int) {\n\tfor _, x := range xs {\n\t\tx := x\n\t\tuse(func() int { return x })\n\t}\n}\n"
	repository(t, map[string]string{
		"go.mod": withGo("1.21"), ".golyze.yaml": "rules:\n  modernize/forvar: error\n  unused/unused-object: error\n", "m.go": copies,
		"a.go": "//go:build e2e\n\n" + real, "s.go": "//go:build !e2e\n\npackage m\n\nfunc G(xs []int) { helper() }\n", "h.go": "package m\n\nfunc helper() {}\n",
	})
	put(t, map[string]string{"go.mod": withGo("1.24"), "a.go": real})
	removed(t, "s.go")
	const shows = "which shows 1 finding in code from before this change (modernize/forvar 1); golyze run fails on it until golyze baseline update records it\n"
	wantRaised(t, 1, "h.go:3:6: func helper is unused (unused/unused-object)\n"+
		"go.mod:3: go went from 1.21 to 1.24, "+shows+"a.go came into the build, "+shows+
		"1 finding is in code that this change did not edit (h.go:3): fix it if you can; the same command records it too\n"+
		"1 new since HEAD (2 existing not shown)\n")
}

// The line above is about the other module, so "the same command" would be the wrong one.
func TestRunNewWithFilesThatCameIntoTheBuildOfTwoModules(t *testing.T) {
	const tag = "//go:build e2e\n\n"
	real := func(name string) string {
		return "package " + name + "\n\nimport \"fmt\"\n\nfunc G() { fmt.Printf(\"%d\", \"x\") }\n"
	}
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	repository(t, map[string]string{
		"go.work": workspaceOf("./a", "./b"), ".golyze.yaml": "rules:\n  govet/printf: error\n  unused/unused-object: error\n",
		"a/go.mod": mod("a"), "a/g.go": tag + real("a"), "a/s.go": "//go:build !e2e\n\npackage a\n\nfunc G() { helper() }\n", "a/h.go": "package a\n\nfunc helper() {}\n",
		"b/go.mod": mod("b"), "b/g.go": tag + real("b"), "b/b.go": "package b\n",
	})
	put(t, map[string]string{"a/g.go": real("a"), "b/g.go": real("b")})
	removed(t, "a/s.go")
	shows := func(module string) string {
		return module + "/g.go came into the build, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until (cd '" + module + "' && golyze baseline update) records it, and go test can fail on it too\n"
	}
	wantRaised(t, 1, "a/h.go:3:6: func helper is unused (unused/unused-object)\n"+shows("a")+shows("b")+
		unedited("(cd 'a' && golyze baseline update)", "a/h.go:3")+"1 new since HEAD (2 existing not shown)\n", "work")
}
