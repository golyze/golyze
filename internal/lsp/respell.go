package lsp

import (
	"maps"
	"slices"
)

// respell moves what is kept of open files by their names to the names that the
// disk lists now. A rename that changes only the case or the Unicode form of a
// name leaves the document open under the old URI, to which the client still
// expects the findings, while a check reports them by the new name.
func (s *server) respell() {
	for _, from := range slices.Sorted(maps.Keys(s.docs)) {
		to := spelled(from)
		if to == from {
			continue
		}
		s.uris[to] = s.uriFor(from)
		delete(s.uris, from)
		for uri, path := range s.paths {
			if path == from {
				s.paths[uri] = to
			}
		}
		s.docs[to] = s.docs[from]
		delete(s.docs, from)
		for _, m := range s.modules {
			if sh, ok := m.files[from]; ok {
				sh.rename(to)
				m.files[to] = sh
				delete(m.files, from)
			}
		}
	}
}

// rename sets the file of the fixes that the findings offer.
func (sh *shown) rename(to string) {
	for ; sh != nil; sh = sh.placed {
		for i := range sh.diagnostics {
			if d := &sh.diagnostics[i]; d.offer.File != "" {
				d.offer.File = to
			}
		}
	}
}

// renamed reports whether the disk lists one of these files by another name by
// now, so that a check that was given them reports it by that name.
func renamed(docs map[string]document) bool {
	for path := range docs {
		if spelled(path) != path {
			return true
		}
	}
	return false
}
