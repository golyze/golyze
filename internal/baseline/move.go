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

	"github.com/golyze/golyze/internal/escape"
)

// Move takes the allowance of a declaration that is gone to another one, that
// of one rule or, when the entries have none, of every rule.
type Move struct {
	// Module is the directory of the module that both are in.
	Module   string
	Old, New Entry
}

// Command is what a shell runs for the move, in the directory of the module.
func (m Move) Command() string {
	return "golyze baseline move " + ShellQuote(m.Old.String()) + " " + ShellQuote(m.New.String())
}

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
// the entry with the most similar number and name. When they take every entry of
// a declaration to the same one, they are one suggestion.
func (r *Record) Moves(above Counts) []Move {
	type group struct {
		dir, rule string
		test      bool
	}
	if escape.Needed(r.root) {
		return nil // it can be part of the command
	}
	of := func(e Entry) group { return group{e.Dir, e.Rule, e.Test} }
	wanted := map[group][]Entry{}
	for _, e := range entriesOf(above) {
		if !plain(e.Dir) || !plain(e.Decl) {
			continue
		}
		wanted[of(e)] = append(wanted[of(e)], e)
	}
	if len(wanted) == 0 {
		return nil
	}
	var out []Move
	sources := map[string]*Source{}
	var costs []moveCost
	for _, old := range entriesOf(r.Counts) {
		if !r.movable(old) || len(wanted[of(old)]) == 0 || !plain(old.Decl) {
			continue
		}
		if sources[old.Dir] == nil {
			sources[old.Dir] = ReadSource(r.dirOf(old))
		}
		if sources[old.Dir].Has(old) {
			continue
		}
		for _, e := range wanted[of(old)] {
			// The entry must have what e lacks.
			helps := min(above.Violations[e], r.Violations[old]) > 0 || min(above.Suppressions[e], r.Suppressions[old]) > 0
			if !helps || forFile(old) != forFile(e) || r.Fits(r.moving(e, old)) != nil {
				continue
			}
			off := func(a, b int) int { return max(a-b, b-a) }
			number := off(above.Violations[e], r.Violations[old]) + off(above.Suppressions[e], r.Suppressions[old])
			costs = append(costs, moveCost{Move{r.root, old, e}, number, -alike(old.Decl, e.Decl)})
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
	return r.together(out)
}

// together makes one move of a declaration out of the moves of its rules. moves
// are sorted by their old entry. It needs a move for every entry that the record
// has for the declaration, all to the same one: a move of the declaration would
// also take a rule whose findings may be where this run does not show them.
func (r *Record) together(moves []Move) []Move {
	var out []Move
	for len(moves) > 0 {
		old, to := declarationOf(moves[0].Old), declarationOf(moves[0].New)
		n, agree := 1, true
		for ; n < len(moves) && declarationOf(moves[n].Old) == old; n++ {
			agree = agree && declarationOf(moves[n].New) == to
		}
		if agree && n > 1 && n == len(r.entriesAt(old)) {
			out = append(out, Move{r.root, old, to})
		} else {
			out = append(out, moves[:n]...)
		}
		moves = moves[n:]
	}
	return out
}

func declarationOf(e Entry) Entry {
	e.Rule = ""
	return e
}

// entriesAt returns what a move of from takes: from itself, or when it has no
// rule, the entries of its declaration that the record allows anything for.
func (r *Record) entriesAt(from Entry) []Entry {
	if from.Rule != "" {
		if r.movable(from) {
			return []Entry{from}
		}
		return nil
	}
	return slices.DeleteFunc(entriesOf(r.Counts), func(e Entry) bool { return declarationOf(e) != from || !r.movable(e) })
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
// another, or of every entry of a declaration when neither has a rule, and
// returns the file and the number. The old declaration must be gone, or the
// total could grow by what is then recorded for it again.
func (r *Record) Move(from, to Entry) (string, Total, error) {
	switch {
	case from == to:
		return "", Total{}, errors.New("both entries are the same")
	case (from.Rule == "") != (to.Rule == ""):
		return "", Total{}, errors.New("only one of the entries has a rule: give both with one to move that rule, or both without to move every rule")
	case from.Rule != to.Rule:
		return "", Total{}, fmt.Errorf("the entries have different rules, %s and %s, and a move keeps the rule", from.Rule, to.Rule)
	}
	entries := r.entriesAt(from)
	switch {
	case len(entries) == 0:
		return "", Total{}, fmt.Errorf("the baseline has nothing for %q", from)
	case forFile(from) != forFile(to):
		return "", Total{}, fmt.Errorf("only one of %s and %s is about the //golyze:ignore-file comments of a file, and a move cannot make a suppression cover more", from.Decl, to.Decl)
	}
	moving := r.moving(to, entries...)
	if err := r.Fits(moving); err != nil {
		return "", Total{}, err
	}
	if s := ReadSource(r.dirOf(from)); s.Has(from) {
		for _, f := range s.Files {
			if f.Broken && !slices.ContainsFunc(s.Files, func(f SourceFile) bool { return f.Has(from) }) {
				return "", Total{}, fmt.Errorf("%s does not parse, so it can still have %s", escape.Text(f.Path), from.Decl)
			}
		}
		return "", Total{}, fmt.Errorf("%s is still in %s, and only the number of a declaration that is gone can be moved", from.Decl, place(from))
	}
	if !ReadSource(r.dirOf(to)).Has(to) {
		return "", Total{}, fmt.Errorf("there is no %s in %s", to.Decl, place(to))
	}
	path, err := create(r.root, format("Moved with `golyze baseline move`; the total stays the same.\n# <package directory>:<declaration>:<rule>: how many more or fewer", moving))
	var n Total
	for _, e := range entries {
		n.Violations += max(r.Violations[e], 0)
		n.Suppressions += max(r.Suppressions[e], 0)
	}
	return path, n, err
}

// movable reports whether the record allows anything for an entry.
func (r *Record) movable(e Entry) bool { return r.Violations[e] > 0 || r.Suppressions[e] > 0 }

// moving is what a move of the entries to the declaration of to changes. Each
// keeps its rule.
func (r *Record) moving(to Entry, from ...Entry) Counts {
	move := func(allowed map[Entry]int) map[Entry]int {
		out := map[Entry]int{}
		for _, f := range from {
			if n := allowed[f]; n > 0 {
				target := to
				target.Rule = f.Rule
				out[f], out[target] = out[f]-n, out[target]+n
			}
		}
		return out
	}
	return Counts{move(r.Violations), move(r.Suppressions)}
}

// entriesOf returns the entries that have a number of either kind.
func entriesOf(c Counts) []Entry {
	all := maps.Clone(c.Violations)
	if all == nil {
		all = map[Entry]int{}
	}
	maps.Copy(all, c.Suppressions)
	return slices.SortedFunc(maps.Keys(all), compare)
}

// place names the package of an entry.
func place(e Entry) string {
	if e.Test {
		return "the external test package in " + e.Dir
	}
	return e.Dir
}
