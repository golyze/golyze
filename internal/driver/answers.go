package driver

import (
	"bytes"
	"fmt"
	"go/types"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
)

// answers has what analyzers were told about the functions of one package, by question:
// a nil fact when there is none. What the answers are depends on the sources of the
// package and of those it imports only, so a later run with the same ones reads them.
type answers struct {
	kept, found map[string]analysis.Fact
}

// question names what is asked by where obj is declared, or is "" when that is unknown.
func (d *onDemand) question(a *analysis.Analyzer, on *node, obj types.Object, want analysis.Fact) string {
	if p := on.unit.Pkg; d.o.Answers == nil || p.Standard || p.Cgo {
		return ""
	}
	f := d.o.Fset.File(obj.Pos())
	if f == nil {
		return ""
	}
	result, rough := -1, false
	if w, ok := want.(interface{ Wanted() (int, bool) }); ok {
		result, rough = w.Wanted()
	}
	return fmt.Sprintf("%s %s %d %d %t %s", factType(a), reflect.TypeOf(want), f.Offset(obj.Pos()), result, rough, filepath.Base(f.Name()))
}

// answersOf returns the answers about on, with those of earlier runs.
func (d *onDemand) answersOf(on *node) *answers {
	st := on.askedOf()
	st.keptOnce.Do(func() {
		st.answers = &answers{found: map[string]analysis.Fact{}}
		st.answers.decode(d.o.Answers(on.unit.Pkg))
	})
	return st.answers
}

// answered is fact for a question that no other one leads to.
func (d *onDemand) answered(a *analysis.Analyzer, on *node, obj types.Object, want analysis.Fact, find func() (analysis.Fact, bool)) (analysis.Fact, bool) {
	q := d.question(a, on, obj, want)
	if q == "" {
		return find()
	}
	all, st := d.answersOf(on), on.askedOf()
	f, ok := all.kept[q]
	if !ok {
		st.mu.Lock()
		f, ok = all.found[q]
		st.mu.Unlock()
	}
	if ok {
		return f, f != nil
	}
	if f, ok = find(); !ok {
		f = nil
	}
	st.mu.Lock()
	all.found[q] = f
	st.mu.Unlock()
	return f, ok
}

// keepAnswers hands over the answers for later runs, once the analyzers are done.
func (d *onDemand) keepAnswers(nodes map[*load.Package]*node) {
	if d.o.KeepAnswers == nil {
		return
	}
	for p, n := range nodes {
		if n.asked == nil || n.asked.answers == nil || len(n.asked.answers.found) == 0 {
			continue
		}
		if data := n.asked.answers.encode(); data != nil {
			d.o.KeepAnswers(p, data)
		}
	}
}

// encode returns the questions without a fact, a line for each, an empty line, the others,
// an empty line, and their facts.
func (s *answers) encode() []byte {
	all := maps.Clone(s.kept)
	if all == nil {
		all = map[string]analysis.Fact{}
	}
	maps.Copy(all, s.found)
	var none, some []string
	for q, f := range all {
		if f == nil {
			none = append(none, q)
		} else {
			some = append(some, q)
		}
	}
	slices.Sort(none)
	slices.Sort(some)
	out := []byte(strings.Join(none, "\n") + "\n\n" + strings.Join(some, "\n") + "\n\n")
	if len(some) == 0 {
		return out
	}
	facts := make([]gobFact, len(some))
	for i, q := range some {
		facts[i].Fact = all[q]
	}
	data, _, err := encodeList(facts, nil)
	if err != nil {
		return nil
	}
	return append(out, data...)
}

// decode reads what encode wrote; of anything else it takes nothing.
func (s *answers) decode(data []byte) {
	none, rest, ok := bytes.Cut(data, []byte("\n\n"))
	some, encoded, ok2 := bytes.Cut(rest, []byte("\n\n"))
	if !ok || !ok2 {
		return
	}
	kept := map[string]analysis.Fact{}
	for q := range strings.SplitSeq(string(none), "\n") {
		kept[q] = nil
	}
	if len(encoded) > 0 {
		facts, err := decodeList(bytes.NewReader(encoded))
		questions := strings.Split(string(some), "\n")
		if err != nil || len(facts) != len(questions) {
			return
		}
		for i, q := range questions {
			kept[q] = facts[i].Fact
		}
	}
	s.kept = kept
}
