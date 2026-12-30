package cache

import "path/filepath"

// Kind is a kind of entry in a Store. Only this package makes one, so that
// Trim knows them all.
type Kind struct{ name string }

var kinds []Kind

func newKind(name string) Kind {
	k := Kind{name}
	kinds = append(kinds, k)
	return k
}

// The kinds of entries in a Store.
var (
	Run      = newKind("run")      // the result of a run, with what it depended on
	Listing  = newKind("listing")  // go list's output
	Headers  = newKind("headers")  // what go list reads of the files besides imports
	DirNames = newKind("dirnames") // the names in each directory
	Package  = newKind("pkg")      // the results of a package
	Fixes    = newKind("fixes")    // the fixes of the issues of a run
	Types    = newKind("types")    // the types of a package of another module
	Answers  = newKind("answers")  // facts about the functions of a package of another module
)

// DirKind is a kind whose entries are directories. A new one is added to
// dirKinds, which Trim goes by, and its users ask UseDir for an entry.
type DirKind struct {
	name   string
	digits int // the length of an entry's name, in hex
}

// The kinds of entries that are directories.
var (
	Cgo     = DirKind{"_cgo", 32}    // the output of cgo for a package
	Worker  = DirKind{"worker", 32}  // a golyze with Go rules
	Objects = DirKind{"objects", 32} // the compiled packages of a release
	Changed = DirKind{"changed", 16} // a copy of a repository, for --new
)

// The go command takes a directory without a leading _ for a package of the module
// that the cache is in, whose go build then fails on cgo's output. oldCgo had none,
// and is only here to be removed.
var oldCgo = DirKind{"cgo", 32}

var dirKinds = []DirKind{Cgo, oldCgo, Worker, Objects, Changed}

// In returns the directory of the kind's entries in the cache dir.
func (k DirKind) In(dir string) string { return filepath.Join(dir, k.name) }
