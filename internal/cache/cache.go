// Package cache stores golyze's results on disk, addressed by content keys.
package cache

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Key addresses one entry.
type Key [32]byte

func (k Key) String() string { return hex.EncodeToString(k[:]) }

// Hasher builds a Key from a sequence of values. Every value is written
// with its length, so ("ab", "c") and ("a", "bc") differ.
type Hasher struct{ h hash.Hash }

// NewHasher starts a key; kind separates keys of different uses.
func NewHasher(kind string) *Hasher {
	h := &Hasher{sha256.New()}
	h.String(kind)
	return h
}

// String adds a string.
func (h *Hasher) String(s string) *Hasher {
	h.Int(int64(len(s)))
	h.h.Write([]byte(s))
	return h
}

// Bytes adds bytes.
func (h *Hasher) Bytes(b []byte) *Hasher {
	h.Int(int64(len(b)))
	h.h.Write(b)
	return h
}

// Int adds an integer.
func (h *Hasher) Int(n int64) *Hasher {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(n))
	h.h.Write(b[:])
	return h
}

// Key adds another key.
func (h *Hasher) Key(k Key) *Hasher {
	h.h.Write(k[:])
	return h
}

// Sum returns the key.
func (h *Hasher) Sum() Key {
	var k Key
	h.h.Sum(k[:0])
	return k
}

// Store is a directory of entries. An entry's modification time tells Trim when a
// run last used it.
type Store struct{ dir string }

// DefaultDir is GOLYZE_CACHE, or golyze's directory in the user cache directory.
// It is absolute, or empty when there is none: golyze starts the go command and
// cgo in other directories, with paths in the cache.
func DefaultDir() string {
	if d := os.Getenv("GOLYZE_CACHE"); d != "" {
		abs, err := filepath.Abs(d)
		if err != nil {
			return ""
		}
		return abs
	}
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "golyze")
}

// Open returns the store in dir, creating it.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir}, nil
}

func (s *Store) path(kind Kind, k Key) string {
	hex := k.String()
	return filepath.Join(s.dir, kind.name, hex[:2], hex)
}

// Get reads an entry and marks it as used. A damaged one counts as missing, and
// the Put that follows replaces it.
func (s *Store) Get(kind Kind, k Key) ([]byte, bool) {
	p := s.path(kind, k)
	f, err := os.Open(p)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, false
	}
	sealed := make([]byte, fi.Size())
	if _, err := io.ReadFull(f, sealed); err != nil {
		return nil, false
	}
	b, ok := Unseal(sealed)
	if !ok {
		return nil, false
	}
	now := time.Now()
	if since := now.Sub(fi.ModTime()); since > markInterval || since < -markInterval {
		_ = os.Chtimes(p, now, now)
	}
	return b, true
}

// Move gives an entry another key. What the new key had is gone.
func (s *Store) Move(kind Kind, from, to Key) error {
	p := s.path(kind, to)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.Rename(s.path(kind, from), p)
}

// Put writes an entry. Writers rename a complete temporary file into
// place, so readers never see a partial entry, and concurrent runs that
// write the same key write the same bytes.
func (s *Store) Put(kind Kind, k Key, data []byte) error {
	p := s.path(kind, k)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), tmpName) //golyze:ignore local/tempdir Trim removes it
	if err != nil {
		return err
	}
	if _, err := f.Write(Seal(data)); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), p); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return nil
}
