package linters

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

const jsonTrailingDoc = `Report Decoder.More used to find input after a JSON value.
Outside an array or object, More returns false when the next character is ] or },
so a function that decodes one value and then calls More to refuse the rest
accepts {"a":1}} and {"a":1}] with anything after it. Call Token instead, and
expect io.EOF.

A call is reported when the function creates the decoder, decodes one value with
it outside a loop and then calls More. A decoder that the function reads tokens
or the offset from, or uses in another way than through its methods, such as passed to a
function, is not reported.`

func jsonTrailingInputCheck() *Check {
	a := &analysis.Analyzer{Name: "jsontrailinginput", Doc: jsonTrailingDoc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: runJSONTrailing}
	return &Check{Name: "json-trailing-input", Analyzer: a, Doc: firstLine(jsonTrailingDoc), Local: true, IgnoresGoMod: true}
}

// decoderUse is what a function does with a decoder that it created.
type decoderUse struct {
	decoded bool
	more    *ast.CallExpr
	// other is a use after which More may be right, or that hides what follows.
	other bool
}

func runJSONTrailing(pass *analysis.Pass) (any, error) {
	root := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root()
	uses := map[types.Object]*decoderUse{}
	var created []*decoderUse
	for cur := range root.Preorder((*ast.AssignStmt)(nil)) {
		if v := newDecoder(pass.TypesInfo, cur.Node().(*ast.AssignStmt)); v != nil {
			uses[v] = &decoderUse{}
			created = append(created, uses[v])
		}
	}
	if len(uses) == 0 {
		return nil, nil
	}
	for cur := range root.Preorder((*ast.Ident)(nil)) {
		v := pass.TypesInfo.Uses[cur.Node().(*ast.Ident)]
		if u := uses[v]; u != nil {
			u.add(cur, v)
		}
	}
	for _, u := range created {
		if u.more != nil && !u.other {
			pass.Report(analysis.Diagnostic{
				Pos:     u.more.Pos(),
				End:     u.more.End(),
				Message: "More returns false before a ] or }, so input after the value can be accepted: call Token and expect io.EOF",
			})
		}
	}
	return nil, nil
}

// newDecoder returns the variable that a declares for a new decoder.
func newDecoder(info *types.Info, a *ast.AssignStmt) types.Object {
	if a.Tok != token.DEFINE || len(a.Lhs) != 1 || len(a.Rhs) != 1 {
		return nil
	}
	call, ok := ast.Unparen(a.Rhs[0]).(*ast.CallExpr)
	if !ok {
		return nil
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	if f, ok := info.Uses[sel.Sel].(*types.Func); !ok || f.FullName() != "encoding/json.NewDecoder" {
		return nil
	}
	return info.Defs[a.Lhs[0].(*ast.Ident)]
}

// add records one use of the decoder v. The uses come in the order of the source.
func (u *decoderUse) add(cur inspector.Cursor, v types.Object) {
	sel, ok := cur.Parent().Node().(*ast.SelectorExpr)
	if !ok {
		u.other = true
		return
	}
	call, ok := cur.Parent().Parent().Node().(*ast.CallExpr)
	if !ok || call.Fun != sel {
		u.other = true
		return
	}
	switch sel.Sel.Name {
	case "DisallowUnknownFields", "UseNumber":
		return
	case "Decode":
		u.other = u.other || u.decoded
		u.decoded = true
	case "More":
		u.other = u.other || !u.decoded || u.more != nil
		u.more = call
	default:
		u.other = true
	}
	// A loop or a function literal in the scope of v can run the call again.
	for up := range cur.Enclosing((*ast.ForStmt)(nil), (*ast.RangeStmt)(nil), (*ast.FuncLit)(nil)) {
		if up.Node().Pos() > v.Pos() {
			u.other = true
		}
	}
	// So can a goto.
	for fn := range cur.Enclosing((*ast.FuncDecl)(nil)) {
		for b := range fn.Preorder((*ast.BranchStmt)(nil)) {
			if b.Node().(*ast.BranchStmt).Tok == token.GOTO {
				u.other = true
			}
		}
	}
}
