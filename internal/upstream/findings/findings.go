// Package findings compares what golyze finds in the same code when it is built
// from two commits. It knows nothing of the linters, so that the benchmark
// harness, which runs the builds, need not compile them.
package findings

import (
	"cmp"
	"maps"
	"slices"
)

// Finding is one finding without its column, which can differ between two runs
// of the same build.
type Finding struct {
	Rule string `json:"rule"`
	File string `json:"file"` // from the directory that was linted
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Output is what a build of golyze reports on one input.
type Output struct {
	Rules    []string  `json:"rules"` // that were on
	Findings []Finding `json:"findings"`
	// Untyped are the files of packages that do not type-check, which no rule
	// looked at.
	Untyped []string `json:"untyped,omitempty"`
}

// Run is one run of a build on an input. Without an Output, Error says why.
type Run struct {
	Seconds  float64 `json:"seconds"`
	MemoryMB int64   `json:"memoryMB"`
	Output   *Output `json:"output,omitempty"`
	Error    string  `json:"error,omitempty"`
}

// Input is a repository or a directory of upstream test code, with the runs of
// the two builds on it.
type Input struct {
	Name string `json:"name"`
	Base []Run  `json:"base"`
	Head []Run  `json:"head"`
	// Repeats are more runs, with only the rules that differ. A difference that
	// is missing in one of them came and went by chance.
	Repeats []Repeat `json:"repeats,omitempty"`
	// Without are the linters that neither build ran here, each with the reason.
	Without []string `json:"without,omitempty"`
}

// Repeat are runs of the two builds with the same rules.
type Repeat struct {
	Base []Run `json:"base"`
	Head []Run `json:"head"`
}

// Unlinted returns the Input of code that neither build got to lint.
func Unlinted(name, why string) Input {
	runs := []Run{{Error: why}}
	return Input{Name: name, Base: runs, Head: runs}
}

// Failed reports whether a run of a build failed.
func (in Input) Failed() bool {
	for _, r := range in.rounds() {
		if slices.ContainsFunc(slices.Concat(r.Base, r.Head), func(r Run) bool { return r.Output == nil }) {
			return true
		}
	}
	return false
}

func (in Input) rounds() []Repeat {
	return append([]Repeat{{in.Base, in.Head}}, in.Repeats...)
}

// Located is a finding with the input it is in.
type Located struct {
	Input string `json:"input"`
	Finding
}

// Message is a finding whose text changed.
type Message struct {
	Located        // with the text before
	After   string `json:"after"`
}

// Rule is what changed for one rule.
type Rule struct {
	Name string `json:"rule"`
	// Base and Head count the findings of the two builds.
	Base     int       `json:"base"`
	Head     int       `json:"head"`
	New      []Located `json:"new,omitempty"`
	Lost     []Located `json:"lost,omitempty"`
	Messages []Message `json:"messages,omitempty"`
}

// Silent reports whether the rule lost all of its findings.
func (r Rule) Silent() bool { return r.Base > 0 && r.Head == 0 }

// Failure is an input that a build could not lint.
type Failure struct {
	Input string `json:"input"`
	Build string `json:"build"`
	Error string `json:"error"`
}

// Comparison is what differs between the builds over all inputs.
type Comparison struct {
	Inputs   []string  `json:"inputs"`
	Failures []Failure `json:"failures,omitempty"`
	Changed  []Rule    `json:"changed,omitempty"`
	// Unstable are the findings that differed between runs of one build. The
	// rest leaves them out.
	Unstable []Located `json:"unstable,omitempty"`
	// Seen counts the findings of the head build by rule, those of the base
	// build for a rule that has none left.
	Seen map[string]int `json:"seen"`
	// Unseen are the rules that found nothing in any input with either build.
	Unseen []string `json:"unseen,omitempty"`
	// Added and Removed are the rules that only one of the builds has.
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
	// Untyped counts the files of Output.Untyped by input.
	Untyped map[string]int `json:"untyped,omitempty"`
	// Without is Input.Without by input.
	Without map[string][]string `json:"without,omitempty"`
}

// Changed returns the rules whose findings in the input differ between the
// builds.
func (in Input) Changed() []string {
	var out []string
	for _, r := range Compare([]Input{in}).Changed {
		out = append(out, r.Name)
	}
	return out
}

// Compare compares the builds.
func Compare(inputs []Input) Comparison {
	c := Comparison{Seen: map[string]int{}, Untyped: map[string]int{}, Without: map[string][]string{}}
	base, head := map[string]bool{}, map[string]bool{}
	for _, in := range inputs {
		// Without the rules of a build that failed, they would look removed.
		if len(in.failures()) > 0 {
			continue
		}
		for _, side := range []struct {
			runs  []Run
			rules map[string]bool
		}{{in.Base, base}, {in.Head, head}} {
			for _, r := range side.runs {
				for _, name := range r.Output.Rules {
					side.rules[name] = true
				}
			}
		}
	}
	// A rule that one build lacks is a difference between the rules, which the
	// comparison of the options shows.
	both := func(rule string) bool { return base[rule] && head[rule] }
	for name := range base {
		if !head[name] {
			c.Removed = append(c.Removed, name)
		}
	}
	for name := range head {
		if !base[name] {
			c.Added = append(c.Added, name)
		}
	}

	rules := map[string]*Rule{}
	for _, in := range inputs {
		// Two jobs can lint one repository, each with a part of the linters.
		if !slices.Contains(c.Inputs, in.Name) {
			c.Inputs = append(c.Inputs, in.Name)
		}
		if len(in.Without) > 0 {
			c.Without[in.Name] = append(c.Without[in.Name], in.Without...)
		}
		if failures := in.failures(); len(failures) > 0 {
			c.Failures = append(c.Failures, failures...)
			continue
		}
		if n := len(in.Head[0].Output.Untyped); n > 0 {
			c.Untyped[in.Name] = n
		}
		c.add(rules, in, both)
	}

	for _, name := range slices.Sorted(maps.Keys(rules)) {
		r := rules[name]
		c.Seen[name] = cmp.Or(r.Head, r.Base)
		if len(r.New)+len(r.Lost)+len(r.Messages) > 0 {
			c.Changed = append(c.Changed, *r)
		}
	}
	for name := range base {
		if both(name) && c.Seen[name] == 0 {
			c.Unseen = append(c.Unseen, name)
		}
	}
	for _, names := range [][]string{c.Added, c.Removed, c.Unseen} {
		slices.Sort(names)
	}
	return c
}

func (in Input) failures() []Failure {
	var out []Failure
	for _, build := range []string{"base", "head"} {
		for _, round := range in.rounds() {
			runs := round.Base
			if build == "head" {
				runs = round.Head
			}
			// One run alone cannot tell what differs from run to run. After a failure
			// there is no second one.
			if len(runs) < 2 && !in.Failed() {
				out = append(out, Failure{in.Name, build, "was not linted twice"})
				break
			}
			if i := slices.IndexFunc(runs, func(r Run) bool { return r.Output == nil }); i >= 0 {
				out = append(out, Failure{in.Name, build, cmp.Or(runs[i].Error, "no output")})
				break // the runs of one build usually fail alike
			}
		}
	}
	return out
}

// place is where a rule reports, without the text. The text can depend on the
// other rules that run, which a Repeat leaves out.
type place struct {
	rule, file string
	line       int
}

func (f Finding) place() place { return place{f.Rule, f.File, f.Line} }

// shifts returns the places where the builds differ, with the sign of how many
// findings fewer the head build has.
func (r Repeat) shifts() (at map[place]int, base, head map[Finding]int, unstable map[Finding]bool) {
	base, unstable = stable(r.Base)
	head, more := stable(r.Head)
	maps.Copy(unstable, more)
	at, fewer := map[place]int{}, map[place]int{}
	for _, side := range []struct {
		from, other map[Finding]int
		sign        int
	}{{base, head, 1}, {head, base, -1}} {
		for f, n := range side.from {
			if !unstable[f] && n != side.other[f] {
				fewer[f.place()] += side.sign * n
				at[f.place()] = cmp.Compare(fewer[f.place()], 0)
			}
		}
	}
	return at, base, head, unstable
}

func (c *Comparison) add(rules map[string]*Rule, in Input, both func(rule string) bool) {
	first, base, head, unstable := in.rounds()[0].shifts()
	for _, r := range in.Repeats {
		again, b, h, chance := r.shifts()
		for _, from := range []map[Finding]int{base, head} {
			for f := range from {
				if base[f] == head[f] || !chance[f] && cmp.Compare(b[f], h[f]) == cmp.Compare(base[f], head[f]) {
					continue
				}
				if sign, ok := again[f.place()]; !ok || sign != first[f.place()] {
					unstable[f] = true
				}
			}
		}
	}
	rule := func(name string) *Rule {
		if rules[name] == nil {
			rules[name] = &Rule{Name: name}
		}
		return rules[name]
	}
	for f := range unstable {
		if both(f.Rule) {
			c.Unstable = append(c.Unstable, Located{in.Name, f})
		}
	}
	sortLocated(c.Unstable)

	lost, added := map[place][]Finding{}, map[place][]Finding{}
	differences := func(from, other map[Finding]int, count func(*Rule) *int, to map[place][]Finding) {
		for f, n := range from {
			if unstable[f] || !both(f.Rule) {
				continue
			}
			*count(rule(f.Rule)) += n
			for range n - other[f] {
				to[f.place()] = append(to[f.place()], f)
			}
		}
	}
	differences(base, head, func(r *Rule) *int { return &r.Base }, lost)
	differences(head, base, func(r *Rule) *int { return &r.Head }, added)

	for p, before := range lost {
		after := added[p]
		slices.SortFunc(before, compare)
		slices.SortFunc(after, compare)
		r := rule(p.rule)
		n := min(len(before), len(after))
		for i := range n {
			r.Messages = append(r.Messages, Message{Located{in.Name, before[i]}, after[i].Text})
		}
		r.Lost = append(r.Lost, located(in.Name, before[n:])...)
		added[p] = after[n:]
	}
	for p, after := range added {
		r := rule(p.rule)
		r.New = append(r.New, located(in.Name, after)...)
	}
	for _, r := range rules {
		sortLocated(r.New)
		sortLocated(r.Lost)
		slices.SortFunc(r.Messages, func(a, b Message) int {
			return cmp.Or(compareLocated(a.Located, b.Located), cmp.Compare(a.After, b.After))
		})
	}
}

// stable counts the findings that all runs report equally often, and returns the
// others.
func stable(runs []Run) (counts map[Finding]int, unstable map[Finding]bool) {
	counts, unstable = map[Finding]int{}, map[Finding]bool{}
	for i, r := range runs {
		now := map[Finding]int{}
		for _, f := range r.Output.Findings {
			now[f]++
		}
		for _, fs := range []map[Finding]int{now, counts} {
			for f := range fs {
				if i > 0 && counts[f] != now[f] {
					unstable[f] = true
				}
			}
		}
		for f, n := range now {
			counts[f] = max(counts[f], n)
		}
	}
	return counts, unstable
}

func located(input string, fs []Finding) []Located {
	out := make([]Located, len(fs))
	for i, f := range fs {
		out[i] = Located{input, f}
	}
	return out
}

func compare(a, b Finding) int {
	return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Text, b.Text))
}

func compareLocated(a, b Located) int {
	return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Input, b.Input), compare(a.Finding, b.Finding))
}

func sortLocated(fs []Located) { slices.SortFunc(fs, compareLocated) }

// TestCode is a directory of upstream test code to lint, as a build of golyze
// finds it.
type TestCode struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	// GOPATH is set for code without a go.mod, whose imports are relative to
	// the directory src of this one. Dir is that directory then.
	GOPATH string `json:"gopath,omitempty"`
	// Linters are those with rules from the module. The others can fail on code
	// that was not written for them.
	Linters []string `json:"linters"`
}
