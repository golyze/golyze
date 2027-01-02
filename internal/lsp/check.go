package lsp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// outcome is what a check leaves to show.
type outcome struct {
	took time.Duration
	// unchecked is why there is nothing to check in the module any more.
	unchecked string
	// misnamed are the files that no lookup reads because of their name.
	misnamed []string
	err      error
	res      *Result
	files    map[string]shown
	others   map[string]document
}

// check checks a module once the check that runs, which it ends, is over. It
// ends the checks of modules that depend on it and are checked because another
// one changed, which start again later.
func (s *server) check(m *module) {
	s.waiting = slices.DeleteFunc(s.waiting, func(w *module) bool { return w == m })
	m.changed, m.preempted, m.dependent = nil, false, false
	real, err := filepath.EvalSymlinks(m.dir)
	for _, other := range s.modules {
		if err == nil && other != m && other.dependent && other.cancel != nil && other.deps[real] {
			other.preempted = true
			other.cancel()
		}
	}
	switch {
	case s.stopping:
	case m.cancel != nil:
		m.again = true
		m.cancel()
	default:
		s.start(m)
	}
}

func (s *server) start(m *module) {
	s.respell()
	docs, others := s.documentsOf(m)
	m.docs, m.reading = docs, others
	encoding, run, trusted := s.encoding, s.Check, s.trusted
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	s.log(severityInfo, "golyze is checking "+m.dir)
	warn := s.warner(ctx, m)
	go func() {
		// Before the check, so that what changes while it runs is reported.
		read := readsOf(m.dir)
		s.events <- func() {
			m.reads = read.files
			if !s.stopping {
				s.watchOutside(read.watchers)
			}
		}
		out := checkModule(ctx, run, trusted, Request{Dir: m.dir, Warn: warn}, docs, others, encoding)
		s.events <- func() {
			cancel()
			m.cancel = nil
			switch {
			case s.stopping:
			case m.again || renamed(docs) || renamed(others):
				m.again = false
				s.start(m)
			case m.preempted:
				m.preempted, m.dependent = false, false
				for dir := range m.checking {
					s.wait(m, dir)
				}
			case out.err == nil && out.res != nil && len(out.res.Gone) > 0 && !m.gone:
				// Not left to the change of the files: not every editor sends those, and the
				// findings that are missing now would stay away until the next save.
				s.log(severityInfo, "golyze checks "+m.dir+" again, since files went away: "+strings.Join(out.res.Gone, "\n"))
				m.gone = true
				s.start(m)
			default:
				m.dependent, m.gone = false, false
				s.finish(m, out)
			}
		}
	}()
}

// documentsOf returns the open files of a module, and those of all others.
func (s *server) documentsOf(m *module) (docs, others map[string]document) {
	docs, others = map[string]document{}, map[string]document{}
	for path, doc := range s.docs {
		if pathname.Within(m.dir, path) && load.ModuleRoot(filepath.Dir(path)) == m.dir {
			docs[path] = doc
		} else {
			others[path] = doc
		}
	}
	return docs, others
}

// warner returns what shows a warning about a module once, until ctx ends.
func (s *server) warner(ctx context.Context, m *module) func(string) {
	return func(text string) {
		s.events <- func() {
			if ctx.Err() == nil {
				s.once(func() { s.warn(text) }, "warning", m.dir, text)
			}
		}
	}
}

// codeOf returns the module whose code a change of the file changes, or "".
func codeOf(path string) string {
	// A check writes there itself.
	if !isCode(path) && filepath.Base(path) != "go.mod" || strings.Contains(path, "/"+TempPrefix) {
		return ""
	}
	root := load.ModuleRoot(filepath.Dir(path))
	// No package is in a hidden directory.
	if rel, err := filepath.Rel(root, path); err != nil || strings.Contains("/"+rel, "/.") {
		return ""
	}
	return root
}

// moduleChanged notes that the code of a module changed, for the other modules
// that have open files or findings, or are checked right now.
func (s *server) moduleChanged(root string) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return
	}
	for _, dir := range slices.Sorted(maps.Keys(s.modules)) {
		m := s.modules[dir]
		has := m.cancel != nil || s.hasOpen(m)
		for _, sh := range m.files {
			has = has || len(sh.diagnostics) > 0
		}
		if at, err := filepath.EvalSymlinks(dir); err == nil && at != real && has {
			s.wait(m, real)
		}
	}
}

func (s *server) wait(m *module, changed string) {
	if m.changed == nil {
		m.changed = map[string]bool{}
		s.waiting = append(s.waiting, m)
	}
	m.changed[changed] = true
}

func (s *server) hasOpen(m *module) bool {
	return slices.ContainsFunc(slices.AppendSeq(slices.Collect(maps.Keys(s.docs)), maps.Keys(s.openRest)), func(path string) bool {
		return load.ModuleRoot(filepath.Dir(path)) == m.dir
	})
}

// next starts to check the first waiting module that depends on one that
// changed, once the checks of the modules that it depends on are done: one at a
// time, so that they take little from a saved one. It waits for no other check,
// which can hang. A module without an open file is not checked, and loses its
// findings, which can be wrong now.
func (s *server) next() {
	if s.stopping || slices.ContainsFunc(s.checked(), func(m *module) bool { return m.dependent && m.cancel != nil }) {
		return
	}
	running := map[string]bool{}
	for _, m := range s.modules {
		if dir, err := filepath.EvalSymlinks(m.dir); err == nil && m.cancel != nil {
			running[dir] = true
		}
	}
	scanned := map[string][]string{}
	for i := 0; i < len(s.waiting); {
		m := s.waiting[i]
		if m.cancel != nil {
			i++ // its own check has to end first
			continue
		}
		// While all that changed are checked, there is nothing to decide, and
		// what it depends on is read only after that.
		if !slices.ContainsFunc(slices.Collect(maps.Keys(m.changed)), func(dir string) bool { return !running[dir] }) {
			i++
			continue
		}
		var deps map[string]bool
		if real, err := filepath.EvalSymlinks(m.dir); err == nil {
			deps = dependencies(real, realTexts(s.docs), scanned)
		}
		changed := m.changed
		stale := slices.ContainsFunc(slices.Collect(maps.Keys(changed)), func(dir string) bool { return deps[dir] })
		if stale && slices.ContainsFunc(slices.Collect(maps.Keys(running)), func(dir string) bool { return deps[dir] }) {
			i++
			continue
		}
		s.waiting = slices.Delete(s.waiting, i, i+1)
		m.changed = nil
		if !stale {
			continue
		}
		if !s.hasOpen(m) {
			s.log(severityInfo, "golyze removed the findings of "+m.dir+", which has no open file and depends on a module that changed")
			s.update(m, nil)
			m.docs, m.others, m.problems = nil, nil, nil
			continue
		}
		m.dependent, m.checking, m.deps = true, changed, deps
		s.start(m)
		return
	}
}

// realTexts returns the text of the open files by paths whose module root has no
// symbolic links.
func realTexts(docs ...map[string]document) map[string][]byte {
	out := map[string][]byte{}
	for _, m := range docs {
		for path, doc := range m {
			dir := load.ModuleRoot(filepath.Dir(path))
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				out[moved(path, dir, real)] = doc.text
			}
		}
	}
	return out
}

// unsaved returns the text of the open files of other modules that the module in
// root depends on, by the paths that a check has for them. It adds their modules to
// named.
func unsaved(root string, trusted []string, docs, others map[string]document, named map[string]string) (edited map[string][]byte, read map[string]document) {
	edited, read = map[string][]byte{}, map[string]document{}
	var deps map[string]bool
	for path, doc := range others {
		if onDisk(path, doc.text) {
			continue
		}
		dir := load.ModuleRoot(filepath.Dir(path))
		real, ok := trusts(trusted, dir)
		if !ok {
			continue
		}
		if deps == nil {
			deps = dependencies(root, realTexts(others, docs), map[string][]string{})
		}
		if !deps[real] {
			continue
		}
		at := checkedAs(real)
		if to := moved(path, dir, at); below(at, filepath.Dir(to)) {
			edited[to], read[path], named[at] = doc.text, doc, dir
		}
	}
	return edited, read
}

// allowed returns an error when the client's name of the module that is checked in
// dir leads elsewhere now, or a link leads to a file of edited, which then can lie
// elsewhere. named has the client's names of modules by checkedAs, because trusted
// goes by those.
func allowed(trusted []string, dir string, named map[string]string, edited map[string][]byte) error {
	leads := func(root string) bool {
		now, ok := trusts(trusted, cmp.Or(named[root], root))
		return ok && checkedAs(now) == root
	}
	if !leads(dir) {
		return fmt.Errorf("%s changed while golyze ran, and leads elsewhere", named[dir])
	}
	for _, path := range slices.Sorted(maps.Keys(edited)) {
		if root := load.ModuleRoot(filepath.Dir(path)); !leads(root) || !below(root, filepath.Dir(path)) {
			return fmt.Errorf("%s changed while golyze ran, and leads elsewhere", filepath.Dir(path))
		}
	}
	return nil
}

// prepare fills in what a golyze that runs in a module gets: the directory and the
// unsaved text, by the names of checkedAs. It returns why none may run there, if
// so, what it reads of other modules, and the files below a link, which it does
// not check.
func (r *Request) prepare(trusted []string, docs, others map[string]document) (unchecked string, read map[string]document, linked []string) {
	dir := r.Dir
	// A link can lead elsewhere since the last check.
	real, ok := trusts(trusted, dir)
	switch {
	case !load.IsModuleRoot(dir):
		return "it has no go.mod any more", nil, nil
	case !ok:
		return "it is in none of the trusted directories any more", nil, nil
	case !configured(real):
		return "no Go file has a .golyze.yaml in its directory or above", nil, nil
	}
	at := checkedAs(real)
	r.Dir = at
	named := map[string]string{at: dir}
	r.Allowed = func(edited map[string][]byte) error { return allowed(trusted, at, named, edited) }
	r.Edited, read = unsaved(real, trusted, docs, others, named)
	for path, doc := range docs {
		switch to := moved(path, dir, at); {
		case onDisk(path, doc.text):
		case !below(at, filepath.Dir(to)):
			linked = append(linked, path)
		default:
			r.Edited[to] = doc.text
		}
	}
	return "", read, linked
}

func checkModule(ctx context.Context, run func(context.Context, Request) (*Result, error), trusted []string, r Request, docs, others map[string]document, encoding string) outcome {
	start := time.Now()
	out := outcome{}
	dir := r.Dir
	var linked []string
	if real, ok := trusts(trusted, dir); ok {
		for _, path := range misnamed(real) {
			out.misnamed = append(out.misnamed, moved(path, real, dir))
		}
	}
	if out.unchecked, out.others, linked = r.prepare(trusted, docs, others); out.unchecked != "" {
		return out
	}
	real := r.Dir
	if out.res, out.err = run(ctx, r); out.err == nil && ctx.Err() == nil {
		for i := range out.res.Findings {
			f := &out.res.Findings[i]
			f.File = moved(f.File, real, dir)
		}
		// Those of other modules are there for their packages only.
		out.res.LeftOut = slices.DeleteFunc(out.res.LeftOut, func(path string) bool { return load.ModuleRoot(filepath.Dir(path)) != real })
		for i, path := range out.res.LeftOut {
			out.res.LeftOut[i] = moved(path, real, dir)
		}
		out.res.LeftOut = append(out.res.LeftOut, linked...)
		for i, path := range out.res.Untyped {
			out.res.Untyped[i] = moved(path, real, dir)
		}
		out.files = place(out.res.Findings, out.res.Untyped, docs, encoding)
	}
	out.took = time.Since(start)
	return out
}

// finish shows the outcome of a check that was not ended.
func (s *server) finish(m *module, out outcome) {
	if out.err == nil {
		m.known = maps.Clone(m.docs)
		maps.Copy(m.known, m.reading)
	}
	m.others, m.reading = out.others, nil
	var problems []string
	for _, path := range out.misnamed {
		problems = append(problems, fmt.Sprintf("golyze: %s is not read: rename it to %s", path, config.FileName))
	}
	switch {
	case out.unchecked != "":
		s.log(severityInfo, fmt.Sprintf("golyze checks nothing in %s: %s", m.dir, out.unchecked))
		s.update(m, nil)
	case out.err != nil:
		problem, details := explained(out.err)
		s.log(severityError, fmt.Sprintf("golyze could not check %s: %s", m.dir, details))
		problems = append(problems, fmt.Sprintf("golyze could not check %s, so its findings stay as they were: %s", m.dir, problem))
	default:
		s.log(severityInfo, fmt.Sprintf("golyze checked %s in %s: %d findings", m.dir, out.took.Round(time.Millisecond), len(out.res.Findings)))
		for _, path := range out.res.LeftOut {
			s.log(severityInfo, "golyze does not check "+path+", which is in no package of this build")
		}
		// Without a file, its package and those that import it are not analyzed either.
		if unread := slices.Concat(out.res.Gone, out.res.Unread); len(unread) > 0 {
			s.log(severityError, "golyze: "+strings.Join(unread, "\n"))
			problems = append(problems, firstLines("golyze: findings are missing, because files could not be read:", unread))
		} else if n := out.res.Unanalyzed; n > 0 {
			problems = append(problems, notAnalyzed(m.dir, n))
		}
		if len(out.res.Failures) > 0 {
			s.log(severityError, "golyze: "+strings.Join(out.res.Failures, "\n"))
			problems = append(problems, firstLines("golyze: findings are missing, because rules failed:", out.res.Failures))
		}
		// Before what stays of earlier findings is added, which follows the text too.
		s.followEdits(out.files)
		for _, path := range out.res.Untyped {
			if was, now := m.files[path], out.files[path]; len(was.diagnostics) > 0 {
				now.diagnostics, now.placed = keep(was, now), nil
				out.files[path] = now
			}
		}
		s.update(m, out.files)
	}
	for _, p := range problems {
		if !slices.Contains(m.problems, p) {
			s.warn(p)
		}
	}
	m.problems = problems
}

// followEdits moves what a check found in an open file to the text that the file
// has now, which can have been edited since the check read it.
func (s *server) followEdits(files map[string]shown) {
	for path, sh := range files {
		if doc, open := s.docs[path]; open {
			files[path] = movedTo(sh, doc)
		}
	}
}

// explained returns why there is no result, for the user and for the log.
func explained(err error) (problem, details string) {
	problem = err.Error()
	if e, ok := errors.AsType[*OutputError](err); ok && e.Output != "" {
		first, _, _ := strings.Cut(e.Output, "\n")
		return problem + ": " + first, problem + ": " + e.Output
	}
	return problem, problem
}

func notAnalyzed(dir string, n int) string {
	if n == 1 {
		return fmt.Sprintf("golyze did not analyze 1 package of %s, because it or a package that it imports does not compile.", dir)
	}
	return fmt.Sprintf("golyze did not analyze %d packages of %s, because they or packages that they import do not compile.", n, dir)
}

// firstLines is title with the failures below it, the first ones when there are many.
func firstLines(title string, failures []string) string {
	const limit = 5
	lines := []string{title}
	for _, f := range failures {
		// The stack of a panic follows, which the log has.
		line, _, _ := strings.Cut(f, "\n")
		lines = append(lines, line)
	}
	if more := len(failures) - limit; more > 0 {
		lines = append(lines[:limit+1], fmt.Sprintf("and %d more", more))
	}
	return strings.Join(lines, "\n")
}

// update sends the files whose findings or text are not what the editor has.
func (s *server) update(m *module, files map[string]shown) {
	paths := map[string]bool{}
	for path := range m.files {
		paths[path] = true
	}
	for path := range files {
		paths[path] = true
	}
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		was := m.files[path]
		now, ok := files[path]
		_, open := s.docs[path]
		if !ok {
			now = shown{diagnostics: []diagnostic{}}
			// A new go.mod can have given the file to another module.
			open = open && load.ModuleRoot(filepath.Dir(path)) == m.dir
		}
		if !open {
			now.version = nil
		}
		keep := open || len(now.diagnostics) > 0
		// An editor moves what it shows along with an edit, so the same
		// findings can be in the wrong place there when the text is another.
		if (keep || len(was.diagnostics) > 0) && (was.text != now.text || !slices.Equal(was.diagnostics, now.diagnostics)) {
			s.publish(path, now)
		}
		if keep {
			// The editor has one list for a file. What another module still held
			// after a go.mod came or went would be taken for that list.
			for _, other := range s.modules {
				delete(other.files, path)
			}
			m.files[path] = now
		} else {
			delete(m.files, path)
		}
	}
}
