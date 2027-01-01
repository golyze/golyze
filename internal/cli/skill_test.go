package cli

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/skill"
)

func TestSkillCommands(t *testing.T) {
	skills, err := skill.All()
	if err != nil {
		t.Fatal(err)
	}
	// Outside a Go module, and without a go command that could reach the
	// network.
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	var list strings.Builder
	var names []string
	for _, s := range skills {
		list.WriteString(s.Name + "\t" + s.Description + "\n")
		names = append(names, s.Name)
		if code, stdout, stderr := run("skill", "get", s.Name); code != 0 || stdout != s.Text || stderr != "" {
			t.Errorf("skill get %s: exit %d, stdout %q, stderr %q", s.Name, code, stdout, stderr)
		}
	}
	if !slices.Contains(names, "golyze") {
		t.Errorf("the skills are %q, want golyze among them", names)
	}
	if code, stdout, stderr := run("skill", "list"); code != 0 || stdout != list.String() || stderr != "" {
		t.Errorf("skill list: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	want := "golyze: unknown skill \"nothing\"; the skills are: " + strings.Join(names, ", ") + "\n"
	if code, stdout, stderr := run("skill", "get", "nothing"); code != 2 || stdout != "" || stderr != want {
		t.Errorf("unknown skill: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// filled has the commands that a skill names without the arguments they need.
var filled = map[string][]string{
	"golyze baseline --rules <rule>":                                  {"baseline", "--rules", "govet/unusedresult"},
	"golyze baseline --rules <rule> --findings <path>":                {"baseline", "--rules", "govet/unusedresult", "--findings", "./..."},
	"golyze run ./pkg":                                                {"run", "./..."},
	"golyze run --rules <rule> --fix-suggestions --recorded <path>":   {"run", "--rules", "govet/unusedresult", "--fix-suggestions", "--recorded", "./..."},
	"golyze baseline update --base <commit>":                          {"baseline", "update", "--base", "HEAD"},
	"golyze baseline update --base <commit> ./pkg":                    {"baseline", "update", "--base", "HEAD", "./..."},
	"golyze explain <rule>":                                           {"explain", "govet/unusedresult"},
	"golyze rule new":                                                 {"rule", "new", "no_sleep"},
	"golyze rule add":                                                 {"rule", "add", "golang.org/x/tools/go/analysis/passes/nilness@" + toolsVersion()},
	"golyze rule add <package>":                                       {"rule", "add", "golang.org/x/tools/go/analysis/passes/nilness@" + toolsVersion()},
	"golyze rule new <name>":                                          {"rule", "new", "no_sleep"},
	"golyze rule rename <old> <new>":                                  {"rule", "rename", "local/no_time_now", "local/use_clock"},
	"golyze rule sample <rule>":                                       {"rule", "sample", "local/no_time_now"},
	`golyze run --new="origin/$GITHUB_BASE_REF"`:                      {"run", "--new=HEAD"},
	"golyze run --new=<commit>":                                       {"run", "--new=HEAD"},
	"golyze run --new --rules <rule>":                                 {"run", "--new", "--rules", "local/no_time_now"},
	`golyze feedback local/no_time_now internal/db/db.go:42 --useful`: {"feedback", "local/no_time_now", "clock.go:5", "--useful"},
	`golyze feedback local/no_time_now internal/db/db.go:97 --not-useful --reason "a test fixes the clock here"`: {"feedback", "local/no_time_now", "clock.go:5", "--not-useful", "--reason", "r"},
}

var (
	shellBlock = regexp.MustCompile("(?ms)^ *```sh\n(.*?)^ *```$")
	anyBlock   = regexp.MustCompile("(?ms)^ *```.*?^ *```$")
	fence      = regexp.MustCompile("(?m)^ *```(.*)$")
	codeSpan   = regexp.MustCompile("`([^`\n]+)`")
	// A call of golyze, behind the variables that are set for it.
	golyzeCall = regexp.MustCompile(`^((?:[A-Z]+=\S+ )*)golyze( |$)`)
)

// skillCommandsIn returns the commands of golyze in the text of a skill: the
// lines of shell blocks, and in the text between them the calls, and the flags
// on their own as flags of golyze run.
func skillCommandsIn(text string) []string {
	var found []string
	for _, m := range shellBlock.FindAllStringSubmatch(text, -1) {
		for line := range strings.SplitSeq(m[1], "\n") {
			line, _, _ = strings.Cut(line, " #")
			if line = strings.TrimSpace(line); line != "" {
				found = append(found, line)
			}
		}
	}
	for _, m := range codeSpan.FindAllStringSubmatch(anyBlock.ReplaceAllString(text, ""), -1) {
		switch span := m[1]; {
		case strings.HasPrefix(span, "-"):
			found = append(found, "golyze run "+span)
		// The name of the tool alone is no call.
		case golyzeCall.MatchString(span) && span != "golyze":
			found = append(found, span)
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// Every command that a skill names has to run. An unknown command or flag, and
// a file or package that does not exist, exits with 2.
func TestSkillsNameWorkingCommands(t *testing.T) {
	skills, err := skill.All()
	if err != nil {
		t.Fatal(err)
	}
	ran := map[string]bool{} // several skills name the same command
	for _, s := range skills {
		commands := skillCommandsIn(s.Text)
		if len(commands) == 0 {
			t.Errorf("%s: found no command", s.Name)
		}
		for i, m := range fence.FindAllStringSubmatch(s.Text, -1) {
			if i%2 == 0 && !slices.Contains([]string{"sh", "go", "yaml", "md"}, m[1]) {
				t.Errorf("%s: a block starts with ```%s, whose commands no test runs; use sh for commands", s.Name, m[1])
			}
		}
		for _, line := range commands {
			if ran[line] {
				continue
			}
			ran[line] = true
			t.Run(s.Name+"/"+line, func(t *testing.T) {
				skillModule(t)
				// They refuse where golyze is set up.
				if line == "golyze init" {
					if err := os.Remove(".golyze.yaml"); err != nil {
						t.Fatal(err)
					}
				}
				call := golyzeCall.FindStringSubmatch(line)
				if call == nil {
					t.Fatalf("%q does not run golyze", line)
				}
				for variable := range strings.FieldsSeq(call[1]) {
					name, value, _ := strings.Cut(variable, "=")
					t.Setenv(name, value)
				}
				args, ok := filled[line]
				if !ok {
					args = strings.Fields(line[len(call[0]):])
				}
				if args[0] == "rule" && args[1] == "rename" {
					nameAnalyzer(t, "no_time_now", "use_clock")
				}
				if code, stdout, stderr := run(args...); code != 0 && code != 1 {
					t.Errorf("exit %d, stdout %q, stderr %q\nFix the skill in internal/skill, or add the arguments that the command needs to filled.", code, stdout, stderr)
				}
			})
		}
	}
}

// What a skill has an agent run for another build shows what the change added,
// also when it is committed, and no old finding.
func TestSkillsRunOtherBuildsWithNew(t *testing.T) {
	skills, err := skill.All()
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	for _, s := range skills {
		for _, line := range skillCommandsIn(s.Text) {
			args, ok := strings.CutPrefix(line, "GOOS=windows golyze run ")
			if !ok {
				continue
			}
			ran = true
			t.Run(s.Name+"/"+line, func(t *testing.T) {
				changedRepo(t)
				const old = "package m\n\nimport \"errors\"\n\nfunc Old() {\n\terrors.New(\"x\")\n}\n"
				put(t, map[string]string{"x_windows.go": old})
				git(t, "add", "-A")
				git(t, "commit", "-q", "-m", "old")
				git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
				put(t, map[string]string{"x_windows.go": old + "\nfunc New() {\n\terrors.New(\"y\")\n}\n"})
				git(t, "commit", "-q", "-a", "-m", "new")
				t.Setenv("GOOS", "windows")
				code, stdout, stderr := run(append([]string{"run"}, strings.Fields(args)...)...)
				if code != 1 || !strings.Contains(stdout, "x_windows.go:10:") || strings.Contains(stdout, "x_windows.go:6:") {
					t.Errorf("exit %d, stdout %q, stderr %q, want the finding of line 10 without the old one of line 6", code, stdout, stderr)
				}
			})
		}
	}
	if !ran {
		t.Error("no skill names a run with GOOS=windows")
	}
}

// skillModule makes a repository with what the commands of the skills name.
func skillModule(t *testing.T) {
	t.Helper()
	changedRepo(t)
	put(t, map[string]string{
		".golyze.yaml":      dropped + "  local/no_time_now: shadow\n",
		rulesFile:           noCalls("no_time_now", "time.Now"),
		"x_windows.go":      "package m\n",
		"clock.go":          "package m\n\nimport \"time\"\n\nfunc Now() { time.Now() }\n",
		"m.go":              "package m\n",
		"internal/db/db.go": "package db\n\nimport \"errors\"\n\nfunc Close() {\n\terrors.New(\"x\") //golyze:ignore govet/unusedresult r\n}\n",
		".golyze/baseline/govet/unusedresult.yaml": "\"internal/db:Old@db.go\": 1\n",
	})
}

// Without a version, mise can pin a release from before the one that writes the record.
func TestSkillsPinAVersion(t *testing.T) {
	skills, err := skill.All()
	if err != nil {
		t.Fatal(err)
	}
	pins := 0
	for _, s := range skills {
		for _, m := range codeSpan.FindAllStringSubmatch(s.Text, -1) {
			// The bare command, without what it installs, is prose.
			if !strings.HasPrefix(m[1], "mise use --") {
				continue
			}
			pins++
			if !strings.HasSuffix(m[1], "@<version>") {
				t.Errorf("%s: `%s` names no version", s.Name, m[1])
			}
		}
	}
	if pins == 0 {
		t.Error("no skill installs golyze with mise")
	}
}

func TestSkillCommandsIn(t *testing.T) {
	const text = "# golyze\n\n```sh\ngolyze run --new\ngolyze rule list # all\n```\n\n" +
		"Run `golyze explain <rule>` or `GOOS=windows golyze run x.go`, with `--fix` too, `golyze`, `.golyze.yaml` and `golyze/typecheck`.\n\n" +
		"- like\n\n  ```go\n  f() //golyze:ignore a/b `golyze no`\n  ```\n"
	want := []string{"GOOS=windows golyze run x.go", "golyze explain <rule>", "golyze rule list", "golyze run --fix", "golyze run --new"}
	if got := skillCommandsIn(text); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
