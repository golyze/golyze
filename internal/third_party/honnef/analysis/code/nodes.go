package code

import (
	"go/ast"
	"go/token"
	"iter"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"sync"
	"weak"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// nodeLists has the nodes of a package by their type, but for the identifiers. About
// 60 checks look for nodes of few types, and an inspector goes past every node of the
// package for each.
type nodeLists struct {
	once   sync.Once
	byType map[reflect.Type]*nodeList
	files  []fileNodes // by position
}

// nodeList has the nodes of one type in the order in which an inspector visits them.
type nodeList struct {
	nodes []ast.Node
	order []int32 // of each among the nodes of all types
	files []int32 // for each file, how many nodes the ones before have
}

type fileNodes struct {
	from, to token.Pos
	index    int
}

// lists has the lists of an inspector for as long as something uses it.
var lists sync.Map // from weak.Pointer[inspector.Inspector] to *nodeLists

func nodesOf(pass *analysis.Pass) *nodeLists {
	ins := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	key := weak.Make(ins)
	v, ok := lists.Load(key)
	if !ok {
		var had bool
		if v, had = lists.LoadOrStore(key, new(nodeLists)); !had {
			runtime.AddCleanup(ins, func(key weak.Pointer[inspector.Inspector]) { lists.Delete(key) }, key)
		}
	}
	l := v.(*nodeLists)
	l.once.Do(func() { l.fill(ins) })
	return l
}

func (l *nodeLists) fill(ins *inspector.Inspector) {
	l.byType = map[reflect.Type]*nodeList{}
	order := int32(0)
	ins.Preorder(nil, func(n ast.Node) {
		order++
		switch n := n.(type) {
		case *ast.Ident:
			return
		case *ast.File:
			l.files = append(l.files, fileNodes{n.FileStart, n.FileEnd, len(l.files)})
			for _, list := range l.byType {
				list.files = append(list.files, int32(len(list.nodes)))
			}
		}
		t := reflect.TypeOf(n)
		list := l.byType[t]
		if list == nil {
			list = &nodeList{files: make([]int32, len(l.files))}
			l.byType[t] = list
		}
		list.nodes = append(list.nodes, n)
		list.order = append(list.order, order)
	})
	for _, list := range l.byType {
		list.files = append(list.files, int32(len(list.nodes)))
	}
	slices.SortFunc(l.files, func(a, b fileNodes) int { return int(a.from - b.from) })
}

// of returns the lists of the types, or false when an inspector is to be used.
func (l *nodeLists) of(types []ast.Node) ([]*nodeList, bool) {
	if len(types) == 0 || len(types) > 8 {
		return nil, false
	}
	out := make([]*nodeList, 0, len(types))
	for _, n := range types {
		if _, ok := n.(*ast.Ident); ok {
			return nil, false
		}
		if list := l.byType[reflect.TypeOf(n)]; list != nil && !slices.Contains(out, list) {
			out = append(out, list)
		}
	}
	return out, true
}

// inOrder goes over the nodes from[i] up to to[i] of each list.
func inOrder(lists []*nodeList, from, to []int32) iter.Seq[ast.Node] {
	return func(yield func(ast.Node) bool) {
		if len(lists) == 1 {
			for _, n := range lists[0].nodes[from[0]:to[0]] {
				if !yield(n) {
					return
				}
			}
			return
		}
		for {
			next := -1
			for i, list := range lists {
				if from[i] < to[i] && (next < 0 || list.order[from[i]] < lists[next].order[from[next]]) {
					next = i
				}
			}
			if next < 0 {
				return
			}
			n := lists[next].nodes[from[next]]
			from[next]++
			if !yield(n) {
				return
			}
		}
	}
}

// preorder goes over the nodes that [inspector.Inspector.Preorder] visits, in its order.
func preorder(pass *analysis.Pass, types []ast.Node) iter.Seq[ast.Node] {
	lists, ok := nodesOf(pass).of(types)
	if !ok {
		return func(yield func(ast.Node) bool) {
			for c := range Cursor(pass).Preorder(types...) {
				if !yield(c.Node()) {
					return
				}
			}
		}
	}
	from, to := make([]int32, len(lists)), make([]int32, len(lists))
	for i, list := range lists {
		to[i] = int32(len(list.nodes))
	}
	return inOrder(lists, from, to)
}

// Within goes over the statements and functions of the types in root, a function of the
// package, root included. It visits what [ast.Inspect] does, in the same order, or nothing
// when root is in a file that the pass's inspector leaves out, such as a generated one.
func Within(pass *analysis.Pass, root ast.Node, types ...ast.Node) iter.Seq[ast.Node] {
	l := nodesOf(pass)
	lists, ok := l.of(types)
	start, end := root.Pos(), root.End()
	f := sort.Search(len(l.files), func(i int) bool { return l.files[i].to > start })
	if !ok {
		panic("code.Within: no list for such nodes")
	}
	if f == len(l.files) || l.files[f].from > start {
		return func(func(ast.Node) bool) {}
	}
	file := l.files[f].index
	from, to := make([]int32, len(lists)), make([]int32, len(lists))
	for i, list := range lists {
		first, last := list.files[file], list.files[file+1]
		in := list.nodes[first:last]
		from[i] = first + int32(sort.Search(len(in), func(i int) bool { return in[i].Pos() >= start }))
		to[i] = first + int32(sort.Search(len(in), func(i int) bool { return in[i].Pos() >= end }))
		for from[i] < to[i] && list.nodes[from[i]].End() > end {
			from[i]++ // it starts with root
		}
	}
	return inOrder(lists, from, to)
}
