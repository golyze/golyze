package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/pathname"
)

// sharedTree has something that each run of TestRunsShareACache reports otherwise.
var sharedTree = map[string]string{
	"m/go.mod":                             "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
	"m/.golyze.yaml":                       "rules:\n  govet/printf: error\n  golyze/unused-suppression: error\noverrides:\n  - files: [\"moved/**\"]\n    rules: {govet/printf: warning}\n",
	"m/tags.yaml":                          "rules:\n  govet/printf: error\nbuilds:\n  special: {tags: [special]}\n",
	"m/other.yaml":                         "rules:\n  govet/printf: warning\n",
	"m/a/a.go":                             "package a\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\n\nfunc A() { fmt.Printf(\"%d\", \"x\"); errors.New(\"x\") }\n\nfunc L() { fmt.Printf(\"%d\", \"y\") } //nolint:govet\n",
	"m/a/more.go":                          "package a\n\nimport \"fmt\"\n\nfunc M() { fmt.Printf(\"%d\", \"m\") }\n",
	"m/a/old.go":                           "package a\n\nimport \"fmt\"\n\nfunc O() { fmt.Printf(\"%d\", \"o\") } //golyze:ignore govet/gone renamed\n",
	"m/a/a_test.go":                        "package a\n\nimport \"fmt\"\n\nfunc init() { fmt.Printf(\"%d\", \"t\") }\n",
	"m/b/b.go":                             "package b\n\nimport \"fmt\"\n\nfunc B() { fmt.Printf(\"%d\", \"b\") }\n",
	"m/b/.golyze.yaml":                     "extends: [../.golyze.yaml]\nrules:\n  govet/unusedresult: error\n",
	"m/b/tag.go":                           "//go:build special\n\npackage b\n\nimport \"fmt\"\n\nfunc T() { fmt.Printf(\"%d\", \"tag\") }\n",
	"m/b/os_plan9.go":                      "package b\n\nimport \"fmt\"\n\nfunc P() { fmt.Printf(\"%d\", \"plan9\") }\n",
	"m/b/arch_mips.go":                     "package b\n\nimport \"fmt\"\n\nfunc R() { fmt.Printf(\"%d\", \"mips\") }\n",
	"m/b/cgo.go":                           "//go:build cgo\n\npackage b\n\nimport \"fmt\"\n\nfunc C() { fmt.Printf(\"%d\", \"cgo\") }\n",
	"m/b/experiment.go":                    "//go:build goexperiment.arenas\n\npackage b\n\nimport \"fmt\"\n\nfunc E() { fmt.Printf(\"%d\", \"experiment\") }\n",
	"m/x/x.go":                             "//go:build never\n\npackage x\n",
	"m/lib.go":                             "package m\n\nimport \"example.com/lib\"\n\nvar V int = lib.V\n",
	"m/.golyze/baseline/govet/printf.yaml": "\"a:A@a.go\": 1\n\"a:Gone@a.go\": 2\n",
	"lib/go.mod":                           "module example.com/lib\n\ngo 1.27\n",
	"lib/lib.go":                           "package lib\n\nvar V int\n",
	"lib2/go.mod":                          "module example.com/lib\n\ngo 1.27\n",
	"lib2/lib.go":                          "package lib\n\nvar V string\n",
	"go.work":                              "go 1.27\n\nuse ./m\n\nreplace example.com/lib => ./lib2\n",
	// Two copies of a module below configurations of their own, for a link to
	// lead to either.
	"one/.golyze.yaml": "rules:\n  govet/printf: error\n",
	"one/svc/go.mod":   "module example.com/svc\n\ngo 1.27\n",
	"one/svc/a.go":     "package svc\n\nimport \"fmt\"\n\nfunc F() { fmt.Printf(\"%d\", \"x\") }\n",
	"two/.golyze.yaml": "rules:\n  govet/printf: warning\n",
	"two/svc/go.mod":   "module example.com/svc\n\ngo 1.27\n",
	"two/svc/a.go":     "package svc\n\nimport \"fmt\"\n\nfunc F() { fmt.Printf(\"%d\", \"x\") }\n",
	// The code before a change that raised the go line, and where it is now.
	"old/go.mod":       "module example.com/old\n\ngo 1.21\n",
	"old/a.go":         "package old\n\nimport \"os\"\n\nfunc F(xs []string, use func(func())) {\n\tfor _, x := range xs {\n\t\tx := x\n\t\tuse(func() { _ = os.Remove(x) })\n\t}\n}\n",
	"now/go.mod":       "module example.com/old\n\ngo 1.24\n",
	"now/.golyze.yaml": "rules:\n  modernize/forvar: error\n  local/r: {level: error, premise: {go: \">=1.24\"}}\n",
}

// sharedRun is a run on the same files as the others, with one thing changed.
type sharedRun struct {
	name string
	set  func(o *Options)
	env  map[string]string
	// link is where the link to a directory leads during the run.
	link string
	// from is the run that this one differs from by one thing, "first" if empty.
	from string
	// same says why the result is that of the run it differs from.
	same string
}

// TestRunsShareACache runs golyze in many ways on one set of files. Each must
// report the same on a cache that all the others have used as on an empty one.
//
// TestCachedEdits in internal/cli does this for edits of the files. Here it is what
// the user or the caller asks for, which the key of a run or of a package has to hold.
func TestRunsShareACache(t *testing.T) {
	useGoRules(t, callRule("r", "os.Remove"))
	out, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	goCache := strings.TrimSpace(string(out))
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, sharedTree)
	// With the same times, only where the link leads tells the copies apart.
	for _, name := range []string{"svc/go.mod", "svc/a.go", "svc"} {
		info, err := os.Stat(filepath.Join(root, "one", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(root, "two", name), info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	// Where go has the file of go env -w on Linux and on macOS.
	homes := map[string]string{}
	for _, goDir := range []string{".config/go", "Library/Application Support/go"} {
		for _, home := range []string{"plain", "tagged"} {
			// Or go starts a process that writes to the directory after the test.
			homes[home+"/"+goDir+"/telemetry/mode"] = "off"
		}
		homes["tagged/"+goDir+"/env"] = "GOFLAGS=-tags=special\n"
	}
	writeTree(t, filepath.Join(root, "home"), homes)
	dir, link := filepath.Join(root, "m"), filepath.Join(root, "link")
	load := func(name string) *config.Config {
		cfg, err := config.Load(filepath.Join(dir, name), Presets)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	one, another, tagged := load(".golyze.yaml"), load("other.yaml"), load("tags.yaml")
	unsaved, err := config.Parse(one.Path, []byte("rules:\n  govet/unusedresult: error\n"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	moved := func(from string) *config.Lookup {
		return config.Every(one).For(func(d string, _ bool) string {
			if d == filepath.Join(dir, from) {
				return filepath.Join(dir, "moved")
			}
			return d
		}, from)
	}
	// The key of the places names what differs, as that of run --new does.
	renamed := func(to string) func(*Options) {
		return func(o *Options) {
			lookup := config.Every(one).For(func(d string, _ bool) string { return d }, to)
			o.Config, o.Configs = nil, lookup.WithOldIDs(map[string]map[string]string{pathname.RealParent(one.Path): {"govet/gone": to}})
		}
	}
	within := func(pattern string) *Targets {
		targets, err := ResolveTargets(Options{Dir: dir, Config: one, Patterns: []string{pattern}})
		if err != nil {
			t.Fatal(err)
		}
		return targets
	}
	patterns := func(p ...string) func(*Options) {
		return func(o *Options) { o.Patterns = p }
	}
	in := func(d string) func(*Options) {
		return func(o *Options) { o.Dir = d }
	}
	// A Lookup keeps what it has found, so each run has its own.
	nearest := func(o *Options) { o.Config, o.Configs = nil, config.Nearest(Presets) }
	linked := func(o *Options) {
		o.Dir = link
		nearest(o)
	}
	nearestRules := func(o *Options) {
		nearest(o)
		o.Rules = []string{"govet/unusedresult"}
	}
	before := func(set func(*Options)) func(*Options) {
		return func(o *Options) {
			o.Dir = filepath.Join(root, "old")
			o.Config, o.Configs = nil, config.Nearest(Presets).For(func(d string, _ bool) string {
				if d == o.Dir {
					return filepath.Join(root, "now")
				}
				return d
			}, "now")
			set(o)
		}
	}
	raisedTo := func(version string) func(*Options) {
		return before(func(o *Options) { o.RaiseGo = map[string]string{"example.com/old": version} })
	}
	runs := []sharedRun{
		{name: "first"},
		{name: "in a", set: in(filepath.Join(dir, "a"))},
		{name: "in b", set: in(filepath.Join(dir, "b"))},
		{name: "a link to one", set: linked, link: "one/svc"},
		{name: "a link to two", set: linked, link: "two/svc", from: "a link to one"},
		{name: "./a", set: patterns("./a")},
		{name: "./b", set: patterns("./b")},
		{name: "./a ./b", set: patterns("./a", "./b")},
		{name: "a/a.go", set: patterns("a/a.go")},
		{name: "a/more.go", set: patterns("a/more.go")},
		{name: "b/b.go", set: patterns("b/b.go")},
		{name: "a/a.go ./b", set: patterns("a/a.go", "./b")},
		{name: "./a ./x", set: patterns("./a", "./x")},
		// x has no file that is built, which fails only a run that was asked for it.
		{name: "x was written", from: "./a ./x", set: func(o *Options) {
			o.Patterns, o.Named = []string{"./a", "./x"}, []string{"x"}
		}},
		{name: "other.yaml", set: func(o *Options) { o.Config = another }},
		{name: "tags.yaml", set: func(o *Options) { o.Config = tagged }},
		{name: "unsaved", set: func(o *Options) { o.Config = unsaved }},
		{name: "a is elsewhere", set: func(o *Options) { o.Config, o.Configs = nil, moved("a") }},
		{name: "b is elsewhere", set: func(o *Options) { o.Config, o.Configs = nil, moved("b") }},
		{name: "gone is printf", set: renamed("govet/printf")},
		{name: "gone is unusedresult", set: renamed("govet/unusedresult"), from: "gone is printf"},
		{name: "nearest", set: nearest},
		{name: "nearest unsaved", from: "nearest", set: func(o *Options) {
			o.Config, o.Configs = nil, config.NearestWith(one.Path, []byte("rules:\n  govet/printf: warning\n"), Presets)
		}},
		{name: "compare", set: func(o *Options) { o.Compare = true }},
		{name: "baseline", set: func(o *Options) { o.Baseline = true }},
		{name: "fewer", from: "baseline", set: func(o *Options) { o.Baseline, o.Fewer = true, true }},
		{name: "absent", from: "fewer", set: func(o *Options) {
			o.Baseline, o.Fewer = true, true
			o.Absent = allAbsent{}
		}},
		{name: "sole", from: "compare", set: func(o *Options) { o.Compare, o.Sole, o.Rules = true, true, []string{"govet/printf"} }},
		{name: "held", from: "compare", set: func(o *Options) { o.Compare, o.Held, o.Rules = true, true, []string{"govet/printf"} }},
		{name: "rules", set: func(o *Options) { o.Rules = []string{"govet/printf"} }},
		{name: "another rule", from: "rules", set: func(o *Options) { o.Rules = []string{"golyze/unused-suppression"} }},
		{name: "rules nearest", from: "nearest", set: nearestRules},
		{name: "edited", set: func(o *Options) {
			o.Edited = map[string][]byte{filepath.Join(dir, "a", "more.go"): []byte("package a\n")}
		}},
		{name: "listed", set: func(o *Options) { o.Listed = true }},
		{name: "left out", set: func(o *Options) {
			o.LeaveOutUnbuilt = true
			o.Edited = map[string][]byte{filepath.Join(dir, "b", "tag.go"): []byte("//go:build special\n\npackage b\n")}
		}},
		{name: "skip unread", set: func(o *Options) { o.SkipUnread = true }, same: "go can read every file"},
		{name: "part", set: func(o *Options) { o.Part = true }},
		{name: "fresh", set: func(o *Options) { o.Fresh = true }, same: "it lints again"},
		{name: "fixes", set: func(o *Options) { o.Fixes = true }, same: "Issues have the fixes apart"},
		{name: "timing", set: func(o *Options) { o.Timing = true }, same: "it is about the run"},
		{name: "before", set: before(func(*Options) {})},
		{name: "old go", from: "before", set: before(func(o *Options) { o.OldGo = true })},
		{name: "files", from: "before", set: before(func(o *Options) { o.Files = "others" }), same: "the files are the same here"},
		{name: "raised go", from: "before", set: raisedTo("1.24")},
		{name: "go raised less", from: "raised go", set: raisedTo("1.21.1")},
		{name: "tags in GOFLAGS", env: map[string]string{"GOFLAGS": "-tags=special"}},
		{name: "tags in go env -w", env: map[string]string{"HOME": filepath.Join(root, "home", "tagged")}},
		{name: "GOOS", env: map[string]string{"GOOS": "plan9"}},
		{name: "GOARCH", env: map[string]string{"GOOS": "linux", "GOARCH": "mips"}},
		{name: "CGO_ENABLED", env: map[string]string{"CGO_ENABLED": "0"}},
		{name: "GOEXPERIMENT", env: map[string]string{"GOEXPERIMENT": "arenas"}},
		{name: "GOWORK", env: map[string]string{"GOWORK": filepath.Join(root, "go.work")}},
		// The modules beside m are not in the go.work.
		{name: "workspace", from: "GOWORK", env: map[string]string{"GOWORK": filepath.Join(root, "go.work")}, set: func(o *Options) { o.Workspace = true }},
	}
	// Each narrows the levels of the rules to other files.
	for _, w := range []struct{ pattern, from string }{
		{"./a", "rules nearest"}, {"./b", "rules within ./a"},
		{"a/a.go", "rules nearest"}, {"b/b.go", "rules within a/a.go"},
	} {
		targets := within(w.pattern)
		runs = append(runs, sharedRun{name: "rules within " + w.pattern, from: w.from, set: func(o *Options) {
			nearestRules(o)
			o.Within = targets
		}})
	}
	// b does not parse and a imports it: only a run that keeps the issues at
	// imports says so in a too.
	broken := func(o *Options) {
		o.Edited = map[string][]byte{
			filepath.Join(dir, "a", "more.go"): []byte("package a\n\nimport _ \"example.com/m/b\"\n"),
			filepath.Join(dir, "b", "b.go"):    []byte("package b\n\nfunc B( {}\n"),
		}
	}
	runs = append(runs,
		sharedRun{name: "b is broken", set: broken},
		sharedRun{name: "kept at imports", from: "b is broken", set: func(o *Options) {
			broken(o)
			o.KeepAtImports = true
		}})
	base := Options{Dir: dir, Patterns: []string{"./..."}, Config: one}
	everyOption(t, base, runs)

	run := func(t *testing.T, r sharedRun, cacheDir string) string {
		for name, value := range map[string]string{
			"HOME": filepath.Join(root, "home", "plain"), "XDG_CONFIG_HOME": "", "GOENV": "",
			"GOPATH": filepath.Join(root, "gopath"), "GOCACHE": goCache, "GOFLAGS": "", "GOWORK": "off",
			"GOOS": "", "GOARCH": "", "GOEXPERIMENT": "", "CGO_ENABLED": "1",
		} {
			t.Setenv(name, value)
		}
		for name, value := range r.env {
			t.Setenv(name, value)
		}
		if r.link != "" {
			_ = os.Remove(link)
			if err := os.Symlink(filepath.Join(root, r.link), link); err != nil {
				t.Skip(err)
			}
		}
		o := base
		o.CacheDir = cacheDir
		if r.set != nil {
			r.set(&o)
		}
		res, err := Run(o)
		return resultText(t, res, err)
	}
	fresh := map[string]string{}
	for _, r := range runs {
		t.Run("alone/"+r.name, func(t *testing.T) {
			fresh[r.name] = run(t, r, t.TempDir())
			from := r.from
			if from == "" {
				from = "first"
			}
			if same := fresh[r.name] == fresh[from]; r.name != "first" && same != (r.same != "") {
				t.Errorf("reports what %q does: %v, want %v\n%s", from, same, !same, fresh[r.name])
			}
		})
	}
	cacheDir := t.TempDir()
	backwards := slices.Clone(runs)
	slices.Reverse(backwards)
	for i, order := range [][]sharedRun{runs, backwards} {
		for _, r := range order {
			t.Run(fmt.Sprintf("round %d/%s", i+1, r.name), func(t *testing.T) {
				if got := run(t, r, cacheDir); got != fresh[r.name] {
					t.Errorf("the runs before change what this one reports\n%s", onlyIn(got, fresh[r.name]))
				}
			})
		}
	}
}

// everyOption fails for a field of Options that no run sets: a new one has to be
// in the key of the run, or to have no effect on the result.
func everyOption(t *testing.T, base Options, runs []sharedRun) {
	without := map[string]string{
		"Golyzes":   "their results are parts, which TestEditDuringPart is about",
		"Procs":     "speed",
		"Log":       "where to write",
		"Warn":      "where to write",
		"Progress":  "what is on Warn",
		"Labels":    "profiles",
		"CacheDir":  "what the test compares",
		"TempDir":   "where Edited is written",
		"CopyBelow": "which entries of other checkouts it uses",
	}
	set := map[string]bool{}
	for _, r := range runs {
		if r.set == nil {
			continue
		}
		o := base
		r.set(&o)
		for _, field := range reflect.VisibleFields(reflect.TypeFor[Options]()) {
			if field.IsExported() && !reflect.DeepEqual(reflect.ValueOf(o).FieldByIndex(field.Index).Interface(), reflect.ValueOf(base).FieldByIndex(field.Index).Interface()) {
				set[field.Name] = true
			}
		}
	}
	for _, field := range reflect.VisibleFields(reflect.TypeFor[Options]()) {
		if _, left := without[field.Name]; field.IsExported() && !left && !set[field.Name] {
			t.Errorf("no run sets Options.%s: add one that reports something else with it", field.Name)
		}
	}
}

// aboutTheRun are the fields of Result that say how the run went, or that a run
// without a change leaves out.
var aboutTheRun = []string{"Times", "Part", "Packages", "Files"}

var tempFile = regexp.MustCompile(`golyze-\w+[0-9]+`)

func resultText(t *testing.T, res *Result, err error) string {
	t.Helper()
	if err != nil {
		return "error: " + tempFile.ReplaceAllString(err.Error(), "TEMP") + "\n"
	}
	var b strings.Builder
	v := reflect.ValueOf(*res)
	for _, f := range reflect.VisibleFields(v.Type()) {
		if f.Anonymous || !f.IsExported() || slices.Contains(aboutTheRun, f.Name) {
			continue
		}
		field := v.FieldByIndex(f.Index)
		if field.IsZero() || isEmpty(field) {
			continue
		}
		if err, ok := field.Interface().([]error); ok {
			fmt.Fprintf(&b, "%s: %v\n", f.Name, err)
			continue
		}
		text, err := json.Marshal(field.Interface())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s: %s\n", f.Name, text)
	}
	return b.String()
}

// isEmpty: gob makes no difference between an empty list and none.
func isEmpty(v reflect.Value) bool {
	return (v.Kind() == reflect.Slice || v.Kind() == reflect.Map) && v.Len() == 0
}

func onlyIn(cached, fresh string) string {
	var b strings.Builder
	only := func(what, a, other string) {
		for line := range strings.Lines(a) {
			if !strings.Contains(other, line) {
				b.WriteString(what + ": " + line)
			}
		}
	}
	only("with the cache", cached, fresh)
	only("with an empty one", fresh, cached)
	return b.String()
}

type allAbsent struct{}

func (allAbsent) Absent(string, baseline.Entry) bool { return true }
func (allAbsent) Read() []baseline.File              { return nil }
