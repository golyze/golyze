package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var objectName = regexp.MustCompile(`object: (\S+)`)

// A name copied from rule ast has to work in where, in run and in rule try.
func TestObjectNamesAgree(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n",
		"a.go": `package m

import "os"

type Client struct{}

func (c *Client) Do() {}

func Own() {}

func Pair[A, B any](a A, b B) {}

func Use(c *Client) {
	os.Exit(1)
	Own()
	c.Do()
	Pair[int, string](1, "a")
}
`,
	})
	code, stdout, stderr := run("rule", "ast", "a.go")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	printed := map[string]bool{}
	for _, m := range objectName.FindAllStringSubmatch(stdout, -1) {
		printed[m[1]] = true
	}
	names := []string{"os.Exit", "example.com/m.Own", "(example.com/m.Client).Do", "example.com/m.Pair"}
	for _, n := range names {
		if !printed[n] {
			t.Errorf("rule ast does not print %q:\n%s", n, stdout)
		}
	}

	write := func(name, src string) {
		if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(".golyze/rules", 0o755); err != nil {
		t.Fatal(err)
	}
	write(".golyze/rules/banned.yaml", `message: "banned {f}"
hint: h
pattern: $f($*_)
where:
  f: { object: { in: [`+strings.Join(names, ", ")+`] } }
examples:
  invalid: ["func f() { os.Exit(1) }"]
  valid: ["func f() {}"]
`)
	write("golyze.yaml", "rules:\n  local/banned: error\n")
	want := []string{"banned os.Exit", "banned Own", "banned c.Do", "banned Pair[int, string]"}

	_, stdout, stderr = run("rule", "try", ".golyze/rules/banned.yaml", "a.go")
	got := strings.Split(strings.TrimSpace(stdout), "\n")
	for i, l := range got {
		_, got[i], _ = strings.Cut(l, ": ")
	}
	if strings.Join(got, "|") != strings.Join(want, "|") || stderr != "" {
		t.Errorf("rule try: %q, stderr %q", got, stderr)
	}
	_, stdout, stderr = run("run", "--no-cache", "--format", "text")
	for _, w := range want {
		if !strings.Contains(stdout, w+" (local/banned)") {
			t.Errorf("run does not report %q:\n%s%s", w, stdout, stderr)
		}
	}
}

func TestRuleASTLine(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n",
		"a.go": `package m

import "os"

func f() { // 5
	if err := os.Remove("x"); err != nil {
		return
	} // 8
}

var (
	v = 1
	w = 2
)
`,
	})
	for line, first := range map[string]string{
		"5":  "5:1   FuncDecl",
		"6":  "6:2   IfStmt",
		"7":  "7:3   ReturnStmt",
		"8":  "6:2   IfStmt",
		"12": "12:2  ValueSpec",
		"11": "11:1  GenDecl var",
	} {
		code, stdout, stderr := run("rule", "ast", "a.go:"+line)
		if got, _, _ := strings.Cut(stdout, "\n"); code != 0 || got != first {
			t.Errorf("line %s: exit %d, stderr %q, first line %q, want %q", line, code, stderr, got, first)
		}
	}
	code, stdout, stderr := run("rule", "ast", "a.go:2")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "no statement or declaration contains the line") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRuleASTStdin(t *testing.T) {
	module(t, nil)
	stdin := func(src string) {
		if err := os.WriteFile("in", []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("in")
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdin
		os.Stdin = f
		t.Cleanup(func() { os.Stdin = old; _ = f.Close() })
	}
	// No package clause, no import, and a name that does not type-check.
	stdin("func f() {\n\ttime.Sleep(missing)\n}\n")
	code, stdout, stderr := run("rule", "ast", "-:2")
	want := `2:2   ExprStmt
2:2     CallExpr
2:2       SelectorExpr        func(d time.Duration)     object: time.Sleep
2:2         Ident time
2:7         Ident Sleep       func(d time.Duration)     object: time.Sleep
2:13      Ident missing
`
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
	// A package clause below a comment, and code on its line.
	stdin("// c\npackage q; func g() { time.Now() }\n")
	code, stdout, stderr = run("rule", "ast", "-")
	if code != 0 || !strings.HasPrefix(stdout, "2:12  FuncDecl\n") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
	stdin("func f( {\n")
	code, stdout, stderr = run("rule", "ast", "-")
	if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "golyze: -:1:") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// The imports golyze adds to a file are not the file's.
func TestRuleASTAddedImports(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n",
		// Nothing else of the package leads to net/http.
		"a.go":        "package m\n\nfunc f() { _ = http.StatusText(200) }\n",
		"bad/b.go":    "package bad\n\nfunc f() {\n\tx := (\n}\n",
		"golyze.yaml": "no-such-key: true\n",
	})
	code, stdout, stderr := run("rule", "ast", "a.go")
	if code != 0 || !strings.HasPrefix(stdout, "3:1   FuncDecl\n") || !strings.Contains(stdout, "object: net/http.StatusText") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
	code, stdout, stderr = run("rule", "ast", "bad/b.go")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "b.go:5:1") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRuleTryForgedLines(t *testing.T) {
	module(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.25\n",
		"a.go":        "package m\n",
		"r.yaml":      "message: m\nhint: h\npattern: f()\n",
		"golyze.yaml": "rules: {\"\\e]52;x\\a\\ngolyze: forged\": bogus}\n",
	})
	// A line directive puts its file name in the parser's errors.
	forged := "/*line x\ngolyze: forged \x1b]52;x\a:1*/ func f( {\n"
	for name, src := range map[string]string{
		"in.go":      "package m\n\n" + forged,
		"out.go":     "//go:build never\n\npackage m\n\n" + forged,
		"snippet.go": forged,
		"a.go":       "",
	} {
		if src != "" {
			if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, args := range [][]string{{"rule", "try", "r.yaml", name}, {"rule", "ast", name}} {
			_, _, stderr := run(args...)
			if strings.ContainsRune(stderr, '\x1b') || strings.Contains(stderr, "\ngolyze: forged") {
				t.Errorf("%q: stderr %q", args, stderr)
			}
		}
	}
}

func TestRuleASTBesideCgo(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n",
		"c.go":   "package m\n\nimport \"C\"\n",
		"a.go":   "package m\n\nfunc f() { _ = http.StatusText(200) }\n",
	})
	code, stdout, stderr := run("rule", "ast", "a.go")
	if code != 0 || !strings.Contains(stdout, "object: net/http.StatusText") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
	}
}
