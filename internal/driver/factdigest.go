package driver

import (
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"encoding/gob"
	"fmt"
	"math"
	"reflect"
	"slices"

	"golang.org/x/tools/go/analysis"
)

var (
	gobEncoder      = reflect.TypeFor[gob.GobEncoder]()
	binaryMarshaler = reflect.TypeFor[encoding.BinaryMarshaler]()
)

// appendFact appends what gob sends of a fact in a form that is the same in
// every process: a map sorted, and no type numbers. Whatever changes the
// decoded fact must change it, so it follows gob's choice of what to send:
// exported fields that are no channels or functions, and what a value's own
// GobEncode or MarshalBinary returns. The bytes of a GobEncode that uses gob
// itself can differ between processes; importers are then checked again
// without need.
func appendFact(b []byte, fact analysis.Fact) (out []byte, err error) {
	err = caught(func() error {
		out, err = appendValue(b, reflect.ValueOf(fact))
		return err
	})
	return out, err
}

func appendString(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func appendValue(b []byte, v reflect.Value) ([]byte, error) {
	t := v.Type()
	for _, enc := range []reflect.Type{gobEncoder, binaryMarshaler} {
		self := v
		if !t.Implements(enc) {
			if t.Kind() == reflect.Pointer || !v.CanAddr() || !reflect.PointerTo(t).Implements(enc) {
				continue
			}
			self = v.Addr()
		}
		// gob sends no zero value, and calling one's method can panic.
		if v.IsZero() {
			return append(b, 0), nil
		}
		var data []byte
		var err error
		if enc == gobEncoder {
			data, err = self.Interface().(gob.GobEncoder).GobEncode()
		} else {
			data, err = self.Interface().(encoding.BinaryMarshaler).MarshalBinary()
		}
		return appendString(append(b, 1), string(data)), err
	}
	var err error
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return append(b, 0), nil
		}
		b = append(b, 1)
		if v.Kind() == reflect.Interface {
			et := v.Elem().Type()
			b = appendString(appendString(b, et.PkgPath()), et.String())
		}
		return appendValue(b, v.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !sent(t.Field(i)) {
				continue
			}
			if b, err = appendValue(b, v.Field(i)); err != nil {
				return nil, err
			}
		}
		return b, nil
	case reflect.Slice, reflect.Array:
		b = binary.AppendUvarint(b, uint64(v.Len()))
		if v.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			return append(b, v.Bytes()...), nil
		}
		for i := range v.Len() {
			if b, err = appendValue(b, v.Index(i)); err != nil {
				return nil, err
			}
		}
		return b, nil
	case reflect.Map:
		// gob sends an empty map, and not a nil one.
		if v.IsNil() {
			return append(b, 0), nil
		}
		b = append(b, 1)
		sums := make([][sha256.Size]byte, 0, v.Len())
		for it := v.MapRange(); it.Next(); {
			entry, err := appendValue(nil, it.Key())
			if err != nil {
				return nil, err
			}
			if entry, err = appendValue(entry, it.Value()); err != nil {
				return nil, err
			}
			sums = append(sums, sha256.Sum256(entry))
		}
		slices.SortFunc(sums, func(x, y [sha256.Size]byte) int { return slices.Compare(x[:], y[:]) })
		b = binary.AppendUvarint(b, uint64(len(sums)))
		for _, s := range sums {
			b = append(b, s[:]...)
		}
		return b, nil
	case reflect.String:
		return appendString(b, v.String()), nil
	case reflect.Bool:
		if v.Bool() {
			return append(b, 1), nil
		}
		return append(b, 0), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return binary.AppendVarint(b, v.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return binary.AppendUvarint(b, v.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return binary.LittleEndian.AppendUint64(b, math.Float64bits(v.Float())), nil
	case reflect.Complex64, reflect.Complex128:
		c := v.Complex()
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(real(c)))
		return binary.LittleEndian.AppendUint64(b, math.Float64bits(imag(c))), nil
	}
	return nil, fmt.Errorf("gob does not encode a %s", t)
}

// sent reports whether gob sends a struct's field.
func sent(f reflect.StructField) bool {
	t := f.Type
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return f.IsExported() && t.Kind() != reflect.Chan && t.Kind() != reflect.Func
}
