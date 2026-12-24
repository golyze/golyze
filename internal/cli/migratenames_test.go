package cli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	printfOn = guarded + "rules:\n  govet/printf: error\n  staticcheck/SA5009: off\n"
	// printfs has a violation in A, one below a comment in B, and a comment for another
	// rule too in C.
	printfs = "package m\n\nimport \"fmt\"\n\nfunc A() { fmt.Printf(\"%d\\n\", \"a\") }\n\nfunc B() {\n\t//golyze:ignore govet/printf B is right\n\tfmt.Printf(\"%d\\n\", \"b\")\n}\n\nfunc C() {\n\tfmt.Printf(\"%d\\n\", \"c\") //golyze:ignore errcheck/unchecked-error,govet/printf both\n}\n"
	another = "package m\n\nimport \"fmt\"\n\nfunc D() { fmt.Printf(\"%d\\n\", \"d\") }\n"
)

// toOld gives a text the IDs of an older golyze.
var toOld = strings.NewReplacer("govet/printf", "vet/printf", "golyze:govet", "golyze:vet")

// older gives all files the names of an older golyze, and commits them.
func older(t *testing.T) {
	t.Helper()
	files := outsideGit(t)
	for name, text := range files {
		files[name] = toOld.Replace(text)
	}
	put(t, files)
	commitAll(t)
}

// migrates runs golyze migrate and returns what it prints.
func migrates(t *testing.T) string {
	t.Helper()
	code, stdout, stderr := run("migrate")
	if code != 0 || stderr != "" {
		t.Fatalf("golyze migrate: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	return approval.ReplaceAllString(stdout, "FILE")
}

const nothingOld = "Nothing here has a name that golyze changed or removed.\n"

// settled makes sure that a second golyze migrate changes nothing.
func settled(t *testing.T) {
	t.Helper()
	before := outsideGit(t)
	if out := migrates(t); out != nothingOld {
		t.Errorf("a second time: %s", out)
	}
	if !maps.Equal(outsideGit(t), before) {
		t.Error("a second golyze migrate changed files")
	}
}

// notMigrated makes sure that golyze refuses with want and changes nothing.
func notMigrated(t *testing.T, want string) {
	t.Helper()
	before := outsideGit(t)
	code, stdout, stderr := run("migrate")
	if code != 2 || stdout != "" || !strings.Contains(stderr, want) {
		t.Errorf("golyze migrate: exit %d, stdout %q, stderr %q, want 2 and %q", code, stdout, stderr, want)
	}
	if !maps.Equal(outsideGit(t), before) {
		t.Error("golyze migrate changed files")
	}
}

func TestMigrateNames(t *testing.T) {
	const removed = " was removed; use golyze/unused-suppression and golyze/suppression-reason for the comments of golyze"
	const code = "package db\n\nimport \"fmt\"\n\nfunc A() {\n\tfmt.Printf(\"%d\\n\", \"a\") //golyze:ignore vet/printf a is right\n\tfmt.Printf(\"%d\\n\", \"b\")\n}\n\n//golyze:ignore nolintlint/directive for an old tool\nfunc B() {}\n"
	repository(t, map[string]string{
		"go.mod":         goMod,
		"golyze.yaml":    "extends: [./shared.conf, golyze:vet]\nrules:\n  vet/printf: error # calls\n  # directives\n  nolintlint/directive: error\n  errcheck/unchecked-error: off\noverrides:\n  - files: [\"**/*_test.go\"]\n    rules:\n      nolintlint/directive: off\n      vet/printf: warn\n",
		"shared.conf":    "rules:\n  gosimple/S1000: warn\n",
		"ci.yml":         "rules:\n  vetshadow/shadow: warn\n",
		"other.yaml":     "rules:\n  vet/printf: 1\nmore: x\n", // of another tool
		"db/db.go":       code,
		"db/db_test.go":  "package db\n\nimport \"fmt\"\n\nfunc init() { fmt.Printf(\"%d\\n\", \"t\") }\n",
		"db/never.go":    "//go:build never\n\npackage db\n\n//golyze:ignore-file nolintlint/directive,stylecheck/ST1003 why\n",
		"doc.md":         "vet/printf\n",
		"vendor/v/v.go":  "package v\n\n//golyze:ignore vet/printf x\nvar V int\n",
		"sub/go.mod":     "module example.com/sub\n\ngo 1.25\n",
		"sub/golyze.yml": "",
		"sub/sub.go":     "package sub\n\n//golyze:ignore vet/nilness x\nvar S int\n",
	})
	if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, `unknown preset "golyze:vet": it is golyze:govet now; run golyze migrate, which updates golyze.yaml and the comments`) {
		t.Errorf("before: exit %d, stderr %q", code, stderr)
	}
	before := outsideGit(t)
	want := maps.Clone(before)
	maps.Copy(want, map[string]string{
		"golyze.yaml": "extends: [./shared.conf, golyze:govet]\nrules:\n  govet/printf: error # calls\n  # directives\n  errcheck/unchecked-error: off\noverrides:\n  - files: [\"**/*_test.go\"]\n    rules:\n      govet/printf: warn\n",
		"shared.conf": "rules:\n  staticcheck/S1000: warn\n",
		"ci.yml":      "rules:\n  govet/shadow: warn\n",
		"db/db.go":    strings.NewReplacer("vet/printf", "govet/printf", "//golyze:ignore nolintlint/directive for an old tool\n", "").Replace(code),
		"db/never.go": "//go:build never\n\npackage db\n\n//golyze:ignore-file staticcheck/ST1003 why\n",
		"sub/sub.go":  "package sub\n\n//golyze:ignore govet/nilness x\nvar S int\n",
	})
	out := migrates(t)
	for _, line := range []string{
		"golyze.yaml:1: golyze:vet -> golyze:govet",
		"golyze.yaml:3: vet/printf -> govet/printf",
		"golyze.yaml:5: nolintlint/directive" + removed,
		"golyze.yaml:10: nolintlint/directive" + removed,
		"golyze.yaml:11: vet/printf -> govet/printf",
		"shared.conf:2: gosimple/S1000 -> staticcheck/S1000",
		"ci.yml:2: vetshadow/shadow -> govet/shadow",
		"db/db.go:6: vet/printf -> govet/printf",
		"db/db.go:10: nolintlint/directive" + removed + "; the comment named no other rule and is gone: //golyze:ignore nolintlint/directive for an old tool",
		"db/never.go:5: nolintlint/directive" + removed,
		"db/never.go:5: stylecheck/ST1003 -> staticcheck/ST1003",
		"sub/sub.go:3: vet/nilness -> govet/nilness",
	} {
		if !strings.Contains("\n"+out, "\n"+filepath.FromSlash(line)+"\n") {
			t.Errorf("the output has no line %q", line)
		}
	}
	if n := strings.Count(out, "\n"); n != 12 {
		t.Errorf("%d lines:\n%s", n, out)
	}
	now := outsideGit(t)
	for name, text := range want {
		if now[name] != text {
			t.Errorf("%s:\n%s\nwant\n%s", name, now[name], text)
		}
	}
	if len(now) != len(want) {
		t.Errorf("there are %d files, want %d", len(now), len(want))
	}
	if got := onlyFindings(t, "run", "./..."); got != "db/db.go:7 govet/printf\ndb/db_test.go:5 govet/printf\n" {
		t.Errorf("after: %s", got)
	}
	settled(t)
}

// In a module with a record, nothing is new after golyze migrate, and nothing else is
// allowed.
func TestMigrateIsNoWayAroundTheGuards(t *testing.T) {
	const weaker = "golyze/weakened-config\n"
	old := toOld.Replace(printfOn)
	for _, tc := range []struct {
		name string
		// before is changed before golyze migrate, and after then.
		before, after map[string]string
		want          string
	}{
		{"nothing else", nil, nil, ""},
		{"off, before", map[string]string{"golyze.yaml": strings.Replace(old, "printf: error", "printf: off", 1)}, nil, "golyze.yaml:4 " + weaker},
		{"off, after", nil, map[string]string{"golyze.yaml": strings.Replace(printfOn, "printf: error", "printf: off", 1)}, "golyze.yaml:4 " + weaker},
		{"off under the new ID", map[string]string{"golyze.yaml": old + "  govet/printf: off\n"}, nil, "golyze.yaml:5 " + weaker},
		{"off in some files", nil, map[string]string{"golyze.yaml": printfOn + "overrides:\n  - files: [a.go]\n    rules: {govet/printf: off}\n"}, "golyze.yaml:8 " + weaker},
		{"another comment", map[string]string{"b.go": strings.Replace(another, "\") }", "\") //golyze:ignore vet/printf d\n}", 1)}, nil, "b.go:5 golyze/new-suppression\n"},
		{"another comment in the same place", map[string]string{"a.go": toOld.Replace(strings.Replace(printfs, "func A() { fmt.Printf(\"%d\\n\", \"a\") }", "func A() {\n\tfmt.Printf(\"%d\\n\", \"a\") //golyze:ignore vet/printf a\n}", 1))}, nil, "a.go:6 golyze/new-suppression\n"},
		{"another violation", map[string]string{"b.go": another}, nil, "b.go:5 govet/printf\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": printfs})
			record(t, 0, "recorded 1 finding and 3 suppressions and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf")
			older(t)
			put(t, tc.before)
			had := outsideGit(t)
			if out := migrates(t); !strings.Contains(out, "FILE: what the baseline has for vet/printf counts for govet/printf\n") {
				t.Errorf("golyze migrate: %s", out)
			}
			// It adds a file to the record, and compacts nothing.
			for name, text := range outsideGit(t) {
				if was, ok := had[name]; ok && strings.HasPrefix(name, ".golyze") && text != was {
					t.Errorf("golyze migrate changed %s", name)
				}
			}
			put(t, tc.after)
			settled(t)
			for _, compacted := range []bool{false, true} {
				if compacted {
					if code, stdout, stderr := run("baseline", "compact"); code != 0 {
						t.Fatalf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
					}
				}
				if got := onlyFindings(t, "run"); got != tc.want {
					t.Errorf("golyze run, compacted %t:\n%swant\n%s", compacted, got, tc.want)
				}
				if got := onlyFindings(t, "run", "--changed=HEAD"); got != tc.want {
					t.Errorf("golyze run --changed, compacted %t:\n%swant\n%s", compacted, got, tc.want)
				}
			}
			for name, text := range outsideGit(t) {
				if strings.Contains(strings.ReplaceAll(text, "govet/", ""), "vet/printf") {
					t.Errorf("%s still has the old ID:\n%s", name, text)
				}
			}
		})
	}
}

// Without golyze migrate, the new ID with a lower level is weaker all the same.
func TestWeakerInsteadOfMigrate(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": "package m\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	older(t)
	put(t, map[string]string{"golyze.yaml": strings.Replace(printfOn, "error", "off", 1)})
	for _, args := range [][]string{{"run"}, {"run", "--changed=HEAD"}} {
		if got := onlyFindings(t, args...); got != "golyze.yaml:4 golyze/weakened-config\n" {
			t.Errorf("%v: %s", args, got)
		}
	}
	// Migrated in one change and weaker in the next one.
	put(t, map[string]string{"golyze.yaml": toOld.Replace(printfOn)})
	migrates(t)
	commitAll(t)
	put(t, map[string]string{"golyze.yaml": strings.Replace(printfOn, "error", "off", 1)})
	if got := onlyFindings(t, "run", "--changed=HEAD"); got != "golyze.yaml:4 golyze/weakened-config\n" {
		t.Errorf("the next change: %s", got)
	}
}

// A repository that was changed by hand and recorded again has everything twice.
func TestMigrateABaselineWithBothIDs(t *testing.T) {
	const two = "package m\n\nimport \"fmt\"\n\nfunc A() {\n\tfmt.Printf(\"%d\\n\", \"a\")\n\tfmt.Printf(\"%d\\n\", \"b\")\n}\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": two})
	record(t, 0, "recorded 2 findings and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf")
	older(t)
	put(t, map[string]string{"golyze.yaml": printfOn})
	record(t, 0, "recorded 2 findings in FILE\n", "--rules", "govet/printf")
	commitAll(t)
	if out := migrates(t); out != "FILE: what the baseline has for vet/printf counts for govet/printf\n" {
		t.Errorf("golyze migrate: %s", out)
	}
	if got := onlyFindings(t, "run"); got != "" {
		t.Errorf("golyze run: %s", got)
	}
	put(t, map[string]string{"a.go": strings.Replace(two, "}\n", "\tfmt.Printf(\"%d\\n\", \"c\")\n}\n", 1)})
	for _, args := range [][]string{{"run"}, {"run", "--changed=HEAD"}} {
		if got := onlyFindings(t, args...); !strings.Contains(got, "govet/printf") {
			t.Errorf("%v: a third violation is allowed: %s", args, got)
		}
	}
	settled(t)
}

// Whoever writes the renames by hand does not get room for as much again.
func TestHandmadeRenamesOfABaselineWithBothIDs(t *testing.T) {
	const two = "package m\n\nimport \"fmt\"\n\nfunc A() {\n\tfmt.Printf(\"%d\\n\", \"a\")\n\tfmt.Printf(\"%d\\n\", \"b\")\n}\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": two,
		".golyze/baseline/snapshot.yaml": "violations:\n  \".:A:govet/printf\": 2\n  \".:A:vet/printf\": 2\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	commitAll(t)
	put(t, map[string]string{
		"a.go":                     strings.Replace(two, "}\n", "\tfmt.Printf(\"%d\\n\", \"c\")\n}\n", 1),
		".golyze/approvals/x.yaml": "renames: {vet/printf: govet/printf}\n",
	})
	if got := onlyFindings(t, "run", "--changed=HEAD"); !strings.Contains(got, "a.go:8 govet/printf") {
		t.Errorf("golyze run --changed: %s", got)
	}
	// The two numbers of A are moved to its new name and to another function.
	removed(t, ".golyze/approvals/x.yaml")
	put(t, map[string]string{"a.go": strings.Replace(two, "func A()", "func C()", 1) + strings.Replace(two[strings.Index(two, "func A()"):], "func A()", "\nfunc D()", 1)})
	for from, to := range map[string]string{".:A:govet/printf": ".:C:govet/printf", ".:A:vet/printf": ".:D:vet/printf"} {
		if code, stdout, stderr := run("baseline", "move", from, to); code != 0 {
			t.Fatalf("move %s: exit %d, stdout %q, stderr %q", from, code, stdout, stderr)
		}
	}
	migrates(t)
	if got := onlyFindings(t, "run", "--changed=HEAD"); strings.Count(got, "govet/printf") < 2 {
		t.Errorf("golyze run --changed after the moves: %s", got)
	}
}

// A scheduled compaction can run before golyze migrate, in a repository of which
// only the comments have an old ID.
func TestCompactBeforeMigrate(t *testing.T) {
	const conf = "extends: [golyze:recommended]\nrules:\n  staticcheck/SA5009: off\n  golyze/new-suppression: error\n  golyze/weakened-config: error\n  golyze/missing-baseline: error\n  golyze/suppression-reason: error\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": conf, "a.go": printfs, "b.go": strings.Replace(another, "\") }", "\") //golyze:ignore govet/printf\n}", 1)})
	record(t, 0, "recorded 2 findings and 4 suppressions and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf,golyze/suppression-reason")
	older(t)
	if code, stdout, stderr := run("baseline", "compact"); code != 0 {
		t.Fatalf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	migrates(t)
	if got := onlyFindings(t, "run"); got != "" {
		t.Errorf("golyze run: %s", got)
	}
}

// What the baseline has for a removed rule goes with the next compaction.
func TestMigrateARemovedRule(t *testing.T) {
	const both = "package m\n\nimport \"os\"\n\nfunc A() {\n\tos.Remove(\"a\") //golyze:ignore nolintlint/directive,errcheck/unchecked-error a\n}\n"
	const conf = guarded + "rules:\n  errcheck/unchecked-error: error\n  nolintlint/directive: error\noverrides:\n  - files: [b.go]\n    rules: {nolintlint/directive: off}\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": conf, "a.go": both,
		".golyze/baseline/snapshot.yaml":    "violations:\n  \".:A:nolintlint/directive\": 2\nsuppressions:\n  \".:A:errcheck/unchecked-error\": 1\n  \".:A:nolintlint/directive\": 1\n",
		".golyze/config/summary.yaml":       "summaries:\n  golyze.yaml:\n    rules: {errcheck/unchecked-error: error, golyze/new-suppression: error, golyze/weakened-config: error, golyze/missing-baseline: error, nolintlint/directive: error}\n    overrides:\n      - files: [b.go]\n        rules: {nolintlint/directive: off}\n",
		".golyze/approvals/0123456789.yaml": "config:\n  \"golyze.yaml:nolintlint/directive\": warn\n",
	})
	if out := migrates(t); strings.Contains(out, "FILE") || strings.Count(out, "nolintlint/directive was removed") != 3 {
		t.Errorf("golyze migrate: %s", out)
	}
	for _, args := range [][]string{{"run"}, {"run", "--changed=HEAD"}} {
		if got := onlyFindings(t, args...); got != "" {
			t.Errorf("%v: %s", args, got)
		}
	}
	settled(t)
	if code, stdout, stderr := run("baseline", "compact"); code != 0 {
		t.Fatalf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for name, text := range outsideGit(t) {
		if strings.Contains(text, "nolintlint/directive") {
			t.Errorf("%s still has the rule:\n%s", name, text)
		}
	}
	if got := onlyFindings(t, "run"); got != "" {
		t.Errorf("compacted: %s", got)
	}
}

// Another branch recorded under the old ID, and is merged after a compaction folded
// the rename in: golyze migrate is run again.
func TestMigrateAgainAfterAMerge(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": printfs})
	record(t, 0, "recorded 1 finding and 3 suppressions and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf")
	older(t)
	migrates(t)
	if code, _, stderr := run("baseline", "compact"); code != 0 {
		t.Fatalf("compact: %s", stderr)
	}
	put(t, map[string]string{
		"b.go":                              another,
		"a.go":                              strings.Replace(printfs, "func A() { fmt.Printf(\"%d\\n\", \"a\") }", "func A() {\n\tfmt.Printf(\"%d\\n\", \"a\")\n\tfmt.Printf(\"%d\\n\", \"a2\")\n}", 1),
		".golyze/approvals/0123456789.yaml": "violations:\n  \".:A:vet/printf\": 1\n  \".:D:vet/printf\": 1\n",
	})
	commitAll(t)
	if got := onlyFindings(t, "run"); got != "a.go:6 govet/printf\na.go:7 govet/printf\nb.go:5 govet/printf\n" {
		t.Errorf("merged: %s", got)
	}
	migrates(t)
	if got := onlyFindings(t, "run"); got != "" {
		t.Errorf("migrated again: %s", got)
	}
}

// Every golyze.yaml has its own files, and each module its own record.
func TestMigrateSeveralModules(t *testing.T) {
	repository(t, map[string]string{
		"go.mod": goMod, "golyze.yaml": printfOn, "a.go": printfs,
		"x/go.mod": "module example.com/x\n\ngo 1.25\n", "x/golyze.yaml": "extends: [../golyze.yaml]\nrules:\n  govet/printf: warn\n", "x/x.go": printfs,
	})
	record(t, 0, "recorded 1 finding and 3 suppressions and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf")
	t.Chdir("x")
	record(t, 0, "recorded 1 finding and 3 suppressions and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf")
	t.Chdir("..")
	older(t)
	t.Chdir("x")
	out := migrates(t)
	if strings.Count(out, "what the baseline has for vet/printf") != 2 || !strings.Contains(out, filepath.Join("..", "golyze.yaml")+":4: vet/printf -> govet/printf\n") {
		t.Errorf("golyze migrate: %s", out)
	}
	settled(t)
	for _, dir := range []string{".", ".."} {
		t.Chdir(dir)
		for _, args := range [][]string{{"run"}, {"run", "--changed=HEAD"}} {
			if got := onlyFindings(t, args...); got != "" {
				t.Errorf("in %s, %v: %s", dir, args, got)
			}
		}
	}
}

// The comments in the source of a Go rule change its hash, which the baseline has.
func TestMigrateBesideAGoRule(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "no println"))
	ownGit(t)
	textFormat(t)
	golyze := func(want int, text string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		out, err := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != want || !strings.Contains(string(out), text) {
			t.Fatalf("golyze %q: exit %d, want %d with %q, %v:\n%s", args, code, want, text, err, out)
		}
	}
	const more = ".golyze/rules/more.go"
	put(t, map[string]string{
		"golyze.yaml": printfOn + "  local/call: error\n", "main.go": "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Printf(\"%d\\n\", \"x\") //golyze:ignore govet/printf x\n\tprintln(1)\n}\n",
		more: "package rules\n\n//golyze:ignore vet/printf here too\nvar more = 1\n",
	})
	git(t, "init", "-q", "-b", "main")
	git(t, "config", "maintenance.auto", "false")
	golyze(0, "recorded", "baseline", "record", "--rules", recordGuard+",local/call")
	older(t)
	golyze(2, "run golyze migrate", "run")
	golyze(0, "the baseline accepts the Go rules with their new comments", "migrate")
	golyze(0, "0 findings", "run")
	golyze(0, "0 new since HEAD", "run", "--changed=HEAD")
	golyze(0, nothingOld, "migrate")

	// Not when something else changed in them.
	git(t, "checkout", "-q", "--", ".")
	git(t, "clean", "-q", "-f", ".golyze")
	put(t, map[string]string{more: read(t, more) + "\nvar evenMore = 2\n"})
	golyze(0, "vet/printf -> govet/printf", "migrate")
	golyze(1, "golyze/weakened-config", "run")
}

func TestMigrateRefuses(t *testing.T) {
	const comment = "package m\n\n//golyze:ignore vet/printf x\nvar A int\n"
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "shared.yaml"), []byte("rules:\n  vet/printf: error\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "a.go"), []byte(comment), 0o644); err != nil {
		t.Fatal(err)
	}
	link := func(from, to string) func() {
		return func() {
			if err := os.Symlink(from, to); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
		then  func()
		want  string
	}{
		{"an extended file elsewhere", map[string]string{"golyze.yaml": "extends: [" + filepath.Join(outside, "shared.yaml") + "]\n"}, nil, "outside this repository"},
		{"an extended file of another repository", map[string]string{"golyze.yaml": "extends: [./vendor/golyze.yaml]\n", "vendor/golyze.yaml": "rules:\n  vet/printf: off\n"}, nil, "in a copy of another one"},
		{"a link to a configuration", nil, link(filepath.Join(outside, "shared.yaml"), "golyze.yaml"), "outside this repository"},
		{"a link to a Go file", nil, link(filepath.Join(outside, "a.go"), "b.go"), "outside this repository"},
		{"a file that is no YAML", map[string]string{"golyze.yaml": "rules: [\n  vet/printf\n"}, nil, "golyze.yaml: yaml:"},
		{"an alias", map[string]string{"golyze.yaml": "rules:\n  nolintlint/directive: &l off\n  govet/printf: *l\n"}, nil, "golyze.yaml: line 2: golyze cannot remove nolintlint/directive"},
		{"a record that cannot be read", map[string]string{".golyze/approvals/x.yaml": "violation: {}\n"}, nil, "x.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"go.mod": goMod, "a.go": comment}
			maps.Copy(files, tc.files)
			repository(t, files)
			if tc.then != nil {
				tc.then()
			}
			notMigrated(t, tc.want)
		})
	}
	t.Run("outside git", func(t *testing.T) {
		module(t, map[string]string{"go.mod": goMod, "a.go": comment})
		if code, _, stderr := run("migrate"); code != 2 || !strings.Contains(stderr, "is in no git repository") || read(t, "a.go") != comment {
			t.Errorf("exit %d, stderr %q", code, stderr)
		}
	})
	t.Run("a file that cannot be written", func(t *testing.T) {
		repository(t, map[string]string{"go.mod": goMod, "a.go": comment, "sub/golyze.yaml": "rules:\n  vet/printf: off\n"})
		if err := os.Chmod("sub", 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod("sub", 0o755) })
		if code, stdout, stderr := run("migrate"); code != 3 || stdout != "" || !strings.Contains(stderr, "nothing was migrated") || read(t, "a.go") != comment {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	})
}

// Links inside the repository lead to a file that is changed once.
func TestMigrateThroughLinks(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, "conf/lint": "rules:\n  vet/printf: off\n", "a/a.go": "package a\n\n//golyze:ignore vet/printf x\nvar A int\n"})
	for to, from := range map[string]string{"golyze.yaml": "conf/lint", "b.go": "a/a.go"} {
		if err := os.Symlink(from, to); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(strings.TrimSpace(migrates(t)), "\n")
	if want := []string{"conf/lint:2: vet/printf -> govet/printf", "a/a.go:3: vet/printf -> govet/printf"}; !slices.Equal(lines, want) {
		t.Errorf("got %q, want %q", lines, want)
	}
	if fi, err := os.Lstat("golyze.yaml"); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("golyze.yaml is no link any more")
	}
	settled(t)
}

// An ID that never was stays, and golyze run says what it could be.
func TestMigrateLeavesOtherMistakes(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  vet/prinft: off\n", "a.go": "package m\n\n//golyze:ignore vet/prinft x\nvar A int\n"})
	settled(t)
	if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, `(did you mean govet/printf?)`) {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if code, _, stderr := run("migrate", "golangci"); code != 2 || stderr != "golyze: unknown migrate command \"golangci\"\n" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

// Without a baseline, the comments and findings are those from before the change.
func TestChangedWithMigrate(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": strings.Replace(printfs, "govet/printf both", "govet/printf,nolintlint/directive both", 1)})
	older(t)
	migrates(t)
	if got := onlyFindings(t, "run", "--changed=HEAD"); got != "" {
		t.Errorf("golyze run --changed: %s", got)
	}
	if _, stdout, _ := run("run", "--changed=HEAD"); strings.Contains(stdout, "new suppression") {
		t.Errorf("golyze run --changed: %s", stdout)
	}
}

// The rewritten comment changes the line of a finding of another rule, which still
// stands for that one and not for a new one in the same file.
func TestChangedBesideAMigratedComment(t *testing.T) {
	const removes = "package m\n\nimport \"os\"\n\nfunc A() {\n\tprintln()\n}\n\nfunc B() {\n\tos.Remove(\"a\") //golyze:ignore govet/printf known\n}\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n", "a.go": removes})
	older(t)
	migrates(t)
	put(t, map[string]string{"a.go": strings.Replace(removes, "println()", "os.Remove(\"a\")", 1)})
	if got := onlyFindings(t, "run", "--changed=HEAD"); got != "a.go:6 errcheck/unchecked-error\n" {
		t.Errorf("golyze run --changed: %s", got)
	}
}

// What nobody had approved before golyze migrate is not new, and what comes with it is.
func TestChangedWithUnapproved(t *testing.T) {
	const conf = "extends: [golyze:govet]\nrules:\n  staticcheck/SA5009: off\n  golyze/new-suppression: error\n  golyze/weakened-config: error\n  golyze/missing-baseline: error\n"
	const off = "  govet/copylocks: off\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": conf, "a.go": printfs})
	record(t, 0, "recorded 1 finding and 3 suppressions and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf")
	put(t, map[string]string{"golyze.yaml": conf + off, "sub/golyze.yaml": "rules: {staticcheck/SA4006: error}\n", "sub/a.go": "package sub\n"})
	older(t)
	migrates(t)
	if got := onlyFindings(t, "run"); got != "golyze.yaml:7 golyze/weakened-config\nsub/golyze.yaml:1 golyze/weakened-config\n" {
		t.Errorf("golyze run: %s", got)
	}
	if got := onlyFindings(t, "run", "--changed=HEAD"); got != "" {
		t.Errorf("golyze run --changed: %s", got)
	}
	put(t, map[string]string{"a.go": strings.Replace(printfs, "\"b\")\n", "\"b\")\n\tfmt.Printf(\"%d\\n\", \"b\") //golyze:ignore govet/printf more\n", 1)})
	if got := onlyFindings(t, "run", "--changed=HEAD"); got != "a.go:10 golyze/new-suppression\n" {
		t.Errorf("golyze run --changed with another comment: %s", got)
	}
}

// Without golyze migrate, the approvals still have the old ID: the change that
// renames the comments by hand gets the findings.
func TestChangedWithCommentsRenamedByHand(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": printfs})
	record(t, 0, "recorded 1 finding and 3 suppressions and 1 configuration in FILE\n", "--rules", recordGuard+",govet/printf")
	older(t)
	put(t, map[string]string{"golyze.yaml": printfOn, "a.go": printfs})
	for _, args := range [][]string{{"run"}, {"run", "--changed=HEAD"}} {
		if got := onlyFindings(t, args...); !strings.Contains(got, "a.go:8 golyze/new-suppression\n") {
			t.Errorf("%v: %s", args, got)
		}
	}
}

// Of a baseline with both IDs, the change that migrates does not get what nobody had
// approved before, and one that writes the renames by hand gets no room for more.
func TestChangedSuppressionsOfABaselineWithBothIDs(t *testing.T) {
	line := func(what string) string {
		return "\tfmt.Printf(\"%d\\n\", \"" + what + "\") //golyze:ignore govet/printf " + what + "\n"
	}
	two := "package m\n\nimport \"fmt\"\n\nfunc A() {\n" + line("a") + line("b") + "}\n"
	for _, byHand := range []bool{false, true} {
		repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": "package m\n",
			".golyze/baseline/snapshot.yaml": "suppressions:\n  \".:A:govet/printf\": 1\n  \".:A:vet/printf\": 1\n"})
		record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
		put(t, map[string]string{"a.go": two})
		commitAll(t)
		if byHand {
			put(t, map[string]string{".golyze/approvals/x.yaml": "renames: {vet/printf: govet/printf}\n", "a.go": strings.Replace(two, "}\n", line("c")+"}\n", 1)})
		} else {
			migrates(t)
		}
		if got := onlyFindings(t, "run", "--changed=HEAD"); byHand != strings.Contains(got, "golyze/new-suppression") {
			t.Errorf("by hand %t: %s", byHand, got)
		}
	}
}

// A change that also compacts has no file with the renames left. Room that nothing
// used before is not for what the change adds, as with the new ID from the start.
func TestChangedWithMigrateAndCompact(t *testing.T) {
	const nothing = "package m\n\nfunc A() {}\n"
	const elsewhere = "package m\n\nimport \"fmt\"\n\nfunc E() { fmt.Printf(\"%d\\n\", 1.5) }\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": nothing,
		".golyze/baseline/snapshot.yaml": "violations:\n  \".:A:govet/printf\": 1\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	older(t)
	put(t, map[string]string{"golyze.yaml": printfOn, "e.go": elsewhere,
		".golyze/baseline/snapshot.yaml": "violations:\n  \".:E:govet/printf\": 1\n"})
	if got := onlyFindings(t, "run", "--changed=HEAD"); got != "e.go:5 govet/printf\n" {
		t.Errorf("golyze run --changed: %s", got)
	}
}

// Somebody changed the names by hand and recorded again, and nobody runs golyze
// migrate, since nothing asks for it.
func TestChangedOfABaselineWithBothIDs(t *testing.T) {
	call := func(what string) string { return "\tfmt.Printf(\"%d\\n\", \"" + what + "\")\n" }
	const head = "package m\n\nimport \"fmt\"\n\n"
	a := func(calls string) string { return head + "func A() {\n" + calls + "}\n" }
	b := head + "func B() {\n" + call("b") + "}\n"
	both := a(call("a") + call("b"))
	for _, tt := range []struct {
		name, snapshot, before string
		change                 map[string]string
		want                   string
	}{
		{name: "approved in another function", snapshot: "  \".:A:govet/printf\": 2\n  \".:A:vet/printf\": 2\n", before: both,
			change: map[string]string{"b.go": b, ".golyze/approvals/x.yaml": "violations: {\".:B:govet/printf\": 1}\n"}},
		{name: "approved in the same function", snapshot: "  \".:A:govet/printf\": 2\n  \".:A:vet/printf\": 2\n", before: both,
			change: map[string]string{"a.go": a(call("a") + call("b") + call("c")), ".golyze/approvals/x.yaml": "violations: {\".:A:govet/printf\": 1}\n"}},
		{name: "approved under the old ID", snapshot: "  \".:A:govet/printf\": 2\n  \".:A:vet/printf\": 2\n", before: both,
			change: map[string]string{"b.go": b, ".golyze/approvals/x.yaml": "violations: {\".:B:vet/printf\": 1}\n"}, want: "b.go:6 govet/printf\n"},
		{name: "room beside a number below zero", snapshot: "  \".:A:govet/printf\": 1\n  \".:A:vet/printf\": -1\n", before: a(""),
			change: map[string]string{"a.go": a(call("a"))}, want: "a.go:6 govet/printf\n"},
		{name: "room moved beside a number below zero", snapshot: "  \".:A:govet/printf\": 1\n  \".:Z:vet/printf\": -1\n", before: a(""),
			change: map[string]string{"b.go": b, ".golyze/approvals/x.yaml": "violations: {\".:A:govet/printf\": -1, \".:B:govet/printf\": 1}\n"}, want: "b.go:6 govet/printf\n"},
		{name: "a number below zero that the change removes", snapshot: "  \".:A:govet/printf\": 1\n  \".:A:vet/printf\": -1\n", before: a(""),
			change: map[string]string{"a.go": a(call("a")), ".golyze/approvals/0.yaml": "violations: {\".:A:govet/printf\": 1}\n"}, want: "a.go:6 govet/printf\n"},
		{name: "room beside an approval under the old ID", snapshot: "  \".:A:govet/printf\": 1\n", before: a(""),
			change: map[string]string{"a.go": a(call("a")), ".golyze/approvals/x.yaml": "violations: {\".:A:vet/printf\": 1}\n"}, want: "a.go:6 govet/printf\n"},
		{name: "two for an approval under both IDs", snapshot: "  \".:A:govet/printf\": 1\n", before: a(""),
			change: map[string]string{"a.go": a(call("a") + call("b")), ".golyze/approvals/x.yaml": "violations: {\".:A:govet/printf\": 1, \".:A:vet/printf\": 1}\n"},
			want:   "a.go:6 govet/printf\na.go:7 govet/printf\n"},
		{name: "room moved beside an approval under the old ID", snapshot: "  \".:A:govet/printf\": 1\n", before: a(""),
			change: map[string]string{"b.go": b, ".golyze/approvals/x.yaml": "violations: {\".:A:govet/printf\": -1, \".:B:govet/printf\": 1, \".:Z:vet/printf\": 1}\n"}, want: "b.go:6 govet/printf\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": strings.Replace(tt.before, "import \"fmt\"\n\nfunc A() {\n}", "func A() {\n}", 1),
				".golyze/approvals/0.yaml": "violations:\n" + tt.snapshot})
			record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
			commitAll(t)
			put(t, tt.change)
			if got := onlyFindings(t, "run", "--changed=HEAD"); got != tt.want {
				t.Errorf("golyze run --changed: %s", got)
			}
		})
	}
}

// The names in the comments were changed by hand, and the baseline still has the old
// ID. golyze run reports them, but a change that leaves both alone added nothing.
func TestChangedSuppressionsUnderTheOldID(t *testing.T) {
	line := func(what string) string {
		return "\tfmt.Printf(\"%d\\n\", \"" + what + "\") //golyze:ignore govet/printf " + what + "\n"
	}
	one := "package m\n\nimport \"fmt\"\n\nfunc A() {\n" + line("a") + "}\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": "package m\n",
		".golyze/approvals/0.yaml": "suppressions:\n  \".:A:vet/printf\": 1\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	put(t, map[string]string{"a.go": one})
	commitAll(t)
	put(t, map[string]string{"b.go": "package m\n\nfunc B() {}\n"})
	if got := onlyFindings(t, "run", "--changed=HEAD"); got != "" {
		t.Errorf("golyze run --changed: %s", got)
	}
	put(t, map[string]string{"a.go": strings.Replace(one, "}\n", line("b")+"}\n", 1)})
	if got := onlyFindings(t, "run", "--changed=HEAD"); !strings.Contains(got, "golyze/new-suppression") {
		t.Errorf("golyze run --changed with a second comment: %s", got)
	}
	put(t, map[string]string{"a.go": one})
	migrates(t)
	for _, args := range [][]string{{"run"}, {"run", "--changed=HEAD"}} {
		if got := onlyFindings(t, args...); got != "" {
			t.Errorf("%v after golyze migrate: %s", args, got)
		}
	}
}

// A number below zero under the old ID does not make comments that were approved
// look like some that nobody had approved.
func TestChangedSuppressionsBesideANumberBelowZero(t *testing.T) {
	line := func(what string) string {
		return "\tfmt.Printf(\"%d\\n\", \"" + what + "\") //golyze:ignore govet/printf " + what + "\n"
	}
	one := "package m\n\nimport \"fmt\"\n\nfunc A() {\n" + line("a") + "}\n"
	repository(t, map[string]string{"go.mod": goMod, "golyze.yaml": printfOn, "a.go": one,
		".golyze/approvals/0.yaml": "suppressions:\n  \".:A:govet/printf\": 1\n  \".:A:vet/printf\": -1\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	commitAll(t)
	put(t, map[string]string{"a.go": strings.Replace(one, "}\n", line("b")+"}\n", 1)})
	if got := onlyFindings(t, "run", "--changed=HEAD"); !strings.Contains(got, "golyze/new-suppression") {
		t.Errorf("golyze run --changed: %s", got)
	}
}
