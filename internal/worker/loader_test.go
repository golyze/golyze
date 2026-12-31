package worker

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// elfWith is a program with nothing but the name of its loader, or none.
func elfWith(t *testing.T, loader string) []byte {
	t.Helper()
	h := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_AARCH64), Version: 1, Phoff: 64, Ehsize: 64, Phentsize: 56, Shentsize: 64}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), 1
	name := loader + "\x00"
	var b bytes.Buffer
	parts := []any{&h}
	if loader != "" {
		h.Phnum = 1
		parts = append(parts, elf.Prog64{Type: uint32(elf.PT_INTERP), Off: 120, Filesz: uint64(len(name))}, []byte(name))
	}
	for _, part := range parts {
		if err := binary.Write(&b, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

func TestKeyHere(t *testing.T) {
	root := t.TempDir()
	put := func(key string, content []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, key), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, key, binFile), content, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	here := filepath.Join(root, "ld-here.so")
	if err := os.WriteFile(here, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	put("static", elfWith(t, ""))
	put("here", elfWith(t, here))
	put("other", []byte("no ELF file"))
	for _, key := range []string{"none", "static", "here", "other"} {
		if got := keyHere(root, key); got != key {
			t.Errorf("%s: %s", key, got)
		}
	}
	gone := elfWith(t, filepath.Join(root, "ld-gone.so"))
	put("gone", gone)
	second := keyHere(root, "gone")
	if second == "gone" {
		t.Fatal("a binary with a loader that is not here is used")
	}
	put(second, elfWith(t, here))
	if got := keyHere(root, "gone"); got != second {
		t.Errorf("the binary for this system is at %s, not at %s", second, got)
	}
	put(second, gone)
	if got := keyHere(root, "gone"); got == second || got == "gone" {
		t.Errorf("a third system gets %s", got)
	}
}
