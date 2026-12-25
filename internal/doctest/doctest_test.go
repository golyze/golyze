// Package doctest checks that the examples in the documentation load.
package doctest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cli"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/pattern"
	"github.com/golyze/golyze/internal/schematest"
)

const root = "../.."

type example struct {
	file string
	line int
	lang string
	text string
}

var fence = regexp.MustCompile("^( *)```([a-z]*)$")

// examples returns the fenced blocks of a Markdown file.
func examples(path string) ([]example, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []example
	var cur *example
	var indent string
	for i, line := range strings.Split(string(data), "\n") {
		m := fence.FindStringSubmatch(line)
		switch {
		case cur != nil && m != nil:
			out = append(out, *cur)
			cur = nil
		case cur != nil:
			cur.text += strings.TrimPrefix(line, indent) + "\n"
		case m != nil:
			indent = m[1]
			cur = &example{file: path, line: i + 1, lang: m[2]}
		}
	}
	if cur != nil {
		return nil, fmt.Errorf("%s:%d: the block does not end", path, cur.line)
	}
	return out, nil
}

// planned reports whether the example starts with a comment that marks it as
// not working yet.
func (e example) planned() bool {
	first, _, _ := strings.Cut(e.text, "\n")
	return (strings.HasPrefix(first, "#") || strings.HasPrefix(first, "//")) && strings.Contains(first, "(planned)")
}

func TestExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	skills, err := filepath.Glob(filepath.Join(root, "internal", "skill", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	files = append(append(files, filepath.Join(root, "README.md")), skills...)
	checked := 0
	for _, f := range files {
		es, err := examples(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			var check func(*testing.T, example) error
			switch {
			case e.planned():
				continue
			case e.lang == "yaml":
				check = checkYAML
			case e.lang == "go" && strings.Contains(e.text, "\npackage "):
				check = checkGo
			default:
				continue
			}
			checked++
			t.Run(fmt.Sprintf("%s:%d", filepath.Base(e.file), e.line), func(t *testing.T) {
				if err := check(t, e); err != nil {
					t.Errorf("%s:%d: %v\nFix the example, or start it with a comment that contains (planned) if it does not work yet.", e.file, e.line, err)
				}
			})
		}
	}
	if checked == 0 {
		t.Fatal("found no examples")
	}
}

func checkYAML(t *testing.T, e example) error {
	var keys map[string]any
	if err := yaml.Unmarshal([]byte(e.text), &keys); err != nil {
		return err
	}
	if _, ok := keys["pattern"]; ok {
		return checkRule(t, e)
	}
	if _, ok := keys["jobs"]; ok {
		return checkWorkflow(e)
	}
	// A golyze.yaml has rules as well.
	if strings.HasPrefix(e.text, "# .golyze/approvals/") || slices.ContainsFunc([]string{"violations", "suppressions", "summaries", "config"}, func(section string) bool { return keys[section] != nil }) {
		return checkBaseline(t, e)
	}
	if _, ok := keys["useful"]; ok {
		return checkJudgment(t, e)
	}
	return checkConfig(t, e)
}

// checkJudgment checks that golyze reads the file of a judgment.
func checkJudgment(t *testing.T, e example) error {
	path := filepath.Join(t.TempDir(), "judgment.yaml")
	if err := os.WriteFile(path, []byte(e.text), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := baseline.ReadJudgment(path)
	return err
}

// golyzeCommand is a call of golyze in a workflow, with up to two words after it.
var golyzeCommand = regexp.MustCompile(`(?m)^\s*(?:- )?(?:run: )?golyze ([a-z]+(?: [a-z]+)?)`)

// checkWorkflow checks that the commands of a GitHub Actions workflow exist.
func checkWorkflow(e example) error {
	if !strings.HasPrefix(e.text, "# .github/workflows/") {
		return errors.New("a workflow starts with the comment `# .github/workflows/<name>.yaml`")
	}
	calls := golyzeCommand.FindAllStringSubmatch(e.text, -1)
	if len(calls) == 0 {
		return errors.New("the workflow does not run golyze")
	}
	for _, c := range calls {
		var stderr strings.Builder
		// No flag has this name, so nothing but a known command says so.
		if cli.Main(append(strings.Fields(c[1]), "--no-such-flag"), io.Discard, &stderr); !strings.Contains(stderr.String(), "no-such-flag") {
			return errors.New(stderr.String())
		}
	}
	return nil
}

// checkBaseline reads a file of a baseline, which the first line names.
func checkBaseline(t *testing.T, e example) error {
	first, _, _ := strings.Cut(e.text, "\n")
	name, ok := strings.CutPrefix(first, "# .golyze/")
	if !ok {
		return errors.New("a file of a baseline starts with the comment `# .golyze/<path>.yaml`")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".golyze", name), e.text)
	r, err := baseline.Load(dir)
	if err == nil && r.Empty() && len(r.Renames()) == 0 {
		err = errors.New("golyze reads no file of this name")
	}
	return err
}

// ruleFile is the comment that names a rule's file, which is also its ID.
var ruleFile = regexp.MustCompile(`^# \.golyze/rules/([a-z0-9-]+\.yaml)\n`)

func checkRule(t *testing.T, e example) error {
	m := ruleFile.FindStringSubmatch(e.text)
	if m == nil {
		return errors.New("a pattern rule starts with the comment `# .golyze/rules/<name>.yaml`")
	}
	path := filepath.Join(t.TempDir(), m[1])
	write(t, path, e.text)
	r, err := pattern.LoadFile(path)
	if err != nil {
		return err
	}
	names := pattern.NewObjects(func() map[string]bool { return nil }, func(string) bool { return false })
	for _, n := range r.Names() {
		if v := names.Check(n.Name); v != (pattern.Verdict{}) {
			return fmt.Errorf("line %d: %s%s", n.Line, v.Wrong, v.Doubt)
		}
	}
	if len(r.Invalid)+len(r.Valid) == 0 {
		return nil // golyze run accepts a rule without examples
	}
	return errors.Join(pattern.NewTester().Test(r)...)
}

// checkConfig loads the example from two directories down, where a relative
// `extends` finds an empty golyze.yaml, with a stand-in for each local rule: a
// Go rule for one whose value has `fix` or `style`, which the value of such a
// pattern rule cannot have.
func checkConfig(t *testing.T, e example) error {
	top := t.TempDir()
	write(t, filepath.Join(top, "golyze.yaml"), "")
	dir := filepath.Join(top, "services", "billing")
	path := filepath.Join(dir, "golyze.yaml")
	write(t, path, e.text)
	c, err := config.Load(path, engine.Presets)
	if err != nil {
		return err
	}
	inGo := map[string]bool{}
	for id, r := range c.Rules {
		inGo[id] = r.Fix != "" || r.Style != nil
	}
	for _, o := range c.Overrides {
		for id, r := range o.Rules {
			inGo[id] = inGo[id] || r.Fix != ""
		}
	}
	defer func() { engine.GoRules, engine.IsWorker = nil, false }()
	for id, goRule := range inGo {
		if name, ok := strings.CutPrefix(id, "local/"); ok && goRule {
			engine.GoRules, engine.IsWorker = append(engine.GoRules, &analysis.Analyzer{Name: name, Doc: name}), true
		} else if ok {
			write(t, filepath.Join(dir, ".golyze", "rules", name+".yaml"), "message: m\nhint: h\npattern: time.Now()\n")
		}
	}
	if c, err = config.Load(path, engine.Presets); err != nil {
		return err
	}
	if _, err = engine.Checks(c); err != nil {
		return err
	}
	var schema, stderr strings.Builder
	if code := cli.Main([]string{"config", "schema"}, &schema, &stderr); code != 0 {
		return fmt.Errorf("config schema: %s", stderr.String())
	}
	if err := schematest.Compile(t, []byte(schema.String()))(e.text); err != nil {
		return fmt.Errorf("golyze accepts it, golyze config schema does not: %w", err)
	}
	return nil
}

// checkGo type-checks the example. A path under example.com, or one the
// repository does not require, stands for a package the reader has.
func checkGo(_ *testing.T, e example) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "example.go", e.text, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	var errs []error
	conf := types.Config{
		Importer: importer.ForCompiler(fset, "source", nil),
		Error: func(err error) {
			if m := missing.FindStringSubmatch(err.Error()); m == nil || !readersPackage[m[1]] {
				errs = append(errs, err)
			}
		},
	}
	_, _ = conf.Check("example", fset, []*ast.File{f}, nil)
	return errors.Join(errs...)
}

var missing = regexp.MustCompile(`could not import (\S+) `)

var readersPackage = map[string]bool{
	"example.com/shop/rules/ctxfirst": true,
	"go.uber.org/nilaway":             true,
	"github.com/kkHAIKE/contextcheck": true,
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
