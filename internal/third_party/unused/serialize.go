package unused

import (
	"go/types"

	"golang.org/x/tools/go/types/objectpath"
)

type ObjectPath struct {
	PkgPath string
	ObjPath objectpath.Path
}

// XXX make sure that node 0 always exists and is always the root

// SerializedGraph is one package's graph. Upstream's Merge, which joins the
// graphs of several packages for whole-program mode, is left out (golyze).
type SerializedGraph struct {
	nodes  []Node
	object func(types.Object) Object
}
