package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/report"
)

const (
	forVar = "rules:\n  modernize/forvar: error\n  govet/printf: error\n"
	// copies has a finding of modernize/forvar from Go 1.22 on.
	copies = "package m\n\nfunc use(func() int) {}\n\nfunc Old(xs []int) {\n\tfor _, x := range xs {\n\t\tx := x\n\t\tuse(func() int { return x })\n\t}\n}\n"
	// anotherCopy has one more, which goes into Old.
	anotherCopy = "\tfor _, y := range xs {\n\t\ty := y\n\t\tuse(func() int { return y })\n\t}\n"
	logs        = "package m\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {\n\ts := t.Name()\n\tt.Logf(s)\n}\n"
)

func withGo(version string) string { return "module example.com/m\n\ngo " + version + "\n" }

// wantRaised runs golyze run --new=HEAD and compares all that it prints.
func wantRaised(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	got, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, args...)...)
	if got != code || stdout != want || stderr != "" {
		t.Errorf("exit %d, want %d; stderr %q; got:\n%swant:\n%s", got, code, stderr, stdout, want)
	}
}

func TestRunNewWithARaisedGoLine(t *testing.T) {
	repository(t, map[string]string{"go.mod": withGo("1.21"), ".golyze.yaml": forVar, "m.go": copies, "m_test.go": logs})
	const line = "go.mod:3: go went from 1.21 to 1.24, which shows "
	raised := func(added string) string {
		return line + "2 findings in code from before this change (govet/printf 1, modernize/forvar 1); golyze run fails on them until golyze baseline update records them, and go test can fail on them too\n" +
			added + " new since HEAD (2 existing not shown)\n"
	}
	put(t, map[string]string{"go.mod": withGo("1.24")})
	wantRaised(t, 0, raised("0"))
	wantRaised(t, 0, line+"1 finding in code from before this change (modernize/forvar 1); golyze run fails on it until golyze baseline update --rules modernize/forvar records it\n"+
		"0 new since HEAD (1 existing not shown)\n", "--rules", "modernize/forvar")

	_, stdout, _ := run("run", "--new=HEAD", "--format", "json")
	var out struct {
		Existing int
		RaisedGo []report.RaisedGo
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.Existing != 2 || len(out.RaisedGo) != 1 || out.RaisedGo[0].Pos.Line != 3 || !strings.HasPrefix("go.mod:3: "+out.RaisedGo[0].Text, line) || len(out.RaisedGo[0].Rules) != 2 || out.RaisedGo[0].Rules[1] != (report.RuleCount{Rule: "modernize/forvar", Count: 1}) {
		t.Errorf("json: %s", stdout)
	}

	// A new one next to the old one, in the same function, is still found.
	put(t, map[string]string{"m.go": strings.Replace(copies, "\tfor _, x", anotherCopy+"\tfor _, x", 1)})
	wantRaised(t, 1, "m.go:7:3: forvar: copying variable is unneeded (modernize/forvar)\n"+raised("1"))
	put(t, map[string]string{"m.go": copies})

	// The second run on the old code has its list of packages from the first.
	commitAll(t)
	put(t, map[string]string{"go.mod": withGo("1.21"), "m.go": copies + "\nfunc Other() {}\n"})
	commitAll(t)
	put(t, map[string]string{"go.mod": withGo("1.24")})
	wantRaised(t, 0, raised("0"))

	if code, stdout, stderr := run("baseline", "update", "--base", "HEAD"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, stdout, stderr)
	}
	wantRaised(t, 0, "recorded: govet/printf: 1 more existing finding\nrecorded: modernize/forvar: 1 more existing finding\n0 new since HEAD (2 existing not shown)\n")
	if code, stdout, _ := run("run"); code != 0 {
		t.Errorf("golyze run after the update: exit %d, %s", code, stdout)
	}
	// What is recorded stays so next to a new one.
	put(t, map[string]string{"m.go": strings.Replace(copies, "\tfor _, x", anotherCopy+"\tfor _, x", 1)})
	wantRaised(t, 1, "m.go:7:3: forvar: copying variable is unneeded (modernize/forvar)\nrecorded: govet/printf: 1 more existing finding\nrecorded: modernize/forvar: 1 more existing finding\n1 new since HEAD (2 existing not shown)\n")
}

// All findings of a line count.
func TestRunNewCountsWhatARaisedGoLineShowsAsTheBaselineDoes(t *testing.T) {
	const old = "package m\n\nfunc A(x interface{}) {}\n"
	repository(t, map[string]string{"go.mod": withGo("1.17"), ".golyze.yaml": "rules:\n  modernize/any: error\n", "m.go": old})
	const line = "go.mod:3: go went from 1.17 to 1.24, which shows "
	put(t, map[string]string{"go.mod": withGo("1.24")})
	wantRaised(t, 0, line+"1 finding in code from before this change (modernize/any 1); golyze run fails on it until golyze baseline update records it\n0 new since HEAD (1 existing not shown)\n")

	put(t, map[string]string{"go.mod": withGo("1.17"), "m.go": strings.Replace(old, "x interface{}", "x interface{}, y interface{}", 1)})
	commitAll(t)
	put(t, map[string]string{"go.mod": withGo("1.24")})
	wantRaised(t, 0, line+"2 findings in code from before this change (modernize/any 2); golyze run fails on them until golyze baseline update records them\n0 new since HEAD (2 existing not shown)\n")
	if code, stdout, stderr := run("baseline", "update", "--base", "HEAD"); code != 0 || !strings.Contains(stdout, "modernize/any: 2 more") {
		t.Errorf("baseline update: exit %d, %s%s", code, stdout, stderr)
	}
}

func TestRunNewWithARaisedGoLineAndWarnings(t *testing.T) {
	repository(t, map[string]string{"go.mod": withGo("1.21"), ".golyze.yaml": "rules:\n  modernize/forvar: warning\n", "m.go": copies})
	put(t, map[string]string{"go.mod": withGo("1.24")})
	wantRaised(t, 0, "go.mod:3: go went from 1.21 to 1.24, which shows 1 finding in code from before this change (modernize/forvar 1); golyze run lists it until golyze baseline update records it\n"+
		"0 new since HEAD (1 existing not shown)\n", "--deny-warnings")
}

// Before, the rule was off there, and golyze run fails on what it finds now.
func TestRunNewWithAGoLineThatMeetsAPremise(t *testing.T) {
	repository(t, map[string]string{
		"go.mod": withGo("1.21"), "m.go": exits, rulesFile: noExit,
		".golyze.yaml": "rules:\n  local/noexit: { level: error, premise: { go: \">=1.24\" } }\n",
	})
	put(t, map[string]string{"go.mod": withGo("1.24")})
	wantRaised(t, 0, "go.mod:3: go went from 1.21 to 1.24, which shows 1 finding in code from before this change (local/noexit 1); golyze run fails on it until golyze baseline update records it\n"+
		"0 new since HEAD (1 existing not shown)\n")
}

func TestRunNewWithRaisedGoLinesOfModulesThatMoved(t *testing.T) {
	module := func(name, version string) string { return "module example.com/" + name + "\n\ngo " + version + "\n" }
	repository(t, map[string]string{
		"go.work": "go 1.27\n\nuse ./a\nuse ./b\n", ".golyze.yaml": forVar,
		"a/go.mod": module("a", "1.21"), "a/m.go": copies, "b/go.mod": module("b", "1.21"), "b/m.go": copies,
	})
	git(t, "mv", "a", "c")
	put(t, map[string]string{"go.work": "go 1.27\n\nuse ./c\nuse ./b\n", "c/go.mod": module("a/v2", "1.24"), "b/go.mod": module("b", "1.23")})
	line := func(module, to string) string {
		return module + "/go.mod:3: go went from 1.21 to " + to + ", which shows 1 finding in code from before this change (modernize/forvar 1); golyze run fails on it until (cd '" + module + "' && golyze baseline update) records it\n"
	}
	wantRaised(t, 0, line("c", "1.24")+"0 new since HEAD (1 existing not shown)\n", "./c/...")
	wantRaised(t, 0, line("b", "1.23")+line("c", "1.24")+"0 new since HEAD (2 existing not shown)\n", "./b/...", "./c/...")
}

// Elsewhere, golyze baseline update is about another module or none, and says pass or
// names other commands.
func TestRunNewNamesAnUpdateThatRecordsWhatARaisedGoLineShows(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const update = "golyze baseline update"
	mod := func(name, version string) string { return "module example.com/" + name + "\n\ngo " + version + "\n" }
	for _, tc := range []struct {
		name     string
		files    map[string]string // beside the module a
		raised   []string          // the modules
		dir      string
		args     []string // of golyze run
		commands []string
	}{
		{
			name:   "from the module above",
			files:  map[string]string{"go.work": workspaceOf(".", "./a"), "go.mod": mod("m", "1.27"), "m.go": "package m\n"},
			raised: []string{"a"}, args: []string{"./a/..."}, commands: []string{"(cd 'a' && " + update + ")"},
		},
		{
			name:   "from a root without a module",
			files:  map[string]string{"go.work": workspaceOf("./a")},
			raised: []string{"a"}, args: []string{"./a/..."}, commands: []string{"(cd 'a' && " + update + ")"},
		},
		{
			name:   "in the module",
			files:  map[string]string{"go.work": workspaceOf("./a")},
			raised: []string{"a"}, dir: "a", commands: []string{update},
		},
		{
			name:   "two modules",
			files:  map[string]string{"go.work": workspaceOf("./a", "./b"), "b/go.mod": mod("b", "1.21"), "b/m.go": copies},
			raised: []string{"a", "b"}, args: []string{"work"}, commands: []string{"(cd 'a' && " + update + ")", "(cd 'b' && " + update + ")"},
		},
		{
			name:   "with a configuration",
			files:  map[string]string{"go.work": workspaceOf("./a"), "ci.yaml": forVar, ".golyze.yaml": "rules:\n  govet/printf: error\n"},
			raised: []string{"a"}, args: []string{"--config", "ci.yaml", "./a/..."}, commands: []string{"(cd 'a' && " + update + " --config ../ci.yaml)"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{".golyze.yaml": forVar, "a/go.mod": mod("a", "1.21"), "a/m.go": copies}
			maps.Copy(files, tc.files)
			repository(t, files)
			for _, name := range tc.raised {
				put(t, map[string]string{name + "/go.mod": mod(name, "1.24")})
			}
			if tc.dir != "" {
				t.Chdir(tc.dir)
			}
			code, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, tc.args...)...)
			var commands []string
			for line := range strings.Lines(stdout) {
				if _, rest, ok := strings.Cut(line, " until "); ok {
					command, _, _ := strings.Cut(rest, " records ")
					commands = append(commands, command)
				}
			}
			if code != 0 || !slices.Equal(commands, tc.commands) {
				t.Fatalf("exit %d, names %q, want %q\n%s%s", code, commands, tc.commands, stdout, stderr)
			}
			for _, command := range commands {
				cmd := exec.Command("sh", "-c", "golyze() { "+baseline.ShellQuote(exe)+` "$@"; }; `+command)
				cmd.Env = append(os.Environ(), asGolyze+"=1")
				if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "modernize/forvar: 1 more") {
					t.Errorf("%s: %v\n%s", command, err, out)
				}
			}
			if code, stdout, stderr := run(append([]string{"run"}, tc.args...)...); code != 0 {
				t.Errorf("golyze run after the commands: exit %d\n%s%s", code, stdout, stderr)
			}
		})
	}
}

// laterToolchain makes go one of Go 1.25 that takes that of the test for the go line
// with the version it returns.
func laterToolchain(t *testing.T) string {
	t.Helper()
	const old = "go1.25.0"
	if out, err := exec.Command("env", "GOTOOLCHAIN="+old, "GOWORK=off", "go", "env", "GOVERSION").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Setenv("GOROOT", "")
	t.Setenv("GOTOOLCHAIN", old+"+auto")
	return strings.TrimPrefix(strings.Fields(runtime.Version())[0], "go")
}

// A package that does not type-check with the later toolchain did before the change.
func TestRunNewWithAGoLineThatBreaksAPackage(t *testing.T) {
	version := laterToolchain(t)
	const p = "package p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(name) }\n"
	repository(t, map[string]string{
		"go.mod": withGo("1.25"), ".golyze.yaml": "rules:\n  govet/printf: error\n",
		"m.go": copies, "p/p.go": p, "p/old.go": "//go:build !go1.26\n\npackage p\n\nconst name = \"p\"\n",
	})
	raise := map[string]string{"go.mod": withGo(version)}
	put(t, raise)
	wantRaised(t, 1, "p/p.go:5:24: undefined: name (golyze/typecheck)\n\tp/old.go declares name, but //go:build !go1.26 leaves it out of this build\n1 new since HEAD (0 existing not shown)\n")

	// The change also makes it type-check again.
	put(t, map[string]string{"p/new.go": "//go:build go1.26\n\npackage p\n\nconst name = \"p\"\n"})
	wantRaised(t, 0, "0 new since HEAD (0 existing not shown)\n")
	put(t, map[string]string{"p/p.go": p + "\nfunc G() { fmt.Printf(\"%d\", \"x\") }\n"})
	wantRaised(t, 1, "p/p.go:7:24: printf: fmt.Printf format %d has arg \"x\" of wrong type string (govet/printf)\n1 new since HEAD (0 existing not shown)\n")
}

// A directory can hold a package and a test of which only one type-checks.
func TestRunNewWithAGoLineThatBreaksAPackageOrItsTest(t *testing.T) {
	version := laterToolchain(t)
	const gated = "//go:build !go1.26\n\npackage m\n\nconst name = \"m\"\n"
	test := func(pkg, value string) string {
		return "package " + pkg + "\n\nimport \"testing\"\n\nfunc TestM(t *testing.T) { t.Log(" + value + ") }\n"
	}
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"the package, next to a broken test": {
			map[string]string{"m.go": "package m\n\nfunc F() string { return name }\n", "old.go": gated, "m_test.go": test("m_test", "missing")},
			"m.go:3:26: undefined: name (golyze/typecheck)\n\told.go declares name, but //go:build !go1.26 leaves it out of this build\nnot compared: . (does not type-check at HEAD)\n1 new since HEAD (1 existing not shown)\n",
		},
		"the test alone": {
			map[string]string{"m.go": "package m\n\nfunc F(x interface{}) {}\n", "old_test.go": gated, "m_test.go": test("m", "name")},
			"m_test.go:5:34: undefined: name (golyze/typecheck)\n\told_test.go declares name, but //go:build !go1.26 leaves it out of this build\n1 new since HEAD (0 existing not shown)\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			repository(t, tc.files)
			put(t, map[string]string{"go.mod": withGo("1.25"), ".golyze.yaml": "rules:\n  govet/printf: error\n"})
			commitAll(t)
			put(t, map[string]string{"go.mod": withGo(version)})
			wantRaised(t, 1, tc.want)
		})
	}
}

// go takes a later toolchain for the later line, and its standard library can have
// deprecated something since.
func TestRunNewWithAGoLineThatTakesALaterToolchain(t *testing.T) {
	version := laterToolchain(t)
	repository(t, map[string]string{
		"go.mod": withGo("1.25"), ".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
		"m.go": "package m\n\nimport \"net/http/httputil\"\n\nfunc F(p *httputil.ReverseProxy) { p.Director = nil }\n",
	})
	put(t, map[string]string{"go.mod": withGo(version)})
	wantRaised(t, 0, "go.mod:3: go went from 1.25 to "+version+", which shows 1 finding in code from before this change (staticcheck/SA1019 1); golyze run fails on it until golyze baseline update records it\n"+
		"0 new since HEAD (1 existing not shown)\n")
}

// The findings in a package that imports a broken one can depend on its facts.
func TestRunNewWithAGoLineThatBreaksADependency(t *testing.T) {
	version := laterToolchain(t)
	const wrapper = "package %s\n\nimport %q\n\nfunc Logf(format string, a ...any) { %s.Logf(format, a...) }\n"
	const caller = "package %s\n\nimport %q\n\nfunc G() { %s.Logf(\"%%d\", \"x\") }\n"
	const own = "\nfunc H() { fmt.Printf(\"%d\", \"x\") }\n"
	q := strings.Replace(fmt.Sprintf(caller, "q", "example.com/m/p", "p"), "import ", "import \"fmt\"\nimport ", 1) + own
	repository(t, map[string]string{
		"go.mod": withGo("1.25"), ".golyze.yaml": "rules:\n  govet/printf: error\n  staticcheck/SA1019: error\n",
		"p/p.go":   "package p\n\nimport \"fmt\"\n\nfunc Logf(format string, a ...any) { fmt.Printf(format, a...) }\n\nfunc F() string { return name }\n",
		"p/old.go": "//go:build !go1.26\n\npackage p\n\nconst name = \"p\"\n",
		"q/q.go":   q,
		"s/s.go":   fmt.Sprintf(wrapper, "s", "example.com/m/p", "p"),
		"r/r.go":   fmt.Sprintf(caller, "r", "example.com/m/s", "s"),
		// Only the raise shows this one, in a package that imports neither.
		"m.go": "package m\n\nimport \"net/http/httputil\"\n\nfunc F(p *httputil.ReverseProxy) { p.Director = nil }\n",
	})
	put(t, map[string]string{"go.mod": withGo(version), "p/new.go": "//go:build go1.26\n\npackage p\n\nconst name = \"p\"\n"})
	line := "go.mod:3: go went from 1.25 to " + version + ", which shows 1 finding in code from before this change (staticcheck/SA1019 1); golyze run fails on it until golyze baseline update records it\n"
	wantRaised(t, 0, line+"0 new since HEAD (4 existing not shown)\n")

	// The findings of both runs count once, so another one like them is new.
	put(t, map[string]string{"q/q.go": strings.Replace(q, own, "\nfunc H() {\n\tfmt.Printf(\"%d\", \"x\")\n\tfmt.Printf(\"%d\", \"x\")\n}\n", 1)})
	wantRaised(t, 1, "q/q.go:10:14: printf: fmt.Printf format %d has arg \"x\" of wrong type string (govet/printf)\n"+line+"1 new since HEAD (4 existing not shown)\n")
}

// The package that imports the broken one has Go rules of its own, so another golyze
// lints it.
func TestRunNewWithAGoLineThatBreaksADependencyOfAnotherGolyze(t *testing.T) {
	bin := goRuleModule(t, fixRules)
	files := map[string]string{
		"go.mod": withGo("1.25"), ".golyze.yaml": "rules:\n  govet/printf: error\n",
		"p/p.go":         "package p\n\nimport \"fmt\"\n\nfunc Logf(format string, a ...any) { fmt.Printf(format, a...) }\n\nfunc F() string { return name }\n",
		"p/old.go":       "//go:build !go1.26\n\npackage p\n\nconst name = \"p\"\n",
		"q/q.go":         "package q\n\nimport \"example.com/m/p\"\n\nfunc G() { p.Logf(\"%d\", \"x\") }\n",
		"q/.golyze.yaml": "rules:\n  govet/printf: error\n  local/r: error\n",
	}
	maps.Copy(files, rulesIn(t, "q", fixRules))
	version := laterToolchain(t)
	repository(t, files)
	put(t, map[string]string{"go.mod": withGo(version), "p/new.go": "//go:build go1.26\n\npackage p\n\nconst name = \"p\"\n"})
	out, err := exec.Command(bin, "run", "--new=HEAD").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "new since HEAD (1 existing not shown)") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestRunNewWithAGoLineAndARuleThatFailsWithTheOldOne(t *testing.T) {
	repository(t, map[string]string{
		"go.mod": withGo("1.21"), ".golyze.yaml": "rules:\n  local/callrule: error\n  modernize/forvar: error\n",
		rulesFile: rulesOf(callsRule{Name: "callrule", Message: "no calls", FailsAt: "1.21"}), "m.go": copies,
	})
	put(t, map[string]string{"go.mod": withGo("1.24")})
	const failed = "golyze: at HEAD: example.com/m: callrule: cannot read Go 1.21\n"
	for range 2 { // the second is the cached run
		code, stdout, stderr := run("run", "--new=HEAD")
		want := "go.mod:3: go went from 1.21 to 1.24, which shows 1 finding in code from before this change (modernize/forvar 1); golyze run fails on it until golyze baseline update records it\n" +
			"0 new since HEAD (2 existing not shown)\n"
		if code != 0 || stdout != want || stderr != failed {
			t.Errorf("exit %d; stderr %q; got:\n%s", code, stderr, stdout)
		}
	}
	code, stdout, _ := run("run", "--new=HEAD", "--format", "json", "--rules", "local/callrule")
	if code != 0 || strings.Contains(stdout, "RaisedGo") {
		t.Errorf("exit %d, json: %s", code, stdout)
	}
}
