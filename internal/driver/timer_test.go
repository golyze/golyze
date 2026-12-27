package driver

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nishanths/exhaustive/passes/enumerated"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/together"
)

type timerFact struct{}

func (*timerFact) AFact() {}

// timerPackage writes a package that imports others.
func timerPackage(t *testing.T, name string, imports ...*load.Package) *load.Package {
	t.Helper()
	src := "package " + name + "\n"
	importMap := map[string]string{}
	for _, p := range imports {
		src += "\nimport _ \"" + p.PkgPath + "\"\n"
		importMap[p.PkgPath] = p.PkgPath
	}
	path := filepath.Join(t.TempDir(), name+".go")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return &load.Package{ID: name, PkgPath: name, Name: name, ImportMap: importMap, Imports: imports, Sources: []string{path}}
}

func timerRun(t *testing.T, roots []*load.Package, o Options) *Timer {
	t.Helper()
	g := &load.Graph{ByID: map[string]*load.Package{}, Roots: roots}
	for _, r := range roots {
		for _, p := range append(slices.Clone(r.Imports), r) {
			g.ByID[p.ID] = p
		}
	}
	o.Fset, o.Roots, o.Timer = token.NewFileSet(), roots, cmp.Or(o.Timer, &Timer{})
	if res := Run(g, o); len(res.Errors) > 0 {
		t.Fatal(res.Errors)
	}
	return o.Timer
}

// TestTimerUsers checks who a run of an analyzer is counted for: only the
// rules that run on the package, through all they require, and on every package
// those that need its facts.
func TestTimerUsers(t *testing.T) {
	nothing := func(*analysis.Pass) (any, error) { return nil, nil }
	analyzer := func(name string, requires ...*analysis.Analyzer) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Requires: requires, Run: nothing}
	}
	base := analyzer("base")
	mid := analyzer("mid", base)
	one, two := analyzer("one", mid), analyzer("two", mid)
	three := analyzer("three", two)
	facts := analyzer("facts", base)
	facts.FactTypes = []analysis.Fact{&timerFact{}}
	local := analyzer("local", base)
	pair := []*analysis.Analyzer{one, two}
	one.Run = func(pass *analysis.Pass) (any, error) {
		together.Run(pass, "both", pair, func() {})
		return nil, nil
	}

	dep := timerPackage(t, "dep")
	all, some := timerPackage(t, "all", dep), timerPackage(t, "some", dep)
	analyzers := []*analysis.Analyzer{one, two, three, facts, local}
	selections := map[*load.Package]*Selection{all: {analyzers}, some: {[]*analysis.Analyzer{one}}}
	timer := timerRun(t, []*load.Package{all, some}, Options{
		Analyzers: analyzers, Select: func(p *load.Package) *Selection { return selections[p] },
		Skip:  func(*ast.File) bool { return false },
		Local: map[*analysis.Analyzer]bool{local: true}, Views: map[*analysis.Analyzer]bool{base: true},
	})
	wantUsers(t, timer, []string{
		"base for ",                          // its view on some, which runs with base
		"base for facts",                     // on dep
		"base for local",                     // its view on all
		"base for one facts",                 // on some
		"base for one two three facts local", // on all
		"both for one",
		"both for one two three",
		"facts for facts",
		"local for local",
		"mid for one",
		"mid for one two three",
		"one for one",
		"three for three",
		"two for two three",
	})
}

func wantUsers(t *testing.T, timer *Timer, want []string) {
	t.Helper()
	var got []string
	for _, w := range timer.Works() {
		var users []string
		for _, u := range w.For {
			users = append(users, u.Name)
		}
		got = append(got, w.Name+" for "+strings.Join(users, " "))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestTimerReruns checks that what runs again with other settings is counted
// for the rules that run again only.
func TestTimerReruns(t *testing.T) {
	base := &analysis.Analyzer{Name: "base", Run: func(*analysis.Pass) (any, error) { return nil, nil }}
	var both []*analysis.Analyzer
	analyzer := func(name string) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Requires: []*analysis.Analyzer{base}, Run: func(pass *analysis.Pass) (any, error) {
			together.Run(pass, "both", both, func() {})
			return nil, nil
		}}
	}
	one, two := analyzer("one"), analyzer("two")
	both = []*analysis.Analyzer{one, two}
	timer := timerRun(t, []*load.Package{timerPackage(t, "p")}, Options{
		Analyzers: both, RerunRequired: map[*analysis.Analyzer]bool{base: true},
		Reruns: []Rerun{{Prepare: func() {}, Analyzers: func(*load.Package) []*analysis.Analyzer { return []*analysis.Analyzer{two} }}},
	})
	wantUsers(t, timer, []string{"base for one two", "base for two", "both for one two", "both for two", "one for one", "two for two"})
}

// TestTimerDependencies checks the runs for facts on dependencies: those of
// the standard library have more analyzers than others, whichever comes first,
// and what they require is counted for those that run there.
func TestTimerDependencies(t *testing.T) {
	nothing := func(*analysis.Pass) (any, error) { return nil, nil }
	base := &analysis.Analyzer{Name: "base", Run: nothing}
	// The facts of ctrlflow need bodies, so it does not run on lib.
	skipped := *ctrlflow.Analyzer
	skipped.Requires, skipped.Run, skipped.ResultType = []*analysis.Analyzer{base}, nothing, nil
	// Those of enumerated come from declarations, so it does.
	everywhere := &analysis.Analyzer{Name: "everywhere", Requires: []*analysis.Analyzer{base}, FactTypes: enumerated.Analyzer.FactTypes, Run: nothing}
	rule := &analysis.Analyzer{Name: "rule", Requires: []*analysis.Analyzer{&skipped}, Run: nothing}
	std := timerPackage(t, "std")
	std.Standard = true
	lib := timerPackage(t, "lib")
	timer := timerRun(t, []*load.Package{timerPackage(t, "p", lib, std)}, Options{Analyzers: []*analysis.Analyzer{everywhere, rule}})
	wantUsers(t, timer, []string{
		"base for everywhere",      // on lib
		"base for everywhere rule", // on std and p
		"ctrlflow for rule",
		"everywhere for everywhere",
		"rule for rule",
	})
}

// TestTogetherLabels checks that what an analyzer does together, and does
// after that, keeps the labels of the analyzer.
func TestTogetherLabels(t *testing.T) {
	var during, after string
	label := func() string {
		// Only a profile shows the labels of a goroutine.
		var b bytes.Buffer
		if err := pprof.Lookup("goroutine").WriteTo(&b, 1); err != nil {
			t.Error(err)
		}
		var labels []string
		for l := range strings.Lines(b.String()) {
			if strings.HasPrefix(l, "# labels:") {
				labels = append(labels, l)
			}
		}
		return strings.Join(labels, "")
	}
	a := &analysis.Analyzer{Name: "labelled"}
	a.Run = func(pass *analysis.Pass) (any, error) {
		together.Run(pass, "both", []*analysis.Analyzer{a}, func() { during = label() })
		after = label()
		return nil, nil
	}
	timerRun(t, []*load.Package{timerPackage(t, "p")}, Options{Analyzers: []*analysis.Analyzer{a}, Labels: true})
	const analyzer = `"analyzer":"labelled"`
	if !strings.Contains(during, analyzer) || !strings.Contains(after, analyzer) || !strings.Contains(after, `"work":`) {
		t.Errorf("during:\n%s\nafter:\n%s", during, after)
	}
}

// TestTimerCPU checks what is counted of an analyzer that computes, one that
// waits, one that computes in a goroutine, and one that does work for another.
func TestTimerCPU(t *testing.T) {
	const amount = 300 * time.Millisecond
	compute := func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		for start := threadCPU(); threadCPU()-start < amount; {
		}
	}
	analyzer := func(name string, run func(*analysis.Pass)) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Run: func(pass *analysis.Pass) (any, error) {
			run(pass)
			return nil, nil
		}}
	}
	var analyzers []*analysis.Analyzer
	analyzers = []*analysis.Analyzer{
		analyzer("computes", func(*analysis.Pass) { compute() }),
		analyzer("waits", func(*analysis.Pass) { time.Sleep(amount) }),
		analyzer("starts", func(*analysis.Pass) {
			done := make(chan struct{})
			go func() { defer close(done); compute() }()
			<-done
		}),
		analyzer("shares", func(pass *analysis.Pass) { together.Run(pass, "shared", analyzers, compute) }),
	}
	var profile bytes.Buffer
	if err := pprof.StartCPUProfile(&profile); err != nil {
		t.Skip(err) // as with go test -cpuprofile
	}
	timer := timerRun(t, []*load.Package{timerPackage(t, "p")}, Options{Analyzers: analyzers, Procs: 2})
	pprof.StopCPUProfile()
	called := map[string]time.Duration{}
	for _, w := range timer.Works() {
		called[w.Name] = w.CPU
	}
	if err := timer.AddProfile(profile.Bytes()); err != nil {
		t.Fatal(err)
	}
	// A profile has a sample per 10ms, on a busy machine fewer.
	const much, little = amount / 3, amount / 10
	for _, w := range timer.Works() {
		if w.Elapsed < amount && w.Name != "shares" {
			t.Errorf("%s: %v elapsed, want %v or more", w.Name, w.Elapsed, amount)
		}
		started := w.CPU - called[w.Name]
		switch w.Name {
		case "computes", "shared":
			// The samples can add up to more than the clock of the thread says, with
			// the race detector by a sixth. Counted twice, it would be all of amount.
			if called[w.Name] < amount || started > much {
				t.Errorf("%s: %v CPU on its goroutine and %v on others", w.Name, called[w.Name], started)
			}
		case "starts":
			if called[w.Name] > little || started < much {
				t.Errorf("%s: %v CPU on its goroutine and %v on others", w.Name, called[w.Name], started)
			}
		default:
			if w.CPU > little {
				t.Errorf("%s: %v CPU", w.Name, w.CPU)
			}
		}
	}
	if err := timer.AddProfile([]byte("no profile")); err == nil {
		t.Error("no error for what is no profile")
	}
}

// TestTimerFrom checks that a timer that has not started counts nothing, and that
// it counts all of a run that is under way when it starts.
func TestTimerFrom(t *testing.T) {
	const amount = 200 * time.Millisecond
	var timer *Timer
	starts := false
	waits := &analysis.Analyzer{Name: "waits", Run: func(*analysis.Pass) (any, error) {
		// A time set before the run could pass before the analyzer starts.
		if starts {
			timer.From = time.Now()
		}
		time.Sleep(amount)
		return nil, nil
	}}
	for _, c := range []struct {
		from    time.Duration
		elapsed bool
		cpu     bool // the elapsed time stands for it
	}{{time.Hour, false, false}, {time.Hour, true, true}, {-time.Second, true, false}} {
		timer, starts = &Timer{From: time.Now().Add(c.from)}, c.cpu
		timerRun(t, []*load.Package{timerPackage(t, "p")}, Options{Analyzers: []*analysis.Analyzer{waits}, Timer: timer})
		w := timer.Works()[0]
		if (w.Elapsed >= amount) != c.elapsed || (w.CPU >= amount) != c.cpu {
			t.Errorf("from %v: elapsed %v, CPU %v", c.from, w.Elapsed, w.CPU)
		}
	}
}
