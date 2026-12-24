package linters

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

const newPointerDoc = `Report comparing with the address of a new value.
No other pointer is equal to the address of &T{} or new(T) made in the
comparison, so ==, != and a switch case always have the same result, as do
errors.Is and the ErrorIs and NotErrorIs of testify with such a target. To
match the type of an error, use errors.As.

A type of size zero is not reported, since its pointers can be equal. For
errors.Is, neither is a type that has an Is method, which may accept a new
value, nor a type of another package in which any type has one, or of a
package that is reached only through an alias, as that of another module.`

// stdWithIs are the standard library packages in which a type has an Is
// method. The export data that golyze carries for them leaves out the
// unexported types, so looking through their scope misses those of net.
var stdWithIs = []string{"net", "net/http", "os/signal", "syscall"}

func newPointerComparisonCheck() *Check {
	a := &analysis.Analyzer{Name: "newpointercomparison", Doc: newPointerDoc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: runNewPointer}
	// FindsByName: an Is method added to any type of a dependency changes the
	// result for a package that never names that type.
	return &Check{Name: "new-pointer-comparison", Analyzer: a, Doc: firstLine(newPointerDoc), Local: true, IgnoresGoMod: true, FindsByName: true}
}

func runNewPointer(pass *analysis.Pass) (any, error) {
	c := &newPointers{pass: pass, withIs: map[*types.Package]bool{}}
	root := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root()
	for cur := range root.Preorder((*ast.BinaryExpr)(nil), (*ast.SwitchStmt)(nil), (*ast.CallExpr)(nil)) {
		switch n := cur.Node().(type) {
		case *ast.BinaryExpr:
			c.binary(n)
		case *ast.SwitchStmt:
			c.cases(n)
		case *ast.CallExpr:
			c.errorIs(n)
		}
	}
	return nil, nil
}

type newPointers struct {
	pass *analysis.Pass
	// withIs says of each package looked through whether a type of it has an
	// Is method.
	withIs map[*types.Package]bool
}

func (c *newPointers) binary(n *ast.BinaryExpr) {
	if n.Op != token.EQL && n.Op != token.NEQ {
		return
	}
	if c.newValue(n.X) == nil && c.newValue(n.Y) == nil {
		return
	}
	result := "false"
	if n.Op == token.NEQ {
		result = "true"
	}
	c.pass.ReportRangef(n, "%s with the address of a new value is always %s", n.Op, result)
}

func (c *newPointers) cases(n *ast.SwitchStmt) {
	if n.Tag == nil {
		return
	}
	for _, s := range n.Body.List {
		for _, e := range s.(*ast.CaseClause).List {
			if c.newValue(e) != nil {
				c.pass.ReportRangef(e, "this case never matches, since it is the address of a new value")
			}
		}
	}
}

// errorIs reports a call of errors.Is, or of testify's ErrorIs, whose target
// is a new value.
func (c *newPointers) errorIs(call *ast.CallExpr) {
	fn, ok := typeutil.Callee(c.pass.TypesInfo, call).(*types.Func)
	if !ok || fn.Pkg() == nil {
		return
	}
	var format string
	switch fn.Pkg().Path() {
	case "errors", "github.com/pkg/errors", "golang.org/x/xerrors":
		if fn.Name() == "Is" && fn.Signature().Recv() == nil {
			format = "errors.Is is always false for the address of a new value; to match the type, use errors.As"
		}
	case "github.com/stretchr/testify/assert", "github.com/stretchr/testify/require":
		switch fn.Name() {
		case "ErrorIs", "ErrorIsf":
			format = "ErrorIs always fails for the address of a new value; to match the type, use ErrorAs"
		case "NotErrorIs", "NotErrorIsf":
			format = "NotErrorIs always passes for the address of a new value; to match the type, use NotErrorAs"
		}
	}
	if format == "" {
		return
	}
	target := c.target(call)
	if target == nil {
		return
	}
	if elem := c.newValue(target); elem != nil && !c.mayAccept(elem) {
		c.pass.ReportRangef(call, "%s", format)
	}
}

// target returns the argument for the second parameter of type error, which
// also holds for a method expression, whose first argument is the receiver.
func (c *newPointers) target(call *ast.CallExpr) ast.Expr {
	sig, ok := c.pass.TypesInfo.TypeOf(call.Fun).(*types.Signature)
	if !ok {
		return nil
	}
	seen := false
	for i := range min(sig.Params().Len(), len(call.Args)) {
		if !types.Identical(sig.Params().At(i).Type(), errorType) {
			continue
		}
		if seen {
			return call.Args[i]
		}
		seen = true
	}
	return nil
}

// newValue returns T if e is &T{...} or new(T) and no other pointer can be
// equal to it, and nil otherwise.
func (c *newPointers) newValue(e ast.Expr) types.Type {
	var elem types.Type
	switch e := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		if lit, ok := ast.Unparen(e.X).(*ast.CompositeLit); ok && e.Op == token.AND {
			elem = c.pass.TypesInfo.TypeOf(lit)
		}
	case *ast.CallExpr:
		id, ok := ast.Unparen(e.Fun).(*ast.Ident)
		if !ok {
			return nil
		}
		if b, ok := c.pass.TypesInfo.Uses[id].(*types.Builtin); !ok || b.Name() != "new" {
			return nil
		}
		if p, ok := c.pass.TypesInfo.TypeOf(e).(*types.Pointer); ok {
			elem = p.Elem()
		}
	}
	if elem == nil || mayBeZeroSize(elem) {
		return nil
	}
	return elem
}

// mayBeZeroSize is not types.Sizes, which panics on a type parameter. A type
// parameter can stand for a type of size zero.
func mayBeZeroSize(t types.Type) bool {
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Array:
		return u.Len() == 0 || mayBeZeroSize(u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			if !mayBeZeroSize(f.Type()) {
				return false
			}
		}
		return true
	}
	return false
}

// mayAccept reports whether an Is method may take a new *elem for an equal
// error: one of the type itself, or, for a type of another package, one of any
// type there, whose body golyze does not read.
func (c *newPointers) mayAccept(elem types.Type) bool {
	if hasIs(types.NewPointer(elem)) {
		return true
	}
	named, ok := types.Unalias(elem).(*types.Named)
	if !ok {
		return false
	}
	pkg := named.Obj().Pkg()
	if pkg == nil || pkg == c.pass.Pkg {
		return false
	}
	// A package that is only reached through an alias in another one can gain
	// an Is method without the cache seeing it, so nothing is said about its
	// types. io/fs is not such a package: it cannot change, and os.PathError is
	// its PathError.
	if !slices.Contains(c.pass.Pkg.Imports(), pkg) && pkg.Path() != "io/fs" {
		return true
	}
	found, ok := c.withIs[pkg]
	if !ok {
		found = slices.Contains(stdWithIs, pkg.Path()) || slices.ContainsFunc(pkg.Scope().Names(), func(name string) bool {
			t, ok := pkg.Scope().Lookup(name).(*types.TypeName)
			if !ok || t.IsAlias() {
				return false
			}
			if types.IsInterface(t.Type()) {
				return hasIs(t.Type())
			}
			return hasIs(types.NewPointer(t.Type()))
		})
		c.withIs[pkg] = found
	}
	return found
}

// hasIs reports whether t has the method Is(error) bool, the one that
// errors.Is calls.
func hasIs(t types.Type) bool {
	sel := types.NewMethodSet(t).Lookup(nil, "Is")
	if sel == nil {
		return false
	}
	sig, ok := sel.Obj().Type().(*types.Signature)
	return ok && sig.Params().Len() == 1 && types.Identical(sig.Params().At(0).Type(), errorType) &&
		sig.Results().Len() == 1 && types.Identical(sig.Results().At(0).Type(), types.Typ[types.Bool])
}
