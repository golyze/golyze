package check

import (
	"go/token"
	"go/types"
	"reflect"
	"unsafe"
)

// scopeFields are the fields of types.Scope that dropLocals empties, or nil when this
// version of go/types has others.
var scopeFields = func() *[2]uintptr {
	t := reflect.TypeFor[types.Scope]()
	children, ok := t.FieldByName("children")
	elems, found := t.FieldByName("elems")
	if !ok || !found || children.Type != reflect.TypeFor[[]*types.Scope]() || elems.Type != reflect.TypeFor[map[string]types.Object]() {
		return nil
	}
	return &[2]uintptr{children.Offset, elems.Offset}
}()

var noScope = types.NewScope(nil, token.NoPos, token.NoPos, "")

// dropLocals empties the scopes of the functions of a package, which hold on to all
// that is declared in them for as long as an importer needs the package. Only what
// analyzes the package itself reads them: a package from export data, as go vet and
// the go command use for imports, has none.
//
// An importer may read the package meanwhile, so each write is of one word.
func dropLocals(pkg *types.Package) {
	if pkg == nil || scopeFields == nil {
		return
	}
	scope := pkg.Scope()
	for file := range scope.Children() {
		for child := range file.Children() {
			p := unsafe.Pointer(child)
			children := *(*[]*types.Scope)(unsafe.Add(p, scopeFields[0]))
			for k := range children {
				children[k] = noScope
			}
			*(*map[string]types.Object)(unsafe.Add(p, scopeFields[1])) = nil
		}
		children := *(*[]*types.Scope)(unsafe.Add(unsafe.Pointer(file), scopeFields[0]))
		for k := range children {
			children[k] = noScope
		}
	}
}

// Release drops the syntax and the type information of the package's source, once
// only its importers need it.
func (u *Unit) Release() {
	u.Files, u.Info = nil, nil
	dropLocals(u.Types)
}
