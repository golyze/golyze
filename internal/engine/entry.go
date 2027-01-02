package engine

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"go/token"
	"reflect"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/load"
)

// entryRest is what few packages have in their entry.
type entryRest struct {
	Shown      []shownDeclaration
	Suppressed issueList
	Uses       []ruleUse
	Foreign    []foreignComment
	Unshown    []Unshown
	TestMain   token.Position
	Headers    []load.Header
}

// encode writes the entry without gob, except for its entryRest. An edited run
// reads the entry of every package, and gob prepares to read the types anew for
// each: that took longer than to open the files, and half of the bytes of an
// entry described types or hashes one byte at a time.
func (e *pkgEntry) encode() ([]byte, error) {
	o := e.Outcome.Outcome
	issues, err := issueList(o.Issues).GobEncode()
	if err != nil {
		return nil, err
	}
	var rest bytes.Buffer
	if r := (entryRest{e.Shown, o.Suppressed, o.Uses, o.Foreign, o.Unshown, o.TestMain, e.Headers}); !reflect.ValueOf(r).IsZero() {
		if err := gob.NewEncoder(&rest).Encode(r); err != nil {
			return nil, err
		}
	}
	var ids []byte
	for _, d := range e.Deps {
		ids = append(ids, d.ID...)
	}
	var b []byte
	blob := func(d []byte) { b = append(binary.AppendUvarint(b, uint64(len(d))), d...) }
	b = append(b, byte(o.Standing), byte(boolInt(e.Own)))
	for _, k := range []cache.Key{e.Surface.API, e.Surface.FactsBeyond, e.Facts.Digest, e.Config} {
		b = append(b, k[:]...)
	}
	blob(ids)
	b = binary.AppendUvarint(b, uint64(len(e.Deps)))
	for _, d := range e.Deps {
		b = binary.AppendUvarint(b, uint64(len(d.ID)))
		b = append(append(b, d.API[:]...), d.FactsDigest[:]...)
	}
	for _, d := range [][]byte{e.Surface.Beyond, e.Facts.Encoded, e.Facts.ByObject, e.Refs, e.Bodies.encode(), e.Outcome.Fixes, issues, []byte(e.Checkout), rest.Bytes()} {
		blob(d)
	}
	return b, nil
}

var errEntry = errors.New("not a cache entry")

// decode reads what encode wrote. The entry holds on to b.
func (e *pkgEntry) decode(b []byte) error {
	bad := false
	take := func(n uint64) []byte {
		if bad || n > uint64(len(b)) {
			bad = true
			return nil
		}
		d := b[:n:n]
		b = b[n:]
		return d
	}
	num := func() uint64 {
		n, k := binary.Uvarint(b)
		if k <= 0 {
			bad = true
			return 0
		}
		b = b[k:]
		return n
	}
	blob := func() []byte {
		if d := take(num()); len(d) > 0 {
			return d
		}
		return nil
	}
	o := &e.Outcome.Outcome
	if s := take(2); !bad {
		o.Standing, e.Own = standing(s[0]), s[1] != 0
	}
	for _, k := range []*cache.Key{&e.Surface.API, &e.Surface.FactsBeyond, &e.Facts.Digest, &e.Config} {
		copy(k[:], take(32))
	}
	ids := string(blob())
	n := num()
	if bad || n > uint64(len(b)) {
		return errEntry
	}
	if n > 0 {
		e.Deps = make([]depRef, n)
	}
	for i := range e.Deps {
		d := &e.Deps[i]
		size := num()
		if bad || size > uint64(len(ids)) {
			return errEntry
		}
		d.ID, ids = ids[:size], ids[size:]
		copy(d.API[:], take(32))
		copy(d.FactsDigest[:], take(32))
	}
	e.Surface.Beyond, e.Facts.Encoded, e.Facts.ByObject, e.Refs = blob(), blob(), blob(), blob()
	bad = !e.Bodies.decode(blob()) || bad
	e.Outcome.Fixes = blob()
	issues := blob()
	e.Checkout = string(blob())
	rest := blob()
	if bad || len(b) > 0 || len(ids) > 0 {
		return errEntry
	}
	if err := (*issueList)(&o.Issues).GobDecode(issues); err != nil {
		return err
	}
	if rest == nil {
		return nil
	}
	var r entryRest
	if err := gob.NewDecoder(bytes.NewReader(rest)).Decode(&r); err != nil {
		return err
	}
	e.Shown, o.Suppressed, o.Uses, o.Foreign, o.Unshown, o.TestMain, e.Headers = r.Shown, r.Suppressed, r.Uses, r.Foreign, r.Unshown, r.TestMain, r.Headers
	return nil
}
