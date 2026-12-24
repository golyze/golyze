package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	guarded     = "extends:\n  - golyze:recommended\n"
	recordGuard = "golyze/new-suppression,golyze/weakened-config"
	// guardsOff is what the report of a migration says of them.
	guardsOff = "golyze/missing-baseline, golyze/new-suppression and golyze/weakened-config are off. They report new suppressions and weaker configuration until a person approves them. To turn them on, set the three to error in the new file, and run golyze baseline record --rules " + recordGuard + "\n"
	// noGuards turns the rules that need a record off.
	noGuards = "  golyze/missing-baseline: off\n  golyze/new-suppression: off\n  golyze/weakened-config: off\n"
	// cleanA has nothing to report.
	cleanA = "package m\n\nfunc A() {}\n"
)

// removed deletes files or directories of the module.
func removed(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMissingBaseline(t *testing.T) {
	textFormat(t)
	many := "package m\n\nimport \"errors\"\n\nfunc A() {\n" + strings.Repeat("\terrors.New(\"a\")"+ignored+"\n", 20) + "}\n"
	module(t, map[string]string{"go.mod": goMod, "a.go": many, "sub/a.go": "package sub\n", "sub/golyze.yaml": guarded})
	wantFindings(t, "only a nested configuration", 1, "sub/golyze.yaml:1 golyze/missing-baseline\n")
	removed(t, "sub/golyze.yaml")
	wantFindings(t, "no golyze.yaml", 0, "")
	put(t, map[string]string{"golyze.yaml": guarded})
	wantFindings(t, "a new golyze.yaml", 1, "golyze.yaml:1 golyze/missing-baseline\n")

	commands := approveCommands(t)
	if want := "golyze baseline record --rules " + recordGuard; !slices.Equal(commands, []string{want}) {
		t.Fatalf("commands %q, want %q", commands, want)
	}
	if code, stdout, stderr := paste(t, commands[0]); code != 0 || !strings.HasPrefix(stdout, "recorded 20 suppressions and 1 configuration in ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "recorded", 0, "")
	record(t, 0, "nothing to record: no finding at the error or warning level and no suppression and no weaker configuration and no change to a rule is outside the baseline\n", "--rules", recordGuard)

	compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before, and 20 suppressions, 0 fewer\nupdated the summary of the configurations\n")
	wantFindings(t, "compacted", 0, "")
	compacted(t, "nothing to compact: the baseline has 0 findings and 20 suppressions\n")

	removed(t, ".golyze")
	wantFindings(t, "the record removed", 1, "golyze.yaml:1 golyze/missing-baseline\n")
	compacted(t, "nothing to compact: there is no baseline\n")
	wantFindings(t, "the record removed and compacted", 1, "golyze.yaml:1 golyze/missing-baseline\n")

	// With only suppressions there is still nothing to compare golyze.yaml with.
	put(t, map[string]string{".golyze/approvals/1.yaml": "suppressions:\n  \".:A:govet/unusedresult\": 20\n"})
	wantFindings(t, "only suppressions recorded", 1, "golyze.yaml:1 golyze/missing-baseline\n")
	compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before, and 20 suppressions, 0 fewer\n")
	wantFindings(t, "only suppressions compacted", 1, "golyze.yaml:1 golyze/missing-baseline\n")

	removed(t, ".golyze")
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  golyze/missing-baseline: off\n"})
	if _, stdout, _ := run("run"); strings.Count(stdout, "(golyze/new-suppression)") != 20 || strings.Contains(stdout, "golyze.yaml") {
		t.Errorf("without golyze/missing-baseline: %s", stdout)
	}
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  golyze/missing-baseline: warning\n"})
	if code, stdout, _ := run("run"); code != 1 || strings.Count(stdout, "(golyze/new-suppression)") != 20 {
		t.Errorf("a warning stands for errors: exit %d, %s", code, stdout)
	}
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  golyze/missing-baseline: off\n  golyze/new-suppression: off\n  golyze/weakened-config: off\n"})
	wantFindings(t, "all off", 0, "")
}

func TestWeakenedConfig(t *testing.T) {
	textFormat(t)
	const strict = "extends:\n  - golyze:recommended\nrules:\n  gosec/G104: warning\n"
	for _, tc := range []struct {
		name string
		now  map[string]string
		// want has the file and line of each finding, with the entry to approve.
		want []string
	}{
		{"a rule off", map[string]string{"golyze.yaml": strict + "  govet/unusedresult: off\n"}, []string{"golyze.yaml:5 golyze.yaml:govet/unusedresult"}},
		{"a rule removed", map[string]string{"golyze.yaml": guarded}, []string{"golyze.yaml:1 golyze.yaml:gosec/G104"}},
		{"an override", map[string]string{"golyze.yaml": strict + "overrides:\n  - files: [\"**/*_test.go\"]\n    rules:\n      gosec/G104: shadow\n"}, []string{"golyze.yaml:8 golyze.yaml:gosec/G104 in **/*_test.go"}},
		{"ignores", map[string]string{"golyze.yaml": strict + "ignores:\n  - \"**\"\n"}, []string{"golyze.yaml:6 golyze.yaml:ignores **"}},
		{"ignores of golyze.yaml", map[string]string{"golyze.yaml": strict + "  govet/unusedresult: off\nignores: [golyze.yaml]\n"}, []string{"golyze.yaml:5 golyze.yaml:govet/unusedresult", "golyze.yaml:6 golyze.yaml:ignores golyze.yaml"}},
		{"the rule itself off", map[string]string{"golyze.yaml": strict + "  golyze/weakened-config: off\n"}, []string{"golyze.yaml:5 golyze.yaml:golyze/weakened-config"}},
		{
			"the rule off for golyze.yaml", map[string]string{"golyze.yaml": strict + "overrides:\n  - files: [golyze.yaml]\n    rules: {golyze/weakened-config: off}\n"},
			[]string{"golyze.yaml:7 golyze.yaml:golyze/weakened-config in golyze.yaml"},
		},
		{"new-suppression off", map[string]string{"golyze.yaml": strict + "  golyze/new-suppression: off\n"}, []string{"golyze.yaml:5 golyze.yaml:golyze/new-suppression"}},
		{"a nested configuration", map[string]string{"golyze.yaml": strict, "sub/golyze.yaml": "rules: {}\n"}, []string{"sub/golyze.yaml:1 sub/golyze.yaml"}},
		{"a stricter nested one", map[string]string{"golyze.yaml": strict, "sub/golyze.yaml": "extends: [../golyze.yaml]\n"}, []string{"sub/golyze.yaml:1 sub/golyze.yaml"}},
		{"no configuration", map[string]string{}, []string{"golyze.yaml:1 golyze.yaml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": strict, "a.go": cleanA, "sub/a.go": "package sub\n"})
			record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
			wantFindings(t, "recorded", 0, "")
			removed(t, "golyze.yaml")
			put(t, tc.now)
			var findings, entries []string
			for _, w := range tc.want {
				at, entry, _ := strings.Cut(w, " ")
				findings, entries = append(findings, at+" golyze/weakened-config\n"), append(entries, entry)
			}
			if len(tc.want) == 0 {
				wantFindings(t, "not weaker", 0, "")
				return
			}
			wantFindings(t, "weaker", 1, strings.Join(findings, ""))
			compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before\nupdated the summary of the configurations\n"+keptFor(t, entries))
			wantFindings(t, "weaker, and compacted", 1, strings.Join(findings, ""))
			commands := approveCommands(t)
			for i, entry := range entries {
				if want := "golyze approve '" + entry + "' --reason '...'"; i >= len(commands) || commands[i] != want {
					t.Fatalf("commands %q, want %q", commands, want)
				}
				if code, stdout, stderr := paste(t, commands[i]); code != 0 {
					t.Fatalf("%s: exit %d, stdout %q, stderr %q", commands[i], code, stdout, stderr)
				}
				notApproved(t, "nothing to approve", entry, "--reason", "again")
			}
			wantFindings(t, "approved", 0, "")
			if code, stdout, stderr := run("baseline", "compact"); code != 0 || strings.Contains(stdout, "kept") {
				t.Errorf("compact: exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			if len(tc.now) > 0 {
				wantFindings(t, "approved and compacted", 0, "")
			}
		})
	}
}

func TestWeakenedConfigByPresets(t *testing.T) {
	textFormat(t)
	for _, tc := range []struct {
		name, now string
		code      int
		want      string
	}{
		{"a preset removed", "extends: [\"golyze:golyze\", \"golyze:errcheck\"]\n", 1, "golyze.yaml:1:1: unused/unused-object went from error to off"},
		{"its rules spelled out", "extends: [\"golyze:errcheck\", \"golyze:golyze\"]\nrules:\n  unused/unused-object: error\n", 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": "extends: [\"golyze:golyze\", \"golyze:errcheck\", \"golyze:unused\"]\n", "a.go": cleanA})
			record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
			put(t, map[string]string{"golyze.yaml": tc.now})
			code, stdout, stderr := run("run")
			if code != tc.code || !strings.HasPrefix(stdout, tc.want) || strings.Count(stdout, "went from") != tc.code {
				t.Errorf("exit %d, stdout %q, stderr %q, want exit %d, %q", code, stdout, stderr, tc.code, tc.want)
			}
		})
	}
}

// keptFor is what golyze baseline compact says of entries that nobody approved.
// It does not know of a configuration that the summary has not.
func keptFor(t *testing.T, entries []string) string {
	t.Helper()
	var out strings.Builder
	for _, e := range entries {
		if e != "sub/golyze.yaml" {
			out.WriteString("kept what the summary has for " + e + ": the change is not approved\n")
		}
	}
	return out.String()
}

// TestWeakenedConfigAfterAnUpgrade has a record of an older golyze, whose preset
// had a rule more: only what golyze.yaml itself no longer has is weaker.
func TestWeakenedConfigAfterAnUpgrade(t *testing.T) {
	textFormat(t)
	const (
		gone    = "gosec/G104"
		was     = "extends: [\"golyze:golyze\", \"golyze:unused\"]\n"
		finding = "golyze.yaml:1 golyze/weakened-config\n"
	)
	for _, tc := range []struct {
		name, now string
		presets   bool // whether the record says what came from a preset
		code      int
		want      string
	}{
		{"preset changed", was, true, 0, ""},
		{"record without presets", was, false, 1, finding},
		{"preset removed too", "extends: [\"golyze:golyze\"]\nrules:\n  unused/unused-object: error\n", true, 1, finding},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": was, "a.go": cleanA})
			record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
			paths, err := filepath.Glob(".golyze/approvals/*.yaml")
			if err != nil || len(paths) != 1 {
				t.Fatal(paths, err)
			}
			data, err := os.ReadFile(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			for _, add := range [][2]string{{"    rules:\n", "      " + gone + ": error\n"}, {"      golyze:unused:\n", "        - " + gone + "\n"}} {
				if strings.Count(text, add[0]) != 1 {
					t.Fatalf("no single %q in\n%s", add[0], text)
				}
				text = strings.Replace(text, add[0], add[0]+add[1], 1)
			}
			if !tc.presets {
				text, _, _ = strings.Cut(text, "    presets:\n")
			}
			put(t, map[string]string{paths[0]: text, "golyze.yaml": tc.now})
			wantFindings(t, tc.name, tc.code, tc.want)
		})
	}
}

func TestWeakenedConfigCannotBeHidden(t *testing.T) {
	textFormat(t)
	const weaker = guarded + "rules:\n  govet/unusedresult: off\n"
	for name, files := range map[string]map[string]string{
		"a comment for a file": {"a.go": "//golyze:ignore-file golyze/weakened-config x\npackage m\n"},
		"a comment in it":      {"golyze.yaml": "extends:\n  - golyze:recommended\nrules:\n  govet/unusedresult: off #golyze:ignore golyze/weakened-config x\n"},
		"feedback":             {".golyze/feedback/1.yaml": "config:\n  \"golyze.yaml:govet/unusedresult\": off\n"},
		"a violation":          {".golyze/approvals/1.yaml": "violations:\n  \".:@golyze.yaml:golyze/weakened-config\": 9\n"},
		"a suppression":        {".golyze/approvals/1.yaml": "suppressions:\n  \".:@golyze.yaml:golyze/weakened-config\": 9\n"},
		"ignores":              {"golyze.yaml": weaker + "ignores: [\"**\", \"golyze.yaml\"]\n"},
		"the rule at warning":  {"golyze.yaml": weaker + "  golyze/weakened-config: warning\n"},
		"the rule at shadow":   {"golyze.yaml": weaker + "  golyze/weakened-config: shadow\n"},
		"every rule off":       {"golyze.yaml": "rules: {}\n"},
		"a summary emptied":    {".golyze/config/summary.yaml": "summaries:\n  golyze.yaml: {}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": guarded, "a.go": cleanA})
			record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
			compacted(t, "folded in 1 approval file; the baseline has 0 findings, 0 fewer than before\nupdated the summary of the configurations\n")
			put(t, map[string]string{"golyze.yaml": weaker})
			put(t, files)
			code, stdout, stderr := run("run")
			if name == "a summary emptied" {
				// Someone who edits the record has it in the diff.
				if code != 0 {
					t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
				}
				return
			}
			if code != 1 || !strings.Contains(stdout, "govet/unusedresult went from error to off, which is not approved (golyze/weakened-config)\n") && !strings.Contains(stdout, "cannot be suppressed") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}

func TestMissingBaselineCannotBeHidden(t *testing.T) {
	textFormat(t)
	for name, files := range map[string]map[string]string{
		"a comment for a file":   {"a.go": "//golyze:ignore-file golyze/missing-baseline x\npackage m\n"},
		"feedback":               {".golyze/feedback/1.yaml": "summaries:\n  golyze.yaml: {}\n"},
		"a violation":            {".golyze/approvals/1.yaml": "violations:\n  \".:@golyze.yaml:golyze/missing-baseline\": 9\n"},
		"ignores":                {"golyze.yaml": guarded + "ignores: [\"**\", \"golyze.yaml\"]\n"},
		"an approval of nothing": {".golyze/approvals/1.yaml": "config:\n  \"golyze.yaml:golyze/missing-baseline\": off\n"},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": guarded, "a.go": cleanA})
			put(t, files)
			if code, stdout, stderr := run("run"); code != 1 || !strings.Contains(stdout, "(golyze/missing-baseline)\n") && !strings.Contains(stdout, "cannot be suppressed") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}

// A finding of another rule in golyze.yaml, on the same line, must not take the
// place of these: golyze shows one of a line for other rules.
func TestGuardFindingsOfOneLine(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": "extends: [golyze:recommended]\nrules: {gosec/G104: error, gosec/G304: error}\n", "a.go": cleanA})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	put(t, map[string]string{"golyze.yaml": "extends: [golyze:recommended]\nrules: {gosec/G104: \"off\", gosec/G304: warning}\n"})
	wantFindings(t, "two on a line", 1, "golyze.yaml:2 golyze/weakened-config\ngolyze.yaml:2 golyze/weakened-config\n")
}

func TestWeakenedConfigAfterMoreChanges(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": guarded, "a.go": cleanA, "sub/a.go": "package sub\n"})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  govet/unusedresult: warning\n"})
	text := approved(t, "golyze.yaml:govet/unusedresult", "--reason", "for now")
	if want := "config:\n  \"golyze.yaml:govet/unusedresult\": \"warning\"\nat: \"golyze.yaml:4\"\nreason: \"for now\"\n"; !strings.HasSuffix(text, want) {
		t.Errorf("the approval is\n%s", text)
	}
	wantFindings(t, "warning is approved", 0, "")
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  govet/unusedresult: off\n"})
	wantFindings(t, "off is not", 1, "golyze.yaml:4 golyze/weakened-config\n")
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  gosec/G104: error\n"})
	wantFindings(t, "stricter", 0, "")
	compacted(t, "folded in 2 approval files; the baseline has 0 findings, 0 fewer than before\nupdated the summary of the configurations\n")
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  govet/unusedresult: warning\n"})
	wantFindings(t, "going back after a compaction", 1, "golyze.yaml:1 golyze/weakened-config\ngolyze.yaml:4 golyze/weakened-config\n")

	// An approved new file is recorded whole.
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  gosec/G104: error\n", "sub/golyze.yaml": "rules:\n  govet/unusedresult: error\n"})
	approved(t, "sub/golyze.yaml", "--reason", "sub is generated")
	wantFindings(t, "the new file approved", 0, "")
	put(t, map[string]string{"sub/golyze.yaml": "rules:\n  govet/unusedresult: off\n"})
	wantFindings(t, "and weakened", 1, "sub/golyze.yaml:2 golyze/weakened-config\n")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", "golyze/weakened-config")
	wantFindings(t, "recorded again", 0, "")
}

func TestApproveConfigRefuses(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": guarded, "a.go": cleanA})
	notApproved(t, "golyze baseline record --rules", "golyze.yaml:govet/unusedresult", "--reason", "x")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	notApproved(t, "nothing to approve", "golyze.yaml:govet/unusedresult", "--reason", "x")
	notApproved(t, "nothing to approve", "golyze.yaml", "--reason", "x")
	notApproved(t, "nothing to approve", "sub/golyze.yaml", "--reason", "x")
	notApproved(t, "say with --reason", "golyze.yaml:govet/unusedresult")
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  govet/unusedresult: off\n"})
	notApproved(t, "nothing to approve", "golyze.yaml:govet/unusedresult in **", "--reason", "x")
	put(t, map[string]string{"other.yaml": "rules: {}\n"})
	notApproved(t, "nothing to approve", "other.yaml", "--reason", "x")
}

func TestWeakenedConfigWithTheFlag(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": guarded, "ci/strict.yaml": guarded, "a.go": cleanA})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	wantFindings(t, "another file", 1, "ci/strict.yaml:1 golyze/weakened-config\n", "--config", "ci/strict.yaml")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard, "--config", "ci/strict.yaml")
	wantFindings(t, "the other file recorded", 0, "", "--config", "ci/strict.yaml")
	put(t, map[string]string{"ci/strict.yaml": guarded + "rules:\n  govet/unusedresult: off\n"})
	wantFindings(t, "the nearest one", 0, "")
	wantFindings(t, "the other file weaker", 1, "ci/strict.yaml:4 golyze/weakened-config\n", "--config", "ci/strict.yaml")
	commands := approveCommands(t, "--config", "ci/strict.yaml")
	if want := "golyze approve 'ci/strict.yaml:govet/unusedresult' --config 'ci/strict.yaml' --reason '...'"; !slices.Equal(commands, []string{want}) {
		t.Fatalf("commands %q, want %q", commands, want)
	}
	// A plain compaction keeps what nobody approved there.
	if code, stdout, stderr := run("baseline", "compact"); code != 0 || !strings.Contains(stdout, "kept what the summary has for ci/strict.yaml:govet/unusedresult") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := paste(t, commands[0]); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "approved", 0, "", "--config", "ci/strict.yaml")
	removed(t, "ci")
	wantFindings(t, "the other file gone", 1, "ci/strict.yaml:1 golyze/weakened-config\n")
}

// The configuration can be above the module, and golyze run in a directory below.
func TestWeakenedConfigAboveTheModule(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"golyze.yaml": guarded, "api/go.mod": goMod, "api/a.go": cleanA, "api/sub/a.go": "package sub\n"})
	t.Chdir(filepath.Join("api", "sub"))
	code, stdout, stderr := run("baseline", "record", "--rules", recordGuard)
	if code != 0 || !strings.HasPrefix(stdout, "recorded 1 configuration in ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "recorded", 0, "")
	put(t, map[string]string{"../../golyze.yaml": guarded + "rules:\n  govet/unusedresult: off\n"})
	commands := approveCommands(t)
	if want := "golyze approve '../golyze.yaml:govet/unusedresult' --reason '...'"; !slices.Equal(commands, []string{want}) {
		t.Fatalf("commands %q, want %q", commands, want)
	}
	if code, stdout, stderr := paste(t, commands[0]); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "approved", 0, "")
}

// A configuration must not take itself, or files, out of the comparison.
func TestWeakenedConfigCannotLeave(t *testing.T) {
	textFormat(t)
	setUp := func(t *testing.T) {
		module(t, map[string]string{"go.mod": goMod, "golyze.yaml": guarded, "a.go": cleanA, "sub/a.go": "package sub\n", "sub/golyze.yaml": guarded, "e2e/a_test.go": "package e2e\n"})
		record(t, 0, "recorded 2 configurations in FILE\n", "--rules", recordGuard)
		wantFindings(t, "recorded", 0, "")
	}
	link := func(t *testing.T, name, to string) {
		removed(t, name)
		if err := os.Symlink(to, name); err != nil {
			t.Skip(err)
		}
	}
	t.Run("a link that cannot be read", func(t *testing.T) {
		for _, to := range []string{"golyze.yaml", "nowhere.yaml", strings.Repeat("x", 300)} {
			for _, name := range []string{"golyze.yaml", "sub/golyze.yaml"} {
				setUp(t)
				link(t, name, to)
				if code, stdout, stderr := run("run"); code != 2 || !strings.Contains(stderr, "golyze.yaml") {
					t.Errorf("%s to %.20s: exit %d, stdout %q, stderr %q", name, to, code, stdout, stderr)
				}
			}
		}
	})
	t.Run("tests that it ignores", func(t *testing.T) {
		setUp(t)
		put(t, map[string]string{"e2e/golyze.yaml": "extends: [../golyze.yaml]\nignores: [\"**/*_test.go\"]\n"})
		wantFindings(t, "new", 1, "e2e/golyze.yaml:1 golyze/weakened-config\n")
		put(t, map[string]string{"a.go": cleanA + "\nfunc B() {}\n"})
		wantFindings(t, "after an edit", 1, "e2e/golyze.yaml:1 golyze/weakened-config\n")
		put(t, map[string]string{"e2e/golyze.yaml": "extends: [../golyze.yaml]\n"})
		approved(t, "e2e/golyze.yaml", "--reason", "x")
		wantFindings(t, "approved", 0, "")
		put(t, map[string]string{"e2e/golyze.yaml": "extends: [../golyze.yaml]\nignores: [\"**/*_test.go\"]\n"})
		wantFindings(t, "recorded", 1, "e2e/golyze.yaml:2 golyze/weakened-config\n")
	})
	t.Run("a module of its own", func(t *testing.T) {
		setUp(t)
		put(t, map[string]string{"sub/go.mod": "module example.com/sub\n\ngo 1.25\n", "sub/golyze.yaml": "rules: {}\n"})
		t.Chdir("sub")
		wantFindings(t, "without a record", 1, "golyze.yaml:1 golyze/missing-baseline\n")
		commands := approveCommands(t)
		if want := "golyze baseline record --rules " + recordGuard; !slices.Equal(commands, []string{want}) {
			t.Fatalf("commands %q, want %q", commands, want)
		}
		if code, stdout, stderr := paste(t, commands[0]); code != 0 {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		wantFindings(t, "recorded", 0, "")
		// The no-change rerun depends on the record around it too.
		removed(t, ".golyze")
		wantFindings(t, "the record removed", 1, "golyze.yaml:1 golyze/missing-baseline\n")
		removed(t, "../.golyze")
		wantFindings(t, "no record around it", 0, "")
	})
	t.Run("a module of its own with a lower level", func(t *testing.T) {
		for _, level := range []string{"warning", "shadow"} {
			setUp(t)
			put(t, map[string]string{"sub/go.mod": "module example.com/sub\n\ngo 1.25\n", "sub/golyze.yaml": "rules:\n  golyze/missing-baseline: " + level + "\n"})
			t.Chdir("sub")
			wantFindings(t, level, 1, "golyze.yaml:1 golyze/missing-baseline\n")
		}
	})
	t.Run("a module of its own without a configuration", func(t *testing.T) {
		setUp(t)
		put(t, map[string]string{"sub/go.mod": "module example.com/sub\n\ngo 1.25\n"})
		removed(t, "golyze.yaml", "sub/golyze.yaml")
		t.Chdir("sub")
		wantFindings(t, "removed", 1, "go.mod:1 golyze/missing-baseline\n")
		put(t, map[string]string{"../golyze.yaml": guarded, "golyze.yaml": guarded})
		wantFindings(t, "restored", 1, "golyze.yaml:1 golyze/missing-baseline\n")
	})
	t.Run("a module that never had a configuration", func(t *testing.T) {
		module(t, map[string]string{"go.mod": goMod, "sub/a.go": "package sub\n", "sub/golyze.yaml": guarded, "tools/go.mod": "module example.com/tools\n\ngo 1.25\n", "tools/a.go": "package tools\n"})
		record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
		t.Chdir("tools")
		wantFindings(t, "tools", 1, "go.mod:1 golyze/missing-baseline\n")
	})
	t.Run("a go.mod that moves up", func(t *testing.T) {
		module(t, map[string]string{"app/go.mod": "module example.com/m/app\n\ngo 1.25\n", "app/golyze.yaml": guarded, "app/a.go": "package app\n"})
		t.Chdir("app")
		record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
		removed(t, "go.mod")
		put(t, map[string]string{"../go.mod": goMod, "golyze.yaml": "rules: {}\n"})
		wantFindings(t, "rules off", 1, "golyze.yaml:1 golyze/missing-baseline\n")
		removed(t, "golyze.yaml")
		wantFindings(t, "no configuration", 1, "../go.mod:1 golyze/missing-baseline\n")
	})
	t.Run("what a run without a file to lint depends on", func(t *testing.T) {
		setUp(t)
		put(t, map[string]string{"strict.yaml": "rules:\n  gosec/G104: error\n", "e2e/golyze.yaml": "extends: [../strict.yaml, golyze:golyze]\nignores: [\"**/*_test.go\"]\n", "e2e/a_test.go": "package e2e\n\nimport \"errors\"\n\nfunc a() { errors.New(\"a\") }\n"})
		record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
		wantFindings(t, "recorded", 0, "", "./e2e")
		put(t, map[string]string{"strict.yaml": "rules:\n  gosec/G104: \"off\"\n"})
		wantFindings(t, "an extended file edited", 1, "strict.yaml:2 golyze/weakened-config\n", "./e2e")
		put(t, map[string]string{"strict.yaml": "rules:\n  gosec/G104: error\n"})
		wantFindings(t, "and back", 0, "", "./e2e")
		put(t, map[string]string{"e2e/golyze.yaml": "extends: [../strict.yaml, golyze:golyze]\n"})
		if code, stdout, stderr := run("run", "./e2e"); code != 1 || !strings.Contains(stdout, "(gosec/G104)") {
			t.Errorf("linted again: exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	})
	t.Run("a link above the module after a run", func(t *testing.T) {
		module(t, map[string]string{"api/go.mod": goMod, "api/a.go": cleanA})
		t.Chdir("api")
		wantFindings(t, "no configuration", 0, "")
		link(t, "../golyze.yaml", "nowhere")
		if code, stdout, stderr := run("run"); code != 2 {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	})
}

func TestRunChangedReportsWeakenedConfig(t *testing.T) {
	textFormat(t)
	changedRepo(t)
	const clean = "0 new since HEAD (1 existing not shown)\n"
	put(t, map[string]string{"golyze.yaml": guarded})
	wantGuardsSinceHead(t, 1, "golyze.yaml:1 golyze/missing-baseline\n1 new since HEAD (1 existing not shown)\n")
	commitAll(t)
	// It was missing before the change, and what the change adds is still reported.
	wantGuardsSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	put(t, map[string]string{"app/s.go": strings.Replace(suppressedA, "package m", "package app", 1)})
	if code, stdout, _ := run("run", "--new=HEAD"); code != 1 || !strings.Contains(stdout, "(golyze/new-suppression)") {
		t.Errorf("an added suppression in a module without a record: exit %d, %s", code, stdout)
	}
	removed(t, "app/s.go")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	commitAll(t)
	wantGuardsSinceHead(t, 0, clean)

	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  gosec/G104: error\n  govet/unusedresult: warning\n"})
	const weaker = "golyze.yaml:5 golyze/weakened-config\n"
	wantGuardsSinceHead(t, 1, weaker+"1 new since HEAD (1 existing not shown)\n")
	wantGuardsSinceHead(t, 1, weaker+"1 new since HEAD (0 existing not shown)\n", "./app")
	commitAll(t)
	wantGuardsSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	put(t, map[string]string{"golyze.yaml": guarded + "rules:\n  govet/unusedresult: off\n"})
	wantGuardsSinceHead(t, 1, "golyze.yaml:4 golyze/weakened-config\n1 new since HEAD (0 existing not shown)\n")
	approved(t, "golyze.yaml:govet/unusedresult", "--reason", "x")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n")
	commitAll(t)

	// Only the targets that have the file are concerned.
	put(t, map[string]string{"app/golyze.yaml": "rules: {}\n"})
	wantGuardsSinceHead(t, 1, "app/golyze.yaml:1 golyze/weakened-config\n1 new since HEAD (0 existing not shown)\n")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n", "./lib")
	removed(t, "app/golyze.yaml", ".golyze")
	wantGuardsSinceHead(t, 1, "golyze.yaml:1 golyze/missing-baseline\n1 new since HEAD (0 existing not shown)\n")
}

func TestRunChangedWithoutAnOlderConfiguration(t *testing.T) {
	textFormat(t)
	changedRepo(t)
	put(t, map[string]string{"golyze.yaml": guarded, "sub/a.go": "package sub\n", "sub/golyze.yaml": "extends: [../golyze.yaml]\n"})
	record(t, 0, "recorded 2 configurations in FILE\n", "--rules", recordGuard)
	commitAll(t)

	// A module that the change made had no finding before.
	put(t, map[string]string{"sub/go.mod": "module example.com/sub\n\ngo 1.25\n", "sub/golyze.yaml": "rules: {}\n"})
	t.Chdir("sub")
	wantGuardsSinceHead(t, 1, "golyze.yaml:1 golyze/missing-baseline\n1 new since HEAD (0 existing not shown)\n")
	t.Chdir("..")
	removed(t, "sub")

	// Of a new configuration that nobody approved, more can be weaker.
	put(t, map[string]string{"app/golyze.yaml": "extends: [../golyze.yaml]\n", "e2e/a_test.go": "package e2e\n", "e2e/golyze.yaml": "extends: [../golyze.yaml]\n"})
	approved(t, "sub/golyze.yaml", "--reason", "x")
	commitAll(t)
	wantGuardsSinceHead(t, 0, "0 new since HEAD (3 existing not shown)\n")
	put(t, map[string]string{"app/golyze.yaml": "rules: {}\n", "e2e/golyze.yaml": "ignores: [\"*_test.go\"]\n"})
	wantGuardsSinceHead(t, 1, "app/golyze.yaml:1 golyze/weakened-config\n1 new since HEAD (0 existing not shown)\n", "./app")
	wantGuardsSinceHead(t, 1, "e2e/golyze.yaml:1 golyze/weakened-config\n1 new since HEAD (0 existing not shown)\n", "./e2e")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", "./lib")
}

func TestRunChangedAfterAGoModMoved(t *testing.T) {
	textFormat(t)
	changedRepo(t)
	const nested = "module example.com/m/app2\n\ngo 1.25\n"
	put(t, map[string]string{"app2/go.mod": nested, "app2/a.go": "package app2\n", "app2/golyze.yaml": guarded})
	t.Chdir("app2")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	commitAll(t)
	removed(t, "go.mod")
	put(t, map[string]string{"golyze.yaml": "rules: {}\n"})
	wantGuardsSinceHead(t, 1, "golyze.yaml:1 golyze/missing-baseline\n1 new since HEAD (0 existing not shown)\n", ".")
}

// No change of the repository is one of a file outside it.
func TestRunChangedWithAConfigurationElsewhere(t *testing.T) {
	textFormat(t)
	changedRepo(t)
	put(t, map[string]string{"../shared.yaml": guarded, "golyze.yaml": "extends: [../shared.yaml]\n"})
	commitAll(t)
	wantGuardsSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	removed(t, "golyze.yaml")
	commitAll(t)
	put(t, map[string]string{"../go.mod": "module example.com/above\n\ngo 1.25\n", "../a.go": "package above\n", "../golyze.yaml": guarded, "golyze.yaml": "rules: {}\n"})
	commitAll(t)
	t.Chdir("..")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	t.Chdir("work")
	wantGuardsSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	removed(t, "../go.mod", "../a.go", "../golyze.yaml", "../.golyze", "golyze.yaml")
	commitAll(t)

	put(t, map[string]string{"../strict.yaml": guarded})
	wantGuardsSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n", "--config", "../strict.yaml")
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard, "--config", "../strict.yaml")
	commitAll(t)
	put(t, map[string]string{"../strict.yaml": guarded + "rules:\n  gosec/G104: \"off\"\n  govet/unusedresult: warning\n"})
	wantGuardsSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n", "--config", "../strict.yaml")
	removed(t, ".golyze")
	wantGuardsSinceHead(t, 1, "../strict.yaml:1 golyze/missing-baseline\n1 new since HEAD (1 existing not shown)\n", "--config", "../strict.yaml")
}

// wantGuardsSinceHead is wantSinceHead without the lines of the hints.
func wantGuardsSinceHead(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	got, stdout, stderr := run(append([]string{"run", "--new=HEAD"}, args...)...)
	if out := findingLines(stdout); got != code || out != want {
		t.Errorf("%v: exit %d, want %d\n%swant\n%sstderr: %s", args, got, code, out, want, stderr)
	}
}

// uncheckedA has a finding of a linter that golangci-lint has on by default, and a
// comment for it.
const uncheckedA = "package m\n\nimport \"os\"\n\nfunc A() {\n\tos.Remove(\"a\") //golyze:ignore errcheck/unchecked-error best effort\n}\n"

func TestMigrateBelowARecord(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{
		"go.mod": goMod, "a.go": cleanA, "golyze.yaml": guarded,
		"api/go.mod": nestedMod, "api/a.go": strings.Replace(uncheckedA, "package m", "package api", 1), "api/.golangci.yml": "version: \"2\"\n",
	})
	record(t, 0, "recorded 1 configuration in FILE\n", "--rules", recordGuard)
	t.Chdir("api")
	const command = "golyze baseline record --rules " + recordGuard
	code, stdout, stderr := run("migrate", "golangci-lint")
	if want := "The record in ../.golyze covers the module in . too, so golyze run reports golyze/missing-baseline there, whatever the new file says, until the module has a record of its own. Ask the maintainers, and then run there " + command + "\n"; code != 0 || !strings.Contains(stderr, want) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "migrated", 1, "golyze.yaml:1 golyze/missing-baseline\n")
	if code, stdout, stderr := paste(t, command); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "recorded", 0, "")
}

func TestMigrateLeavesTheGuardsOff(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a.go": uncheckedA, ".golangci.yml": "version: \"2\"\n"})
	code, stdout, stderr := run("migrate", "golangci-lint")
	const command = "golyze baseline record --rules " + recordGuard
	if code != 0 || !strings.Contains(stdout+stderr, guardsOff) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	data, err := os.ReadFile("golyze.yaml")
	if err != nil {
		t.Fatal(err)
	}
	config := string(data)
	if !strings.Contains(config, "  # "+command+"\n  golyze/missing-baseline: \"off\"\n") {
		t.Errorf("golyze.yaml has no comment that says how to turn the rules on:\n%s", config)
	}
	wantFindings(t, "after migrating", 0, "")
	for _, id := range []string{"missing-baseline", "new-suppression", "weakened-config"} {
		if !strings.Contains(config, "golyze/"+id+": \"off\"") {
			t.Errorf("golyze/%s is not off:\n%s", id, config)
		}
		config = strings.Replace(config, "golyze/"+id+": \"off\"", "golyze/"+id+": error", 1)
	}
	put(t, map[string]string{"golyze.yaml": config})
	wantFindings(t, "turned on", 1, "golyze.yaml:1 golyze/missing-baseline\n")
	if code, stdout, stderr := paste(t, command); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantFindings(t, "turned on and recorded", 0, "")
}
