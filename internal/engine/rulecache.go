package engine

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/config"
	"github.com/wadackel/golyze/internal/driver"
	"github.com/wadackel/golyze/internal/linters"
	"github.com/wadackel/golyze/internal/load"
	"github.com/wadackel/golyze/internal/report"
)

// Throwaway prototype: the results of Go rules without facts are kept per
// rule and package, so a changed rule runs alone.

func expRuleCache() bool { return os.Getenv("GOLYZE_EXP_RULECACHE") != "" && IsWorker }

func goRuleSet() map[*analysis.Analyzer]bool {
	m := map[*analysis.Analyzer]bool{}
	for _, a := range GoRules {
		if !hasFacts(a) {
			m[a] = true
		}
	}
	return m
}

func hasFacts(a *analysis.Analyzer) bool {
	return len(a.FactTypes) > 0 || slices.ContainsFunc(a.Requires, func(r *analysis.Analyzer) bool {
		return hasFacts(r) && r.Name != "ctrlflow" && r.Name != "buildssa"
	})
}

// ruleHashes identifies each analyzer by the source of the packages its Run
// functions are in, which the launching golyze hashed with their imports.
var ruleHashes = sync.OnceValue(func() map[*analysis.Analyzer]string {
	b, _ := os.ReadFile(os.Getenv("GOLYZE_EXP_PKGS"))
	pkgs := map[string]string{}
	_ = json.Unmarshal(b, &pkgs)
	out := map[*analysis.Analyzer]string{}
	var of func(a *analysis.Analyzer) string
	of = func(a *analysis.Analyzer) string {
		fn := runtime.FuncForPC(reflect.ValueOf(a.Run).Pointer()).Name()
		i := strings.LastIndex(fn, "/")
		pkg := fn[:i+1+strings.Index(fn[i+1:], ".")]
		s := a.Name + "\x00" + pkg + "\x00" + pkgs[pkg] + "\x00" + pkgs[""]
		if expBreak != "level" {
			b, _ := json.Marshal([]any{expConfig.Rules["local/"+a.Name].Level, expConfig.Rules["local/"+a.Name].Options})
			s += string(b)
		}
		for _, r := range a.Requires {
			s += "\x00" + of(r)
		}
		return s
	}
	for _, a := range GoRules {
		out[a] = fmt.Sprintf("%x", cache.NewHasher("rule").String(of(a)).Sum())
	}
	return out
})

func baseID() string {
	if id := os.Getenv("GOLYZE_EXP_BASE"); id != "" {
		s := id
		// Rules with facts stay with the base.
		for _, a := range GoRules {
			if hasFacts(a) {
				s += ruleHashes()[a]
			}
		}
		return s
	}
	return binaryIDReal()
}

type ruleBlob map[string]ruleResult // by rule ID

type ruleResult struct {
	Hash   string
	Issues []report.Issue
}

type ruleCache struct {
	store  *cache.Store
	checks []*linters.Check
	mu     sync.Mutex
	blobs  map[*load.Package]ruleBlob
}

func (c *ruleCache) key(p *load.Package, state map[*load.Package]*pkgState) cache.Key {
	h := cache.NewHasher("rules").Key(state[p].key)
	if os.Getenv("GOLYZE_EXP_PURE") == "" && expBreak != "deps" {
		for _, d := range depRefs(p, state) {
			h.String(d.ID).Key(d.API).Key(d.FactsDigest)
		}
	}
	return h.Sum()
}

func (c *ruleCache) read(k cache.Key) ruleBlob {
	b, ok := c.store.Get("rules", k)
	if !ok {
		return ruleBlob{}
	}
	var r ruleBlob
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&r) != nil {
		return ruleBlob{}
	}
	return r
}

func (c *ruleCache) write(k cache.Key, r ruleBlob) {
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(r) == nil {
		_ = c.store.Put("rules", k, buf.Bytes())
	}
}

// fill splits issues of a package among the given rules' results.
func fill(r ruleBlob, checks []*linters.Check, issues []report.Issue) (rest []report.Issue) {
	for _, chk := range checks {
		r[chk.ID()] = ruleResult{Hash: ruleHashes()[chk.Analyzer]}
	}
	for _, is := range issues {
		if e, ok := r[is.Rule]; ok {
			e.Issues = append(e.Issues, is)
			r[is.Rule] = e
		} else {
			rest = append(rest, is)
		}
	}
	return rest
}

// missing lists the rules without a current result in the blob.
func (c *ruleCache) missing(r ruleBlob) []*linters.Check {
	var out []*linters.Check
	for _, chk := range c.checks {
		if e, ok := r[chk.ID()]; !ok || e.Hash != ruleHashes()[chk.Analyzer] {
			out = append(out, chk)
		}
	}
	return out
}

// complete runs, for the roots whose base results came from the cache, the
// rules they have no result of, and returns every root's rule issues.
func (c *ruleCache) complete(roots []*load.Package, state map[*load.Package]*pkgState, run func([]*load.Package, []*analysis.Analyzer, func(driver.Finished)), issuesOf func(driver.Finished) []report.Issue, logf func(string, ...any)) []report.Issue {
	var wg sync.WaitGroup
	need := map[*linters.Check]bool{}
	var todo []*load.Package
	var absent []*load.Package
	for _, p := range roots {
		if c.blobs[p] == nil {
			absent = append(absent, p)
		}
	}
	for _, p := range absent {
		wg.Go(func() {
			r := c.read(c.key(p, state))
			c.mu.Lock()
			defer c.mu.Unlock()
			c.blobs[p] = r
		})
	}
	wg.Wait()
	for _, p := range roots {
		if m := c.missing(c.blobs[p]); len(m) > 0 {
			todo = append(todo, p)
			for _, chk := range m {
				need[chk] = true
			}
		}
	}
	if len(todo) > 0 {
		var checks []*linters.Check
		var as []*analysis.Analyzer
		for _, chk := range c.checks {
			if need[chk] {
				checks = append(checks, chk)
				as = append(as, chk.Analyzer)
			}
		}
		in := map[*load.Package]bool{}
		for _, p := range todo {
			in[p] = true
		}
		run(todo, as, func(f driver.Finished) {
			if !in[f.Unit.Pkg] {
				return
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			r := c.blobs[f.Unit.Pkg]
			fill(r, checks, issuesOf(f))
			c.write(c.key(f.Unit.Pkg, state), r)
		})
		logf("ran %d rules alone on %d packages", len(as), len(todo))
	}
	var out []report.Issue
	for _, p := range roots {
		for _, chk := range c.checks {
			out = append(out, c.blobs[p][chk.ID()].Issues...)
		}
	}
	return out
}

// ruleSet identifies the enabled Go rules and their sources.
func ruleSet() string {
	if !expRuleCache() {
		return ""
	}
	var s []string
	for _, a := range GoRules {
		s = append(s, a.Name+ruleHashes()[a])
	}
	return strings.Join(s, " ")
}

var (
	expConfig *config.Config
	expBreak  = os.Getenv("GOLYZE_EXP_BREAK")
)

// expBaseConfig is the configuration besides the Go rules' own entries.
func expBaseConfig() string {
	m := map[string][]any{}
	for id, r := range expConfig.Rules {
		if !strings.HasPrefix(id, "local/") {
			m[id] = []any{r.Level, r.Options}
		}
	}
	b, _ := json.Marshal([]any{m, fmt.Sprintf("%+v %+v", expConfig.Overrides, expConfig.Ignores), expConfig.Tags})
	return string(b)
}
