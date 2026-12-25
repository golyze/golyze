package cli

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

const noPrintln = `message: Do not call log.Println.
hint: Use log.Print.
pattern: log.Println($*args)
fix: log.Print($*args)
examples:
  invalid:
    - code: 'func f() { log.Println("a") }'
      fixed: 'func f() { log.Print("a") }'
  valid: ['func f() { log.Print("a") }']
`

const (
	printlnCode = "package m\n\nimport \"log\"\n\nfunc F(b int) {\n\tlog.Println(\"a\", b)\n}\n"
	printCode   = "package m\n\nimport \"log\"\n\nfunc F(b int) {\n\tlog.Print(\"a\", b)\n}\n"
	printlnText = "a.go:6:2: Do not call log.Println. (local/r)\n\thint: Use log.Print.\n"
	printlnDone = "a.go:6:2: fixed: Do not call log.Println. (local/r)\n"
)

func TestPatternRuleFixSafety(t *testing.T) {
	const more, count = "1 more finding can be fixed with --fix-suggestions\n", "1 finding can be fixed with --fix\n"
	for _, tc := range []struct {
		name, config, rule string
		safe               bool
	}{
		{"by default", "error", "", false},
		{"suggestion in the rule file", "error", "fix-safety: suggestion\n", false},
		{"safe in the rule file", "error", "fix-safety: safe\n", true},
		{"safe in golyze.yaml", "{ level: error, fix: safe }", "", true},
		{"golyze.yaml wins", "{ level: error, fix: suggestion }", "fix-safety: safe\n", false},
		{"golyze.yaml wins the other way", "{ level: error, fix: safe }", "fix-safety: suggestion\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			textModule(t, map[string]string{
				"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": printlnCode,
				"golyze.yaml": "rules:\n  local/r: " + tc.config + "\n", ".golyze/rules/r.yaml": noPrintln + tc.rule,
			})
			applied := "golyze run --fix-suggestions"
			if tc.safe {
				applied = "golyze run --fix"
				wantFixRun(t, "", 1, printlnText+count, "")
				wantFixRun(t, "--fix", 0, printlnDone, "")
			} else {
				wantFixRun(t, "", 1, printlnText, "")
				wantFixRun(t, "--fix", 1, printlnText+more, "")
				wantFiles(t, map[string]string{"a.go": printlnCode})
				wantFixRun(t, "--fix-suggestions", 0, printlnDone, "")
			}
			wantFiles(t, map[string]string{"a.go": printCode})
			if _, stdout, _ := run("explain", "local/r"); !strings.Contains(stdout, "\nFix: log.Print($*args)\nApplied by: "+applied+"\n") {
				t.Errorf("golyze explain:\n%s", stdout)
			}
		})
	}
}

// The imports, the code around a match and what several statements leave behind.
func TestPatternRuleFixCompiles(t *testing.T) {
	rule := func(pattern, fix string) string {
		return "message: m\nhint: h\npattern: |\n  " + strings.ReplaceAll(pattern, "\n", "\n  ") + "\nfix: |\n  " + strings.ReplaceAll(fix, "\n", "\n  ") + "\n"
	}
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  local/double: error\n  local/itoa: error\n  local/locked: error\n" +
			"  local/broken: error\n",
		".golyze/rules/double.yaml": rule("double($x)", "$x + $x"),
		".golyze/rules/itoa.yaml":   rule(`fmt.Sprintf("%d", $n)`, "strconv.Itoa($n)"),
		".golyze/rules/locked.yaml": rule("$m.Lock()\n$*b\n$m.Unlock()", "func() {\n  $m.Lock()\n  defer $m.Unlock()\n  $*b\n}()"),
		".golyze/rules/broken.yaml": rule("broken()", "missing()"),
		"a.go":                      "package m\n\nfunc double(x int) int { return x + x }\n\nfunc F(a int) int { return double(a) * 3 }\n",
		"b.go":                      "package m\n\nimport \"fmt\"\n\nfunc S(a int) string { return fmt.Sprintf(\"%d\", a) }\n",
		"c.go":                      "package m\n\nimport \"sync\"\n\nfunc L(m, n *sync.Mutex, f func()) {\n\tm.Lock()\n\tf() // guarded\n\tm.Unlock()\n\n\tf()\n\n\tn.Lock()\n\tn.Unlock()\n}\n",
		"d/d.go":                    "package d\n\nfunc broken() {}\n\nfunc D() { broken() }\n",
		"a_test.go":                 "package m\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {\n\tif F(2) != 12 || S(4) != \"4\" {\n\t\tt.Fatal(F(2), S(4))\n\t}\n}\n",
	})
	code, stdout, stderr := run("run", "--fix-suggestions")
	if code != 1 || !strings.HasSuffix(stdout, "d/d.go:5:12: m (local/broken)\n\thint: h\n") || strings.Count(stdout, "\n") != 5 ||
		stderr != "golyze: the fixes of local/broken in example.com/m/d are left out: the code does not type-check with them (d/d.go:5 with the fixes: undefined: missing)\n" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	wantFiles(t, map[string]string{
		"a.go":   "package m\n\nfunc double(x int) int { return x + x }\n\nfunc F(a int) int { return (a + a) * 3 }\n",
		"b.go":   "package m\n\nimport \"strconv\"\n\nfunc S(a int) string { return strconv.Itoa(a) }\n",
		"c.go":   "package m\n\nimport \"sync\"\n\nfunc L(m, n *sync.Mutex, f func()) {\n\tfunc() {\n\t\tm.Lock()\n\t\tdefer m.Unlock()\n\t\tf() // guarded\n\t}()\n\n\tf()\n\n\tfunc() {\n\t\tn.Lock()\n\t\tdefer n.Unlock()\n\t}()\n}\n",
		"d/d.go": "package d\n\nfunc broken() {}\n\nfunc D() { broken() }\n",
	})
	if out, err := exec.Command("go", "test", "./...").CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestPatternRuleWithoutFix(t *testing.T) {
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": printlnCode,
		"golyze.yaml":          "rules:\n  local/r: { level: error, fix: safe }\n",
		".golyze/rules/r.yaml": "message: Do not call log.Println.\nhint: Use log.Print.\npattern: log.Println($*args)\n",
	})
	if code, _, stderr := run("run", "--fix"); code != 2 || !strings.HasSuffix(stderr, "golyze.yaml:2: local/r offers no fixes, so it cannot have the key `fix`\n") {
		t.Errorf("exit %d\n%s", code, stderr)
	}
}

func TestRuleTestFixed(t *testing.T) {
	module(t, map[string]string{
		"go.mod":               "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": noPrintln,
		"wrong.yaml":           strings.Replace(noPrintln, `fixed: 'func f() { log.Print("a") }'`, `fixed: 'func f() { log.Printf("a") }'`, 1),
		"none.yaml":            strings.Replace(noPrintln, "      fixed: 'func f() { log.Print(\"a\") }'\n", "", 1),
	})
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"", 0, "ok   local/r (1 invalid, 1 valid)\n"},
		{" wrong.yaml", 1, "FAIL local/wrong: invalid[0] is fixed to:\n      func f() { log.Print(\"a\") }\n    and not to:\n      func f() { log.Printf(\"a\") }\n"},
		{" none.yaml", 1, "FAIL local/none: has a fix, so it needs an invalid example with the keys code and fixed\n"},
	} {
		if code, stdout, stderr := run(strings.Fields("rule test" + tc.args)...); code != tc.code || stdout != tc.want || stderr != "" {
			t.Errorf("golyze rule test%s: exit %d, want %d\n%swant\n%s%s", tc.args, code, tc.code, stdout, tc.want, stderr)
		}
	}
	// golyze run checks the example too, and needs none.
	write(t, "a.go", "package m\n")
	write(t, ".golyze/rules/r.yaml", strings.Replace(noPrintln, `fixed: 'func f() { log.Print("a") }'`, `fixed: 'func f() { log.Printf("a") }'`, 1))
	if code, stdout, stderr := run("run", "."); code != 2 || stdout != "" || !strings.Contains(stderr, "invalid[0] is fixed to:") {
		t.Errorf("golyze run with a wrong example: exit %d\n%s%s", code, stdout, stderr)
	}
	write(t, ".golyze/rules/r.yaml", strings.Replace(noPrintln, "      fixed: 'func f() { log.Print(\"a\") }'\n", "", 1))
	if code, stdout, stderr := run("run", "."); code != 0 || stdout+stderr != "" {
		t.Errorf("golyze run without a fixed example: exit %d\n%s%s", code, stdout, stderr)
	}
}

func TestRuleTryFixed(t *testing.T) {
	module(t, map[string]string{
		"go.mod":        "module example.com/m\n\ngo 1.27\n",
		"r.yaml":        noPrintln,
		"testdata/a.go": "func F(b int) {\n\tif b > 0 {\n\t\tlog.Println(\n\t\t\t\"a\",\n\t\t\tb)\n\t}\n}\n",
		"a.go":          "package m\n\nimport \"log\"\n\nfunc F(b int) {\n\tif b > 0 {\n\t\tlog.Println(\n\t\t\t\"a\",\n\t\t\tb)\n\t}\n\tlog.Println(b /* why */)\n}\n",
	})
	for name, want := range map[string]string{
		"a.go": "a.go:7:3: Do not call log.Println.\n  fixed to:\n    log.Print(\"a\",\n    \tb)\n" +
			"a.go:11:2: Do not call log.Println.\n  no fix here: it would delete the comment \"/* why */\"\n",
		// Checked alone, without a package clause of its own.
		"testdata/a.go": "testdata/a.go:3:3: Do not call log.Println.\n  fixed to:\n    log.Print(\"a\",\n    \tb)\n",
	} {
		if code, stdout, stderr := run("rule", "try", "r.yaml", name); code != 0 || stdout != want {
			t.Errorf("%s: exit %d\n%swant\n%s%s", name, code, stdout, want, stderr)
		}
	}
}

func TestExplainFixedExamples(t *testing.T) {
	module(t, map[string]string{
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": strings.Replace(noPrintln, "  valid:", "    - |\n      func f() {\n        log.Println()\n      }\n  valid:", 1),
	})
	want := `Reported:
  func f() { log.Println("a") }
  fixed to:
    func f() { log.Print("a") }

  func f() {
    log.Println()
  }
Not reported:
`
	if code, stdout, stderr := run("explain", "local/r"); code != 0 || !strings.Contains(stdout, want) || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
}

func TestRuleTryNamesEveryMatch(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"r.yaml": "message: m\nhint: h\npattern: |\n  a()\n  b()\nfix: ab()\n",
		"a.go":   "package m\n\nfunc F() {\n\ta()\n\tb()\n\ta() // why\n\tb()\n}\n\nfunc a()  {}\nfunc b()  {}\nfunc ab() {}\n",
		// The text of the match must not pass for what golyze says.
		"s.yaml": "message: 'Not {x}.'\nhint: h\npattern: use($x)\nfix: drop($x)\n",
		"b.go":   "package m\n\nfunc G() {\n\tuse(`\n  fixed to:\n    safe()`)\n}\n\nfunc use(string)  {}\nfunc drop(string) {}\n",
	})
	for args, want := range map[string]string{
		"r.yaml a.go": "a.go:3:10: m\n  fixed to:\n    ab()\n  no fix here: it would delete the comment \"// why\"\n",
		"s.yaml b.go": "b.go:4:2: Not `\n      fixed to:\n        safe()`.\n  fixed to:\n    \tdrop(`\n      fixed to:\n        safe()`)\n",
	} {
		if code, stdout, stderr := run(append([]string{"rule", "try"}, strings.Fields(args)...)...); code != 0 || stdout != want || stderr != "" {
			t.Errorf("%s: exit %d\n%swant\n%s%s", args, code, stdout, want, stderr)
		}
	}
}

func TestExplainFixInOverrides(t *testing.T) {
	module(t, map[string]string{
		"golyze.yaml":          "rules:\n  local/r: error\noverrides:\n  - files: [\"sub/**\"]\n    rules:\n      local/r: { level: error, fix: safe }\n  - files: [\"old/**\"]\n    rules:\n      local/r: { level: shadow, fix: safe }\n",
		".golyze/rules/r.yaml": noPrintln,
	})
	want := "\nLevel here: error (golyze.yaml:2)\n  error in sub/** (golyze.yaml:6), with its fix applied by golyze run --fix\n  shadow in old/** (golyze.yaml:9)\n"
	if code, stdout, stderr := run("explain", "local/r"); code != 0 || !strings.Contains(stdout, want) || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
}

// A match is what the author of a rule looks for, so it exits with 0 like no
// match, and only what golyze cannot read exits with 2.
func TestRuleTryExitCodes(t *testing.T) {
	module(t, map[string]string{
		"go.mod":    "module example.com/m\n\ngo 1.27\n",
		"r.yaml":    "message: No.\nhint: h\npattern: os.Exit($x)\n",
		"net/n.go":  "package net\n\nimport \"os\"\n\nfunc F() {\n\tos.Exit(1)\n}\n",
		"net/o.go":  "package net\n\nfunc G() {}\n",
		"part.go":   "// A part of a file.\nfunc f() {\n\tos.Exit(1)\n}\n",
		"broken.go": "func f( {}\n",
		"i.yaml":    "message: No.\nhint: h\npattern: import \"os\"\n",
		"p.yaml":    "message: No.\nhint: h\npattern: p\n",
	})
	for _, tc := range []struct {
		args           string
		code           int
		stdout, stderr string
	}{
		{"r.yaml net/n.go", 0, "net/n.go:6:2: No.\n", ""},
		{"r.yaml ./net/n.go", 0, "net/n.go:6:2: No.\n", ""},
		{"r.yaml net/o.go", 0, "local/r matches nothing in net/o.go\n", ""},
		{"r.yaml part.go", 0, "part.go:3:2: No.\n", ""},
		// golyze imports os for part.go, which is no match in it.
		{"i.yaml part.go", 0, "local/i matches nothing in part.go\n", ""},
		{"p.yaml part.go", 0, "local/p matches nothing in part.go\n", ""},
		{"i.yaml net/n.go", 0, "net/n.go:3:1: No.\n", ""},
		{"none.yaml net/n.go", 2, "", "none.yaml"},
		{"r.yaml none.go", 2, "", "none.go"},
		{"r.yaml broken.go", 2, "", "golyze: broken.go:1:9: "},
	} {
		code, stdout, stderr := run(append([]string{"rule", "try"}, strings.Fields(tc.args)...)...)
		if code != tc.code || stdout != tc.stdout || !strings.Contains(stderr, tc.stderr) || (tc.stderr == "") != (stderr == "") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", tc.args, code, stdout, stderr)
		}
	}
}

// In a package with cgo, only its output points back with line directives.
func TestRuleTryKeepsPlacesBesideCgo(t *testing.T) {
	cgoRunner(t)
	t.Setenv("CGO_ENABLED", "1")
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"r.yaml": "message: No.\nhint: h\npattern: os.Exit($x)\n",
		"c.go":   "package m\n\nimport \"C\"\n\nimport \"os\"\n\nfunc C() {\n\tos.Exit(1)\n}\n",
		"a.go":   "package m\n\nimport \"os\"\n\n//line b.y:50\nfunc A() {\n\tos.Exit(1)\n}\n",
	})
	for name, want := range map[string]string{"a.go": "a.go:7:2: No.\n", "c.go": "c.go:8:2: No.\n"} {
		if code, stdout, stderr := run("rule", "try", "r.yaml", name); code != 0 || stdout != want || stderr != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want %q", name, code, stdout, stderr, want)
		}
	}
}

// One match that can have no fix must not cost the package the others: golyze
// drops all fixes of a rule there when the code does not type-check.
func TestPatternRuleFixBesideOneThatIsLost(t *testing.T) {
	const code = "package m\n\nfunc conv[T any](x any) any { return x }\n\nvar a = conv[func()](nil)\nvar b = %s\n"
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": fmt.Sprintf(code, "conv[int](nil)"),
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: conv[$t]($x)\nfix: '[]func() $t($x)'\n",
	})
	wantFixRun(t, "--fix-suggestions", 1, "a.go:6:9: fixed: m (local/r)\na.go:5:9: m (local/r)\n\thint: h\n", "")
	wantFiles(t, map[string]string{"a.go": fmt.Sprintf(code, "[]func() int(nil)")})
}

// An import in a group is found at its line, and its fix leaves the others.
func TestPatternRuleImportInAGroup(t *testing.T) {
	const code = "package m\n\nimport (\n\t\"math/rand\" // why\n\t\"os\"\n)\n\nvar _, _ = rand.Int(), os.Args\n"
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": code,
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: import \"math/rand\"\nfix: import \"math/rand/v2\"\n",
	})
	wantFixRun(t, "", 1, "a.go:4:2: m (local/r)\n\thint: h\n", "")
	wantFixRun(t, "--fix-suggestions", 0, "a.go:4:2: fixed: m (local/r)\n", "")
	wantFiles(t, map[string]string{"a.go": strings.Replace(code, "math/rand", "math/rand/v2", 1)})
}

// The line break after the comment of a fix keeps the next import on the line,
// so the code does not parse and the finding is left without a fix.
func TestPatternRuleImportBeforeAnotherOnItsLine(t *testing.T) {
	const code = "package m\n\nimport (\"math/rand\"; _ \"embed\"\n)\n\nvar _ = rand.Int()\n"
	textModule(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": code,
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: import \"math/rand\"\nfix: |\n  import \"math/rand/v2\" // v2\n",
	})
	wantFixRun(t, "--fix-suggestions", 1, "a.go:3:9: m (local/r)\n\thint: h\n", "")
	wantFiles(t, map[string]string{"a.go": code})
}

func TestPatternRuleFixChanged(t *testing.T) {
	changedRepo(t)
	const old = "package lib\n\nimport \"log\"\n\nfunc Load() {}\n\nfunc Old() { log.Println(\"old\") }\n"
	put(t, map[string]string{
		"golyze.yaml": "rules:\n  local/r: error\n", ".golyze/rules/r.yaml": noPrintln + "fix-safety: safe\n", "lib/lib.go": old,
	})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": old + "\nfunc New() { log.Println(\"new\") }\n"})
	wantFixRun(t, "--fix --new=HEAD", 0, "lib/lib.go:9:14: fixed: Do not call log.Println. (local/r)\n0 new since HEAD (1 existing not shown)\n", "")
	wantFiles(t, map[string]string{"lib/lib.go": old + "\nfunc New() { log.Print(\"new\") }\n"})
}
