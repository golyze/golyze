package baseline

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// FileName returns the base name of a file as entries have it, with composed letters.
// macOS can list a name decomposed that git has composed, and a record of the listed one
// would not apply on another system.
func FileName(path string) string { return norm.NFC.String(filepath.Base(path)) }

// OfFile names what is outside all declarations of a file.
func OfFile(path string) string { return FileMark + FileName(path) }

// PathIn returns the path of the file that an entry of the module in a directory is about.
// For an entry that names none, it is one of a Go file that is not there.
func (e Entry) PathIn(module string) string {
	name := e.FileName()
	if name == "" {
		name = "_.go"
	}
	return onDisk(filepath.Join(module, filepath.FromSlash(e.Dir)), name)
}

// onDisk returns the path of a file by the name that FileName returned for it.
func onDisk(dir, name string) string {
	if strings.ContainsFunc(name, func(r rune) bool { return r >= utf8.RuneSelf }) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if FileName(e.Name()) == name {
				return filepath.Join(dir, e.Name())
			}
		}
	}
	return filepath.Join(dir, name)
}
