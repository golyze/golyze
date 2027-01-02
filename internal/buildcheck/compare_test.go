package main

import "testing"

func TestClassify(t *testing.T) {
	says := func(text string, at ...place) said {
		var s said
		s.add(text, at...)
		return s
	}
	goSays := says("lib.go:3:9: undefined: x", place{"/m/lib/lib.go", 3})
	for name, tc := range map[string]struct {
		g    said
		z    golyzeSaid
		want string
	}{
		"both pass":                {said{}, golyzeSaid{}, ""},
		"both reject":              {goSays, golyzeSaid{said: goSays}, ""},
		"at the import":            {goSays, golyzeSaid{said: says("a.go:3: could not import m/lib (type error in m/lib: lib.go:3:9: undefined: x)", place{"/m/a.go", 3})}, ""},
		"another line":             {goSays, golyzeSaid{said: says("lib.go:4: undefined: x", place{"/m/lib/lib.go", 4})}, "elsewhere"},
		"go names no place":        {says("no module"), golyzeSaid{said: goSays}, ""},
		"golyze passes":            {goSays, golyzeSaid{}, "passes"},
		"golyze refuses":           {said{}, golyzeSaid{said: goSays}, "refuses"},
		"golyze gives up":          {said{}, golyzeSaid{said: goSays, unfinished: true}, "fails"},
		"both give up":             {goSays, golyzeSaid{said: says("go list: no module"), unfinished: true}, ""},
		"golyze crashes as go may": {goSays, golyzeSaid{said: says("panic: x"), crashed: true}, "crashes"},
		"golyze hangs":             {said{}, golyzeSaid{said: says("x"), hung: true}, "hangs"},
	} {
		got := ""
		for _, d := range classify(name, &tc.g, &tc.z) {
			got = d.class.key()
		}
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
