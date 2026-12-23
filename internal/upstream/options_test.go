package upstream

import (
	"slices"
	"strings"
	"testing"
)

func TestCheckOptions(t *testing.T) {
	const m = "example.com/up"
	recorded := func() *Records {
		return &Records{
			Linters: map[string]Linter{"alpha": {Modules: []string{m}, GolangciLint: GolangciLint{Fixed: map[string]string{"generated": "true"}}}},
			Options: map[string]Options{m: {
				LeaveOut:   map[string]string{"tools": "Generates code."},
				OfferedAs:  map[Item]string{"flag l": "max-lines"},
				NotOffered: []Decision{{Reason: "Prints the version.", Items: []Item{"flag V"}}, {Reason: "About output.", Items: []Item{"flag out*"}}},
				Unreviewed: []Item{"flag strict"},
				NotFound:   map[string]string{"words": "A parameter of Run."},
			}},
		}
	}
	code := func() Code {
		return Code{Linters: map[string]LinterCode{"alpha": {
			Modules: []string{m}, Analyzers: []string{"up"},
			Rules: []RuleCode{{Name: "naming", Options: []string{"max-lines", "min-len", "words"}}, {Name: "layout"}},
		}}}
	}
	items := func() map[Item]string {
		return map[Item]string{
			"flag l": "up.go", "flag V": "up.go", "flag output": "up.go", "flag strict": "up.go", "flag generated": "up.go",
			"option Config.NamingMinLen": "config.go", "rule up": "up.go", "rule naming": "up.go", "rule layout": "up.go",
		}
	}
	change := func(edit func(o *Options)) func(*Records, *Code, map[Item]string) {
		return func(r *Records, _ *Code, _ map[Item]string) {
			o := r.Options[m]
			edit(&o)
			r.Options[m] = o
		}
	}
	for _, tt := range []struct {
		name string
		edit func(r *Records, c *Code, items map[Item]string)
		want []string
	}{
		{name: "everything recorded", edit: func(*Records, *Code, map[Item]string) {}},
		{
			name: "new items upstream",
			edit: func(_ *Records, _ *Code, items map[Item]string) {
				items["flag new"], items["rule fresh"], items["option Config.Extra"] = "up.go", "fresh.go", "config.go"
			},
			want: []string{
				"example.com/up has flag new (up.go), and golyze has no option or rule of that name for the whole linter: offer it, or add it to modules.example.com/up in internal/upstream/options.yaml",
				"example.com/up has option Config.Extra (config.go)",
				"example.com/up has rule fresh (fresh.go)",
			},
		},
		{
			name: "names of something else in golyze",
			edit: func(_ *Records, _ *Code, items map[Item]string) {
				items["flag words"], items["flag up"], items["rule max-lines"] = "up.go", "up.go", "up.go"
			},
			want: []string{"example.com/up has flag up", "example.com/up has flag words", "example.com/up has rule max-lines"},
		},
		{
			name: "several analyzers",
			edit: func(_ *Records, _ *Code, items map[Item]string) {
				delete(items, "flag generated")
				items["flag up.generated"], items["flag other.generated"] = "up.go", "other.go"
			},
			want: []string{"example.com/up has flag other.generated (other.go)"},
		},
		{
			name: "removed decision",
			edit: change(func(o *Options) { o.NotOffered = o.NotOffered[1:] }),
			want: []string{"example.com/up has flag V (up.go)"},
		},
		{
			name: "removed upstream",
			edit: func(_ *Records, _ *Code, items map[Item]string) {
				for _, i := range []Item{"flag V", "flag output", "flag strict", "option Config.NamingMinLen"} {
					delete(items, i)
				}
			},
			want: []string{
				"the module has no flag V: remove it from not-offered",
				"the module has no flag out*: remove it from not-offered",
				"the module has no flag strict: remove it from unreviewed",
				"golyze's min-len stands for nothing that was found in example.com/up",
			},
		},
		{
			name: "removed from golyze",
			edit: func(_ *Records, c *Code, _ map[Item]string) {
				l := c.Linters["alpha"]
				l.Rules = []RuleCode{{Name: "naming"}, {Name: "layout"}}
				c.Linters["alpha"] = l
			},
			want: []string{
				`offered-as.flag l: golyze has no option or rule "max-lines" for the module`,
				"example.com/up has option Config.NamingMinLen (config.go)",
				"golyze has no option or rule words for the module: remove it from not-found",
			},
		},
		{
			name: "golyze offers it now",
			edit: func(_ *Records, c *Code, _ map[Item]string) {
				l := c.Linters["alpha"]
				l.Rules[0].Options = append(l.Rules[0].Options, "strict")
				l.Rules[1].Options = []string{"strict"}
			},
			want: []string{"golyze has flag strict, as strict: remove it from unreviewed"},
		},
		{
			name: "recorded twice",
			edit: change(func(o *Options) { o.Unreviewed = append(o.Unreviewed, "flag V") }),
			want: []string{"flag V is in not-offered and in unreviewed: remove one"},
		},
		{
			name: "no reasons",
			edit: change(func(o *Options) {
				o.NotOffered[0].Reason = ""
				o.LeaveOut = map[string]string{"tools": ""}
				o.NotFound = map[string]string{"words": ""}
			}),
			want: []string{"not-offered[0] has no reason", "not-found.words does not say where", "leave-out.tools does not say why"},
		},
		{
			name: "counterpart found",
			edit: func(_ *Records, _ *Code, items map[Item]string) { items["key naming.words"] = "up.go" },
			want: []string{"not-found.words has a counterpart in the module: remove it"},
		},
		{
			name: "rule that upstream does not have",
			edit: func(_ *Records, _ *Code, items map[Item]string) { delete(items, "rule layout") },
			want: []string{"golyze's layout stands for nothing that was found in example.com/up"},
		},
		{
			name: "only rule under a name of golyze",
			edit: func(_ *Records, c *Code, items map[Item]string) {
				l := c.Linters["alpha"]
				l.Rules = l.Rules[:1]
				c.Linters["alpha"] = l
				delete(items, "rule naming")
				delete(items, "rule layout")
			},
		},
		{
			name: "record of another module",
			edit: func(r *Records, _ *Code, _ map[Item]string) {
				r.Options["example.com/gone"] = Options{Unreviewed: []Item{"flag x"}}
			},
			want: []string{"no linter in internal/upstream/linters.yaml names the module example.com/gone: remove it"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, i := recorded(), code(), items()
			tt.edit(r, &c, i)
			want(t, r.CheckOptions(c, map[string]map[Item]string{m: i}), tt.want...)
		})
	}

	r := recorded()
	r.MaxUnreviewed = 1
	want(t, r.CheckUnreviewed())
	r.MaxUnreviewed = 0
	want(t, r.CheckUnreviewed(), "has 1 items under unreviewed, and 0 are allowed")
	r.MaxUnreviewed = 2
	want(t, r.CheckUnreviewed(), "lower max-unreviewed there from 2 to 1")

	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"tools/gen.go": "package tools\n"})
	sources := map[string]Source{m: {Dir: dir}}
	want(t, r.CheckScopes(sources))
	r.Options[m] = Options{Within: []string{"moved"}, LeaveOut: map[string]string{"tools/": "Generates code."}}
	want(t, r.CheckScopes(sources), "the module has no moved", "the module has no tools/")
}

func TestOptionModules(t *testing.T) {
	repo := t.TempDir()
	writeFiles(t, repo, map[string]string{"go.mod": "module example.com/golyze\n\nrequire example.com/imported v1.1.0\n"})
	r := &Records{
		Linters: map[string]Linter{"alpha": {Modules: []string{"example.com/imported", "example.com/copied"}}},
		Copies: map[string]Copy{
			"part":  {Module: Module{Module: "example.com/imported", Version: "v1.0.0"}},
			"older": {Module: Module{Module: "example.com/copied", Version: "v1.9.0"}},
			"newer": {Module: Module{Module: "example.com/copied", Version: "v1.10.0"}},
		},
	}
	got, err := r.OptionModules(repo)
	want := []Module{{"example.com/copied", "v1.10.0"}, {"example.com/imported", "v1.1.0"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
	delete(r.Copies, "older")
	delete(r.Copies, "newer")
	if _, err := r.OptionModules(repo); err == nil || !strings.Contains(err.Error(), "has no copy of: example.com/copied") {
		t.Errorf("got the error %v for a module without a version", err)
	}
}
