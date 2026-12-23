package driver

import (
	"sync"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
)

// slowRuns reports the analyzer runs that take long, to Options.Slow.
type slowRuns struct {
	after  time.Duration
	report func(*analysis.Analyzer, *load.Package)
	mu     sync.Mutex // one report at a time
}

// watch starts timing a run of a on p. The caller calls done when the run
// returns; no report of this run is made or still being made after that.
func (s *slowRuns) watch(a *analysis.Analyzer, p *load.Package) (done func()) {
	if s.report == nil {
		return func() {}
	}
	returned := false
	t := time.AfterFunc(s.after, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !returned {
			s.report(a, p)
		}
	})
	return func() {
		if !t.Stop() {
			s.mu.Lock()
			returned = true
			s.mu.Unlock()
		}
	}
}
