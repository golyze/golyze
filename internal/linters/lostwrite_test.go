package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

const lostWriteCases = `package a

type sub struct {
	ch      chan struct{}
	backlog int
}

func record(int) {}

func issue(subs map[string]sub, tasks int) {
	for _, s := range subs {
		select {
		case s.ch <- struct{}{}:
			record(s.backlog)
		default:
			s.backlog += tasks // want "s is a copy that nothing reads after this, so the change to s.backlog is lost"
		}
	}
}

func storedBack(subs map[string]sub, tasks int) {
	for k, s := range subs {
		select {
		case s.ch <- struct{}{}:
			record(s.backlog)
		default:
			s.backlog += tasks
			subs[k] = s
		}
	}
}

type tag struct {
	key, value string
	n          int
	arr        [2]int
	list       []int
	m          map[string]int
	next       *tag
}

type outer struct {
	tag
	in  tag
	ptr *embedded
	*deep
}

type embedded struct{ x int }
type deep struct{ y int }

func (t tag) valueReceiver() {
	t.n = 1 // want "t is a copy"
}

func (t tag) returned() tag {
	t.n = 1
	return t
}

func (t *tag) pointerReceiver() {
	t.n = 1
}

func parameter(t tag) {
	t.n++ // want "change to t.n is lost"
}

func locals(tags []tag, m map[string]tag, p *tag, x any, ch chan tag) {
	a := tags[0]
	a.key = "a" // want "change to a.key is lost"

	b := m["b"]
	b.arr[0] = 1 // want "change to b.arr.0. is lost"

	c := *p
	c.key = "c"
	c.value = "c" // want "change to c.value is lost"

	d, ok := m["d"]
	_ = ok
	d.key = "d" // want "change to d.key is lost"

	var e = <-ch
	e.key = "e" // want "change to e.key is lost"

	switch f := x.(type) {
	case tag:
		f.n = 1 // want "change to f.n is lost"
	}

	var g tag
	g = tags[1]
	g.n = 1 // want "change to g.n is lost"
}

func branches(tags []tag, yes bool) {
	a := tags[0]
	if yes {
		a.n = 1 // want "change to a.n is lost"
	} else {
		a.key = "" // want "change to a.key is lost"
	}
}

func overwritten(tags []tag) string {
	a := tags[0]
	a.key = "x" // want "change to a.key is lost"
	a = tags[1]
	return a.key
}

func inLoop(tags []tag) {
	for i := range tags {
		t := tags[i]
		t.n = i // want "change to t.n is lost"
	}
	for _, t := range tags {
		t.n = 1 // want "change to t.n is lost"
	}
}

func reads(tags []tag, p *tag) (out []tag) {
	a := tags[0]
	a.n = 1
	out = append(out, a)

	b := tags[0]
	b.n = 1
	record(b.n)

	c := tags[0]
	for range 3 {
		record(c.n)
		c.n = 1
	}

	d := tags[0]
	d.n = 1
	d.valueReceiver()

	e := tags[0]
	e.n = 1
	*p = e

	f := tags[0]
	f.n = 1
	record(len(f.list))
	return
}

func throughPointers(tags []tag, outers []outer) {
	for _, t := range tags {
		t.list[0] = 1
		t.m["a"] = 1
		t.next.n = 1
	}
	for _, o := range outers {
		o.ptr.x = 1
		o.y = 1
	}
	for _, o := range outers {
		o.n = 1 // want "change to o.n is lost"
	}
	for _, o := range outers {
		o.in.arr[1] = 1 // want "change to o.in.arr.1. is lost"
	}
	for _, p := range []*tag{} {
		p.n = 1
	}
}

func notCopies() {
	a := tag{}
	a.n = 1
	var b tag
	b.n = 1
}

func named(tags []tag) (t tag) {
	t = tags[0]
	t.n = 1
	return
}

var global tag

func globals() {
	global.n = 1
}

func use(*tag)      {}
func useInt(*int)   {}
func useAny(any)    {}
func set(t *tag)    { t.n = 1 }
func setBoth(t *tag) {
	(*t).key = ""
	set(t)
	t.setValue("")
	useNothing := 0
	_ = useNothing
}
func (t *tag) setValue(v string) { t.value = v }
func (t *tag) reset()            { *t = tag{} }
func (t *tag) inc()              { t.n++; t.arr[0] += 1 }
func (t *tag) get() int          { return t.n }
func (t *tag) add(v int)         { t.list = append(t.list, v) }
func (t *tag) link()             { t.next.n = 1 }
func (t *tag) keep()             { global.next = t; t.n = 1 }
func (t *tag) later() func()     { return func() { t.n = 1 } }
func (t *tag) nothing()          {}
func (t *tag) recurse()          { t.n = 1; t.recurse() }
func (t *embedded) set()         { t.x = 1 }

var shared tag

func redirect(t **tag) { *t = &shared }
func setShared(t *tag) {
	redirect(&t)
	t.n = 1
}
func (t *tag) counted() {
	t.n++
	shared.n++
}

func sideEffects(tags []tag) {
	a := tags[0]
	setShared(&a)

	b := tags[0]
	b.counted() // want "what b.counted writes to it is lost"
}

type iface interface{ setValue(string) }

func calls(tags []tag, outers []outer) {
	a := tags[0]
	a.setValue("a") // want "so what a.setValue writes to it is lost"

	b := tags[0]
	b.reset() // want "what b.reset writes to it is lost"

	c := tags[0]
	setBoth(&c) // want "what setBoth writes to it is lost"

	d := tags[0]
	d.inc() // want "what d.inc writes to it is lost"

	e := outers[0]
	e.setValue("e") // want "what e.setValue writes to it is lost"

	f := outers[0]
	f.in.setValue("f") // want "what f.in.setValue writes to it is lost"

	g := tags[0]
	set((&g)) // want "what set writes to it is lost"

	h := tags[0]
	h.n = 1
	h.setValue("h") // want "what h.setValue writes to it is lost"

	i := tags[0]
	i.setValue("i")
	record(i.n)

	j := outers[0]
	j.ptr.set()
}

func silentCalls(tags []tag, x iface) {
	a := tags[0]
	a.n = 1
	use(&a)

	b := tags[0]
	b.n = 1
	b.get()

	c := tags[0]
	c.add(1)

	d := tags[0]
	d.link()

	e := tags[0]
	e.keep()

	f := tags[0]
	f.later()

	g := tags[0]
	g.n = 1
	g.nothing()

	h := tags[0]
	h.recurse()

	i := tags[0]
	i.n = 1
	useInt(&i.n)

	j := tags[0]
	j.n = 1
	useAny(&j)

	k := tags[0]
	k.n = 1
	fn := k.setValue
	fn("")

	l := tags[0]
	l.n = 1
	(*tag).setValue(&l, "")
}

func addresses(tags []tag) *tag {
	a := tags[0]
	p := &a
	a.n = 1
	record(p.n)

	b := tags[0]
	s := b.arr[:]
	b.arr[0] = 1
	record(s[0])

	c := tags[0]
	c.n = 1
	return &c
}

func later(tags []tag) {
	a := tags[0]
	f := func() { record(a.n) }
	a.n = 1
	f()

	b := tags[0]
	defer func() { record(b.n) }()
	b.n = 1

	c := tags[0]
	defer record(c.n)
	c.n = 1

	d := tags[0]
	go func() { record(d.n) }()
	d.n = 1

	e := tags[0]
	func() { e.n = 1 }()

	func() {
		g := tags[0]
		g.n = 1 // want "change to g.n is lost"
	}()
}
`

const lostWriteOrder = `package a

type cfg struct{ n, m int }

func (c *cfg) fill() error { c.n = 1; return nil }
func (c *cfg) set(int)     { c.m = 1 }

func returned(all []cfg) (cfg, error) {
	c := all[0]
	return c, c.fill()
}

func argument(all []cfg) {
	c := all[0]
	c.set(c.n) // want "what c.set writes to it is lost"
}

func beside(all []cfg) int {
	c := all[0]
	return c.n + sum(c.fill())
}

func sum(error) int { return 0 }

func chosen(all []cfg, ch chan cfg, out chan int) {
	c := all[0]
	c.n = 1
	select {
	case c = <-ch:
	default:
	}
	out <- c.n

	for {
		d := all[1]
		select {
		case d = <-ch:
			d.n++ // want "change to d.n is lost"
		case out <- 0:
		}
		if len(out) > 0 {
			break
		}
	}

	e := all[2]
	for {
		select {
		case e = <-ch:
			e.n++
		case out <- e.n:
		}
	}
}

func noIteration(all []cfg) cfg {
	best := all[0]
	best.n = 99
	for _, best = range all[1:] {
		break
	}
	return best
}

func parenthesized(all []cfg) cfg {
	best := all[0]
	best.n = 99
	for _, (best) = range all[1:] {
		break
	}
	return best
}

func received(all []cfg, ch chan cfg) {
	out := []cfg{{}, {}}
	c := all[0]
	select {
	case out[c.n+sum(c.fill())] = <-ch:
	}
}

func overwrittenEach(all []cfg) {
	c := all[0]
	c.n = 1 // want "change to c.n is lost"
	for _, c = range all {
		c.n = 2 // want "change to c.n is lost"
	}
}

func blankLabels(all []cfg) {
	var c cfg
_:
	c = all[0]
	if len(all) > 1 {
		println("x")
	}
	c.n = 42
_:
	println(c.n)
}

func looped(all []cfg) {
	c := all[0]
	for range 3 {
		c.n = 1
		c.m = 2 // want "change to c.m is lost"
	}
}

func indexed(all []struct{ a [2]int }) {
	c := all[0]
	/* want "so the change to c is lost" */ c.a[len(` + "`x\n`" + `)&1] = 1
}
`

func TestLostWriteOrder(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{"a/a.go": lostWriteOrder})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	analysistest.Run(t, dir, lostWriteCheck().Analyzer, "a")
}

func TestLostWrite(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{"a/a.go": lostWriteCases})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	analysistest.Run(t, dir, lostWriteCheck().Analyzer, "a")
}

// The rule needs no facts, so golyze need not analyze dependencies for it.
func TestLostWriteHasNoFacts(t *testing.T) {
	if facts := lostWriteCheck().Analyzer.FactTypes; len(facts) != 0 {
		t.Errorf("FactTypes = %v", facts)
	}
}
