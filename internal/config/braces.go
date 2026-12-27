package config

import (
	"errors"
	"fmt"
	"strings"
)

// maxExpanded is how many globs one with braces can stand for. Each is matched
// against every file, and their number doubles with each {a,b}.
const maxExpanded = 100

// expand returns the globs that one with {a,b} stands for, in the order of bash.
//
// The result is globs and not a part of the regular expression, so that what holds
// for a whole glob also holds for each alternative: ../ in front, the name of a
// directory at the end, and TestFiles. A mistake is an error where bash takes the
// brace for a part of a name, since such a glob would match no file in silence.
func expand(glob string) ([]string, error) {
	at := strings.IndexAny(glob, "{}")
	if at < 0 {
		return []string{glob}, nil
	}
	if glob[at] == '}' {
		return nil, errors.New("has a } without a {; ? stands for a brace in a name")
	}
	alternatives, rest, ok := splitBraces(glob[at+1:])
	switch {
	case !ok:
		return nil, errors.New("has a { without a }; ? stands for a brace in a name")
	case len(alternatives) == 1:
		return nil, errors.New("has braces without a comma: write {a,b}, or ? for a brace in a name")
	}
	tails, err := expand(rest)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range alternatives {
		if strings.TrimSpace(a) != a {
			return nil, errors.New("has a space beside a comma or a brace, which would be a part of the name")
		}
		heads, err := expand(a)
		if err != nil {
			return nil, err
		}
		if len(out)+len(heads)*len(tails) > maxExpanded {
			return nil, fmt.Errorf("stands for more than %d globs", maxExpanded)
		}
		for _, head := range heads {
			for _, tail := range tails {
				out = append(out, glob[:at]+head+tail)
			}
		}
	}
	return out, nil
}

// splitBraces splits what follows a { at its commas, up to the } that closes it.
func splitBraces(s string) (alternatives []string, rest string, ok bool) {
	depth, from := 0, 0
	for i := range len(s) {
		switch {
		case s[i] == '{':
			depth++
		case s[i] == '}' && depth > 0:
			depth--
		case s[i] == '}':
			return append(alternatives, s[from:i]), s[i+1:], true
		case s[i] == ',' && depth == 0:
			alternatives, from = append(alternatives, s[from:i]), i+1
		}
	}
	return nil, "", false
}
