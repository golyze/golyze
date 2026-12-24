package linters

import (
	"flag"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/gone"
)

var update = flag.Bool("update", false, "add the names that golyze has now to testdata/names.txt")

const namesFile = "testdata/names.txt"

// names lists what a golyze.yaml or a comment can name now, as testdata/names.txt has
// it. A linter stands for its two presets.
func names() []string {
	var out []string
	for _, l := range All() {
		out = append(out, "linter "+l.Name)
		for _, c := range l.Checks {
			out = append(out, "rule "+c.ID())
			for _, o := range c.Options() {
				out = append(out, "option "+c.ID()+" "+o.Name)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// known reports whether golyze has a name of testdata/names.txt, or tells what became
// of it.
func known(line string) bool {
	kind, name, _ := strings.Cut(line, " ")
	switch kind {
	case "linter":
		_, ok := gone.All.Linters[name]
		return ok || Get(name) != nil
	case "rule":
		_, err := Lookup(name)
		_, ok := Gone(name)
		return ok || err == nil
	}
	id, option, _ := strings.Cut(name, " ")
	if f, ok := Gone(id); ok && f.Now == "" {
		return true // the options went with the rule
	} else if ok {
		id = f.Now
	}
	c, err := Lookup(id)
	if err != nil {
		return false
	}
	_, has := findOption(c.Options(), option)
	_, ok := gone.Option(id, option)
	return has || ok
}

func TestEverythingThatWas(t *testing.T) {
	data, err := os.ReadFile(namesFile)
	if err != nil {
		t.Fatal(err)
	}
	header, rest, _ := strings.Cut(string(data), "\n\n")
	recorded := strings.Split(strings.TrimSpace(rest), "\n")
	for _, line := range recorded {
		if !known(line) {
			t.Errorf("golyze had the %s, and does not have it now, so that golyze.yaml files and comments that name it stop working: add to gone.All, in internal/gone/gone.go, what it is now or what to use instead, and keep its line in internal/linters/%s", line, namesFile)
		}
	}
	all := slices.Concat(recorded, names())
	slices.Sort(all)
	if all = slices.Compact(all); slices.Equal(all, recorded) {
		return
	}
	if !*update {
		t.Fatalf("internal/linters/%s does not list everything that golyze has, in order: run go test ./internal/linters -run %s -update, which adds it", namesFile, t.Name())
	}
	if err := os.WriteFile(namesFile, []byte(header+"\n\n"+strings.Join(all, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// What gone.All leads to is there, and nothing that it has is.
func TestGone(t *testing.T) {
	fate := func(what string, f gone.Fate, isThere, leads bool) {
		t.Helper()
		switch {
		case isThere:
			t.Errorf("%s is in gone.All, and golyze has it", what)
		case f.Now != "" && !leads:
			t.Errorf("%s became %s, which golyze does not have: change it to what that is now", what, f.Now)
		case (f.Now == "") == (f.Instead == ""):
			t.Errorf("%s has no single answer: %+v", what, f)
		}
	}
	has := func(id string) bool {
		_, err := Lookup(id)
		return err == nil
	}
	for name, f := range gone.All.Linters {
		fate(name, f, Get(name) != nil, Get(f.Now) != nil)
	}
	for id, f := range gone.All.Rules {
		fate(id, f, has(id), has(f.Now))
	}
	for id, options := range gone.All.Options {
		c, err := Lookup(id)
		if err != nil {
			t.Fatalf("the options of %s: %v", id, err)
		}
		for name, f := range options {
			_, isThere := findOption(c.Options(), name)
			_, leads := findOption(c.Options(), f.Now)
			fate(id+" "+name, f, isThere, leads)
		}
	}
}

func TestLookupOfGoneRules(t *testing.T) {
	was := gone.All
	t.Cleanup(func() { gone.All = was })
	gone.All.Rules = maps.Clone(gone.All.Rules)
	gone.All.Rules["govet/cool"] = gone.Fate{Now: "govet/printf"}
	for id, want := range map[string]string{
		"vet/printf":           `unknown rule "vet/printf": it is govet/printf now; run golyze migrate, which updates golyze.yaml and the comments`,
		"vet/cool":             `unknown rule "vet/cool": it is govet/printf now; run golyze migrate, which updates golyze.yaml and the comments`,
		"nolintlint/directive": `unknown rule "nolintlint/directive": it was removed; use golyze/unused-suppression and golyze/suppression-reason for the comments of golyze; run golyze migrate, which updates golyze.yaml and the comments`,
		// These never were.
		"vet/prinft":     `unknown linter "vet" in rule ID "vet/prinft"`,
		"vet/":           `unknown linter "vet" in rule ID "vet/"`,
		"vet":            `rule ID "vet" has no check part (want linter/check)`,
		"nolintlint/foo": `unknown linter "nolintlint" in rule ID "nolintlint/foo"`,
	} {
		if _, err := Lookup(id); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", id, err, want)
		}
	}
}
