package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// putBack is what golyze baseline update says to do for a refused violation that a revert
// brings back.
var putBack = regexp.MustCompile(`if this change reverts [0-9a-f]{12}, (?:write the line (.+) into|change the line (.+) to (.+) in) (\S+?)(?:, run git add '(\S+)')?, and run this command again; if not, fix the code`)

// followPutBack does what the output says, once for a line that is there again.
func followPutBack(t *testing.T, stdout string) (lines []string) {
	t.Helper()
	done := map[string]bool{}
	for _, m := range putBack.FindAllStringSubmatch(stdout, -1) {
		if done[m[0]] {
			continue
		}
		done[m[0]] = true
		file := m[4]
		data, _ := os.ReadFile(file) // gone when the rule has nothing left
		text := string(data)
		if line := m[1]; line != "" {
			text += line + "\n"
			lines = append(lines, line)
		} else {
			if !strings.Contains(text, m[2]+"\n") {
				t.Fatalf("no line %s in:\n%s", m[2], text)
			}
			text = strings.Replace(text, m[2]+"\n", m[3]+"\n", 1)
			lines = append(lines, m[3])
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{file: text})
		if m[5] != "" {
			git(t, "add", m[5])
		}
	}
	return lines
}

// conflictingRevert reverts the first of two fixes, given by the functions of i.go before
// and after each and what the record has, so that the record is in conflict.
func conflictingRevert(t *testing.T, code, record [3]string) {
	t.Helper()
	const head = "package m\n\nimport \"fmt\"\n\ntype T struct{}\n"
	files := func(i int) map[string]string {
		return map[string]string{"i.go": head + code[i], printfRecord: record[i]}
	}
	before := files(0)
	before["go.mod"], before[".golyze.yaml"] = withGo("1.27"), printfRules
	repository(t, before)
	for i := 1; i < 3; i++ {
		put(t, files(i))
		if record[i] == "" {
			removed(t, printfRecord)
		}
		commitAll(t)
	}
	if err := gitFails("revert", "--no-edit", "HEAD~1"); err == nil {
		t.Fatal("no conflict")
	}
}

// printing is a function with a finding for each argument.
func printing(name string, args ...string) string {
	src := "\nfunc " + name + "() {\n\tfmt.Println()\n"
	for _, a := range args {
		src += "\tfmt.Printf(\"%d\", \"" + a + "\")\n"
	}
	return src + "}\n"
}

func TestBaselineUpdateAfterAConflictOfARevert(t *testing.T) {
	const rest = "\nvar _ = 1\n"
	for _, tt := range []struct {
		name         string
		code, record [3]string
		lines        string
	}{
		{
			"a function",
			[3]string{printing("A", "a") + rest + printing("B", "b") + rest + printing("C", "c"), printing("A") + rest + printing("B", "b") + rest + printing("C", "c"), printing("A") + rest + printing("B") + rest + printing("C", "c")},
			[3]string{"\".:A@i.go\": 1\n\".:B@i.go\": 1\n\".:C@i.go\": 1\n", "\".:B@i.go\": 1\n\".:C@i.go\": 1\n", "\".:C@i.go\": 1\n"},
			`".:A@i.go": 1`,
		},
		{
			"two findings of a method, and nothing left in the record",
			[3]string{printing("(*T) A", "a", "b") + rest + printing("B", "b"), printing("(*T) A") + rest + printing("B", "b"), printing("(*T) A") + rest + printing("B")},
			[3]string{"\".:(*T).A@i.go\": 2\n\".:B@i.go\": 1\n", "\".:B@i.go\": 1\n", ""},
			`".:(*T).A@i.go": 2`,
		},
		{
			"a function that kept a finding",
			[3]string{printing("A", "a", "b", "c") + rest + printing("B", "b"), printing("A", "a") + rest + printing("B", "b"), printing("A", "a") + rest + printing("B")},
			[3]string{"\".:A@i.go\": 3\n\".:B@i.go\": 1\n", "\".:A@i.go\": 1\n\".:B@i.go\": 1\n", "\".:A@i.go\": 1\n"},
			`".:A@i.go": 3`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conflictingRevert(t, tt.code, tt.record)
			code, stdout, stderr := run("baseline", "update")
			if code != 1 || stderr != "" {
				t.Fatalf("exit %d, %s%s", code, stdout, stderr)
			}
			if got := strings.Join(followPutBack(t, stdout), "\n"); got != tt.lines {
				t.Fatalf("lines %q, want %q, in:\n%s", got, tt.lines, stdout)
			}
			if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != matches || stderr != "" {
				t.Errorf("again: exit %d, %s%s", code, stdout, stderr)
			}
			for _, args := range [][]string{{"run", "--new=HEAD"}, {"run"}} {
				if code, stdout, stderr := run(args...); code != 0 {
					t.Errorf("%v: exit %d, %s%s", args, code, stdout, stderr)
				}
			}
		})
	}
}

// The history tells which entry is missing, also without a conflict.
func TestBaselineUpdateNamesTheEntryOfARevertWithoutAConflict(t *testing.T) {
	const (
		rest  = "\nvar _ = 1\n"
		entry = "\".:A@i.go\": 1\n"
	)
	follow := func(t *testing.T, line string) {
		t.Helper()
		code, stdout, stderr := run("baseline", "update")
		if code != 1 || strings.Count(stdout, "if this change reverts") != 1 || strings.Contains(stdout, "git add") || stderr != "" {
			t.Fatalf("exit %d, %s%s", code, stdout, stderr)
		}
		if got := followPutBack(t, stdout); len(got) != 1 || got[0] != line {
			t.Fatalf("lines %q, want %q, in:\n%s", got, line, stdout)
		}
	}
	accepted := func(t *testing.T) {
		t.Helper()
		if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != matches || stderr != "" {
			t.Errorf("again: exit %d, %s%s", code, stdout, stderr)
		}
		if code, stdout, stderr := run("run", "--new=HEAD"); code != 0 || !strings.Contains(stdout, "brings back code") {
			t.Errorf("run --new: exit %d, %s%s", code, stdout, stderr)
		}
	}
	// The fix of A left its entry, which the update for the fix of B took out.
	left := func(t *testing.T) {
		t.Helper()
		files := map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": printfRules, "i.go": "package m\n\nimport \"fmt\"\n" + printing("A", "a"), "b.go": "package m\n\nimport \"fmt\"\n" + printing("B", "b", "c"), printfRecord: "\".:B@b.go\": 2\n" + entry}
		repository(t, files)
		put(t, map[string]string{"i.go": strings.Replace(files["i.go"], printing("A", "a"), printing("A"), 1)})
		commitAll(t)
		put(t, map[string]string{"b.go": strings.Replace(files["b.go"], printing("B", "b", "c"), printing("B", "b"), 1), printfRecord: "\".:B@b.go\": 1\n"})
		commitAll(t)
		revert(t, "HEAD~1")
	}
	t.Run("a later update took it out", func(t *testing.T) {
		left(t)
		follow(t, strings.TrimSuffix(entry, "\n"))
		accepted(t)
	})
	t.Run("beside new code", func(t *testing.T) {
		left(t)
		put(t, map[string]string{"n.go": "package m\n\nimport \"fmt\"\n" + printing("N", "n")})
		follow(t, strings.TrimSuffix(entry, "\n"))
		if code, stdout, _ := run("baseline", "update"); code != 1 || strings.Count(stdout, "\tnot recorded") != 1 || !strings.Contains(stdout, refusal) {
			t.Errorf("again: exit %d, %s", code, stdout)
		}
	})
	t.Run("edited since", func(t *testing.T) {
		left(t)
		put(t, map[string]string{"i.go": strings.Replace(read(t, "i.go"), "Println()", "Println(1)", 1)})
		if code, stdout, _ := run("baseline", "update"); code != 1 || !strings.Contains(stdout, refusal) || strings.Contains(stdout, "reverts") {
			t.Errorf("exit %d, %s", code, stdout)
		}
	})
	t.Run("after a conflict was resolved without the line", func(t *testing.T) {
		conflictingRevert(t,
			[3]string{printing("A", "a") + rest + printing("B", "b"), printing("A") + rest + printing("B", "b"), printing("A") + rest + printing("B")},
			[3]string{entry + "\".:B@i.go\": 1\n", "\".:B@i.go\": 1\n", ""})
		if code, stdout, _ := run("baseline", "update"); code != 1 || !strings.Contains(stdout, "run git add") {
			t.Fatalf("exit %d, %s", code, stdout)
		}
		git(t, "add", "-A")
		follow(t, strings.TrimSuffix(entry, "\n"))
		accepted(t)
	})
}

// A number for code that is new would record what the user has to fix.
func TestBaselineUpdateAfterAConflictOfARevertWithNewCode(t *testing.T) {
	const rest = "\nvar _ = 1\n"
	setup := func(t *testing.T) {
		t.Helper()
		conflictingRevert(t,
			[3]string{printing("A", "a") + rest + printing("B", "b"), printing("A") + rest + printing("B", "b"), printing("A") + rest + printing("B")},
			[3]string{"\".:A@i.go\": 1\n\".:B@i.go\": 1\n", "\".:B@i.go\": 1\n", ""})
	}
	t.Run("beside", func(t *testing.T) {
		setup(t)
		put(t, map[string]string{"i.go": read(t, "i.go") + printing("N", "n")})
		code, stdout, _ := run("baseline", "update")
		if code != 1 || strings.Count(stdout, refusal) != 1 || strings.Count(stdout, "reverts") != 1 || strings.Contains(stdout, `".:N@i.go"`) {
			t.Errorf("exit %d, %s", code, stdout)
		}
		followPutBack(t, stdout)
		code, stdout, _ = run("baseline", "update")
		if code != 1 || strings.Count(stdout, "\tnot recorded") != 1 || !strings.Contains(stdout, refusal) || read(t, printfRecord) != "\".:A@i.go\": 1\n" {
			t.Errorf("again: exit %d, %s", code, stdout)
		}
	})
	t.Run("in the same function", func(t *testing.T) {
		setup(t)
		put(t, map[string]string{"i.go": strings.Replace(read(t, "i.go"), `"a")`, `"a"); fmt.Printf("%d", "n")`, 1)})
		if code, stdout, _ := run("baseline", "update"); code != 1 || strings.Count(stdout, refusal) != 2 || strings.Contains(stdout, "reverts") {
			t.Errorf("exit %d, %s", code, stdout)
		}
	})
}
