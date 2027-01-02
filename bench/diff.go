package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/upstream/findings"
)

// comparedLinters are the linters of golyze whose rules go vet and staticcheck
// run too.
const comparedLinters = "govet,modernize,staticcheck,unused"

// repoDiff compares golyze with go vet and staticcheck on one repository.
type repoDiff struct {
	Repo string `json:"repo"`
	// Error says why the repository could not be compared.
	Error string `json:"error,omitempty"`
	// Same is the number of findings that both sides have.
	Same int `json:"same"`
	// Generated is the number of findings of the other tools in generated files
	// and in the templates that these are made from, in which golyze reports
	// nothing.
	Generated   int          `json:"generated"`
	Differences []difference `json:"differences,omitempty"`
}

// difference is a finding that only one side has.
type difference struct {
	Repo string `json:"repo"`
	// Only is who has it: golyze, go vet or staticcheck.
	Only string `json:"only"`
	findings.Finding
}

// diffTools are the programs that a comparison runs. With rules, which are Go rules in
// golyze and the analyzers of vettool, it is about these alone, without staticcheck.
type diffTools struct {
	golyze, staticcheck, vettool linter
	config                       string
	rules                        []string
}

// diffRepos compares golyze with go vet and staticcheck on each repository, with
// every rule that they share, and writes a repoDiff for each to dir. What keeps
// a repository from being compared is a result.
func diffRepos(c *Corpus, w Workdir, repos []Repo, t diffTools, dir string) ([]repoDiff, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var all []repoDiff
	for _, r := range repos {
		start := time.Now()
		d, err := diffRepo(c, w, r, t)
		if err != nil {
			d = repoDiff{Error: strings.ReplaceAll(err.Error(), string(w), ".bench")}
		}
		d.Repo = r.Name
		for i := range d.Differences {
			d.Differences[i].Repo = r.Name
		}
		if err := writeJSON(filepath.Join(dir, r.Name+".json"), d); err != nil {
			return nil, err
		}
		w.dropGocaches(r)
		logf("diff %s: %d the same, %d only on one side, %d in generated files, in %s %s",
			r.Name, d.Same, len(d.Differences), d.Generated, time.Since(start).Round(time.Second), d.Error)
		all = append(all, d)
	}
	return all, nil
}

func diffRepo(c *Corpus, w Workdir, r Repo, t diffTools) (d repoDiff, err error) {
	if err := checkFreeSpace(w); err != nil {
		return repoDiff{}, err
	}
	if err := fetchOne(c, w, r); err != nil {
		return repoDiff{}, fmt.Errorf("fetch: %w", err)
	}
	dir, err := filepath.EvalSymlinks(w.repo(r)) // as the tools print it
	if err != nil {
		return repoDiff{}, err
	}
	cache, err := os.MkdirTemp("", "golyze-bench-diff-")
	if err != nil {
		return repoDiff{}, err
	}
	defer func() { _ = os.RemoveAll(cache) }()
	restore, err := disarmComments(dir)
	defer func() { err = errors.Join(err, restore()) }()
	if err != nil {
		return repoDiff{}, err
	}
	run := func(exit int, args ...string) ([]byte, error) { return runTool(c, w, r, cache, exit, args...) }

	var golyze findings.Output
	others := map[string][]findings.Finding{}
	if len(t.rules) > 0 {
		out, err := run(1, t.golyze.bin, "run", "--no-cache", "--config", t.config, "--rules", strings.Join(t.rules, ","), "--format", "json")
		if err != nil {
			return repoDiff{}, err
		}
		if golyze, err = readRun(dir, out, t.rules); err != nil {
			return repoDiff{}, err
		}
	} else {
		out, err := run(0, t.golyze.bin, "lint", "-rules", comparedLinters)
		if err != nil {
			return repoDiff{}, err
		}
		if err := json.Unmarshal(out, &golyze); err != nil {
			return repoDiff{}, fmt.Errorf("golyze: unreadable JSON: %w", err)
		}
		if out, err = run(1, append([]string{t.staticcheck.bin}, staticcheckAll...)...); err != nil {
			return repoDiff{}, err
		}
		if others["staticcheck"], err = readStaticcheck(out); err != nil {
			return repoDiff{}, err
		}
	}
	if len(golyze.Untyped) > 0 {
		return repoDiff{}, fmt.Errorf("golyze could not type-check the packages of %d files, such as %s", len(golyze.Untyped), golyze.Untyped[0])
	}
	out, err := run(0, "go", "vet", "-vettool="+t.vettool.bin, "-json")
	if err != nil {
		return repoDiff{}, err
	}
	if others["go vet"], err = readVet(out); err != nil {
		return repoDiff{}, err
	}
	return compare(dir, golyze, others), nil
}

// staticcheckAll are the arguments for every check. staticcheck runs its quick
// fixes, which editors show, only when asked to.
var staticcheckAll = []string{"-f", "json", "-checks", "all", "-debug.run-quickfix-analyzers"}

// disarmComments changes the //lint: comments of a clone into others of the same
// length, until restore checks the files out again. staticcheck honors them and
// golyze does not. staticcheck's -show-ignored does not show what they hide from
// U1000, which takes what they name for used, and what only that uses.
func disarmComments(dir string) (restore func() error, err error) {
	restore = func() error { return mustRun(dir, nil, "git", "checkout", "--", ".") }
	return restore, filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() || filepath.Ext(name) != ".go" {
			return err
		}
		src, err := os.ReadFile(name)
		if err != nil || !bytes.Contains(src, []byte("//lint:")) {
			return err
		}
		return os.WriteFile(name, bytes.ReplaceAll(src, []byte("//lint:"), []byte("//off0:")), 0o644)
	})
}

// runTool runs a program on the packages of a repository and returns what it
// printed. exit is the exit code with which it says that it found something.
func runTool(c *Corpus, w Workdir, r Repo, cache string, exit int, args ...string) ([]byte, error) {
	dir := w.repo(r)
	var stdout, stderr bytes.Buffer
	env := c.env(w, r, map[string]string{"GOPROXY": "off", "STATICCHECK_CACHE": cache})
	u, err := command{dir: dir, env: env, args: append(args, r.patterns(dir)...), stdout: &stdout, stderr: &stderr, timeout: 30 * time.Minute}.run()
	if err == nil && u.Exit != 0 && u.Exit != exit {
		err = fmt.Errorf("%s: exit %d: %s", filepath.Base(args[0]), u.Exit, errorLines(stderr.String()))
	}
	return stdout.Bytes(), err
}

// compare returns what only golyze or only another tool reports in dir. Every
// tool reports the findings of a package again for its tests, so the number of
// the same finding does not count.
func compare(dir string, golyze findings.Output, tools map[string][]findings.Finding) repoDiff {
	// go vet knows the analyzers and not the linters that they belong to.
	analyzers := map[string]string{}
	for _, rule := range golyze.Rules {
		if linter, name, _ := strings.Cut(rule, "/"); linter != "staticcheck" && linter != "unused" {
			analyzers[name] = rule
		}
	}
	ours, theirs := map[findings.Finding]bool{}, map[findings.Finding]string{}
	for _, f := range golyze.Findings {
		f.Text = plainText(f)
		ours[f] = true
	}
	var d repoDiff
	generated := map[string]bool{}
	inGenerated := map[findings.Finding]bool{}
	for _, tool := range slices.Sorted(maps.Keys(tools)) {
		for _, f := range tools[tool] {
			if rule := analyzers[f.Rule]; rule != "" {
				f.Rule = rule
			}
			file := f.File
			if rel, err := filepath.Rel(dir, file); err == nil {
				f.File = filepath.ToSlash(rel)
			}
			if _, ok := generated[file]; !ok {
				// The files that cgo writes are in the build cache, outside dir. A
				// //line directive can name the template that a file was made from.
				generated[file] = !filepath.IsLocal(f.File) || !slices.Contains([]string{".go", ".s"}, filepath.Ext(file)) || isGenerated(file)
			}
			if generated[file] {
				inGenerated[f] = true
			} else {
				theirs[f] = tool
			}
		}
	}
	d.Generated = len(inGenerated)
	for f := range ours {
		if theirs[f] != "" {
			d.Same++
		} else {
			d.Differences = append(d.Differences, difference{Only: "golyze", Finding: f})
		}
	}
	for f, tool := range theirs {
		if !ours[f] {
			d.Differences = append(d.Differences, difference{Only: tool, Finding: f})
		}
	}
	slices.SortFunc(d.Differences, compareDifferences)
	return d
}

// plainText returns the text of a finding of golyze as the analyzer has it:
// golyze puts the name of the check in front.
func plainText(f findings.Finding) string {
	text := strings.TrimSpace(f.Text)
	_, name, _ := strings.Cut(f.Rule, "/")
	if t, ok := strings.CutPrefix(text, name+"(related information): "); ok {
		return related + t
	}
	return strings.TrimPrefix(text, name+": ")
}

func isGenerated(file string) bool {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly|parser.ParseComments)
	return err == nil && ast.IsGenerated(f)
}
