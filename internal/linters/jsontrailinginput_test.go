package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

const jsonTrailingCases = `package a

import (
	"encoding/json"
	"errors"
	"io"
)

func one(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() { // want "call Token and expect io.EOF"
		return errors.New("more than one value")
	}
	return nil
}

func inClosure(r io.Reader, v any) func() bool {
	return func() bool {
		d := json.NewDecoder(r)
		return d.Decode(v) == nil && !d.More() // want "call Token and expect io.EOF"
	}
}

func eachReader(rs []io.Reader, v any) bool {
	for _, r := range rs {
		d := json.NewDecoder(r)
		if d.Decode(v) != nil || d.More() { // want "call Token and expect io.EOF"
			return false
		}
	}
	return true
}

func token(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("more than one value")
	}
	return nil
}

func second(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	err := d.Decode(v)
	if err == nil && d.More() {
		err = d.Decode(v)
	}
	return err
}

func stream(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	for d.More() {
		if err := d.Decode(v); err != nil {
			return err
		}
	}
	return nil
}

func doWhile(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	for {
		if err := d.Decode(v); err != nil {
			return err
		}
		if !d.More() {
			return nil
		}
	}
}

func array(r io.Reader, v any) (bool, error) {
	d := json.NewDecoder(r)
	if err := delim(d, '['); err != nil {
		return false, err
	}
	err := d.Decode(v)
	return d.More(), err
}

func delim(d *json.Decoder, want json.Delim) error {
	if t, err := d.Token(); err != nil || t != want {
		return errors.New("unexpected token")
	}
	return nil
}

type reader struct{ d *json.Decoder }

func (r *reader) next(v any) (bool, error) {
	err := r.d.Decode(v)
	return r.d.More(), err
}

func param(d *json.Decoder, v any) (bool, error) {
	err := d.Decode(v)
	return d.More(), err
}

func step(r io.Reader, v any) func() bool {
	d := json.NewDecoder(r)
	return func() bool { return d.Decode(v) == nil && d.More() }
}

func rest(r io.Reader, v any) (io.Reader, bool) {
	d := json.NewDecoder(r)
	_ = d.Decode(v)
	return d.Buffered(), d.More()
}

func offset(data []byte, r io.Reader, v any) bool {
	d := json.NewDecoder(r)
	return d.Decode(v) == nil && (d.More() || len(data[d.InputOffset():]) > 0)
}

func again(r io.Reader, v any) error {
	d := json.NewDecoder(r)
next:
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		goto next
	}
	return nil
}
`

func TestJSONTrailingInput(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{"a/a.go": jsonTrailingCases})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	analysistest.Run(t, dir, jsonTrailingInputCheck().Analyzer, "a")
}
