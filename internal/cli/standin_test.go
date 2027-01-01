package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/worker"
)

// asGolyze makes the test binary run as golyze. In place of a golyze that is
// built with the Go rules of a repository, which takes seconds for each set of
// rules, it then runs a link to itself that has their stand-ins.
const asGolyze = "TEST_AS_GOLYZE"

// callsRule is a Go rule about the calls of a function.
type callsRule struct {
	Name    string `json:"-"`
	Func    string // "" for every one
	Message string
	Except  string // a function where the calls are fine
	Fix     string // what to call instead
	FailsAt string // a `go` line with which the rule returns an error

	Compiled int // the analyzer to run instead, counted from 1 in compiled
}

const rulesFile = ".golyze/rules/rules.go"

// rulesOf is a package of rules that only the stand-in for golyze can run. The
// other commands find the names of the rules in it.
func rulesOf(rules ...callsRule) string {
	var b strings.Builder
	b.WriteString("package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{\n")
	for _, r := range rules {
		data, _ := json.Marshal(r)
		fmt.Fprintf(&b, "\t{Name: %q, Doc: %q, Run: calls(`%s`)},\n", r.Name, r.Message, data)
	}
	b.WriteString("}\n\nfunc calls(string) func(*analysis.Pass) (any, error) { return nil }\n")
	return b.String()
}

// compiled has the analyzers of compiledRules.
var compiled []*analysis.Analyzer

// compiledRules is a package of rules like that of rulesOf, with analyzers of the
// test binary. Only for the value of a package variable: the stand-in is another
// process, which finds the analyzers by the order in which the variables add them.
func compiledRules(analyzers ...*analysis.Analyzer) string {
	var rules []callsRule
	for _, a := range analyzers {
		compiled = append(compiled, a)
		rules = append(rules, callsRule{Name: a.Name, Message: a.Doc, Compiled: len(compiled)})
	}
	return rulesOf(rules...)
}

// readsInput can follow a package of rules from rulesOf or compiledRules. The golyze
// with them then prints, and reads to the end of its input, before its command starts,
// as the initialization of a package of rules can.
const readsInput = "\nvar _, _ = io.ReadAll(os.Stdin)\n"

// standsIn reports whether src is a package of rules that only the stand-in can run.
func standsIn(src string) bool { return strings.Contains(src, "func calls(string)") }

var callsRuleLine = regexp.MustCompile("(?m)^\t{Name: \"(.*?)\", Doc: .* Run: calls\\(`(.*)`\\)},$")

// withRuleModules adds the go.mod of the packages from rulesOf and compiledRules, and
// makes run use the stand-in.
func withRuleModules(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for name, text := range files {
		out[name] = text
		if !strings.HasSuffix(filepath.ToSlash(name), rulesFile) || !standsIn(text) {
			continue
		}
		t.Setenv(asGolyze, "1")
		mod := filepath.ToSlash(filepath.Join(filepath.Dir(name), "go.mod"))
		sum := filepath.ToSlash(filepath.Join(filepath.Dir(name), "go.sum"))
		if _, ok := files[mod]; !ok {
			out[mod] = "module example.com/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n"
			out[sum] = string(goSum)
		}
	}
	return out
}

// goSum has the sums of golang.org/x/tools.
var goSum, _ = os.ReadFile(filepath.Join("..", "..", "go.sum"))

// runAsGolyze is run in a process of its own, which the stand-in can replace.
func runAsGolyze(args []string) (code int, stdout, stderr string) {
	exe, err := os.Executable()
	if err != nil {
		return -1, "", err.Error()
	}
	cmd := exec.Command(exe, args...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) {
			return -1, "", err.Error()
		}
	}
	return cmd.ProcessState.ExitCode(), out.String(), errs.String()
}

// holdStandIn is worker.Hold with the stand-in, for rules from rulesOf and compiledRules.
func holdStandIn(o worker.Options) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%q\x00", o.BuildID, o.RuleDirs)
	for _, dir := range o.RuleDirs {
		src, err := os.ReadFile(filepath.Join(dir, "rules.go"))
		if err != nil || !standsIn(string(src)) {
			return worker.Hold(o)
		}
		fmt.Fprintf(h, "%s\x00", src)
	}
	dir := filepath.Join(cache.Worker.In(o.CacheDir), hex.EncodeToString(h.Sum(nil))[:32])
	bin := filepath.Join(dir, "golyze")
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	tmp, err := cache.MkdirTemp(filepath.Dir(dir))
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	info, err := json.Marshal(worker.Info{RuleDirs: o.RuleDirs, SourceDir: o.SourceDir, BuildID: o.BuildID, Version: o.Version, Published: o.Published})
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	err = os.WriteFile(filepath.Join(tmp, "info.json"), info, 0o644)
	if link := filepath.Join(tmp, "golyze"); err == nil && os.Link(exe, link) != nil {
		var data []byte
		if data, err = os.ReadFile(exe); err == nil {
			err = os.WriteFile(link, data, 0o755)
		}
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dir); err != nil {
		if _, there := os.Stat(bin); there != nil {
			return "", err
		}
	}
	return bin, nil
}

// carryRules makes this process a golyze that is built with Go rules, if it is a
// stand-in.
func carryRules() error {
	holdGolyze = holdStandIn
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	info := worker.InfoOf(exe)
	if len(info.RuleDirs) == 0 {
		return nil
	}
	engine.IsWorker, engine.GoRuleModules = true, info.RuleDirs
	held := sha256.New()
	defer func() { engine.NotInBinary = " with " + hex.EncodeToString(held.Sum(nil)) }()
	for _, dir := range info.RuleDirs {
		src, err := os.ReadFile(filepath.Join(dir, "rules.go"))
		if err != nil {
			return err
		}
		fmt.Fprintf(held, "%s\x00%s\x00", dir, src)
		if strings.Contains(string(src), readsInput) {
			fmt.Println("printed")
			if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
				return err
			}
		}
		found := callsRuleLine.FindAllStringSubmatch(string(src), -1)
		engine.GoRuleCounts = append(engine.GoRuleCounts, len(found))
		for _, m := range found {
			var r callsRule
			if err := json.Unmarshal([]byte(m[2]), &r); err != nil {
				return err
			}
			a := analysis.Analyzer{Name: m[1], Doc: r.Message, Run: r.run}
			if r.Compiled > len(compiled) {
				return fmt.Errorf("local/%s: compiledRules was not called for a package variable", m[1])
			} else if r.Compiled > 0 {
				a = *compiled[r.Compiled-1] // a copy: two packages can have the same one
			}
			engine.GoRules = append(engine.GoRules, &a)
		}
	}
	return nil
}

func (r callsRule) run(pass *analysis.Pass) (any, error) {
	if r.FailsAt != "" && pass.Module.GoVersion == "go"+r.FailsAt {
		return nil, fmt.Errorf("cannot read Go %s", r.FailsAt)
	}
	for _, f := range pass.Files {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == r.Except {
				continue
			}
			ast.Inspect(d, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || r.Func != "" && types.ExprString(call.Fun) != r.Func {
					return true
				}
				d := analysis.Diagnostic{Pos: call.Pos(), End: call.End(), Message: r.Message}
				if r.Fix != "" {
					d.SuggestedFixes = []analysis.SuggestedFix{{Message: "call " + r.Fix, TextEdits: []analysis.TextEdit{{Pos: call.Fun.Pos(), End: call.Fun.End(), NewText: []byte(r.Fix)}}}}
				}
				pass.Report(d)
				return true
			})
		}
	}
	return nil, nil
}

// noCalls is a rule against the calls of a function.
func noCalls(name, function string) string {
	return rulesOf(callsRule{Name: name, Func: function, Message: "no " + function})
}
