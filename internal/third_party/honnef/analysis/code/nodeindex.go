package code

import (
	"go/ast"
	"runtime"
	"sync"
	"weak"

	"golang.org/x/tools/go/ast/inspector"
)

// nodeIndex holds an inspector's nodes by type, in the order Preorder visits
// them, so that a check that wants a few types does not walk the whole tree.
type nodeIndex struct {
	once  sync.Once
	kinds [numKinds][]indexed
}

type indexed struct {
	seq  int32
	node ast.Node
}

var nodeIndexes sync.Map // weak.Pointer[inspector.Inspector] -> *nodeIndex

func indexOf(ins *inspector.Inspector) *nodeIndex {
	k := weak.Make(ins)
	v, ok := nodeIndexes.Load(k)
	if !ok {
		var loaded bool
		v, loaded = nodeIndexes.LoadOrStore(k, &nodeIndex{})
		if !loaded {
			runtime.AddCleanup(ins, func(k weak.Pointer[inspector.Inspector]) { nodeIndexes.Delete(k) }, k)
		}
	}
	x := v.(*nodeIndex)
	x.once.Do(func() {
		seq := int32(0)
		ins.Preorder(nil, func(n ast.Node) {
			if i := kindOf(n); i >= 0 {
				x.kinds[i] = append(x.kinds[i], indexed{seq, n})
			}
			seq++
		})
	})
	return x
}

// visit calls fn on the nodes of the given types in preorder until it
// returns false; ok is false when a type is not indexed.
func (x *nodeIndex) visit(types []ast.Node, fn func(ast.Node) bool) (ok bool) {
	var seen [numKinds]bool
	var lists [][]indexed
	for _, t := range types {
		i := kindOf(t)
		if i < 0 {
			return false
		}
		if !seen[i] && len(x.kinds[i]) > 0 {
			lists = append(lists, x.kinds[i])
		}
		seen[i] = true
	}
	for len(lists) > 1 {
		min := 0
		for i := 1; i < len(lists); i++ {
			if lists[i][0].seq < lists[min][0].seq {
				min = i
			}
		}
		if !fn(lists[min][0].node) {
			return true
		}
		if lists[min] = lists[min][1:]; len(lists[min]) == 0 {
			lists = append(lists[:min], lists[min+1:]...)
		}
	}
	if len(lists) == 1 {
		for _, e := range lists[0] {
			if !fn(e.node) {
				return true
			}
		}
	}
	return true
}

const numKinds = 50

func kindOf(n ast.Node) int {
	switch n.(type) {
	case *ast.ArrayType:
		return 0
	case *ast.AssignStmt:
		return 1
	case *ast.BasicLit:
		return 2
	case *ast.BinaryExpr:
		return 3
	case *ast.BlockStmt:
		return 4
	case *ast.BranchStmt:
		return 5
	case *ast.CallExpr:
		return 6
	case *ast.CaseClause:
		return 7
	case *ast.ChanType:
		return 8
	case *ast.CommClause:
		return 9
	case *ast.CompositeLit:
		return 10
	case *ast.DeclStmt:
		return 11
	case *ast.DeferStmt:
		return 12
	case *ast.Ellipsis:
		return 13
	case *ast.EmptyStmt:
		return 14
	case *ast.ExprStmt:
		return 15
	case *ast.Field:
		return 16
	case *ast.FieldList:
		return 17
	case *ast.File:
		return 18
	case *ast.ForStmt:
		return 19
	case *ast.FuncDecl:
		return 20
	case *ast.FuncLit:
		return 21
	case *ast.FuncType:
		return 22
	case *ast.GenDecl:
		return 23
	case *ast.GoStmt:
		return 24
	case *ast.Ident:
		return 25
	case *ast.IfStmt:
		return 26
	case *ast.ImportSpec:
		return 27
	case *ast.IncDecStmt:
		return 28
	case *ast.IndexExpr:
		return 29
	case *ast.IndexListExpr:
		return 30
	case *ast.InterfaceType:
		return 31
	case *ast.KeyValueExpr:
		return 32
	case *ast.LabeledStmt:
		return 33
	case *ast.MapType:
		return 34
	case *ast.ParenExpr:
		return 35
	case *ast.RangeStmt:
		return 36
	case *ast.ReturnStmt:
		return 37
	case *ast.SelectStmt:
		return 38
	case *ast.SelectorExpr:
		return 39
	case *ast.SendStmt:
		return 40
	case *ast.SliceExpr:
		return 41
	case *ast.StarExpr:
		return 42
	case *ast.StructType:
		return 43
	case *ast.SwitchStmt:
		return 44
	case *ast.TypeAssertExpr:
		return 45
	case *ast.TypeSpec:
		return 46
	case *ast.TypeSwitchStmt:
		return 47
	case *ast.UnaryExpr:
		return 48
	case *ast.ValueSpec:
		return 49
	}
	return -1
}
