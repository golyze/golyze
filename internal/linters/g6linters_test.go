package linters

import "testing"

func TestGoModVersion(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"module m\n\ngo 1.21\n", "1.21"},
		{"module m\n\ngo 1.21\n\ntoolchain go1.24.1\n", "1.24.1"},
		{"module m\n", "1.22"},
	} {
		if got := g6GoModVersion([]byte(c.src)); got != c.want {
			t.Errorf("%q: got %q, want %q", c.src, got, c.want)
		}
	}
}

func TestG6Options(t *testing.T) {
	cfg := func(l *Linter, name string, o map[string]any) error {
		return l.Configure(map[string]map[string]any{name: o})
	}
	t.Run("usetesting defaults and override", func(t *testing.T) {
		l := usetestingLinter()
		a := l.Checks[0].Analyzer
		if a.Flags.Lookup("ossetenv").Value.String() != "true" || a.Flags.Lookup("ostempdir").Value.String() != "false" {
			t.Fatal("defaults differ from golangci-lint's")
		}
		if err := cfg(l, "testing-helper", map[string]any{"os-temp-dir": true}); err != nil {
			t.Fatal(err)
		}
		if a.Flags.Lookup("ostempdir").Value.String() != "true" {
			t.Fatal("option not applied")
		}
		if cfg(l, "testing-helper", map[string]any{"nope": true}) == nil || cfg(l, "testing-helper", map[string]any{"os-chdir": 1}) == nil {
			t.Fatal("want errors for an unknown key and a wrong type")
		}
	})
	t.Run("predeclared mode", func(t *testing.T) {
		l := predeclaredLinter()
		a := l.Checks[0].Analyzer
		if err := cfg(l, "shadows-predeclared", map[string]any{"mode": []any{"declare", "shadow"}, "ignore": []any{"new", "len"}}); err != nil {
			t.Fatal(err)
		}
		if got := a.Flags.Lookup("mode").Value.String(); got != "ds" {
			t.Errorf("mode %q", got)
		}
		if got := a.Flags.Lookup("ignore").Value.String(); got != "new,len" {
			t.Errorf("ignore %q", got)
		}
		if cfg(l, "shadows-predeclared", map[string]any{"mode": []any{"bogus"}}) == nil {
			t.Fatal("want an error for an unknown mode")
		}
	})
	t.Run("forbidigo patterns", func(t *testing.T) {
		l := forbidigoLinter()
		err := cfg(l, "forbidden-identifier", map[string]any{"forbid": []any{
			"^fmt\\.Print$",
			map[string]any{"pattern": "^os\\.Exit$", "pkg": "^os$", "msg": "no exit"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if cfg(l, "forbidden-identifier", map[string]any{"forbid": []any{map[string]any{"bogus": "x"}}}) == nil {
			t.Fatal("want an error for an unknown pattern key")
		}
	})
	t.Run("check names", func(t *testing.T) {
		for _, l := range []*Linter{modernizeLinter(), mndLinter()} {
			for _, c := range l.Checks {
				if c.Name == "" || !c.Default {
					t.Errorf("%s: bad check %+v", l.Name, c)
				}
			}
		}
	})
}
