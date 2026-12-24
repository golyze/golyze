package baseline

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/gone"
)

// Renames has the new ID of each rule that was renamed, by the old one. A record
// is read as if it had always had the new one, so that what another branch adds
// under the old ID counts too.
//
// A key can name one configuration, as ScopedID writes it, since those of a module
// can have several rules with the old ID. One whose rule is another keeps the ID.
type Renames map[string]string

// unclear returns an error when a configuration that the rename did not know has
// something under the old ID: another branch can have added it, with the renamed
// rule or one of its own. What golyze would guess from the configuration as it is
// now, a later change of it could turn into room for another rule. So a key in the
// record has to tell.
func (r *Record) unclear(paths []string, contents []content) error {
	moved := r.renames.moved()
	for _, id := range slices.Sorted(maps.Keys(moved)) {
		if !isLocal(id) {
			continue // a built-in rule is the same one everywhere
		}
		for _, file := range r.holders(id) {
			if _, ok := r.renames[ScopedID(file, id)]; ok {
				continue
			}
			in := slices.IndexFunc(contents, func(c content) bool { return c.renames.moved()[id] != "" })
			key := strconv.Quote(ScopedID(file, id))
			return fmt.Errorf("%s was renamed to %s without %s, which has something in the baseline under the old ID, and golyze cannot tell which rule that is for: ask the user, and under `renames` in %s, add %s: %q if it is for the renamed one, or %s: %q if it is for one that %s had itself", id, moved[id], r.path(file), paths[in], key, moved[id], key, id, file)
		}
		if err := r.overruled(id, paths, contents); err != nil {
			return err
		}
	}
	return nil
}

// overruled returns an error when a configuration that is gone still renames an ID
// for a directory where the next one above, which applies now, says something else.
func (r *Record) overruled(id string, paths []string, contents []content) error {
	for _, e := range entriesOf(r.Counts) {
		if e.Rule != id {
			continue
		}
		applies := r.configOf(e.Dir)
		if applies == "" {
			continue
		}
		near, above := r.renames.above(e.Dir), r.renames.above(path.Dir(applies))
		for now := id; ; {
			key := r.renames.keyOf(near, now)
			to := cmp.Or(r.renames[key], now)
			if to == now {
				break // golyze run reports what stays under an old ID
			}
			if says := cmp.Or(r.renames[r.renames.keyOf(above, now)], now); says != to {
				gone, _ := scope(key)
				in := slices.IndexFunc(contents, func(c content) bool { return c.renames[key] != "" })
				return fmt.Errorf("%s is gone, and %s under `renames` in %s says that its %s is %s now, but in %s, which applies in %s now, it is %s: put the file back and run golyze baseline compact before you delete it, or ask the user which rule the baseline of %s is for, and correct the key", r.path(gone), strconv.Quote(key), paths[in], now, to, applies, e.Dir, says, e.Dir)
			}
			now = to
		}
	}
	return nil
}

// holders returns, sorted, the golyze.yaml files that the record has something for
// under an ID. Those of entries count whatever they name: one that no longer names
// the ID can have had the rule.
func (r *Record) holders(id string) []string {
	files := map[string]bool{}
	for file, all := range r.summaries {
		if slices.ContainsFunc(all, func(s config.Summary) bool { _, ok := rulesOf(s)[id]; return ok }) {
			files[file] = true
		}
	}
	for entry := range r.accepted {
		file, key, _ := strings.Cut(entry, ":")
		if rule, _, _ := strings.Cut(key, " "); rule == id {
			files[file] = true
		}
	}
	for _, e := range entriesOf(r.Counts) {
		if e.Rule != id {
			continue
		}
		if file := r.configOf(e.Dir); file != "" {
			files[file] = true
		}
	}
	for key := range r.rules {
		if k, ok := ParseRuleKey(key); !ok || localRule+k.Name != id {
			continue
		} else if file := cmp.Or(k.File, config.FileName); k.File != "" || config.Exists(r.path(file)) {
			files[file] = true
		}
	}
	return slices.Sorted(maps.Keys(files))
}

// moved returns the new ID of each rule that has another one now, by the old one.
func (rs Renames) moved() map[string]string {
	out := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(rs)) {
		if _, id := scope(key); rs[key] != id && out[id] == "" {
			out[id] = rs[key]
		}
	}
	return out
}

func (r *Record) path(file string) string { return filepath.Join(r.root, filepath.FromSlash(file)) }

// configOf returns the golyze.yaml of a package directory, or "" when there is none
// in the repository. Like that of a run it can be above the module, where above
// looks only as far as a key does.
func (r *Record) configOf(dir string) string {
	root, err := filepath.Abs(r.root)
	if err != nil {
		return ""
	}
	for at := filepath.Join(root, filepath.FromSlash(dir)); ; at = filepath.Dir(at) {
		if path := filepath.Join(at, config.FileName); config.Exists(path) {
			file, err := filepath.Rel(root, path)
			if err != nil {
				return ""
			}
			return filepath.ToSlash(file)
		}
		if config.Exists(filepath.Join(at, ".git")) || filepath.Dir(at) == at {
			return ""
		}
	}
}

// ScopedID is the key of the rule that a configuration, by its path from the
// module's root, has under an ID.
func ScopedID(file, id string) string { return file + ":" + id }

// scope takes a key of Renames apart. Without a configuration, file is "".
func scope(key string) (file, id string) {
	if file, id, ok := strings.Cut(key, ":"); ok {
		return file, id
	}
	return "", key
}

func isRuleID(id string) bool {
	linter, check, _ := strings.Cut(id, "/")
	return linter != "" && check != "" && !escape.Needed(id) && !strings.ContainsAny(id, " :")
}

// isLocal reports whether an ID is that of a repository's own rule.
func isLocal(id string) bool { return strings.HasPrefix(id, localRule) }

// readRenames checks what an approval file has under `renames`.
func readRenames(doc Renames) error {
	for _, key := range slices.Sorted(maps.Keys(doc)) {
		file, id := scope(key)
		scoped := strings.Contains(key, ":")
		if !isRuleID(id) || scoped && !IsConfigName(file) {
			return fmt.Errorf("%q is no rule ID to rename", key)
		}
		// Between the two kinds, the record of a built-in rule would be that of
		// anything a repository calls so.
		if to := doc[key]; !isRuleID(to) || to == id && !scoped || isLocal(to) != isLocal(id) {
			return fmt.Errorf("%q cannot be renamed to %q", key, to)
		} else if !isLocal(id) && (scoped || !gone.Became(id, to)) {
			// What the baseline allows for one rule would be allowed for another.
			return fmt.Errorf("%q cannot be renamed to %q: golyze has no such change of its own rules, which this version knows of", key, to)
		}
	}
	return nil
}

// Gone returns the new ID of each built-in rule that the record has under an old
// one, and "" for a rule that was removed.
func (r *Record) Gone() map[string]string { return r.gone }

// findGone looks for them. The configurations are read with the new IDs without an
// approval file: golyze/weakened-config passes over a rule that golyze does not have,
// and somebody could turn off the renamed one before `golyze migrate` ran.
func (r *Record) findGone() {
	r.gone = map[string]string{}
	add := func(id string) {
		if f, ok := gone.Rule(id); ok {
			r.gone[id] = f.Now
		}
	}
	// A record can have tens of thousands of entries, of few rules.
	rules := map[string]bool{}
	for _, s := range r.sections() {
		for e := range s.of {
			rules[e.Rule] = true
		}
	}
	for id := range rules {
		add(id)
	}
	for _, all := range r.summaries {
		for _, s := range all {
			for id := range rulesOf(s) {
				add(id)
			}
		}
	}
	for entry := range r.accepted {
		_, key, _ := strings.Cut(entry, ":")
		id, _, _ := strings.Cut(key, " ")
		add(id)
	}
	r.renameConfigurations(r.Upgrades())
}

// Upgrades returns the renames that `golyze migrate` would write. Read with them alone,
// an entry that the record has under both IDs counts twice.
func (r *Record) Upgrades() Renames {
	out := Renames{}
	for id, now := range r.gone {
		if now != "" {
			out[id] = now
		}
	}
	return out
}

// Upgrade reads the numbers from before a change with the new IDs too. What counts
// twice is taken off when the record after the change does that, for the rule as a
// whole. Otherwise a file with renames alone, written by hand, would be room that the
// change allows, and so would `golyze baseline move` of one of the two numbers.
//
// What the change leaves under an old ID stays out, since a run does not count it for
// the new one either, unless inComments tells that a comment had the ID before the
// change: then the change can have taken the approval from the comment. A number below
// zero there stays out too: with it, less would seem to have been approved, and a
// comment that the change adds could pass for one from before.
func (r *Record) Upgrade(after *Record, inComments func(id string) bool) {
	rs := r.Upgrades()
	for i, s := range r.sections() {
		for e, n := range s.of {
			if rs.For(e.Dir, e.Rule) == e.Rule {
				continue
			}
			if after != nil && !inComments(e.Rule) {
				n -= max(after.sections()[i].of[e], 0)
			}
			s.of[e] = max(n, 0)
		}
	}
	twice := r.twice(rs)
	r.Rename(rs)
	for i, s := range twice.sections() {
		if len(s.of) == 0 {
			continue
		}
		var now map[Entry]int
		if after != nil {
			now = after.sections()[i].of
		}
		// By rule, what the record after the change allows beyond that before it.
		of, more := r.sections()[i].of, map[string]int{}
		for e, n := range now {
			more[e.Rule] += n
		}
		for e, n := range of {
			more[e.Rule] -= n + s.of[e]
		}
		for e, n := range s.of {
			if more[e.Rule] <= 0 {
				of[e] = max(of[e]+n, min(of[e], now[e]))
			}
		}
	}
}

// twice returns what the renames would count two times, below zero: the numbers of
// entries that the record has under the new ID as well. Each is for the same code, so
// that together they would allow as much again.
func (r *Record) twice(rs Renames) Counts {
	out := Counts{map[Entry]int{}, map[Entry]int{}}
	for i, s := range r.sections() {
		old := map[Entry][]Entry{}
		for was, n := range s.of {
			if e := was; n > 0 {
				if e.Rule = rs.For(was.Dir, was.Rule); e != was {
					old[e] = append(old[e], was)
				}
			}
		}
		var folded map[Entry]int
		for e, all := range old {
			n := max(s.of[e], 0)
			if n == 0 && len(all) == 1 {
				continue
			}
			if folded == nil {
				folded = r.folded(i)
			}
			// When a compaction folded the rename in, an approval of another branch that
			// still has the old ID comes on top of the snapshots.
			if !slices.ContainsFunc(all, func(was Entry) bool { return folded[was] > 0 }) {
				n = max(n-folded[e], 0)
			}
			sum, most := n, n
			for _, was := range all {
				sum += s.of[was]
				most = max(most, s.of[was])
			}
			if sum > most {
				out.sections()[i].of[e] = most - sum
			}
		}
	}
	return out
}

// folded returns a section of the snapshots, without the approval files.
func (r *Record) folded(section int) map[Entry]int {
	out := map[Entry]int{}
	for _, f := range r.Files[:r.snapshots] {
		doc, err := parse(f.Data)
		if err != nil {
			continue // Load has read it
		}
		entries, _ := readEntries([]map[string]int{doc.Violations, doc.Suppressions}[section])
		for e, n := range entries {
			e.Rule = r.renames.For(e.Dir, e.Rule)
			out[e] += n
		}
	}
	return out
}

// add takes the renames of another file. The files have no order, so two that
// disagree, or that lead back to an ID, say nothing.
func (rs Renames) add(more Renames) error {
	for _, key := range slices.Sorted(maps.Keys(more)) {
		if to, ok := rs[key]; ok && to != more[key] {
			return fmt.Errorf("%q is renamed to both %q and %q: remove one of the two files in %s that say so", key, to, more[key], approvalsDir)
		}
		rs[key] = more[key]
	}
	next := map[string][]string{}
	for key, to := range rs {
		if _, id := scope(key); id != to {
			next[id] = append(next[id], to)
		}
	}
	for _, from := range slices.Sorted(maps.Keys(next)) {
		seen, todo := map[string]bool{}, slices.Clone(next[from])
		for len(todo) > 0 {
			id := todo[0]
			todo = todo[1:]
			if id == from {
				return fmt.Errorf("the files in %s rename %q to another ID and back, which has no order: remove one of them", approvalsDir, from)
			}
			if !seen[id] {
				seen[id] = true
				todo = append(todo, next[id]...)
			}
		}
	}
	return nil
}

// follow renames an ID as often as next has another one. add made sure that this
// ends.
func follow(id string, next func(id string) (string, bool)) string {
	for {
		to, ok := next(id)
		if !ok || to == id {
			return id
		}
		id = to
	}
}

// first returns what the first of these configurations that has a key for an ID
// renames it to, or else what every one does.
func (rs Renames) first(files []string, id string) (string, bool) {
	to, ok := rs[rs.keyOf(files, id)]
	return to, ok
}

// keyOf returns the key that first takes, or the ID alone.
func (rs Renames) keyOf(files []string, id string) string {
	for _, file := range files {
		if key := ScopedID(file, id); rs[key] != "" {
			return key
		}
	}
	return id
}

// In returns the ID that a rule of a configuration has now.
func (rs Renames) In(file, id string) string {
	return follow(id, func(id string) (string, bool) { return rs.first([]string{file}, id) })
}

// With returns both, or only the renames themselves when more contradicts them.
func (rs Renames) With(more Renames) Renames {
	out := maps.Clone(rs)
	if out.add(more) != nil {
		return rs
	}
	return out
}

// IDsOf returns the new ID of each renamed rule of a configuration, by the old one.
func (rs Renames) IDsOf(file string) map[string]string {
	out := map[string]string{}
	for key := range rs {
		if _, id := scope(key); rs.In(file, id) != id {
			out[id] = rs.In(file, id)
		}
	}
	return out
}

// For returns the ID that a rule has now in a package directory, where the
// nearest golyze.yaml decides.
func (rs Renames) For(dir, id string) string {
	if len(rs) == 0 {
		return id
	}
	files := rs.above(dir)
	return follow(id, func(id string) (string, bool) { return rs.first(files, id) })
}

// above returns the golyze.yaml files that can apply to a package directory, the
// nearest first.
func (rs Renames) above(dir string) []string {
	files := []string{}
	for at := dir; at != "."; at = path.Dir(at) {
		files = append(files, path.Join(at, config.FileName))
	}
	above := 0
	for key := range rs {
		file, _ := scope(key)
		above = max(above, strings.Count(file, "../"))
	}
	for n := range above + 1 {
		files = append(files, strings.Repeat("../", n)+config.FileName)
	}
	return files
}

// beside returns the ID that a rule in the directory of the record has now, which a
// configuration there says. The key without one can be for a rule of another place.
func (rs Renames) beside(id string) string { return follow(id, rs.told) }

// recorded is part for something new. Without a key beside the rule, the old ID
// would only be unclear afterwards.
func (rs Renames) recorded(key string) string {
	if k, ok := ParseRuleKey(key); ok && k.Name != "" && k.File == "" {
		if _, told := rs.told(key); !told {
			return cmp.Or(rs.moved()[key], key)
		}
	}
	return rs.part(key)
}

// told returns what the configurations beside a rule rename it to.
func (rs Renames) told(id string) (string, bool) {
	files := []string{config.FileName}
	for _, key := range slices.Sorted(maps.Keys(rs)) {
		if file, _ := scope(key); file != "" && !strings.Contains(file, "/") {
			files = append(files, file)
		}
	}
	for _, file := range files {
		if to, ok := rs[ScopedID(file, id)]; ok {
			return to, true
		}
	}
	return "", false
}

// entry returns an entry of a configuration, such as golyze.yaml:l/c in **, with
// the new ID.
func (rs Renames) entry(entry string) string {
	file, key, _ := strings.Cut(entry, ":")
	return configEntry(file, rs.weakening(file, key))
}

// weakening is entry for the key of a config.Weakening.
func (rs Renames) weakening(file, key string) string {
	id, where, some := strings.Cut(key, " ")
	if key == "" || strings.HasPrefix(key, ignoresPrefix) {
		return key
	}
	if id = rs.In(file, id); some {
		return id + " " + where
	}
	return id
}

// part returns the key of a RulePart with the new ID.
func (rs Renames) part(key string) string {
	k, ok := ParseRuleKey(key)
	switch {
	case !ok || k.Name == "":
		return key
	case k.File != "":
		return PremiseKey(k.File, rs.In(k.File, localRule+k.Name))
	}
	return rs.beside(key)
}

// Of returns a change with the new ID of its rule.
func (rs Renames) Of(c ConfigChange) ConfigChange {
	if len(rs) == 0 {
		return c
	}
	if c.Rule != "" {
		c.Rule, c.Key = rs.In(c.File, c.Rule), rs.weakening(c.File, c.Key)
		c.Entry = configEntry(c.File, c.Key)
	}
	c.whole = c.whole.Renamed(func(id string) string { return rs.In(c.File, id) })
	return c
}

// Renames returns those that no compaction has folded in yet.
func (r *Record) Renames() Renames { return r.renames }

// RenamesIn returns those of the approval files that want returns true for.
func (r *Record) RenamesIn(want func(path string) bool) (Renames, error) {
	out := Renames{}
	if len(r.renames) == 0 {
		return out, nil
	}
	for _, f := range r.Files[r.snapshots:] {
		doc, err := parse(f.Data)
		if err != nil {
			return nil, err
		}
		if len(doc.Renames) > 0 && want(f.Path) {
			maps.Copy(out, doc.Renames)
		}
	}
	return out, nil
}

// Rename reads the record with the new IDs.
func (r *Record) Rename(rs Renames) {
	if len(rs) == 0 {
		return
	}
	for _, s := range r.sections() {
		was := maps.Clone(s.of)
		clear(s.of)
		for e, n := range was {
			e.Rule = rs.For(e.Dir, e.Rule)
			s.of[e] += n
		}
	}
	reasons := map[Entry][]string{}
	for e, all := range r.reasons {
		e.Rule = rs.For(e.Dir, e.Rule)
		reasons[e] = append(reasons[e], all...)
	}
	r.reasons = reasons
	r.renameConfigurations(rs)
	r.rules = renamedKeys(r.rules, rs.part)
}

func (r *Record) renameConfigurations(rs Renames) {
	if len(rs) == 0 {
		return
	}
	for file, all := range r.summaries {
		for i, s := range all {
			all[i] = s.Renamed(func(id string) string { return rs.In(file, id) })
		}
	}
	r.accepted = renamedKeys(r.accepted, rs.entry)
}

func renamedKeys(of map[string][]string, to func(key string) string) map[string][]string {
	out := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(of)) {
		out[to(key)] = append(out[to(key)], of[key]...)
	}
	return out
}

// renamedAway returns an error when a new file of the record in root has an ID
// that is the old name of another rule there: it would count for that one.
func renamedAway(root string, doc document) error {
	r, err := Load(root)
	if err != nil || len(r.renames) == 0 {
		return err
	}
	var now []struct{ id, to string }
	add := func(id, to string) { now = append(now, struct{ id, to string }{id, to}) }
	for _, numbers := range []map[string]int{doc.Violations, doc.Suppressions} {
		entries, err := readEntries(numbers)
		if err != nil {
			return err
		}
		for _, e := range slices.SortedFunc(maps.Keys(entries), compare) {
			add(e.Rule, r.renames.For(e.Dir, e.Rule))
		}
	}
	for _, file := range slices.Sorted(maps.Keys(doc.Summaries)) {
		for _, id := range slices.Sorted(maps.Keys(rulesOf(doc.Summaries[file]))) {
			add(id, r.renames.In(file, id))
		}
	}
	for _, entry := range slices.Sorted(maps.Keys(doc.Config)) {
		add(entry, r.renames.entry(entry))
	}
	for _, key := range slices.Sorted(maps.Keys(doc.Rules)) {
		add(key, r.renames.recorded(key))
	}
	for _, n := range now {
		if n.id != n.to {
			return pending(root, n.id, n.to)
		}
	}
	return nil
}

func pending(root, id, to string) error {
	return fmt.Errorf("in %s, %s is the old name of %s: run golyze baseline compact first, which completes that rename", filepath.Join(root, dirName), id, to)
}

// Mention is a place of a record that names a rule: the entries of a package
// directory, a configuration, or, with neither, the hash of the rule beside the
// record.
type Mention struct {
	Dir, File string
}

// Mentions lists where the record names a rule, each place once.
func (r *Record) Mentions(id string) []Mention {
	found := map[Mention]bool{}
	for _, e := range entriesOf(r.Counts) {
		if e.Rule == id {
			found[Mention{Dir: e.Dir}] = true
		}
	}
	for file, all := range r.summaries {
		for _, s := range all {
			if _, ok := rulesOf(s)[id]; ok {
				found[Mention{File: file}] = true
			}
		}
	}
	for entry := range r.accepted {
		if file, key, _ := strings.Cut(entry, ":"); key == id || strings.HasPrefix(key, id+" ") {
			found[Mention{File: file}] = true
		}
	}
	for key := range r.rules {
		if k, ok := ParseRuleKey(key); ok && k.Name != "" && localRule+k.Name == id {
			found[Mention{File: k.File}] = true
		}
	}
	return slices.SortedFunc(maps.Keys(found), func(a, b Mention) int {
		return strings.Compare(a.Dir+"\x00"+a.File, b.Dir+"\x00"+b.File)
	})
}

// ApproveRenames returns a new approval file for the record that renames rules,
// and accepts the parts of rules, by the key of a RulePart. The caller writes it
// together with the other files of the rename.
func (r *Record) ApproveRenames(rs Renames, rules map[string]string) (path string, data []byte, err error) {
	if err := InPlace(r.root); err != nil {
		return "", nil, printable(err)
	}
	for _, key := range slices.Sorted(maps.Keys(rs)) {
		_, id := scope(key)
		// The files have no order, so what one of them renamed is no new rule for
		// the next.
		for _, earlier := range slices.Sorted(maps.Keys(r.renames)) {
			_, old := scope(earlier)
			if old == id && r.renames[key] != rs[key] || old == rs[key] && id != old {
				// The key can be of a configuration that keeps the ID.
				if to := r.renames.moved()[old]; to != "" {
					return "", nil, printable(pending(r.root, old, to))
				}
				return "", nil, printable(fmt.Errorf("in %s, a file still tells which rule %s is: run golyze baseline compact first", filepath.Join(r.root, dirName), old))
			}
		}
	}
	if err := errors.Join(readRenames(rs), maps.Clone(r.renames).add(rs)); err != nil {
		return "", nil, printable(err)
	}
	if len(rs) > 0 {
		data = []byte("# A rule that has a new ID. What the baseline has for the old one counts for the new one.\nrenames:\n")
		for _, key := range slices.Sorted(maps.Keys(rs)) {
			data = fmt.Appendf(data, "  %s: %s\n", strconv.Quote(key), strconv.Quote(rs[key]))
		}
	}
	if twice := r.twice(rs); !twice.empty() {
		data = append(data, format("The baseline has these under both IDs. Without it, each would count twice.", twice)...)
	}
	if len(rules) > 0 {
		data = append(data, "# The Go rules here with the new name. Without it, they are what the baseline accepted.\n"+writeRules(each(rules))...)
	}
	if len(data) == 0 {
		return "", nil, errors.New("there is nothing to rename")
	}
	if _, err := parse(data); err != nil {
		return "", nil, err
	}
	// Two branches that each take off what counts twice add the same file.
	sum := sha256.Sum256(data)
	path = namedPath(r.root, approvalsDir, sum[:6])
	if _, err := os.Lstat(path); err == nil {
		path = newPath(r.root, approvalsDir)
	}
	return path, data, nil
}

// OfPart returns the part of a rule that a configuration turns on with the new ID.
func (rs Renames) OfPart(file string, p RulePart) RulePart {
	now := rs.In(file, p.Rule)
	switch k, ok := ParseRuleKey(p.Key); {
	case !ok || k.Name == "":
	case k.File != "":
		p.Key = PremiseKey(k.File, now)
	default:
		p.Key = now
	}
	p.Rule = now
	return p
}
