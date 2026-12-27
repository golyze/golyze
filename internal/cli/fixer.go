package cli

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// maxPasses is how many times a run applies fixes and lints again: a fix can
// make room for one that overlapped it, or cause a finding of its own.
const maxPasses = 10

// importRounds is how often the imports of the same fixes are repaired: adding
// one can show another that is missing.
const importRounds = 3

// fixer applies the fixes of findings until none is left. It changes no file:
// each pass lints the new text, and what no longer type-checks is not kept.
type fixer struct {
	suggestions bool
	// lint is a run on the files with other text for some.
	lint func(edited map[string][]byte) (*passResult, error)
	// added leaves out, with --new, the findings that were there before.
	added func(edits map[string]changed.Edit, now []report.Issue) ([]report.Issue, error)
	// baseline: the baseline hides findings. hidden are those, on the files as
	// they are, once a later pass has found something to fix.
	baseline bool
	hidden   []report.Issue

	// only, when set, is the file whose findings are fixed, and unsaved has the
	// text of files that differ from the disk, for golyze lsp.
	only    string
	unsaved map[string][]byte

	dir    string // that messages give paths from
	stderr io.Writer
	start  time.Time

	disk map[string][]byte // the files read, as they are, or unsaved
	// had counts, by file and message, the uses of too new symbols without
	// fixes, for the files that were asked for.
	had map[string]map[string]int
	now map[string][]byte // the text of the files with fixes
	// packages is what the last run found of each package, by ID, or nil
	// before the first one that says it.
	packages map[string]engine.Package
	dropped  map[ruleIn]bool
	// wrong are the single fixes that are dropped, and alike what tells them in a
	// later pass, which finds them again in other places.
	wrong map[report.Issue]bool
	alike map[wrongFix]bool
	steps []step
	// last are the findings of the last run, and lost the comments that the fix
	// of a finding deletes.
	last []report.Issue
	lost map[report.Issue][]string
}

// lostComment is a comment that went along with an import that the fixes left
// unused.
type lostComment struct{ file, text string }

// step is the code after a pass. The first one of a run is the code as it was,
// without a pass.
type step struct {
	now     map[string][]byte
	pass    *fix.Pass
	fixed   []report.Issue // by the pass, in the order of its Made
	lost    []lostComment  // by removing imports after it
	dropped int            // how many rules had been dropped
}

// ruleIn is the fixes of one rule in the package in a directory.
type ruleIn struct{ dir, rule string }

func of(is report.Issue) ruleIn { return ruleIn{filepath.Dir(is.Fix().Edits[0].File), is.Rule} }

// wrongFix is a fix by what it changes, and not by where.
type wrongFix struct{ file, rule, before, after string }

// run applies the fixes of the findings.
func (f *fixer) run(issues []report.Issue) error {
	f.steps = []step{{now: f.now, dropped: f.droppedSoFar()}}
	for pass := 0; ; pass++ {
		f.last = issues
		a, err := f.try(f.pick(issues))
		if err != nil {
			return err
		}
		for len(a.fixed) > 0 && len(a.broken) > 0 {
			dropped, err := f.dropWriters(a)
			if err != nil {
				return err
			}
			if !dropped {
				break
			}
			if a, err = f.try(f.pick(issues)); err != nil {
				return err
			}
		}
		if len(a.fixed) > 0 && len(a.broken) > 0 {
			if a, err = f.isolate(f.pick(issues), a); err != nil {
				return err
			}
			if len(a.fixed) == 0 && len(f.pick(issues)) > 0 {
				continue
			}
		}
		if len(a.fixed) == 0 {
			return nil
		}
		next := step{now: a.edited, pass: a.pass, fixed: a.fixed, lost: a.lost, dropped: f.droppedSoFar()}
		if i := slices.IndexFunc(f.steps, func(s step) bool { return f.same(s, next) }); i >= 0 {
			f.settle(i, next)
			return nil
		}
		if pass >= maxPasses {
			fmt.Fprintf(f.stderr, "golyze: fixes are left after %d passes; run the command again\n", maxPasses)
			return nil
		}
		if err := f.remember(issues); err != nil {
			return err
		}
		f.now, f.packages = a.edited, byID(a.res.Packages)
		f.steps = append(f.steps, next)
		if issues, err = f.stillAdded(a); err != nil {
			return err
		}
	}
}

func (f *fixer) droppedSoFar() int { return len(f.dropped) + len(f.wrong) }

// dropWriters drops the single fixes that wrote the code with a type error, and
// says so. It is false when no error tells which fix that is.
func (f *fixer) dropWriters(a *attempt) (bool, error) {
	errs := map[report.Issue]*engine.TypeError{}
	var at []report.Issue
	told := false
	for i, e := range a.res.TypeErrors {
		// One that goes on from another, such as with the place of the other
		// declaration, only counts when that one tells nothing.
		if !a.breaks(e) || told && strings.HasPrefix(e.Message, "\t") {
			continue
		}
		j, ok := a.pass.Wrote(e.File, e.Offset)
		if told = ok; ok {
			is := a.fixed[j]
			if first := errs[is]; first == nil {
				at = append(at, is)
			} else if e.Offset >= first.Offset {
				continue
			}
			errs[is] = &a.res.TypeErrors[i]
		}
	}
	report.Sort(at)
	for _, is := range at {
		if f.wrong == nil {
			f.wrong = map[report.Issue]bool{}
		}
		f.wrong[is] = true
		fmt.Fprintf(f.stderr, "golyze: the fix of %s is left out at %s: the code does not type-check with it", escape.Text(is.Rule), f.at(is))
		e := errs[is]
		if strings.HasPrefix(e.Message, "\t") {
			e = a.errorNear(of(is).dir, byID(a.res.Packages))
		}
		f.writeError(a, e)
	}
	return len(at) > 0, nil
}

// remember notes how to tell the fixes that this pass dropped in the next one.
func (f *fixer) remember(issues []report.Issue) error {
	for _, is := range issues {
		if f.wrong[is] {
			w, err := f.contentOf(is)
			if err != nil {
				return err
			}
			if f.alike == nil {
				f.alike = map[wrongFix]bool{}
			}
			f.alike[w] = true
		}
	}
	return nil
}

func (f *fixer) contentOf(is report.Issue) (wrongFix, error) {
	w := wrongFix{file: is.Pos.Filename, rule: is.Rule}
	for _, e := range is.Fix().Edits {
		text, err := f.read(e.File)
		if err != nil {
			return w, err
		}
		if e.End > len(text) {
			return w, fmt.Errorf("%s: the file changed while golyze ran", e.File)
		}
		w.before += string(text[e.Start:e.End]) + "\x00"
		w.after += e.Text + "\x00"
	}
	return w, nil
}

// isWrong reports whether the fix of a finding was dropped alone.
func (f *fixer) isWrong(is report.Issue) bool {
	if f.wrong[is] || len(f.alike) == 0 {
		return f.wrong[is]
	}
	w, err := f.contentOf(is)
	return err == nil && f.alike[w]
}

// at names the place of a finding.
func (f *fixer) at(is report.Issue) string {
	return fmt.Sprintf("%s:%d", escape.Text(relativeTo(f.dir)(is.Pos.Filename)), is.Pos.Line)
}

// same reports whether the passes that follow two steps do the same.
func (f *fixer) same(a, b step) bool {
	if a.dropped != b.dropped {
		return false
	}
	text := func(s step, name string) []byte {
		if t, ok := s.now[name]; ok {
			return t
		}
		return f.disk[name]
	}
	for _, s := range []step{a, b} {
		for name := range s.now {
			if !bytes.Equal(text(a, name), text(b, name)) {
				return false
			}
		}
	}
	return true
}

// settle ends a run whose next pass would lead back to a step it had: all that
// the passes from there on did was undone. It goes back to the step in the
// circle that has the fewest of those fixes, and says which ones they are.
func (f *fixer) settle(back int, next step) {
	steps := append(slices.Clone(f.steps), next)
	at, fewest := back, len(left(steps[:back+1]))
	for i := back + 1; i < len(f.steps); i++ {
		if n := len(left(steps[:i+1])); n < fewest {
			at, fewest = i, n
		}
	}
	f.now, f.steps = steps[at].now, steps[:at+1]
	rules, lines := map[string][]string{}, map[string][]int{}
	for i, s := range steps[back+1:] {
		for _, is := range s.fixed {
			name := is.Pos.Filename
			rules[name] = append(rules[name], escape.Text(is.Rule))
			if back+1+i == at+1 { // found in the code that is left
				lines[name] = append(lines[name], is.Pos.Line)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(rules)) {
		slices.Sort(rules[name])
		fmt.Fprintf(f.stderr, "golyze: the fixes of %s in %s undo each other", strings.Join(slices.Compact(rules[name]), " and "), escape.Text(relativeTo(f.dir)(name)))
		slices.Sort(lines[name])
		var at []string
		for _, line := range slices.Compact(lines[name]) {
			at = append(at, strconv.Itoa(line))
		}
		if len(at) > 0 {
			fmt.Fprintf(f.stderr, ": change the code by hand at line %s", strings.Join(at, ", "))
		}
		fmt.Fprintln(f.stderr)
	}
}

// left returns the findings whose fixes the code after the last step has.
func left(steps []step) []report.Issue {
	var passes []*fix.Pass
	var fixed [][]report.Issue
	for _, s := range steps {
		if s.pass != nil {
			passes, fixed = append(passes, s.pass), append(fixed, s.fixed)
		}
	}
	var out []report.Issue
	for i, pass := range fix.Left(passes) {
		for j, has := range pass {
			if has {
				out = append(out, fixed[i][j])
			}
		}
	}
	return out
}

func (f *fixer) stillAdded(a *attempt) ([]report.Issue, error) {
	issues := a.res.issues()
	if f.added == nil && (!f.baseline || len(f.pick(issues)) == 0) {
		return issues, nil
	}
	edits := map[string]changed.Edit{}
	for name, text := range a.edited {
		edits[name] = changed.Edit{Before: f.disk[name], After: text}
	}
	if f.added != nil {
		return f.added(edits, issues)
	}
	// The baseline counts by declaration, which a fix can rename: a finding that
	// it allowed before the fixes is not one to fix after them.
	if f.hidden == nil {
		before, err := f.lint(nil)
		if err != nil {
			return nil, err
		}
		f.hidden = before.Hidden
	}
	still := map[report.Issue]bool{}
	for _, is := range a.res.Hidden {
		still[is] = true
	}
	return slices.DeleteFunc(changed.Unknown(edits, slices.Concat(a.res.Hidden, issues), f.hidden), func(is report.Issue) bool { return still[is] }), nil
}

// pick returns the findings whose fixes are to be applied. A rule ID is only
// removed from a suppression comment while the files are as they were: an edited
// one is in another directory, where a rule that looks at paths, such as a Go
// rule about names of directories, finds nothing, and its IDs seem to be unused.
func (f *fixer) pick(issues []report.Issue) []report.Issue {
	var out []report.Issue
	for _, is := range issues {
		if removesID(is) && (len(f.now) > 0 || f.unsaved[is.Pos.Filename] != nil) || f.only != "" && is.Pos.Filename != f.only {
			continue
		}
		if fx := is.Fix(); fx != nil && is.Level != "shadow" && (fx.Safe || f.suggestions) && !f.dropped[of(is)] && !f.isWrong(is) {
			out = append(out, is)
		}
	}
	return out
}

// removesID reports whether a fix removes a rule ID from a suppression comment.
func removesID(is report.Issue) bool { return is.Rule == linters.UnusedSuppression }

// apply returns the pass that makes the fixes of the findings, and the findings
// whose fixes it made.
func (f *fixer) apply(issues []report.Issue) (*fix.Pass, []report.Issue, error) {
	// First, as there is no later pass for those that meet another fix.
	unused, others := []report.Issue(nil), []report.Issue(nil)
	for _, is := range issues {
		if is.Rule == linters.UnusedSuppression {
			unused = append(unused, is)
		} else {
			others = append(others, is)
		}
	}
	if err := engine.JoinRemovals(f.read, unused); err != nil {
		return nil, nil, err
	}
	issues = slices.Concat(unused, others)
	fixes := make([]*report.Fix, len(issues))
	for i, is := range issues {
		fixes[i] = is.Fix()
	}
	pass, err := fix.Make(f.read, fixes)
	if err != nil {
		return nil, nil, err
	}
	var fixed []report.Issue
	for i, is := range issues {
		if pass.Made[i] != nil {
			fixed = append(fixed, is)
			lost, err := f.unasked(is, pass.Lost[i])
			if err != nil {
				return nil, nil, err
			}
			if len(lost) > 0 {
				if f.lost == nil {
					f.lost = map[report.Issue][]string{}
				}
				f.lost[is] = lost
			}
		}
	}
	pass.Made = slices.DeleteFunc(pass.Made, func(edits []report.Edit) bool { return edits == nil })
	return pass, fixed, nil
}

// unasked returns the comments, of those that a fix deletes, that the finding is not
// about. One about comments starts at the first of them.
func (f *fixer) unasked(is report.Issue, lost []string) ([]string, error) {
	if len(lost) == 0 || removesID(is) {
		return nil, nil
	}
	at := is.Written()
	text, err := f.read(at.Filename)
	if err != nil {
		return nil, err
	}
	from := offsetOf(text, at.Line, at.Column)
	about := text[from:]
	if !bytes.HasPrefix(about, []byte("//")) && !bytes.HasPrefix(about, []byte("/*")) {
		return lost, nil
	}
	to := offsetOf(text, is.End.Line, is.End.Column)
	return slices.DeleteFunc(slices.Clone(lost), func(comment string) bool {
		if to > from {
			return bytes.Contains(text[from:to], []byte(comment))
		}
		return bytes.HasPrefix(about, []byte(comment))
	}), nil
}

// offsetOf returns the offset of a line and column, or 0 without one.
func offsetOf(text []byte, line, column int) int {
	if line < 1 {
		return 0
	}
	at := 0
	for range line - 1 {
		next := bytes.IndexByte(text[at:], '\n')
		if next < 0 {
			return len(text)
		}
		at += next + 1
	}
	return min(at+max(column-1, 0), len(text))
}

// read returns the text of a file after the fixes so far.
func (f *fixer) read(name string) ([]byte, error) {
	if text, ok := f.now[name]; ok {
		return text, nil
	}
	if text, ok := f.disk[name]; ok {
		return text, nil
	}
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	// The findings may be about the text before.
	if t := fi.ModTime(); t.After(f.start) && t.Before(time.Now()) {
		return nil, fmt.Errorf("%s changed while golyze ran; run it again", name)
	}
	text, err := os.ReadFile(name)
	if err == nil {
		f.disk[name] = text
	}
	return text, err
}

// attempt is the code with some more fixes.
type attempt struct {
	edited map[string][]byte
	pass   *fix.Pass
	fixed  []report.Issue
	lost   []lostComment
	res    *passResult
	// broken are the packages that type-checked without the fixes.
	broken []engine.Package
}

// try applies the fixes of the findings to the code so far, repairs the
// imports, and lints the result.
func (f *fixer) try(issues []report.Issue) (*attempt, error) {
	pass, fixed, err := f.apply(issues)
	if err != nil || len(fixed) == 0 {
		return &attempt{}, err
	}
	a := &attempt{edited: maps.Clone(f.now), pass: pass, fixed: fixed}
	touched := map[string]bool{}
	defer func() {
		for i, file := range pass.Files {
			pass.Files[i].After = a.edited[file.Name]
		}
	}()
	for _, file := range pass.Files {
		a.edited[file.Name], touched[file.Name] = file.After, true
	}
	for round := 0; ; round++ {
		if a.res, err = f.lint(a.edited); err != nil {
			return nil, err
		}
		newer, err := f.takeNewer(a)
		if err != nil {
			return nil, err
		}
		if a.broken, err = f.broken(a.res); err != nil {
			return nil, err
		}
		if len(a.broken) == 0 || round == importRounds {
			a.addNewer(newer)
			return a, nil
		}
		errs := map[string][]fix.TypeError{}
		for _, e := range a.res.TypeErrors {
			if touched[e.File] {
				errs[e.File] = append(errs[e.File], fix.TypeError{Offset: e.Offset, Message: e.Message})
			}
		}
		repaired := false
		for name, errs := range errs {
			text, lost := fix.Imports(a.edited[name], errs)
			repaired = repaired || !bytes.Equal(text, a.edited[name])
			a.edited[name] = text
			for _, comment := range lost {
				a.lost = append(a.lost, lostComment{name, comment})
			}
		}
		if !repaired {
			a.addNewer(newer)
			return a, nil
		}
	}
}

// takeNewer takes the uses of too new standard library symbols out of the type
// errors of a, and returns those of the files where the fixes added one. A file
// can have some without fixes, and those hold no fix back.
func (f *fixer) takeNewer(a *attempt) ([]engine.TypeError, error) {
	var newer []engine.TypeError
	seen := map[engine.TypeError]bool{} // the variants of a package report the same
	a.res.TypeErrors = slices.DeleteFunc(a.res.TypeErrors, func(e engine.TypeError) bool {
		if _, ok := a.edited[e.File]; ok && e.Newer && !seen[e] {
			seen[e] = true
			newer = append(newer, e)
		}
		return e.Newer
	})
	unknown := map[string][]byte{}
	for _, e := range newer {
		if f.had[e.File] == nil {
			unknown[e.File] = f.disk[e.File]
		}
	}
	if len(unknown) > 0 {
		res, err := f.lint(unknown)
		if err != nil {
			return nil, err
		}
		if f.had == nil {
			f.had = map[string]map[string]int{}
		}
		for name := range unknown {
			f.had[name] = map[string]int{}
		}
		counted := map[engine.TypeError]bool{}
		for _, e := range res.TypeErrors {
			if _, ok := unknown[e.File]; ok && e.Newer && !counted[e] {
				counted[e] = true
				f.had[e.File][e.Message]++
			}
		}
	}
	has := map[[2]string]int{}
	for _, e := range newer {
		has[[2]string{e.File, e.Message}]++
	}
	return slices.DeleteFunc(newer, func(e engine.TypeError) bool {
		return has[[2]string{e.File, e.Message}] <= f.had[e.File][e.Message]
	}), nil
}

// addNewer counts the packages with a use that the fixes added as broken, as
// the Go release that their module asks for cannot build them. Where go/types
// refuses the code already, its errors say why.
func (a *attempt) addNewer(newer []engine.TypeError) {
	dirs := map[string]bool{}
	for _, e := range newer {
		dirs[filepath.Dir(e.File)] = true
	}
	for _, p := range a.broken {
		delete(dirs, p.Dir)
	}
	// The errors of a package that did not type-check before say nothing about
	// the fixes.
	a.res.TypeErrors = slices.DeleteFunc(a.res.TypeErrors, func(e engine.TypeError) bool { return dirs[filepath.Dir(e.File)] })
	for _, p := range a.res.Packages {
		if p.Root && dirs[p.Dir] {
			a.broken = append(a.broken, p)
		}
	}
	for _, e := range newer {
		if dirs[filepath.Dir(e.File)] {
			a.res.TypeErrors = append(a.res.TypeErrors, e)
		}
	}
}

// broken returns the linted packages that do not type-check and did before.
func (f *fixer) broken(res *passResult) ([]engine.Package, error) {
	var out []engine.Package
	for _, p := range res.Packages {
		if !p.Root || !p.Untyped {
			continue
		}
		if f.packages == nil {
			before, err := f.lint(f.now)
			if err != nil {
				return nil, err
			}
			f.packages = byID(before.Packages)
		}
		if !f.packages[p.ID].Untyped {
			out = append(out, p)
		}
	}
	return out, nil
}

func byID(packages []engine.Package) map[string]engine.Package {
	out := make(map[string]engine.Package, len(packages))
	for _, p := range packages {
		out[p.ID] = p
	}
	return out
}

// dirsBelow returns the directories of the packages that p imports, also
// indirectly, without its own.
func dirsBelow(p engine.Package, packages map[string]engine.Package) map[string]bool {
	dirs, seen := map[string]bool{}, map[string]bool{}
	var walk func(p engine.Package)
	walk = func(p engine.Package) {
		for _, id := range p.Imports {
			if !seen[id] {
				seen[id] = true
				dirs[packages[id].Dir] = true
				walk(packages[id])
			}
		}
	}
	walk(p)
	delete(dirs, p.Dir)
	return dirs
}

// isolate finds the rules whose fixes broke packages, drops them for the rest
// of the run, and returns the code with the fixes of the others.
func (f *fixer) isolate(issues []report.Issue, failed *attempt) (*attempt, error) {
	s := &search{fixer: f, issues: issues, packages: byID(failed.res.Packages), hold: map[ruleIn]bool{}}
	for _, is := range issues {
		s.hold[of(is)] = true
	}
	for a, err := failed, error(nil); err != nil || len(a.broken) > 0; a, err = s.with(nil) {
		if err != nil {
			return nil, err
		}
		if !s.release(a.broken) {
			return nil, fmt.Errorf("%s no longer type-checks, and no fix is at fault; run golyze again if the code changed while it ran", a.broken[0].Path)
		}
	}
	rules, seen := map[string][]ruleIn{}, map[ruleIn]bool{}
	for _, is := range issues {
		if u := of(is); !s.hold[u] && !seen[u] {
			seen[u] = true
			rules[u.rule] = append(rules[u.rule], u)
		}
	}
	var groups [][]ruleIn
	for _, rule := range slices.Sorted(maps.Keys(rules)) {
		groups = append(groups, rules[rule])
	}
	if len(groups) == 0 {
		return s.good, nil
	}
	err := s.halves(groups)
	return s.good, err
}

// search is what isolate knows so far.
type search struct {
	*fixer
	issues   []report.Issue
	packages map[string]engine.Package
	// hold are the fixes that type-check together, and good is the code with
	// them, or nil before the first ones were tried.
	hold map[ruleIn]bool
	good *attempt
}

// release takes the fixes in packages that broke, and in those they depend on,
// out of the ones that hold, and reports whether there were any. Without them
// a package can break that has a fix for the same change, such as a new name.
func (s *search) release(broken []engine.Package) bool {
	held := len(s.hold)
	for _, b := range broken {
		dirs := dirsBelow(b, s.packages)
		maps.DeleteFunc(s.hold, func(u ruleIn, _ bool) bool { return u.dir == b.Dir || dirs[u.dir] })
	}
	return len(s.hold) < held
}

// with tries fixes together with those that hold.
func (s *search) with(units []ruleIn) (*attempt, error) {
	a, err := s.try(slices.DeleteFunc(slices.Clone(s.issues), func(is report.Issue) bool {
		return !s.hold[of(is)] && !slices.Contains(units, of(is))
	}))
	if err == nil && len(a.broken) == 0 {
		s.good = a
		for _, u := range units {
			s.hold[u] = true
		}
	}
	return a, err
}

// halves adds the fixes of the rules that are not at fault, given that those
// of all together break something. Few rules are, so trying half of them at a
// time takes fewer runs than one by one.
func (s *search) halves(rules [][]ruleIn) error {
	if len(rules) == 1 {
		return s.single(rules[0])
	}
	for _, half := range [][][]ruleIn{rules[:len(rules)/2], rules[len(rules)/2:]} {
		a, err := s.with(slices.Concat(half...))
		if err == nil && len(a.broken) > 0 {
			err = s.halves(half)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// single drops the fixes of one rule in the packages where they break
// something, and adds the others.
func (s *search) single(units []ruleIn) error {
	drop := func(at []ruleIn, a *attempt) {
		units = without(units, at)
		for _, u := range at {
			s.drop(u, s.packages, a)
		}
	}
	for round := 0; ; round++ {
		// Looking for the ones at fault finds some that hold.
		units = slices.DeleteFunc(slices.Clone(units), func(u ruleIn) bool { return s.hold[u] })
		if len(units) == 0 {
			return nil
		}
		a, err := s.with(units)
		if err != nil || len(a.broken) == 0 {
			return err
		}
		if round > 0 {
			// The rule breaks packages that import each other. Going up from
			// the lowest one takes a run for each step, so try without all.
			var own []ruleIn
			for _, u := range units {
				if slices.ContainsFunc(a.broken, func(p engine.Package) bool { return p.Dir == u.dir }) {
					own = append(own, u)
				}
			}
			b, err := s.with(without(units, own))
			if err != nil {
				return err
			}
			if len(b.broken) == 0 {
				drop(own, a)
				return nil
			}
		}
		at, err := s.blame(a, units)
		if err != nil {
			return err
		}
		drop(at, a)
	}
}

// culprit returns the one of from without which a package type-checks, given
// that it does with base and does not with all of from added.
func (s *search) culprit(p engine.Package, base, from []ruleIn) (ruleIn, error) {
	for len(from) > 1 {
		half := from[:len(from)/2]
		a, err := s.with(slices.Concat(base, half))
		if err != nil {
			return ruleIn{}, err
		}
		if slices.ContainsFunc(a.broken, func(q engine.Package) bool { return q.ID == p.ID }) {
			from = half
		} else {
			base, from = slices.Concat(base, half), from[len(half):]
		}
	}
	return from[0], nil
}

func without(units, others []ruleIn) []ruleIn {
	return slices.DeleteFunc(slices.Clone(units), func(u ruleIn) bool { return slices.Contains(others, u) })
}

// blame returns fixes of one rule that broke packages: those in a broken
// package, or in one that it depends on. A package that depends on a broken one
// is left for later, when the reason may be gone.
func (s *search) blame(a *attempt, units []ruleIn) ([]ruleIn, error) {
	broken := map[string]bool{}
	for _, b := range a.broken {
		broken[b.Dir] = true
	}
	var at, own, imported []ruleIn
	var unclear []engine.Package
	for _, b := range a.broken {
		below := dirsBelow(b, s.packages)
		if slices.ContainsFunc(slices.Collect(maps.Keys(below)), func(dir string) bool { return broken[dir] }) {
			continue
		}
		in := slices.DeleteFunc(slices.Clone(units), func(u ruleIn) bool { return u.dir != b.Dir })
		from := slices.DeleteFunc(slices.Clone(units), func(u ruleIn) bool { return !below[u.dir] })
		switch {
		case len(from) == 0:
			at = append(at, in...)
		case len(in) == 0:
			u, err := s.culprit(b, without(units, from), from)
			if err != nil {
				return nil, err
			}
			at = append(at, u)
		default:
			own, unclear = append(own, in...), append(unclear, b)
		}
	}
	switch {
	case len(at) == 0 && len(unclear) == 0:
		return units, nil
	case len(at) > 0:
		slices.SortFunc(at, func(a, b ruleIn) int { return strings.Compare(a.dir, b.dir) })
		return slices.Compact(at), nil
	}
	// Whether they still break without their own fixes tells.
	rest := without(units, own)
	b, err := s.with(rest)
	if err != nil {
		return nil, err
	}
	for _, p := range unclear {
		if slices.ContainsFunc(b.broken, func(q engine.Package) bool { return q.ID == p.ID }) {
			below := dirsBelow(p, s.packages)
			from := slices.DeleteFunc(slices.Clone(rest), func(u ruleIn) bool { return !below[u.dir] })
			if len(from) == 0 {
				continue
			}
			u, err := s.culprit(p, without(rest, from), from)
			if err != nil {
				return nil, err
			}
			imported = append(imported, u)
		}
	}
	if len(imported) > 0 {
		own = imported
	}
	slices.SortFunc(own, func(a, b ruleIn) int { return strings.Compare(a.dir, b.dir) })
	return slices.Compact(own), nil
}

// drop leaves out fixes for the rest of the run, and says why. a is the code
// that does not type-check with them.
func (f *fixer) drop(u ruleIn, packages map[string]engine.Package, a *attempt) {
	f.dropped[u] = true
	name := u.dir
	for _, p := range packages {
		if p.Dir == u.dir {
			name = p.Path
		}
	}
	fmt.Fprintf(f.stderr, "golyze: the fixes of %s in %s are left out: the code does not type-check with them", escape.Text(u.rule), escape.Text(name))
	f.writeError(a, a.errorNear(u.dir, packages))
}

// writeError ends a line with a type error of the code with some fixes, if any.
func (f *fixer) writeError(a *attempt, e *engine.TypeError) {
	if e != nil {
		text, ok := a.edited[e.File]
		if !ok {
			text, _ = f.read(e.File)
		}
		line := 1 + bytes.Count(text[:min(e.Offset, len(text))], []byte("\n"))
		fmt.Fprintf(f.stderr, " (%s:%d with the fixes: %s)", escape.Text(relativeTo(f.dir)(e.File)), line, escape.Text(e.Message))
	}
	fmt.Fprintln(f.stderr)
}

// errorNear returns the first type error to name for the fixes of the packages
// in dir: one in them, or else in a package that they import or that imports
// them. It is nil without one, as another package's error says nothing of them.
func (a *attempt) errorNear(dir string, packages map[string]engine.Package) *engine.TypeError {
	if e := a.firstError(func(d string) bool { return d == dir }); e != nil {
		return e
	}
	near := map[string]bool{}
	for _, p := range packages {
		below := dirsBelow(p, packages)
		if p.Dir == dir {
			maps.Copy(near, below)
		} else if below[dir] {
			near[p.Dir] = true
		}
	}
	return a.firstError(func(d string) bool { return near[d] })
}

// firstError returns the first type error in the packages that broke and whose
// directory is in, or nil when none of them has an edited file.
func (a *attempt) firstError(in func(dir string) bool) *engine.TypeError {
	var first *engine.TypeError
	for i, e := range a.res.TypeErrors {
		if !a.breaks(e) || !in(filepath.Dir(e.File)) || strings.HasPrefix(e.Message, "\t") { // it goes on from another one
			continue
		}
		if first == nil || cmp.Or(strings.Compare(e.File, first.File), e.Offset-first.Offset) < 0 {
			first = &a.res.TypeErrors[i]
		}
	}
	return first
}

// breaks reports whether an error is in a package that broke.
func (a *attempt) breaks(e engine.TypeError) bool {
	return slices.ContainsFunc(a.broken, func(p engine.Package) bool { return p.Dir == filepath.Dir(e.File) })
}

// maxPlaces is how many findings a line about their fixes names.
const maxPlaces = 3

// writeNotes says what a run that asked for fixes has to know beside the findings:
// the fixes that golyze did not apply because of what they edit, and the comments
// that the applied ones delete, with those of imports in lost. It returns the
// lines about those comments.
func (f *fixer) writeNotes(fixed []report.Issue, lost []lostComment) (deleted []string) {
	type leftOut struct{ rule, why string }
	places := map[leftOut][]string{}
	var order []leftOut
	for _, is := range f.last {
		fx := is.OfferedFix()
		if fx == nil || fx.LeftOut == "" || is.Level == "shadow" || !fx.Safe && !f.suggestions || f.only != "" && is.Pos.Filename != f.only {
			continue
		}
		key := leftOut{is.Rule, fx.LeftOut}
		if places[key] == nil {
			order = append(order, key)
		}
		places[key] = append(places[key], f.at(is))
	}
	for _, key := range order {
		in, more, what := places[key], "", "fixes of %s are"
		if len(in) == 1 {
			what = "fix of %s is"
		}
		if n := len(in) - maxPlaces; n > 0 {
			in, more = in[:maxPlaces], fmt.Sprintf(" and %d more", n)
		}
		fmt.Fprintf(f.stderr, "golyze: the "+what+" left out at %s%s: %s\n", escape.Text(key.rule), strings.Join(in, ", "), more, key.why)
	}
	for _, is := range fixed {
		for _, text := range f.lost[is] {
			text, _, _ = strings.Cut(text, "\n")
			line := fmt.Sprintf("golyze: %s: the fix of %s deletes the comment %s", f.at(is), escape.Text(is.Rule), escape.Text(text))
			fmt.Fprintln(f.stderr, line)
			deleted = append(deleted, line)
		}
	}
	type place struct {
		lostComment
		line int // 0 when several comments of the file have the text
	}
	var gone []place
	for _, c := range lost {
		if lines := fix.CommentLines(f.disk[c.file], c.text); len(lines) == 1 {
			gone = append(gone, place{c, lines[0]})
		} else if len(lines) > 1 {
			gone = append(gone, place{c, 0})
		} // else a fix wrote it
	}
	slices.SortStableFunc(gone, func(a, b place) int { return cmp.Or(strings.Compare(a.file, b.file), a.line-b.line) })
	for _, c := range gone {
		at := escape.Text(relativeTo(f.dir)(c.file))
		if c.line > 0 {
			at = fmt.Sprintf("%s:%d", at, c.line)
		}
		text, _, _ := strings.Cut(c.text, "\n")
		line := fmt.Sprintf("golyze: %s: removing an import that the fixes left unused deletes the comment %s", at, escape.Text(text))
		fmt.Fprintln(f.stderr, line)
		deleted = append(deleted, line)
	}
	return deleted
}

// lostImports returns the comments that went along with imports in the passes
// that count.
func (f *fixer) lostImports() []lostComment {
	var lost []lostComment
	for _, s := range f.steps {
		lost = append(lost, s.lost...)
	}
	return lost
}

// result returns the files that the fixes change, by name, and the findings
// that were fixed in them.
func (f *fixer) result() ([]fix.File, []report.Issue) {
	var files []fix.File
	for _, name := range slices.Sorted(maps.Keys(f.now)) {
		if !bytes.Equal(f.disk[name], f.now[name]) {
			files = append(files, fix.File{Name: name, Before: f.disk[name], After: f.now[name]})
		}
	}
	fixed := slices.DeleteFunc(left(f.steps), func(is report.Issue) bool {
		return !slices.ContainsFunc(is.Fix().Edits, func(e report.Edit) bool {
			return slices.ContainsFunc(files, func(file fix.File) bool { return file.Name == e.File })
		})
	})
	report.Sort(fixed)
	return files, fixed
}
