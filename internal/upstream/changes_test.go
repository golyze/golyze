package upstream

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

func TestDependencies(t *testing.T) {
	r := records(t)
	deps, err := r.Dependencies(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, l := range r.Linters {
		for _, m := range l.Modules {
			if !slices.ContainsFunc(slices.Collect(maps.Keys(deps[name])), func(d Dependency) bool { return d.Module == m }) {
				t.Errorf("%s names %s for %s, which Dependencies does not return: an update of it would not be compared", LintersFile, m, name)
			}
		}
	}
	all := map[Dependency]Version{}
	for name, ds := range deps {
		for d, v := range ds {
			if v.Version == "" && v.Sum == "" {
				t.Errorf("%s: %+v has no version", name, d)
			}
			all[d] = v
		}
	}

	// What no linter depends on could change without a comparison.
	graph, err := load(root, lintersPath, packages.NeedName|packages.NeedImports|packages.NeedDeps|packages.NeedModule)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]*packages.Package{}
	reach(graph, used)
	copies := map[string]bool{}
	for _, p := range used {
		d, _, _ := r.dependency(p)
		if _, ok := all[d]; d.Module != "" && !ok {
			t.Errorf("no linter depends on %+v, which %s imports", d, lintersPath)
		}
		copies[d.Copy] = true
		if p.Module.Replace != nil {
			copies[filepath.Base(p.Module.Replace.Path)] = true
		}
	}
	for name := range r.Copies {
		if !copies[name] {
			t.Errorf("nothing imports the copy %s", name)
		}
	}
}

func TestChanges(t *testing.T) {
	lib, lint, partial := Dependency{Module: "example.com/lib"}, Dependency{Module: "example.com/lint"}, Dependency{Module: "example.com/lint", Copy: "lint"}
	type deps = map[Dependency]Version
	base := map[string]deps{
		"alpha": {lib: {Version: "v1.0.0"}, lint: {Version: "v1.0.0"}, partial: {"v1.0.0", "aa"}},
		"beta":  {lib: {Version: "v1.0.0"}},
		"gone":  {lint: {Version: "v1.0.0"}},
	}
	if got := Changes(base, base); got != nil {
		t.Errorf("a commit differs from itself: %+v", got)
	}
	got := Changes(base, map[string]deps{
		"alpha": {lib: {Version: "v1.1.0"}, partial: {"v1.0.0", "bb"}},
		"beta":  {lib: {Version: "v1.1.0"}},
		"fresh": {lint: {Version: "v2.0.0"}},
	})
	want := []Change{
		{Module: "example.com/lib", Base: "v1.0.0", Head: "v1.1.0", Linters: []string{"alpha", "beta"}},
		{Module: "example.com/lint", Base: "v1.0.0", Linters: []string{"alpha"}},
		{Module: "example.com/lint", Copy: "lint", Base: "v1.0.0", Head: "v1.0.0", Linters: []string{"alpha"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
}

func TestCompareItems(t *testing.T) {
	const m = "example.com/up"
	r := &Records{
		Linters: map[string]Linter{"alpha": {Modules: []string{m}}},
		Options: map[string]Options{m: {
			OfferedAs:  map[Item]string{"flag l": "max-lines"},
			NotOffered: []Decision{{Reason: "Prints the version.", Items: []Item{"flag V"}}},
			Unreviewed: []Item{"flag old*"},
			NotFound:   map[string]string{"words": "A parameter of Run."},
		}},
	}
	code := Code{Linters: map[string]LinterCode{"alpha": {
		Modules: []string{m}, Analyzers: []string{"up"},
		Rules: []RuleCode{{Name: "naming", Options: []string{"max-lines", "strict", "words"}}},
	}}}
	base := map[Item]string{"flag l": "up.go", "flag strict": "up.go", "flag oldest": "up.go", "flag gone": "up.go", "rule naming": "up.go"}
	head := func(more ...Item) map[Item]string {
		items := map[Item]string{"flag l": "up.go", "flag strict": "up.go", "flag oldest": "up.go", "flag V": "up.go", "rule naming": "up.go"}
		for _, i := range more {
			items[i] = "new.go"
		}
		return items
	}

	d := r.CompareItems(code, m, base, head())
	if want := []ItemChange{{Item: "flag V", File: "up.go", Golyze: "does not offer it: Prints the version."}}; !reflect.DeepEqual(d.Added, want) {
		t.Errorf("added %+v, want %+v", d.Added, want)
	}
	if want := []ItemChange{{Item: "flag gone", File: "up.go", Golyze: "does not have it"}}; !reflect.DeepEqual(d.Removed, want) {
		t.Errorf("removed %+v, want %+v", d.Removed, want)
	}
	want(t, d.Problems)
	want(t, d.Unverified, "golyze's words has no counterpart that can be read: A parameter of Run.")

	d = r.CompareItems(code, m, base, head("flag older", "flag extra", "flag (example.com/other)"))
	want(t, d.Problems, "flag (example.com/other)", "example.com/up has flag extra (new.go)", "the new flag older, and internal/upstream/options.yaml has it under unreviewed")
	want(t, d.Unverified, "words", "flag (example.com/other) (new.go) stands for names that cannot be read")

	// A second analyzer with flags puts the names of the analyzers before them.
	named := map[Item]string{}
	for i, file := range head() {
		if rest, ok := strings.CutPrefix(string(i), "flag "); ok && rest != "V" {
			i = Item("flag up." + rest)
		}
		named[i] = file
	}
	named["flag other.fresh"] = "other.go"
	d = r.CompareItems(code, m, head(), named)
	added := slices.Collect(func(yield func(Item) bool) {
		for _, c := range d.Added {
			yield(c.Item)
		}
	})
	if !slices.Equal(added, []Item{"flag other.fresh"}) || len(d.Removed) > 0 {
		t.Errorf("added %v and removed %+v, want only flag other.fresh added", added, d.Removed)
	}
}

func TestExplained(t *testing.T) {
	const m = "example.com/up"
	rec := func(version, rule, reason string) FindingRecord {
		return FindingRecord{Module{m, version}, rule, reason}
	}
	base := []FindingRecord{rec("v1.0.0", "a/one", "Old."), rec("v1.0.0", "a/two", "Old.")}
	changes := []Change{{Module: m, Base: "v1.0.0", Head: "v1.2.0", Linters: []string{"a"}}}
	got, problems := Explained(base, []FindingRecord{
		base[0],
		rec("v1.0.0", "a/two", "Another reason."),
		rec("v1.1.0", "a/one", "On the way."),
		rec("v1.2.0", "a/one", "New."),
		rec("v1.2.0", "a/two", " "),
		rec("v1.3.0", "a/two", "Later."),
		rec("v1.2.0", "b/one", "Of another linter."),
	}, changes)
	want(t, problems, "v1.0.0: a/two: this change does not update", "v1.3.0: a/two: this change does not update", "v1.2.0: b/one: this change does not update")
	if w := map[string][]FindingRecord{"a/one": {rec("v1.1.0", "a/one", "On the way."), rec("v1.2.0", "a/one", "New.")}}; !reflect.DeepEqual(got, w) {
		t.Errorf("got %+v, want %+v", got, w)
	}

	// The code of a copy can change without its version.
	same := []Change{{Module: m, Copy: "up", Base: "v1.0.0", Head: "v1.0.0", Linters: []string{"a"}}}
	got, problems = Explained(base, []FindingRecord{base[0], rec("v1.0.0", "a/two", "Another reason.")}, same)
	want(t, problems)
	if len(got) != 1 || len(got["a/two"]) != 1 {
		t.Errorf("got %+v, want the record of a/two", got)
	}

	// golyze can stop using a module.
	dropped := []Change{{Module: m, Base: "v1.0.0", Linters: []string{"a"}}}
	got, problems = Explained(nil, []FindingRecord{rec("v1.0.0", "a/one", "golyze has its own version now.")}, dropped)
	want(t, problems)
	if len(got["a/one"]) != 1 {
		t.Errorf("got %+v, want the record of a/one", got)
	}
}

func TestCheckFindings(t *testing.T) {
	r := &Records{Copies: map[string]Copy{"copied": {Module: Module{"example.com/copied", "v0.3.0"}}}}
	code := Code{Linters: map[string]LinterCode{"alpha": {Rules: []RuleCode{{Name: "naming"}}}}}
	rec := func(m, version, rule, reason string) FindingRecord {
		return FindingRecord{Module{m, version}, rule, reason}
	}
	problems := r.CheckFindings([]FindingRecord{
		rec("example.com/copied", "v0.3.0", "alpha/naming", "Fine."),
		rec("example.com/copied", "v0.4.0", "alpha/naming", "Not there yet."),
		rec("example.com/gone", "v1.0.0", "alpha/naming", "Fine."),
		rec("example.com/up", "1.0", "alpha/naming", "Fine."),
		rec("example.com/up", "v1.0.0", "alpha/gone", "Fine."),
		rec("example.com/up", "v1.0.0", "beta/naming", "Fine."),
		rec("example.com/up", "v1.0.0", "alpha/naming", ""),
		rec("example.com/up", "v0.9.0", "alpha/naming", "Fine."),
	}, code, map[string]string{"example.com/up": "v1.0.0"})
	want(t, problems, "golyze uses v0.3.0", "1.0 is not a version", "golyze has no linter beta", "alpha/naming: say what changed")
}
