package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

const (
	printfRules  = "rules:\n  govet/printf: error\n"
	wrongPrintf  = "package m\n\nimport \"fmt\"\n\nfunc G() { fmt.Printf(\"%d\", \"x\") }\n"
	onePrintf    = " came into the build, which shows 1 finding in code from before this change (govet/printf 1); golyze run fails on it until golyze baseline update records it, and go test can fail on it too\n"
	longFunc     = "\nfunc F(a, b int) int {\n\tif a > b {\n\t\treturn a - b\n\t}\n\tfor i := a; i < b; i++ {\n\t\ta += i * b\n\t}\n\treturn a\n}\n"
	oneExisting  = "0 new since HEAD (1 existing not shown)\n"
	noneExisting = "0 new since HEAD (0 existing not shown)\n"
)

func buildsOf(tags string) string { return "builds:\n  default: { tags: [" + tags + "] }\n" }

// The outcome is that of the findings in code from before the change. The line is there
// for a file that the tags from before leave out as it was then.
func TestRunNewWithAChangeOfBuilds(t *testing.T) {
	when := func(constraint, code string) string { return "//go:build " + constraint + "\n\n" + code }
	for _, test := range []struct {
		name          string
		before, after map[string]string
		removed       []string
		goflags       string
		args          []string
		code          int
		want          string
	}{
		{name: "a tag added", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules}, want: "i.go" + onePrintf + oneExisting},
		{name: "a tag added to others", before: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("e2e && slow", wrongPrintf), "e.go": when("e2e", strings.Replace(wrongPrintf, "G()", "H()", 1))}, after: map[string]string{".golyze.yaml": buildsOf("e2e, slow") + printfRules}, want: "i.go" + onePrintf + "0 new since HEAD (2 existing not shown)\n"},
		{name: "a tag taken out", before: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("!e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("") + printfRules}, want: "i.go" + onePrintf + oneExisting},
		{name: "builds taken out", before: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("!e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": printfRules}, want: "i.go" + onePrintf + oneExisting},
		{name: "a tag for another", before: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("slow", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("slow") + printfRules}, want: "i.go" + onePrintf + oneExisting},
		{name: "the same tags", before: map[string]string{".golyze.yaml": buildsOf("e2e, slow") + printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": strings.Replace(buildsOf("slow, e2e"), "default", "all", 1) + printfRules}, want: oneExisting},
		{name: "a first configuration", before: map[string]string{"i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules}, want: "i.go" + onePrintf + oneExisting},
		{name: "in what the configuration extends", before: map[string]string{"shared.yaml": printfRules, ".golyze.yaml": "extends: [./shared.yaml]\n", "i.go": when("e2e", wrongPrintf)}, after: map[string]string{"shared.yaml": buildsOf("e2e") + printfRules}, want: "i.go" + onePrintf + oneExisting},
		{name: "in what the configuration extends, but not for it", before: map[string]string{"shared.yaml": printfRules, ".golyze.yaml": "extends: [./shared.yaml]\n" + buildsOf("e2e"), "i.go": when("e2e", wrongPrintf)}, after: map[string]string{"shared.yaml": buildsOf("slow") + printfRules}, want: oneExisting},
		{name: "in a nested configuration", before: map[string]string{".golyze.yaml": printfRules, "a/.golyze.yaml": buildsOf("e2e") + printfRules, "a/a.go": when("e2e", wrongPrintf), "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules}, want: "i.go" + onePrintf + checksMore + inOld("1 finding", "govet/printf 1", "golyze baseline update") + "0 new since HEAD (2 existing not shown)\n"},
		{name: "in the file of --config", before: map[string]string{"ci.yaml": printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{"ci.yaml": buildsOf("e2e") + printfRules}, args: []string{"--config", "ci.yaml"}, want: "i.go" + strings.Replace(onePrintf, "update records", "update --config ci.yaml records", 1) + oneExisting},
		{name: "beside -tags in GOFLAGS", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules}, goflags: "-tags=e2e", want: oneExisting},
		{name: "a file for a system", before: map[string]string{".golyze.yaml": printfRules, "i_plan9.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules}, want: noneExisting},
		{name: "with a new finding", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("e2e", wrongPrintf+"\nfunc H() { fmt.Printf(\"%d\", \"y\") }\n")}, code: 1,
			want: "i.go:9:24: printf: fmt.Printf format %d has arg \"y\" of wrong type string (govet/printf)\n" + "i.go" + onePrintf + "1 new since HEAD (1 existing not shown)\n"},
		{name: "in place of a stub", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf), "s.go": when("!e2e", "package m\n\nfunc G() {}\n")}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules}, want: "i.go" + onePrintf + oneExisting},
		{name: "with the constraint renamed too", before: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("slow") + printfRules, "i.go": when("slow", wrongPrintf)}, want: oneExisting},
		{name: "with a constraint edited too", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("slow") + printfRules, "i.go": when("slow", wrongPrintf)}, want: "i.go" + onePrintf + oneExisting},
		{name: "with a new constraint for it", before: map[string]string{".golyze.yaml": printfRules, "i.go": wrongPrintf}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("e2e", wrongPrintf)}, want: oneExisting},
		{name: "with the file renamed", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "j.go": when("e2e", wrongPrintf)}, removed: []string{"i.go"}, want: "j.go" + onePrintf + oneExisting},
		{name: "with the finding moved out", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf+longFunc), "p.go": "package m\n" + strings.Replace(longFunc, "F", "P", 1)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "i.go": when("e2e", "package m\n"+longFunc), "p.go": wrongPrintf + strings.Replace(longFunc, "F", "P", 1)}, want: "i.go" + onePrintf + oneExisting},
		{name: "with the finding moved out of a file that is gone", before: map[string]string{".golyze.yaml": printfRules, "i.go": when("e2e", wrongPrintf)}, after: map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules, "m.go": wrongPrintf + longFunc}, removed: []string{"i.go"}, want: "m.go" + onePrintf + oneExisting},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.goflags != "" {
				t.Setenv("GOFLAGS", test.goflags)
			}
			repository(t, map[string]string{"go.mod": withGo("1.27"), "m.go": "package m\n"})
			put(t, test.before)
			commitAll(t)
			put(t, test.after)
			removed(t, test.removed...)
			wantRaised(t, test.code, test.want, test.args...)
		})
	}
}

func TestBaselineUpdateAgreesOnAChangeOfBuilds(t *testing.T) {
	repository(t, map[string]string{"go.mod": withGo("1.27"), "m.go": "package m\n", ".golyze.yaml": printfRules, "i.go": "//go:build e2e\n\n" + wrongPrintf})
	put(t, map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules})
	_, stdout, _ := run("run", "--new=HEAD", "--format", "json")
	var out struct{ IntoBuild []report.IntoBuild }
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if b := out.IntoBuild; len(b) != 1 || len(b[0].Files) != 1 || filepath.Base(b[0].Files[0]) != "i.go" || " "+b[0].Text+"\n" != onePrintf || len(b[0].Rules) != 1 || b[0].Rules[0] != (report.RuleCount{Rule: "govet/printf", Count: 1}) {
		t.Errorf("json: %s", stdout)
	}
	if code, _, _ := run("run"); code != 1 {
		t.Errorf("golyze run before the update: exit %d, want 1", code)
	}
	if code, stdout, stderr := run("baseline", "update"); code != 0 || !strings.Contains(stdout, "govet/printf: 1 more") {
		t.Fatalf("baseline update: exit %d, %s%s", code, stdout, stderr)
	}
	if code, stdout, _ := run("run"); code != 0 {
		t.Errorf("golyze run after the update: exit %d, %s", code, stdout)
	}
	wantRaised(t, 0, "recorded: govet/printf: 1 more existing finding\n"+oneExisting)
}

// Each finding has the line of what shows it, and each module has a command of its own.
func TestRunNewWithAChangeOfBuildsBesideOthers(t *testing.T) {
	const tag = "//go:build e2e\n\n"
	t.Run("a raised go line", func(t *testing.T) {
		repository(t, map[string]string{"go.mod": withGo("1.21"), ".golyze.yaml": forVar, "m.go": copies, "i.go": tag + wrongPrintf})
		put(t, map[string]string{"go.mod": withGo("1.24"), ".golyze.yaml": buildsOf("e2e") + forVar})
		wantRaised(t, 0, "go.mod:3: go went from 1.21 to 1.24, which shows 1 finding in code from before this change (modernize/forvar 1); golyze run fails on it until golyze baseline update records it\n"+
			"i.go"+onePrintf+"0 new since HEAD (2 existing not shown)\n")
	})
	t.Run("another module", func(t *testing.T) {
		mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
		repository(t, map[string]string{
			"go.work": workspaceOf("./a", "./b"), ".golyze.yaml": printfRules,
			"a/go.mod": mod("a"), "a/a.go": "package m\n", "a/g.go": tag + wrongPrintf, "b/go.mod": mod("b"), "b/b.go": "package m\n", "b/g.go": tag + wrongPrintf,
		})
		put(t, map[string]string{".golyze.yaml": buildsOf("e2e") + printfRules})
		in := func(module string) string {
			return module + "/g.go" + strings.Replace(onePrintf, "golyze baseline update", "(cd '"+module+"' && golyze baseline update)", 1)
		}
		wantRaised(t, 0, in("a")+in("b")+"0 new since HEAD (2 existing not shown)\n", "work")
	})
}

// A package that type-checked with the tags from before, or had no files with them, is
// broken by the change. One that did not is not compared, as without a change of `builds`.
func TestRunNewWithAChangeOfBuildsThatBreaksAPackage(t *testing.T) {
	const (
		tag     = "//go:build e2e\n\n"
		printfs = "package p\n\nimport \"fmt\"\n\nfunc G() { fmt.Printf(\"%d\", \"x\") }\n"
		bad     = "package p\n\nvar _ string = 1\n"
		wrong   = "cannot use 1 (untyped int constant) as string value in variable declaration (golyze/typecheck)\n"
		one     = "1 new since HEAD (0 existing not shown)\n"
		not     = "not compared: p (does not type-check at HEAD)\n"
	)
	added := buildsOf("e2e") + printfRules
	for _, test := range []struct {
		name          string
		before, after map[string]string
		code          int
		want          string
	}{
		{name: "all of it came into the build", before: map[string]string{"p/i.go": tag + bad}, after: map[string]string{".golyze.yaml": added}, code: 1,
			want: "p/i.go:5:16: " + wrong + one},
		{name: "and the change repairs it", before: map[string]string{"p/i.go": tag + bad}, after: map[string]string{".golyze.yaml": added, "p/i.go": tag + printfs}, code: 1,
			want: "p/i.go:7:24: printf: fmt.Printf format %d has arg \"x\" of wrong type string (govet/printf)\n1 new since HEAD (0 existing not shown)\n"},
		{name: "a file of it did, and the change repairs it", before: map[string]string{"p/x.go": printfs, "p/i.go": tag + bad}, after: map[string]string{".golyze.yaml": added, "p/i.go": tag + "package p\n"},
			want: oneExisting},
		{name: "a file of a package that it imports did", before: map[string]string{
			"p/p.go": "package p\n\nimport \"example.com/m/q\"\n\nvar _ string = q.V\n",
			"q/i.go": tag + "package q\n\nconst V = 1\n", "q/s.go": "//go:build !e2e\n\npackage q\n\nconst V = \"\"\n",
		}, after: map[string]string{".golyze.yaml": added}, code: 1,
			want: "p/p.go:5:16: cannot use q.V (untyped int constant 1) as string value in variable declaration (golyze/typecheck)\n" + one},
		{name: "beside a raised go line", before: map[string]string{"go.mod": withGo("1.21"), "p/i.go": tag + bad}, after: map[string]string{"go.mod": withGo("1.24"), ".golyze.yaml": added}, code: 1,
			want: "p/i.go:5:16: " + wrong + one},
		{name: "broken before", before: map[string]string{"p/x.go": bad, "p/i.go": tag + "package p\n"}, after: map[string]string{".golyze.yaml": added},
			want: not + oneExisting},
		{name: "broken before in the same build", before: map[string]string{".golyze.yaml": added, "p/i.go": tag + bad}, after: map[string]string{".golyze.yaml": buildsOf("e2e, slow") + printfRules},
			want: not + oneExisting},
		{name: "broken before, with the tag renamed", before: map[string]string{".golyze.yaml": added, "p/i.go": tag + bad}, after: map[string]string{".golyze.yaml": buildsOf("slow") + printfRules, "p/i.go": strings.Replace(tag, "e2e", "slow", 1) + bad},
			want: not + oneExisting},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": withGo("1.27"), "m.go": "package m\n", ".golyze.yaml": printfRules})
			put(t, test.before)
			commitAll(t)
			put(t, test.after)
			wantRaised(t, test.code, test.want)
		})
	}
	t.Run("by the tags of each configuration", func(t *testing.T) {
		repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": printfRules, "p/.golyze.yaml": added, "p/i.go": tag + bad, "q/i.go": tag + strings.Replace(bad, "package p", "package q", 1)})
		put(t, map[string]string{".golyze.yaml": added})
		wantRaised(t, 1, "q/i.go:5:16: "+wrong+not+"1 new since HEAD (1 existing not shown)\n")
	})
}
