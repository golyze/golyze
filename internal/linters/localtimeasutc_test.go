package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

const localTimeCases = `package a

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"time"
)

func example(h http.Header) {
	h.Set("Date", time.Now().Format(http.TimeFormat)) // want "^the layout says GMT, but this is local time: call .UTC\\(\\) first, after looking for code that already makes up for the offset$"
}

func converted(h http.Header) {
	h.Set("Date", time.Now().UTC().Format(http.TimeFormat))
	h.Set("Date", time.Now().In(time.UTC).Format(http.TimeFormat))
}

func layouts() {
	t := time.Now()
	_ = t.Format("2006-01-02T15:04:05Z07:00")
	_ = t.Format("2006-01-02T15:04:05Z0700")
	_ = t.Format(time.RFC3339)
	_ = t.Format(time.RFC1123)
	_ = t.Format("2006-01-02T15:04:05Z")    // want "says Z,"
	_ = t.Format("2006-01-02 15:04 UTC")    // want "says UTC,"
	_ = t.AppendFormat(nil, "15:04:05.000Z") // want "says Z,"
}

func unknownLayout(layout string) string { return time.Now().Format(layout) }

const stamp = "20060102150405Z"

func sources(fi os.FileInfo, d fs.DirEntry, sec int64) {
	_ = time.Unix(sec, 0).Format(stamp) // want "says Z"
	_ = fi.ModTime().Format(stamp)      // want "says Z"
	info, _ := d.Info()
	m := info.ModTime()
	_ = m.Add(time.Hour).Truncate(time.Second).Round(time.Second).AddDate(0, 0, 1).Format(stamp) // want "says Z"
	_ = time.UnixMilli(sec).Format(stamp)
	_ = time.Time{}.Format(stamp)
}

func parameter(t time.Time) {
	_ = t.Format(stamp)
	if t.IsZero() {
		t = time.Now()
	}
	_ = t.Format(stamp)
}

func mixed(s string, utc bool) {
	t := time.Now()
	if utc {
		t = t.UTC()
	}
	_ = t.Format(stamp)
	u := time.Now()
	u, _ = time.Parse(stamp, s)
	_ = u.Format(stamp)
	var v time.Time
	v = time.Now()
	_ = v.Format(stamp) // want "says Z"
	var zero time.Time
	_ = zero.Format(stamp)
}

func taken(b []byte, ch chan time.Time, any0 any, all []time.Time) {
	t := time.Now()
	set(&t)
	_ = t.Format(stamp)
	u := time.Now()
	_ = u.UnmarshalText(b)
	_ = u.Format(stamp)
	v := time.Now()
	v = <-ch
	_ = v.Format(stamp)
	w := time.Now()
	for _, w = range all {
	}
	_ = w.Format(stamp)
	switch x := any0.(type) {
	case time.Time:
		_ = x.Format(stamp)
		x = time.Now()
		_ = x.Format(stamp)
	}
}

func set(*time.Time) {}

type server struct {
	started, mixed, tested, decodedElsewhere time.Time
	Started                                  time.Time
}

func newServer() *server { return &server{started: time.Now(), mixed: time.Now()} }

func (s *server) reset(t time.Time) { s.mixed = t }

func (s *server) show() {
	s.Started = time.Now()
	_ = s.started.Format(stamp) // want "says Z"
	_ = s.Started.Format(stamp) // want "says Z"
	_ = s.mixed.Format(stamp)
	_ = s.tested.Format(stamp)
	_ = s.decodedElsewhere.Format(stamp)
}

type positional struct{ at time.Time }

var positions = []*positional{{time.Now()}}

func (p positional) show() string { return p.at.Format(stamp) } // want "says Z"

type record struct {
	Created time.Time
	Nested  []struct{ At time.Time }
	private time.Time
}

func decode(b []byte) {
	r := &record{Created: time.Now(), private: time.Now()}
	r.Nested = append(r.Nested, struct{ At time.Time }{At: time.Now()})
	_ = json.Unmarshal(b, r)
	_ = r.Created.Format(stamp)
	_ = r.Nested[0].At.Format(stamp)
	_ = r.private.Format(stamp) // want "says Z"
}

type scanned struct{ At time.Time }

func scan(b []byte) string {
	var s scanned
	s.At = time.Now()
	into(b, &s)
	return s.At.Format(stamp)
}

func into[T any](b []byte, v *T) {}

type converted1 struct{ at time.Time }
type converted2 struct{ at time.Time }

func convert(c converted2) string {
	a := converted1(c)
	a.at = time.Now()
	return a.at.Format(stamp)
}

type embedded struct{ time.Time }

func (e *embedded) show() {
	e.Time = time.Now()
	_ = e.Format(stamp)          // want "says Z"
	_ = e.Add(1).Format(stamp)   // want "says Z"
}

var booted = time.Now()

func global() string { return booted.Format(stamp) } // want "says Z"

func now() time.Time { return time.Now() }

func either(ok bool) (time.Time, error) {
	if !ok {
		return time.Time{}, nil
	}
	return now(), nil
}

func forwarded() (time.Time, error) { return either(true) }

func named() (t time.Time) {
	t = time.Now()
	return
}

func namedReturn() (t time.Time) {
	defer func() { _ = t.Format(stamp) }()
	t = time.Now()
	return time.Now().UTC()
}

func utc() time.Time { return time.Now().UTC() }

func pick[T any](v T) T { return v }

type clock interface{ Now() time.Time }

func results(c clock) {
	_ = now().Format(stamp) // want "says Z"
	t, _ := forwarded()
	_ = t.Format(stamp)     // want "says Z"
	_ = named().Format(stamp) // want "says Z"
	_ = utc().Format(stamp)
	_ = c.Now().Format(stamp)
	_ = pick(time.Now().UTC()).Format(stamp)
	u := time.Now()
	u = pick(u)
	_ = u.Format(stamp)
}

func loop(d time.Duration) {
	t := time.Now()
	t = t.Add(d)
	_ = t.Format(stamp) // want "says Z"
}

type box[T any] struct{ v T }

func (b *box[T]) set(v T) { b.v = v }

type tree map[string]tree

type list []list

type pointer *pointer

type chain[T any] struct{ Next *chain[T] }

func recursive(t tree, l list, p pointer, c *chain[int]) {
	_ = json.NewEncoder(nil).Encode(t)
	_, _, _ = any(l), any(p), any(c)
}

type made struct{ At time.Time }

func decodeInto[T any](b []byte) (v T) { return }

func genericDecode(b []byte) {
	m := made{At: time.Now()}
	d := decodeInto[made](b)
	_ = d.At.Format(stamp)
	_ = m.At.Format(stamp)
}

type viaVariable struct{ At time.Time }
type viaConversion struct{ At time.Time }
type viaField struct{ At time.Time }
type viaElement struct{ At time.Time }
type viaReturn struct{ At time.Time }

type envelope struct{ Data any }

func boxed() any {
	r := &viaReturn{At: time.Now()}
	_ = r.At.Format(stamp)
	return r
}

func box2(b []byte) {
	v := &viaVariable{At: time.Now()}
	var dst any = v
	_ = json.Unmarshal(b, dst)
	_ = v.At.Format(stamp)
	c := &viaConversion{At: time.Now()}
	_ = json.Unmarshal(b, any(c))
	_ = c.At.Format(stamp)
	f := &viaField{At: time.Now()}
	_ = json.Unmarshal(b, &envelope{Data: f})
	_ = f.At.Format(stamp)
	e := &viaElement{At: time.Now()}
	_ = []any{e}
	_ = e.At.Format(stamp)
}

func anonymous() {
	var a struct{ at time.Time }
	a.at = time.Now()
	var b struct{ at time.Time }
	b.at = time.Now().UTC()
	a = b
	_ = a.at.Format(stamp)
}

type stored struct{ At time.Time }

type store[T any] struct{}

func (store[T]) get() (v T) { return }

type listed struct{ At time.Time }

func decodeAll[T any](out *[]T) {}

func generics() {
	s := stored{At: time.Now()}
	_ = s.At.Format(stamp)
	d := store[stored]{}.get()
	_ = d.At.Format(stamp)
	all := []listed{{At: time.Now()}}
	decodeAll(&all)
	_ = all[0].At.Format(stamp)
}

type sorted struct{ At time.Time }

func order() {
	s := []*sorted{{At: time.Now()}}
	slices.SortFunc(s, func(a, b *sorted) int { return 0 })
	_ = s[0].At.Format(stamp) // want "says Z"
}

func generic() string {
	b := &box[time.Time]{v: time.Now()}
	return b.v.Format(stamp)
}
`

const localTimeTestCases = `package a

import "time"

func inTest() {
	s := newServer()
	s.tested = time.Now()
	_ = time.Now().Format(stamp)
}
`

const localTimeZoneCases = `package b

import "time"

func init() { time.Local = time.UTC }

func now() string { return time.Now().Format("15:04Z") }
`

func TestLocalTimeAsUTC(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{"a/a.go": localTimeCases, "a/a_test.go": localTimeTestCases, "b/b.go": localTimeZoneCases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	analysistest.Run(t, dir, localTimeAsUTCCheck().Analyzer, "a", "b")
}
