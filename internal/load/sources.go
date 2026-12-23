package load

import (
	"io/fs"
	"os"
	"sync"
)

// Sources holds the contents of the files the own lister read whole, so
// that the parser and the hasher take them from memory instead of reading
// them again. A nil Sources reads from disk.
type Sources struct {
	mu sync.Mutex
	m  map[string]source
	// overlay holds contents to take instead of those on disk.
	overlay map[string][]byte
}

type source struct {
	b []byte
	// info, for a file that can change (outside the module cache), is its
	// stat taken before b was read: a stamp from after the read could
	// pair an edit's time with the contents from before it.
	info fs.FileInfo
}

// Overlaid returns the sources with the contents of some files replaced.
func (s *Sources) Overlaid(files map[string][]byte) *Sources {
	if len(files) == 0 {
		return s
	}
	if s == nil {
		s = &Sources{m: map[string]source{}}
	}
	s.overlay = files
	return s
}

func (s *Sources) put(name string, b []byte, info fs.FileInfo) {
	s.mu.Lock()
	s.m[name] = source{b, info}
	s.mu.Unlock()
}

// ReadFile returns the contents of name, and lets them go: a parser that
// reads a file again reads it from disk.
func (s *Sources) ReadFile(name string) ([]byte, error) {
	if s != nil {
		if b, ok := s.overlay[name]; ok {
			return b, nil
		}
		s.mu.Lock()
		src, ok := s.m[name]
		delete(s.m, name)
		s.mu.Unlock()
		if ok {
			return src.b, nil
		}
	}
	return os.ReadFile(name)
}

// Stamped returns the contents of name as the lister read them, and the
// stat taken before; ok is false when the lister did not read the file
// with a stat.
func (s *Sources) Stamped(name string) (b []byte, info fs.FileInfo, ok bool) {
	if s == nil {
		return nil, nil, false
	}
	s.mu.Lock()
	src, ok := s.m[name]
	s.mu.Unlock()
	return src.b, src.info, ok
}

// Drop releases the contents held.
func (s *Sources) Drop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.m = map[string]source{}
	s.mu.Unlock()
}
