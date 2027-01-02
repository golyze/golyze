package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	testDir   = "test/"
	typesDir  = "src/internal/types/testdata/"
	scriptDir = "src/cmd/go/testdata/script/"
)

// fileCase is a test that consists of Go files and of no commands.
type fileCase struct {
	name string
	// packages has the files of each package, by its directory below the one of the
	// test.
	packages map[string]map[string][]byte
	// settings of the module.
	goLine, experiment string
}

// batchSize is how many tests share a module, in which one run of each command
// checks them all.
const batchSize = 40

var (
	lang       = regexp.MustCompile(`(?:^|\s)-lang=go(\d+\.\d+)`)
	experiment = regexp.MustCompile(`\s-goexperiment\s+(\S+)`)
	// special are flags for the compiler that no module can have.
	special = regexp.MustCompile(`\s-(\+|std|p=\S+|complete)(\s|$)`)
	// relative is an import of another package of the same test.
	relative  = regexp.MustCompile(`(?m)^(\s*(?:import\s+)?(?:[\w.]+\s+)?)"\./([^"]+)"`)
	relative2 = regexp.MustCompile(`(import\s*\(?\s*(?:[\w.]+\s+)?)"\./([^"]+)"`)
	clause    = regexp.MustCompile(`(?m)^\s*package\s+([\pL_][\pL\pN_]*)`)
)

// fileCases makes cases of the tests among names, and counts what it leaves out.
func fileCases(root string, names []string, match *regexp.Regexp) ([]fileCase, map[string]int) {
	listed := map[string]bool{}
	inDir := map[string][]string{} // the listed Go files below a directory
	for _, n := range names {
		listed[n] = true
		if strings.HasSuffix(n, ".go") {
			for d := path.Dir(n); d != "."; d = path.Dir(d) {
				inDir[d] = append(inDir[d], n)
			}
		}
	}
	skipped := map[string]int{}
	var out []fileCase
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			skipped["cannot be read"]++
		}
		return data
	}
	// whole reports whether the list has everything of a directory.
	whole := func(dir string) bool {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			return false
		}
		return !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !e.IsDir() && !listed[dir+"/"+e.Name()] })
	}
	grouped := map[string]bool{}
	for _, name := range names {
		if !strings.HasSuffix(name, ".go") || !match.MatchString(name) {
			continue
		}
		switch {
		case strings.HasPrefix(name, typesDir):
			c := fileCase{name: name, packages: map[string]map[string][]byte{}}
			// A directory below that of a kind of test is one package.
			files := []string{name}
			if dir := path.Dir(name); strings.Count(strings.TrimPrefix(dir, typesDir), "/") > 0 {
				if grouped[dir] {
					continue
				}
				grouped[dir] = true
				if !whole(dir) {
					skipped["with files that are not listed"]++
					continue
				}
				c.name, files = dir, inDir[dir]
			}
			c.packages[""] = map[string][]byte{}
			for _, f := range files {
				src := read(f)
				c.packages[""][path.Base(f)] = src
				first, _, _ := strings.Cut(string(src), "\n")
				c.settings(first)
			}
			out = append(out, c)
		case strings.HasPrefix(name, testDir) && !strings.Contains(name, ".dir/"):
			src := read(name)
			recipe := recipeOf(string(src))
			action, _, _ := strings.Cut(recipe, " ")
			if special.MatchString(recipe) {
				skipped["with flags of the compiler"]++
				continue
			}
			c := fileCase{name: name, packages: map[string]map[string][]byte{}}
			c.settings(recipe)
			switch action {
			case "run", "errorcheck", "errorcheckwithauto", "compile", "build", "buildrun", "runoutput", "errorcheckoutput", "cmpout", "asmcheck":
				c.packages[""] = map[string][]byte{path.Base(name): src}
			case "rundir", "compiledir", "errorcheckdir", "errorcheckandrundir", "buildrundir", "builddir", "runindir":
				dir := strings.TrimSuffix(name, ".go") + ".dir"
				if !whole(dir) {
					skipped["with files that are not listed"]++
					continue
				}
				for _, f := range inDir[dir] {
					if path.Dir(f) != dir {
						continue
					}
					src := read(f)
					pkg := ""
					if m := clause.FindSubmatch(src); m != nil {
						pkg = string(m[1])
					}
					// As in cmd/internal/testdir, a package has the name of its
					// first file.
					key := strings.TrimSuffix(path.Base(f), ".go")
					if !strings.Contains(recipe, " -s") {
						for k, files := range c.packages {
							for _, other := range files {
								if m := clause.FindSubmatch(other); m != nil && string(m[1]) == pkg {
									key = k
								}
							}
						}
					}
					if c.packages[key] == nil {
						c.packages[key] = map[string][]byte{}
					}
					c.packages[key][path.Base(f)] = src
				}
			default:
				skipped["with no recipe to use"]++
				continue
			}
			out = append(out, c)
		}
	}
	return out, skipped
}

// recipeOf returns the first comment of a test that is no build constraint,
// which says how to run it.
func recipeOf(src string) string {
	for line := range strings.Lines(src) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//go:build") || strings.HasPrefix(line, "// +build") {
			continue
		}
		return strings.TrimSpace(strings.TrimPrefix(line, "//"))
	}
	return ""
}

func (c *fileCase) settings(recipe string) {
	if m := lang.FindStringSubmatch(recipe); m != nil {
		c.goLine = m[1]
	}
	if m := experiment.FindStringSubmatch(recipe); m != nil {
		c.experiment = m[1]
	}
}

// batches returns what checks the cases, in modules that several share.
func batches(t *tools, cases []fileCase) []job {
	type settings struct{ goLine, experiment string }
	groups := map[settings][]fileCase{}
	var order []settings
	for _, c := range cases {
		s := settings{c.goLine, c.experiment}
		if groups[s] == nil {
			order = append(order, s)
		}
		groups[s] = append(groups[s], c)
	}
	var jobs []job
	for _, s := range order {
		for batch := range slices.Chunk(groups[s], batchSize) {
			j := job{do: func() []difference { return t.checkBatch(batch) }}
			for _, c := range batch {
				j.inputs = append(j.inputs, c.name)
			}
			jobs = append(jobs, j)
		}
	}
	return jobs
}

const moduleName = "example.com/m"

// write makes a module of the cases, each in a directory of its own.
func (t *tools) write(cases []fileCase) (dir string, env []string, err error) {
	dir, err = os.MkdirTemp(t.work, "files-*") //golyze:ignore local/tempdir it is in the one that run removes
	if err != nil {
		return "", nil, err
	}
	goLine := cases[0].goLine
	if goLine == "" {
		goLine = goVersion()
	}
	if e := cases[0].experiment; e != "" {
		env = append(env, "GOEXPERIMENT="+e)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+moduleName+"\n\ngo "+goLine+"\n"), 0o644); err != nil {
		return "", nil, err
	}
	for i, c := range cases {
		for pkg, files := range c.packages {
			at := filepath.Join(dir, caseDir(i), pkg)
			if err := os.MkdirAll(at, 0o755); err != nil {
				return "", nil, err
			}
			for name, src := range files {
				to := []byte(`${1}"` + path.Join(moduleName, caseDir(i)) + `/${2}"`)
				src = relative2.ReplaceAll(relative.ReplaceAll(src, to), to)
				if err := os.WriteFile(filepath.Join(at, name), src, 0o644); err != nil {
					return "", nil, err
				}
			}
		}
	}
	return dir, env, nil
}

func caseDir(i int) string { return fmt.Sprintf("c%04d", i) }

var inCase = regexp.MustCompile(`\bc(\d{4})\b`)

// checkBatch compares the cases in one module, and alone those that the go
// command does not start to build, as it then builds nothing of the module.
func (t *tools) checkBatch(cases []fileCase) []difference {
	if len(cases) == 0 {
		return nil
	}
	dir, env, err := t.write(cases)
	if err != nil {
		return []difference{{class: fails, name: cases[0].name, golyzeSays: "buildcheck: " + err.Error()}}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if len(cases) == 1 {
		return t.compare(cases[0].name, dir, env, []string{"./..."})
	}
	// Those with an error before the first package is compiled.
	_, stderr, _, _ := t.run(dir, env, t.goCmd, "list", "-e", "-deps", "-f={{with .Error}}{{$.ImportPath}} {{$.Dir}} {{.Pos}} {{.ImportStack}}{{end}}", "./...")
	stdout, _, _, _ := t.run(dir, env, t.goCmd, "list", "-e", "-deps", "-f={{with .Error}}{{$.ImportPath}} {{$.Dir}} {{.Pos}} {{.ImportStack}}{{end}}", "./...")
	alone := map[int]bool{}
	for _, m := range inCase.FindAllStringSubmatch(stdout+stderr, -1) {
		alone[atoi(m[1])] = true
	}
	var out []difference
	if len(alone) > 0 {
		var rest []fileCase
		for i, c := range cases {
			if alone[i] {
				out = append(out, t.checkBatch([]fileCase{c})...)
			} else {
				rest = append(rest, c)
			}
		}
		return append(out, t.checkBatch(rest)...)
	}
	each := func() []difference {
		for _, c := range cases {
			out = append(out, t.checkBatch([]fileCase{c})...)
		}
		return out
	}
	z := t.runGolyze(dir, env, []string{"./..."})
	if z.crashed || z.hung || z.unfinished {
		return each()
	}
	g := t.runGo(dir, env, []string{"./..."}, hasFile(dir, "_test.go"))
	goBy, ok := splitByCase(g, len(cases))
	golyzeBy, ok2 := splitByCase(&z.said, len(cases))
	if !ok || !ok2 {
		return each()
	}
	t.compared.Add(int64(len(cases)))
	for i, c := range cases {
		out = append(out, classify(c.name, goBy[i], &golyzeSaid{said: *golyzeBy[i]})...)
	}
	return out
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return n
}

// splitByCase gives each line of s to the case that it names. It reports false for a
// line that names none.
func splitByCase(s *said, n int) ([]*said, bool) {
	out := make([]*said, n)
	for i := range out {
		out[i] = &said{places: map[place]bool{}}
	}
	for _, line := range s.lines {
		m := inCase.FindStringSubmatch(line)
		if m == nil || atoi(m[1]) >= n {
			return nil, false
		}
		out[atoi(m[1])].add(line)
	}
	for p := range s.places {
		if m := inCase.FindStringSubmatch(p.file); m != nil && atoi(m[1]) < n {
			out[atoi(m[1])].places[p] = true
		}
	}
	return out, true
}
