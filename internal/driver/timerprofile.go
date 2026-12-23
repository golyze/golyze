package driver

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// workLabel is the pprof label that says which Work a sample is of. The
// goroutines that an analyzer starts inherit it.
const workLabel = "work"

// cutStack is the number of frames from which a stack may lack its outermost
// ones: runtime/pprof records 64, some of which it shows as none or as two.
const cutStack = 60

var runAnalyzerName = runtime.FuncForPC(reflect.ValueOf(runAnalyzer).Pointer()).Name()

// AddProfile adds the CPU time of the goroutines that analyzers started, from
// a CPU profile, in the format of runtime/pprof, of the runs so far. A profile
// has a sample per 10ms of CPU time, too few for most analyzers, so only what
// the clock of the calling thread misses is taken from it.
func (t *Timer) AddProfile(profile []byte) error {
	samples, err := readSamples(profile, workLabel)
	if err != nil {
		return err
	}
	type cpu struct{ called, started, unknown time.Duration }
	by := map[string]*cpu{}
	for _, s := range samples {
		c := by[s.label]
		if c == nil {
			c = &cpu{}
			by[s.label] = c
		}
		switch outermost := s.stack[len(s.stack)-1]; {
		case slices.Contains(s.stack, runAnalyzerName):
			c.called += s.cpu
		case len(s.stack) >= cutStack || strings.HasPrefix(outermost, "runtime."):
			// The runtime's own stack, as in an allocation, does not lead
			// back to the goroutine.
			c.unknown += s.cpu
		default:
			c.started += s.cpu
		}
	}
	for _, w := range t.Works() {
		if c := by[w.label]; c != nil && c.started > 0 {
			share := float64(c.started) / float64(c.started+c.called)
			t.add(w, 0, c.started+time.Duration(share*float64(c.unknown)))
		}
	}
	return nil
}

type sample struct {
	label string
	cpu   time.Duration
	stack []string // the names of the functions, the innermost first
}

// readSamples returns the samples of a CPU profile that have a label with the
// key. See https://github.com/google/pprof/blob/main/proto/profile.proto for
// the numbers of the fields.
func readSamples(profile []byte, key string) ([]sample, error) {
	z, err := gzip.NewReader(bytes.NewReader(profile))
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(z)
	if err != nil {
		return nil, err
	}
	var texts []string
	functions := map[uint64]uint64{}   // the index of the name, by id
	locations := map[uint64][]uint64{} // ids of functions
	type raw struct {
		locations, values []uint64
		labels            [][2]uint64
	}
	var raws []raw
	err = eachField(b, func(num protowire.Number, _ uint64, b []byte) error {
		switch num {
		case 2: // sample
			raws = append(raws, raw{})
			at := &raws[len(raws)-1]
			return eachField(b, func(num protowire.Number, v uint64, b []byte) (err error) {
				switch num {
				case 1:
					at.locations, err = appendNumbers(at.locations, v, b)
				case 2:
					at.values, err = appendNumbers(at.values, v, b)
				case 3:
					var l [2]uint64
					err = eachField(b, func(num protowire.Number, v uint64, _ []byte) error {
						if num == 1 || num == 2 {
							l[num-1] = v
						}
						return nil
					})
					at.labels = append(at.labels, l)
				}
				return err
			})
		case 4: // location
			var id uint64
			var lines []uint64
			err := eachField(b, func(num protowire.Number, v uint64, b []byte) error {
				switch num {
				case 1:
					id = v
				case 4:
					return eachField(b, func(num protowire.Number, v uint64, _ []byte) error {
						if num == 1 {
							lines = append(lines, v)
						}
						return nil
					})
				}
				return nil
			})
			locations[id] = lines
			return err
		case 5: // function
			var f [2]uint64
			err := eachField(b, func(num protowire.Number, v uint64, _ []byte) error {
				if num == 1 || num == 2 {
					f[num-1] = v
				}
				return nil
			})
			functions[f[0]] = f[1]
			return err
		case 6: // string_table
			texts = append(texts, string(b))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	text := func(i uint64) string {
		if i < uint64(len(texts)) {
			return texts[i]
		}
		return ""
	}
	var out []sample
	for _, r := range raws {
		for _, l := range r.labels {
			if text(l[0]) != key || len(r.values) == 0 {
				continue
			}
			s := sample{label: text(l[1]), cpu: time.Duration(r.values[len(r.values)-1])}
			for _, loc := range r.locations {
				for _, f := range locations[loc] {
					s.stack = append(s.stack, text(functions[f]))
				}
			}
			if len(s.stack) > 0 {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// appendNumbers appends a repeated number, which is packed into b or alone.
func appendNumbers(to []uint64, v uint64, b []byte) ([]uint64, error) {
	if b == nil {
		return append(to, v), nil
	}
	for len(b) > 0 {
		v, n := protowire.ConsumeVarint(b)
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		to, b = append(to, v), b[n:]
	}
	return to, nil
}

// eachField calls f with the fields of a message: the number of one that is a
// number, and the bytes of any other.
func eachField(b []byte, f func(num protowire.Number, v uint64, b []byte) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		var v uint64
		var text []byte
		switch typ {
		case protowire.VarintType:
			v, n = protowire.ConsumeVarint(b)
		case protowire.BytesType:
			text, n = protowire.ConsumeBytes(b)
		default:
			return errors.New("not a profile of runtime/pprof")
		}
		if n < 0 {
			return protowire.ParseError(n)
		}
		if err := f(num, v, text); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}
