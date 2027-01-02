package config

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

// spelledOut returns the globs that one with braces stands for.
func spelledOut(glob string) []string {
	open := strings.IndexByte(glob, '{')
	if open < 0 {
		return []string{glob}
	}
	var cases []string
	depth, from := 0, open+1
	for i := open; i < len(glob); i++ {
		if glob[i] == '{' {
			depth++
		}
		if depth == 1 && (glob[i] == ',' || glob[i] == '}') {
			cases, from = append(cases, glob[from:i]), i+1
		}
		if glob[i] == '}' {
			if depth--; depth == 0 {
				break
			}
		}
	}
	var out []string
	for _, c := range cases {
		out = append(out, spelledOut(glob[:open]+c+glob[from:])...)
	}
	return out
}

// globMatches is what docs/configuration.md says of globs, name by name and without a
// regular expression.
func globMatches(glob, file string) bool {
	if glob == "" {
		return false
	}
	var parts []string
	for p := range strings.SplitSeq(glob, "/") {
		switch {
		case p == "" || p == ".":
		case p == ".." && len(parts) > 0 && parts[len(parts)-1] != "..":
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, p)
		}
	}
	names := strings.Split(file, "/")
	if len(parts) == 0 {
		return true
	}
	last := parts[len(parts)-1]
	if strings.HasSuffix(glob, "/") && last != "**" {
		return partsMatch(append(parts, "**"), names)
	}
	return partsMatch(parts, names) || !strings.ContainsAny(last, "*?") && partsMatch(append(parts, "**"), names)
}

func partsMatch(parts, names []string) bool {
	switch {
	case len(parts) == 0:
		return len(names) == 0
	case len(names) == 0:
		return false
	case parts[0] == "**" && len(parts) == 1:
		return true
	case parts[0] == "**":
		return partsMatch(parts[1:], names) || partsMatch(parts, names[1:])
	}
	// A ** that is a part of a name goes on over slashes.
	for i := range names {
		if nameMatches([]rune(parts[0]), []rune(strings.Join(names[:i+1], "/"))) && partsMatch(parts[1:], names[i+1:]) {
			return true
		}
	}
	return false
}

func nameMatches(part, name []rune) bool {
	switch {
	case len(part) == 0:
		return len(name) == 0
	case part[0] != '*':
		return len(name) > 0 && (part[0] == name[0] || part[0] == '?' && name[0] != '/') && nameMatches(part[1:], name[1:])
	}
	across := len(part) > 1 && part[1] == '*'
	rest := part[1:]
	if across {
		rest = part[2:]
	}
	for i := range len(name) + 1 {
		if nameMatches(rest, name[i:]) {
			return true
		}
		if i < len(name) && name[i] == '/' && !across {
			break
		}
	}
	return false
}

// What is above ** is not said.
var dirsAboveStars = regexp.MustCompile(`\*\*[^/]*[/.]*/\.\.`)

// FuzzGlob compares the regular expression of a glob with globMatches.
func FuzzGlob(f *testing.F) {
	for seed := range uint64(3000) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 3))
		some := func(from string, most int) string {
			var b strings.Builder
			pieces := strings.Split(from, " ")
			for range 1 + r.IntN(most) {
				b.WriteString(pieces[r.IntN(len(pieces))])
			}
			return b.String()
		}
		glob := some("a b é . .. / / ** * ? {a,b} {,/a} {*,b/{a,é}} a/ **/ /** ./ ../", 6)
		globs, err := CompileGlobs([]string{glob})
		if err != nil {
			return
		}
		for range 12 {
			var names []string
			for range 1 + r.IntN(4) {
				names = append(names, some("a b é .x", 2))
			}
			file := strings.Join(names, "/")
			want := false
			for _, g := range spelledOut(glob) {
				if dirsAboveStars.MatchString(g) {
					return
				}
				want = want || globMatches(g, file)
			}
			if got := matchAny(globs, relPath{path: file}); got != want {
				t.Errorf("%q matches %q: %v, want %v", glob, file, got, want)
			}
		}
	})
}
