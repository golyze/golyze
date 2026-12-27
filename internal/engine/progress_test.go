package engine

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/config"
)

// setLongAfter makes a run count as long after d.
func setLongAfter(t *testing.T, d time.Duration) {
	before := LongAfter
	t.Cleanup(func() { LongAfter = before })
	LongAfter = d
}

// TestProgressLines pins the lines that docs/cli.md shows.
func TestProgressLines(t *testing.T) {
	var w strings.Builder
	p := startProgress(Options{Progress: true, Warn: &w}, time.Now().Add(-20*time.Second))
	p.tell()
	p.set(1203, 5120)
	p.one()
	p.tell()
	p.set(5120, 5120)
	p.tell()
	p.stop()
	p.tell()
	const want = `golyze: still loading the packages after 20s
golyze: 1204 of 5120 packages done after 20s, dependencies included
golyze: finishing after 20s
`
	if w.String() != want {
		t.Errorf("printed %q, want %q", w.String(), want)
	}
}

func TestProgressPauses(t *testing.T) {
	var w strings.Builder
	p := startProgress(Options{Progress: true, Warn: &w}, time.Now())
	defer p.stop()
	var pauses []time.Duration
	for range 4 {
		pauses = append(pauses, p.pause)
		p.tell()
	}
	if got, want := fmt.Sprint(pauses), "[10s 20s 30s 30s]"; got != want {
		t.Errorf("pauses %s, want %s", got, want)
	}
}

// TestWriteLong pins the line that docs/cli.md shows.
func TestWriteLong(t *testing.T) {
	saved := func(s ...time.Duration) *Times {
		rules := map[string]Cost{}
		for i, d := range s {
			rules[fmt.Sprintf("x/%c", 'a'+i)] = Cost{CPU: d, Saved: d}
		}
		return &Times{others: []*TimeTable{{Rules: rules}}, took: 156 * time.Second}
	}
	short := saved(time.Second)
	short.took = LongAfter - 1
	for name, c := range map[string]struct {
		times *Times
		want  string
	}{
		"no times":  {nil, ""},
		"short":     {short, ""},
		"few":       {saved(time.Second, 138*time.Second, 55400*time.Millisecond), "golyze: this run took 2m36s; about the CPU time that turning a rule off saves: x/b 2m18s, x/c 55s; golyze run --no-cache --timing shows what each rule costs\n"},
		"many":      {saved(4*time.Second, 5*time.Second, 5*time.Second, 6*time.Second), "golyze: this run took 2m36s; about the CPU time that turning a rule off saves: x/d 6s, x/b 5s, x/c 5s; golyze run --no-cache --timing shows what each rule costs\n"},
		"no costly": {saved(), "golyze: this run took 2m36s; golyze run --no-cache --timing shows what each rule costs\n"},
	} {
		t.Run(name, func(t *testing.T) {
			var w strings.Builder
			if err := c.times.WriteLong(&w); err != nil || w.String() != c.want {
				t.Errorf("printed %q, %v, want %q", w.String(), err, c.want)
			}
		})
	}
}

// TestLongRunNamesRules checks that a run whose timer starts on the way knows
// what the rules cost, and one on few packages at least how long it took.
func TestLongRunNamesRules(t *testing.T) {
	setLongAfter(t, 2*time.Millisecond)
	for _, c := range []struct {
		packages int
		want     string
	}{
		{timedFrom + 5, `golyze: this run took \S+; about the CPU time that turning a rule off saves: \S+ \S+.*\n$`},
		{1, `golyze: this run took [^;]+; golyze run --no-cache --timing .*\n$`},
	} {
		dir := t.TempDir()
		files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  staticcheck/SA4005: error\n"}
		for i := range c.packages {
			files[fmt.Sprintf("p%d/p.go", i)] = fmt.Sprintf("package p%d\n\nfunc F() int { return 1 }\n", i)
		}
		writeTree(t, dir, files)
		var w strings.Builder
		res, err := Run(Options{Dir: dir, Configs: config.Nearest(Presets), Progress: true, Warn: &w})
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Times.WriteLong(&w); err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(c.want).MatchString(w.String()) {
			t.Errorf("%d packages: printed %q, want %s", c.packages, w.String(), c.want)
		}
	}
}
