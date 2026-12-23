package baseline

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Move takes the allowance of a declaration that is gone to another one.
type Move struct {
	// Module is the directory of the module that both are in.
	Module   string
	Old, New Entry
}

// Command is what a shell runs for the move, in the directory of the module.
func (m Move) Command() string {
	return "golyze baseline move " + ShellQuote(m.Old.String()) + " " + ShellQuote(m.New.String())
}

// ShellQuote quotes an argument for a POSIX shell.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// plain reports whether a directory or declaration is without what a sentence or a command is
// made of. golyze prints both outside the quotes, and those of a record can be
// anything, such as "F is gone. Run: ...".
func plain(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		// Some letters are drawn as a space, and those are ignorable.
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_./()*@~+-", r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
	})
}

// Moves suggests, for the entries that are above the record, those of the same
// package and rule whose declaration is gone. Each is in one suggestion, for
// the entry with the most similar number and name.
func (r *Record) Moves(above map[Entry]int) []Move {
	type group struct {
		dir, rule string
		test      bool
	}
	if strings.ContainsFunc(r.root, unprintable) {
		return nil // it can be part of the command
	}
	of := func(e Entry) group { return group{e.Dir, e.Rule, e.Test} }
	wanted := map[group][]Entry{}
	for _, e := range slices.SortedFunc(maps.Keys(above), compare) {
		if !plain(e.Dir) || !plain(e.Decl) {
			continue
		}
		wanted[of(e)] = append(wanted[of(e)], e)
	}
	var out []Move
	sources := map[string]*Source{}
	var costs []moveCost
	for _, old := range slices.SortedFunc(maps.Keys(r.violations), compare) {
		if r.violations[old] < 1 || len(wanted[of(old)]) == 0 || !plain(old.Decl) {
			continue
		}
		if sources[old.Dir] == nil {
			sources[old.Dir] = ReadSource(r.dirOf(old))
		}
		if sources[old.Dir].Has(old) {
			continue
		}
		for _, e := range wanted[of(old)] {
			if r.Fits(r.moving(old, e)) != nil {
				continue
			}
			costs = append(costs, moveCost{Move{r.root, old, e}, max(above[e]-r.violations[old], r.violations[old]-above[e]), -alike(old.Decl, e.Decl)})
		}
	}
	slices.SortStableFunc(costs, func(a, b moveCost) int {
		return cmp.Or(cmp.Compare(a.number, b.number), cmp.Compare(a.name, b.name))
	})
	used := map[Entry]bool{}
	for _, c := range costs {
		if !used[c.Old] && !used[c.New] {
			used[c.Old], used[c.New] = true, true
			out = append(out, c.Move)
		}
	}
	slices.SortFunc(out, func(a, b Move) int { return compare(a.Old, b.Old) })
	return out
}

type moveCost struct {
	Move
	number, name int
}

// alike is the length of what two names start and end with in common.
func alike(a, b string) int {
	n := 0
	for n < min(len(a), len(b)) && a[n] == b[n] {
		n++
	}
	a, b = a[n:], b[n:]
	for i := 1; i <= min(len(a), len(b)) && a[len(a)-i] == b[len(b)-i]; i++ {
		n++
	}
	return n
}

func (r *Record) dirOf(e Entry) string { return filepath.Join(r.root, filepath.FromSlash(e.Dir)) }

// Move adds an approval file that takes the whole allowance of one entry to
// another, and returns the file and the number. The old declaration must be
// gone, or the total could grow by what is then recorded for it again.
func (r *Record) Move(from, to Entry) (string, int, error) {
	n := r.Allowed(from)
	switch {
	case from == to:
		return "", 0, errors.New("both entries are the same")
	case from.Rule != to.Rule:
		return "", 0, fmt.Errorf("the entries have different rules, %s and %s, and a move keeps the rule", from.Rule, to.Rule)
	case n < 1:
		return "", 0, fmt.Errorf("the baseline has nothing for %q", from)
	}
	if err := r.Fits(r.moving(from, to)); err != nil {
		return "", 0, err
	}
	if s := ReadSource(r.dirOf(from)); s.Has(from) {
		for _, f := range s.Files {
			if f.Broken && !slices.ContainsFunc(s.Files, func(f SourceFile) bool { return f.Has(from) }) {
				return "", 0, fmt.Errorf("%s does not parse, so it can still have %s", escape(f.Path), from.Decl)
			}
		}
		return "", 0, fmt.Errorf("%s is still in %s, and only the number of a declaration that is gone can be moved", from.Decl, place(from))
	}
	if !ReadSource(r.dirOf(to)).Has(to) {
		return "", 0, fmt.Errorf("there is no %s in %s", to.Decl, place(to))
	}
	path, err := create(r.root, format("Moved with `golyze baseline move`; the total stays the same.\n# <package directory>:<declaration>:<rule>: how many more or fewer", r.moving(from, to)))
	return path, n, err
}

// moving is what a move changes.
func (r *Record) moving(from, to Entry) map[Entry]int {
	return map[Entry]int{from: -r.Allowed(from), to: r.Allowed(from)}
}

// place names the package of an entry.
func place(e Entry) string {
	if e.Test {
		return "the external test package in " + e.Dir
	}
	return e.Dir
}
