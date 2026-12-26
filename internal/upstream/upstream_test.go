package upstream

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const root = "../.."

func records(t *testing.T) *Records {
	t.Helper()
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func report(t *testing.T, problems []string) {
	t.Helper()
	for _, p := range problems {
		t.Error(p)
	}
}

func TestLinters(t *testing.T) {
	r := records(t)
	code, err := ReadCode(root, r.Copies)
	if err != nil {
		t.Fatal(err)
	}
	report(t, r.CheckLinters(code))
}

func TestOptions(t *testing.T) {
	r := records(t)
	code, err := ReadCode(root, r.Copies)
	if err != nil {
		t.Fatal(err)
	}
	modules, err := r.OptionModules(root)
	if err != nil {
		t.Fatal(err)
	}
	fetched, err := Fetch(modules...)
	if err != nil {
		t.Fatalf("the records could not be compared with the upstream code: %v", err)
	}
	x, err := NewExtractor(root)
	if err != nil {
		t.Fatal(err)
	}
	sources, items := map[string]Source{}, map[string]map[Item]string{}
	for m, src := range fetched {
		sources[m.Module] = src
		if items[m.Module], err = x.Items(src, r.Options[m.Module].Scope()); err != nil {
			t.Fatal(err)
		}
	}
	report(t, r.CheckScopes(sources))
	report(t, r.CheckOptions(code, items))
	report(t, r.CheckUnreviewed())
}

func TestFindings(t *testing.T) {
	r := records(t)
	code, err := ReadCode(root, r.Copies)
	if err != nil {
		t.Fatal(err)
	}
	required, err := Required(root)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := LoadFindings(root)
	if err != nil {
		t.Fatal(err)
	}
	report(t, r.CheckFindings(recorded, code, required))
}

func TestGoMod(t *testing.T) {
	problems, err := records(t).CheckGoMod(root)
	if err != nil {
		t.Fatal(err)
	}
	report(t, problems)
}

func TestUpstreamCode(t *testing.T) {
	r := records(t)
	sources, err := Fetch(r.Modules()...)
	if err != nil {
		t.Fatalf("the records could not be compared with the upstream code: %v", err)
	}
	problems, err := r.CheckCopies(root, sources)
	if err != nil {
		t.Fatal(err)
	}
	report(t, problems)
	if problems, err = r.CheckAPI(root, sources); err != nil {
		t.Fatal(err)
	}
	report(t, problems)

	var corpus struct {
		Tools map[string]struct{ Rev string }
	}
	data, err := os.ReadFile(filepath.Join(root, "bench", "corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	report(t, r.CheckGolangciLint(sources[r.GolangciLint], corpus.Tools["golangci-lint"].Rev))

	golangci := map[string]*Golangci{}
	for m, src := range sources {
		if m.Module != r.GolangciLint.Module {
			continue
		}
		if golangci[m.Version], err = ReadGolangci(src); err != nil {
			t.Fatal(err)
		}
	}
	report(t, r.CheckGolangciItems(golangci))
}

// want fails the test unless problems are exactly those that contain each of
// the texts, in order.
func want(t *testing.T, problems []string, texts ...string) {
	t.Helper()
	ok := len(problems) == len(texts)
	for i := range min(len(problems), len(texts)) {
		ok = ok && strings.Contains(problems[i], texts[i])
	}
	if !ok {
		t.Errorf("got the problems\n\t%s\nwant\n\t%s", strings.Join(problems, "\n\t"), strings.Join(texts, "\n\t"))
	}
}

func TestCheckLinters(t *testing.T) {
	const lib, mod = "example.com/framework", "example.com/alpha"
	code := func() Code {
		return Code{
			Linters: map[string]LinterCode{
				"alpha": {Modules: []string{mod, lib}, Options: []string{"max"}, Flags: []string{"tests"}, Changed: []string{"tests"}},
				"beta":  {Modules: []string{lib}},
			},
			Modules: []string{mod, lib},
		}
	}
	recorded := func() *Records {
		return &Records{
			Libraries: map[string]string{lib: "The framework."},
			Linters: map[string]Linter{
				"alpha": {Modules: []string{mod}, GolangciLint: GolangciLint{Defaults: map[string]string{"max": "3; alpha has 1", "tests": "true; alpha has false"}}},
				"beta":  {GolangciLint: GolangciLint{Files: []string{"beta.go"}}},
			},
			Copies: map[string]Copy{"alpha": {Module: Module{Module: mod}}},
		}
	}
	for _, tt := range []struct {
		name string
		edit func(r *Records, c *Code)
		want []string
	}{
		{name: "everything recorded", edit: func(*Records, *Code) {}},
		{
			name: "no record",
			edit: func(r *Records, _ *Code) { delete(r.Linters, "beta") },
			want: []string{"the linter beta has no record"},
		},
		{
			name: "no record of an imported linter",
			edit: func(r *Records, c *Code) {
				c.Linters["gamma"] = LinterCode{Modules: []string{"example.com/gamma", lib}}
				c.Modules = append(c.Modules, "example.com/gamma")
			},
			want: []string{
				"the linter gamma has no record: add it under linters in internal/upstream/linters.yaml, with modules: [example.com/gamma]",
			},
		},
		{
			name: "linter removed",
			edit: func(_ *Records, c *Code) { delete(c.Linters, "beta") },
			want: []string{"golyze has no linter beta: remove its record"},
		},
		{
			name: "empty record",
			edit: func(r *Records, _ *Code) { r.Linters["beta"] = Linter{} },
			want: []string{"linters.beta names no upstream: add its upstream in modules"},
		},
		{
			name: "own linter with an upstream",
			edit: func(r *Records, _ *Code) { r.Linters["beta"] = Linter{Own: "x", Modules: []string{lib}} },
			want: []string{"linters.beta has own and an upstream"},
		},
		{
			name: "another module",
			edit: func(r *Records, _ *Code) { r.Linters["alpha"] = Linter{Modules: []string{"example.com/old"}} },
			want: []string{
				"linters.alpha does not name example.com/alpha",
				"linters.alpha names example.com/old, which the linter does not use",
				"linters.alpha: golyze sets the linter's flag tests to another default",
				"alpha is a copy of example.com/alpha, which internal/upstream/linters.yaml does not name",
			},
		},
		{
			name: "removed option",
			edit: func(r *Records, _ *Code) { r.Linters["alpha"].GolangciLint.Defaults["min"] = "1" },
			want: []string{"linters.alpha: the linter has no option or flag min"},
		},
		{
			name: "fixed setting",
			edit: func(r *Records, _ *Code) {
				delete(r.Linters["alpha"].GolangciLint.Defaults, "tests")
				l := r.Linters["alpha"]
				l.GolangciLint.Fixed = map[string]string{"tests": "true; alpha has false", "generated": "true; alpha has false"}
				r.Linters["alpha"] = l
			},
		},
		{
			name: "import without a linter",
			edit: func(_ *Records, c *Code) { c.Modules = append(c.Modules, "example.com/helper") },
			want: []string{"internal/linters imports example.com/helper, which no linter refers to"},
		},
		{
			name: "unused library",
			edit: func(r *Records, _ *Code) { r.Libraries["example.com/unused"] = "Nothing." },
			want: []string{"no linter uses the library example.com/unused"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c := recorded(), code()
			tt.edit(r, &c)
			want(t, r.CheckLinters(c), tt.want...)
		})
	}
}

// writeFiles writes files under dir, by path.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		name = filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckCopies(t *testing.T) {
	m := Module{Module: "example.com/up", Version: "v1.2.0"}
	upstream := map[string]string{"same.go": "same", "edited.go": "upstream", "sub/moved.go": "moved", "a.go": "a", "b.go": "b"}
	files := map[string]string{
		"up/same.go": "same", "up/edited.go": "golyze", "up/moved.go": "moved", "up/parts.go": "a and b", "up/NOTES.md": "notes",
	}
	copied := func() Copy {
		return Copy{
			Module: m,
			Files: map[string]File{
				"edited.go": {Change: "Faster."},
				"moved.go":  {From: []string{"sub/moved.go"}},
				"parts.go":  {From: []string{"a.go", "b.go"}, Change: "Parts of both."},
			},
			Own: map[string]string{"NOTES.md": "About the copy."},
		}
	}
	for _, tt := range []struct {
		name  string
		edit  func(c *Copy)
		files map[string]string // on top of the ones above; "" removes one
		want  []string
	}{
		{name: "everything recorded"},
		{
			name:  "new file",
			files: map[string]string{"up/new.go": "new"},
			want:  []string{"internal/third_party/up/new.go is not in example.com/up v1.2.0"},
		},
		{
			name:  "changed file recorded as unchanged",
			files: map[string]string{"up/same.go": "edited"},
			want:  []string{"internal/third_party/up/same.go differs from same.go"},
		},
		{
			name:  "moved file recorded as unchanged",
			files: map[string]string{"up/moved.go": "edited"},
			want:  []string{"internal/third_party/up/moved.go differs from sub/moved.go"},
		},
		{
			name: "record of a change removed",
			edit: func(c *Copy) { delete(c.Files, "edited.go") },
			want: []string{"internal/third_party/up/edited.go differs from edited.go"},
		},
		{
			name: "record of an own file removed",
			edit: func(c *Copy) { delete(c.Own, "NOTES.md") },
			want: []string{"internal/third_party/up/NOTES.md is not in example.com/up"},
		},
		{
			name:  "change undone",
			files: map[string]string{"up/edited.go": "upstream"},
			want:  []string{"internal/third_party/up/edited.go is identical to edited.go"},
		},
		{
			name:  "files removed",
			files: map[string]string{"up/parts.go": "", "up/NOTES.md": ""},
			want:  []string{"up/parts.go does not exist: remove it from files", "up/NOTES.md does not exist: remove it from own"},
		},
		{
			name: "wrong upstream file",
			edit: func(c *Copy) { c.Files["parts.go"] = File{From: []string{"a.go", "c.go"}, Change: "Parts."} },
			want: []string{"files.parts.go: example.com/up v1.2.0 has no file c.go"},
		},
		{
			name: "record without content",
			edit: func(c *Copy) { c.Files["same.go"] = File{} },
			want: []string{"files.same.go says nothing"},
		},
		{
			name:  "no record",
			files: map[string]string{"other/x.go": "x", "loose.go": "x"},
			want:  []string{"internal/third_party/loose.go belongs to no copy", "internal/third_party/other has no record"},
		},
		{
			name:  "text outside the copies",
			files: map[string]string{"../docs.go": "docs"},
			edit: func(c *Copy) {
				c.Outside = map[string]File{"internal/docs.go": {From: []string{"a.go"}, Change: "The texts."}}
			},
		},
		{
			name:  "wrong records of texts outside the copies",
			files: map[string]string{"../docs.go": "docs", "../more.go": "docs"},
			edit: func(c *Copy) {
				c.Outside = map[string]File{
					"internal/docs.go":                {From: []string{"c.go"}, Change: "The texts."},
					"internal/gone.go":                {From: []string{"a.go"}, Change: "The texts."},
					"internal/more.go":                {Change: "The texts."},
					"internal/third_party/up/same.go": {From: []string{"same.go"}, Change: "The texts."},
				}
			},
			want: []string{
				"outside.internal/docs.go: example.com/up v1.2.0 has no file c.go",
				"internal/gone.go does not exist: remove it from outside",
				"outside.internal/more.go does not say which upstream files",
				"internal/third_party/up/same.go is in internal/third_party: move it from outside",
			},
		},
		{
			name: "later version reviewed",
			edit: func(c *Copy) { c.Reviewed = &Reviewed{Version: "v1.3.0", Reason: "Only touches the command."} },
		},
		{
			name: "review behind the copy",
			edit: func(c *Copy) { c.Reviewed = &Reviewed{Version: "v1.2.0"} },
			want: []string{`reviewed.version "v1.2.0" is not after the copied version`, "reviewed has no reason"},
		},
		{
			name: "vulnerability that does not matter",
			edit: func(c *Copy) { c.Vulnerabilities = map[string]string{"GO-2026-0001": "golyze never calls it."} },
		},
		{
			name: "vulnerability without a reason",
			edit: func(c *Copy) { c.Vulnerabilities = map[string]string{"GO-2026-0001": ""} },
			want: []string{"vulnerabilities.GO-2026-0001 has no reason"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src, repo := t.TempDir(), t.TempDir()
			writeFiles(t, src, upstream)
			here := maps.Clone(files)
			for name, content := range tt.files {
				if content == "" {
					delete(here, name)
				} else {
					here[name] = content
				}
			}
			writeFiles(t, filepath.Join(repo, CopiesDir), here)
			c := copied()
			if tt.edit != nil {
				tt.edit(&c)
			}
			r := &Records{Copies: map[string]Copy{"up": c}}
			problems, err := r.CheckCopies(repo, map[Module]Source{m: {Path: m.Module, Version: m.Version, Dir: src}})
			if err != nil {
				t.Fatal(err)
			}
			want(t, problems, tt.want...)
		})
	}

	t.Run("copy removed", func(t *testing.T) {
		repo := t.TempDir()
		if err := os.MkdirAll(filepath.Join(repo, CopiesDir), 0o755); err != nil {
			t.Fatal(err)
		}
		problems, err := (&Records{Copies: map[string]Copy{"up": copied()}}).CheckCopies(repo, nil)
		if err != nil {
			t.Fatal(err)
		}
		want(t, problems, "internal/third_party/up does not exist: remove the record up")
	})
}

func TestCheckGoMod(t *testing.T) {
	r := &Records{Copies: map[string]Copy{"up": {Module: Module{Module: "example.com/up", Version: "v1.2.0"}}}}
	for _, tt := range []struct {
		name, version, replace string
		want                   []string
	}{
		{name: "same version", version: "v1.2.0", replace: "example.com/up => ./internal/third_party/up"},
		{
			name: "another version", version: "v1.3.0", replace: "example.com/up => ./internal/third_party/up",
			want: []string{"go.mod requires example.com/up v1.3.0, and internal/third_party/up is a copy of v1.2.0"},
		},
		{
			name: "no record", version: "v1.2.0", replace: "example.com/up => ./internal/third_party/down",
			want: []string{"which has no record: add down under copies"},
		},
		{
			name: "another module", version: "v1.2.0", replace: "example.com/other => ./internal/third_party/up",
			want: []string{"records as a copy of example.com/up"},
		},
		{
			name: "a fork", version: "v1.2.0", replace: "example.com/up => example.com/fork v1.2.0",
			want: []string{"which is not a copy in internal/third_party"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := t.TempDir()
			writeFiles(t, repo, map[string]string{
				"go.mod": "module example.com/golyze\n\nrequire example.com/up " + tt.version + "\n\nreplace " + tt.replace + "\n",
			})
			problems, err := r.CheckGoMod(repo)
			if err != nil {
				t.Fatal(err)
			}
			want(t, problems, tt.want...)
		})
	}
}

func TestCheckAPI(t *testing.T) {
	const original = `package facts

import "golang.org/x/tools/go/analysis"

type Result struct {
	Objects map[string]bool // by name
	hidden  int
}

func (r Result) Has(name string) bool { return r.Objects[name] }

const (
	A = iota
	B
)

var Analyzer = &analysis.Analyzer{
	Name:       "facts",
	Run:        run,
	FactTypes:  []analysis.Fact{nil},
	ResultType: reflect.TypeFor[Result](),
}

func run(pass *analysis.Pass) (any, error) { return Result{}, nil }
`
	edit := func(old, new string) string {
		if !strings.Contains(original, old) {
			t.Fatalf("no %q to change", old)
		}
		return strings.Replace(original, old, new, 1)
	}
	for _, tt := range []struct {
		name, copy string
		want       []string
	}{
		{name: "identical", copy: original},
		{name: "another way to the result", copy: edit("Run:        run,\n\tFactTypes:  []analysis.Fact{nil},", "Requires: []*analysis.Analyzer{Lazy},\n\tRun:        result,")},
		{name: "more exported", copy: edit("hidden ", "Shown ") + "\nfunc More() {}\n"},
		{name: "a field missing", copy: edit("Objects map[string]bool", "objects map[string]bool"), want: []string{"does not export what example.com/up v1.2.0 does, so a Go rule that uses it does not build in golyze: declare as upstream\n\tfield Result.Objects map[string]bool"}},
		{name: "another result", copy: edit("TypeFor[Result]", "TypeFor[*Result]"), want: []string{"ResultType:\treflect.TypeFor[Result]()"}},
		{name: "another type", copy: edit("name string) bool", "name int) bool"), want: []string{"func (r Result) Has(name string) bool"}},
		{name: "a function missing", copy: edit("Has(", "has("), want: []string{"Has(name string) bool"}},
		{name: "a constant missing", copy: edit("\tB\n", ""), want: []string{"after A: B"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := Module{Module: "example.com/up", Version: "v1.2.0"}
			repo, src := t.TempDir(), t.TempDir()
			writeFiles(t, repo, map[string]string{
				"go.mod":                             "module example.com/golyze\n\nreplace example.com/up => ./internal/third_party/up\n",
				"internal/third_party/up/a/a.go":     tt.copy,
				"internal/third_party/up/own/own.go": "package own\n\nfunc Own() {}\n",
			})
			writeFiles(t, src, map[string]string{
				"a/a.go":      original,
				"a/a_test.go": "package facts\n\nfunc Test() {}\n",
				"left/out.go": "package left\n\nfunc Out() {}\n",
			})
			r := &Records{Copies: map[string]Copy{"up": {Module: m}}}
			problems, err := r.CheckAPI(repo, map[Module]Source{m: {Dir: src}})
			if err != nil {
				t.Fatal(err)
			}
			want(t, problems, tt.want...)
		})
	}
}

func TestCheckGolangciLint(t *testing.T) {
	const commit = "a6dc024d78db02da42e6ded2fe2ec910e88322c4"
	src := Source{Path: "example.com/golangci-lint", Version: "v2.0.1-0.20261215225338-a6dc024d78db", Dir: t.TempDir()}
	writeFiles(t, src.Dir, map[string]string{"pkg/alpha.go": "alpha"})
	r := &Records{Linters: map[string]Linter{"alpha": {GolangciLint: GolangciLint{Files: []string{"pkg/alpha.go"}}}}}
	want(t, r.CheckGolangciLint(src, commit))
	want(t, r.CheckGolangciLint(src, strings.Repeat("0", 40)), "bench/corpus.json pins 0000")
	src.Origin.Hash = strings.Repeat("0", 40)
	want(t, r.CheckGolangciLint(src, commit), `commit "0000`)

	src.Origin.Hash = commit
	r.Linters["beta"] = Linter{GolangciLint: GolangciLint{Files: []string{"pkg/beta.go"}}}
	want(t, r.CheckGolangciLint(src, commit), "linters.beta: golangci-lint v2.0.1-0.20261215225338-a6dc024d78db has no file pkg/beta.go")

	delete(r.Linters, "beta")
	r.GolangciFiles = map[string]string{"pkg/alpha.go": "", "pkg/gone.go": "Quotes code."}
	want(t, r.CheckGolangciLint(src, commit), "golangci-lint.files: golangci-lint v2.0.1-0.20261215225338-a6dc024d78db has no file pkg/gone.go", "does not say what golyze has of pkg/alpha.go")
}
