package lsp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/load"
)

// outcome is what a check leaves to show.
type outcome struct {
	took time.Duration
	// unchecked is why there is nothing to check in the module any more.
	unchecked string
	err       error
	res       *Result
	files     map[string]shown
}

// check checks a module once the check that runs, which it ends, is over.
func (s *server) check(m *module) {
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
	docs := maps.Clone(s.docs)
	maps.DeleteFunc(docs, func(path string, _ document) bool {
		return !within(m.dir, path) || load.ModuleRoot(filepath.Dir(path)) != m.dir
	})
	m.docs = docs
	encoding, run, trusted := s.encoding, s.Check, s.trusted
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	s.log(severityInfo, "golyze is checking "+m.dir)
	warn := func(text string) {
		s.events <- func() {
			if ctx.Err() == nil {
				s.once(func() { s.show(severityWarning, text) }, "warning", m.dir, text)
			}
		}
	}
	go func() {
		out := checkModule(ctx, run, trusted, Request{Dir: m.dir, Warn: warn}, docs, encoding)
		s.events <- func() {
			cancel()
			m.cancel = nil
			switch {
			case s.stopping:
			case m.again:
				m.again = false
				s.start(m)
			default:
				s.finish(m, out)
			}
		}
	}()
}

func checkModule(ctx context.Context, run func(context.Context, Request) (*Result, error), trusted []string, r Request, docs map[string]document, encoding string) outcome {
	start := time.Now()
	out := outcome{}
	dir := r.Dir
	// A link can lead elsewhere since the last check.
	real, ok := trusts(trusted, dir)
	r.Dir = real
	switch {
	case !load.IsModuleRoot(dir):
		out.unchecked = "it has no go.mod any more"
		return out
	case !ok:
		out.unchecked = "it is in none of the trusted directories any more"
		return out
	case !configured(r.Dir):
		out.unchecked = "no Go file has a golyze.yaml in its directory or above"
		return out
	}
	r.Edited = map[string][]byte{}
	var linked []string
	for path, doc := range docs {
		switch to := moved(path, dir, real); {
		case onDisk(path, doc.text):
		case !below(real, filepath.Dir(to)):
			linked = append(linked, path)
		default:
			r.Edited[to] = doc.text
		}
	}
	if out.res, out.err = run(ctx, r); out.err == nil && ctx.Err() == nil {
		for i := range out.res.Findings {
			f := &out.res.Findings[i]
			f.File = moved(f.File, real, dir)
		}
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
	var problems []string
	switch {
	case out.unchecked != "":
		s.log(severityInfo, fmt.Sprintf("golyze checks nothing in %s: %s", m.dir, out.unchecked))
		s.update(m, nil)
	case out.err != nil:
		problem, details := out.err.Error(), out.err.Error()
		if e, ok := errors.AsType[*OutputError](out.err); ok && e.Output != "" {
			first, _, _ := strings.Cut(e.Output, "\n")
			problem, details = problem+": "+first, details+": "+e.Output
		}
		s.log(severityError, fmt.Sprintf("golyze could not check %s: %s", m.dir, details))
		problems = append(problems, fmt.Sprintf("golyze could not check %s, so its findings stay as they were: %s", m.dir, problem))
	default:
		s.log(severityInfo, fmt.Sprintf("golyze checked %s in %s: %d findings", m.dir, out.took.Round(time.Millisecond), len(out.res.Findings)))
		for _, path := range out.res.LeftOut {
			s.log(severityInfo, "golyze does not check "+path+", which is in no package of this build")
		}
		if n := out.res.Unanalyzed; n > 0 {
			problems = append(problems, notAnalyzed(m.dir, n))
		}
		if len(out.res.Failures) > 0 {
			s.log(severityError, "golyze: "+strings.Join(out.res.Failures, "\n"))
			problems = append(problems, failed(out.res.Failures))
		}
		for _, path := range out.res.Untyped {
			if was, now := m.files[path], out.files[path]; len(was.diagnostics) > 0 {
				now.diagnostics = keep(was, now)
				out.files[path] = now
			}
		}
		s.update(m, out.files)
	}
	for _, p := range problems {
		if !slices.Contains(m.problems, p) {
			s.show(severityWarning, p)
		}
	}
	m.problems = problems
}

func notAnalyzed(dir string, n int) string {
	if n == 1 {
		return fmt.Sprintf("golyze did not analyze 1 package of %s, because it or a package that it imports does not compile.", dir)
	}
	return fmt.Sprintf("golyze did not analyze %d packages of %s, because they or packages that they import do not compile.", n, dir)
}

// failed names the rules that failed, the first ones when there are many.
func failed(failures []string) string {
	const limit = 5
	lines := []string{"golyze: findings are missing, because rules failed:"}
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
