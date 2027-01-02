package baseline

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/golyze/golyze/internal/escape"
)

// UpdateCommand makes the record match the code.
func UpdateCommand() escape.Command { return escape.NewCommand("golyze", "baseline", "update") }

// Renamed is a declaration that is gone, whose recorded violations of a rule may be
// those of another one now.
type Renamed struct {
	// Module is the directory of the module that both are in.
	Module   string
	Old, New Entry
}

// RecordsWhenSame says how to record some findings when the command by itself would compare
// with another commit than the run, and could record or refuse others.
func RecordsWhenSame(them string) string {
	return UpdateCommand().Raw() + " records " + them + " when it compares with the same commit as this run"
}

// Hint is the line about it, with the command that takes the violations along, or "".
func (g Renamed) Hint(command escape.Command) string {
	if g.Old.Older() {
		return "the record has " + g.Old.Decl + " without its file, as an older golyze wrote it. " + orWhenSame("Run: ", command, "it with its file")
	}
	from, decl := g.Old.Dir, g.Old.Decl
	if g.Old.File != "" {
		from = path.Join(from, g.Old.File)
	} else if from == "." {
		from = "the package at the module root"
	}
	return decl + " is gone from " + from + ". If you renamed or moved it, " + orWhenSame("run: ", command, "it under the new name")
}

func orWhenSame(run string, command escape.Command, it string) string {
	if command.IsZero() {
		return RecordsWhenSame(it)
	}
	return run + command.Raw()
}

// plain reports whether a directory or declaration is without what a sentence or a command is
// made of. golyze prints both without quotes, and those of a record can be
// anything, such as "F is gone. Run: ...".
func plain(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		// Some letters are drawn as a space, and those are ignorable.
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_./()*@~+-", r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
	})
}

// plain reports whether golyze can print all of an entry without quotes.
func (e Entry) plain() bool { return plain(e.Dir) && plain(e.Decl) && plain(e.File) }

// Renamed finds, for the entries that are above the record, those of the same rule
// whose declaration is gone from the module, or that name no file. Each is there once,
// for the entry of the same declaration in another file, or else for the one with the
// most similar number and name. found has the numbers of the code that the run
// linted. absent reports whether the file of an entry is only left out of the working
// tree.
func (r *Record) Renamed(above, found Counts, absent func(Entry) bool) []Renamed {
	if escape.Needed(r.root) {
		return nil // it can be part of the command
	}
	wanted := map[string][]Entry{}
	var out []Renamed
	for _, e := range sorted(above) {
		if r.Violations[e] > 0 || !e.plain() { // a recorded one was there before
			continue
		}
		if old := e.Anywhere(); old != e && r.Violations[old] > 0 {
			out = append(out, Renamed{r.root, old, e})
			continue
		}
		wanted[e.Rule] = append(wanted[e.Rule], e)
	}
	if len(wanted) == 0 {
		return out
	}
	type cost struct {
		Renamed
		other, far, number, name int
	}
	sources := map[string]*Source{}
	var costs []cost
	for _, old := range sorted(r.Violations) {
		if len(wanted[old.Rule]) == 0 || found[old] > 0 || !old.plain() || old.Older() {
			continue
		}
		if sources[old.Dir] == nil {
			sources[old.Dir] = ReadSource(r.root, old.Dir)
		}
		if sources[old.Dir].Has(old) || absent(old) {
			continue
		}
		for _, e := range wanted[old.Rule] {
			off, far, other := above[e]-r.Violations[old], 0, 1
			if old.Anywhere() == e.Anywhere() {
				other = 0 // only its file is another one
			}
			if old.Dir != e.Dir || old.Test != e.Test {
				far = 1
			}
			costs = append(costs, cost{Renamed{r.root, old, e}, other, far, max(off, -off), -alike(old.Decl, e.Decl)})
		}
	}
	slices.SortStableFunc(costs, func(a, b cost) int {
		return cmp.Or(cmp.Compare(a.other, b.other), cmp.Compare(a.number, b.number), cmp.Compare(a.name, b.name), cmp.Compare(a.far, b.far))
	})
	used := map[Entry]bool{}
	for _, c := range costs {
		if !used[c.Old] && !used[c.New] {
			used[c.Old], used[c.New] = true, true
			out = append(out, c.Renamed)
		}
	}
	slices.SortFunc(out, func(a, b Renamed) int { return compare(a.New, b.New) })
	return out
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

func sorted(c Counts) []Entry { return slices.SortedFunc(maps.Keys(c), compare) }

// Fewer has the violations that a record has more than the code, by entry. The keys
// are Entry.String, since a run without a change reads this from a file.
type Fewer map[string]int
