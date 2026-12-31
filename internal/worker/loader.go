package worker

import (
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Rules that use cgo need the C library of the system that built them, and a cache can
// be shared with one that has another, as Debian and Alpine have.

// keyHere returns key, or another one when the binary in root with that key does not
// start here. That one is left to the systems where it does.
func keyHere(root, key string) string {
	for lacksLoader(filepath.Join(root, key, binFile)) {
		sum := sha256.Sum256([]byte("another system\x00" + key))
		key = hex.EncodeToString(sum[:])[:32]
	}
	return key
}

// lacksLoader reports whether bin names a loader, the program that brings the C library
// in, that this system does not have.
func lacksLoader(bin string) bool {
	f, err := elf.Open(bin)
	if err != nil {
		return false // not there, or of macOS, where every binary has the same loader
	}
	defer func() { _ = f.Close() }()
	for _, p := range f.Progs {
		if p.Type != elf.PT_INTERP {
			continue
		}
		name, err := io.ReadAll(p.Open())
		if err != nil {
			return false
		}
		_, err = os.Stat(strings.TrimRight(string(name), "\x00"))
		return errors.Is(err, fs.ErrNotExist)
	}
	return false
}
