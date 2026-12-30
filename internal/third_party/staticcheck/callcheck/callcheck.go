// Package callcheck is a copy of honnef.co/go/tools/analysis/callcheck
// (MIT, see ../LICENSE); see ../README.md for the changes.
package callcheck

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"
	"honnef.co/go/tools/go/types/typeutil"

	"github.com/golyze/golyze/internal/third_party/staticcheck/buildir"
)

type Call struct {
	Pass  *analysis.Pass
	Instr ir.CallInstruction
	Args  []*Argument

	Parent *ir.Function

	invalids []string
}

func (c *Call) Invalid(msg string) {
	c.invalids = append(c.invalids, msg)
}

type Argument struct {
	Value    Value
	invalids []string
}

type Value struct {
	Value ir.Value
}

func (arg *Argument) Invalid(msg string) {
	arg.invalids = append(arg.invalids, msg)
}

type Check func(call *Call)

// Install makes a run its rules over the call sites Index found: the
// upstream checks each walk every instruction and build the name of every
// callee, once per check. golyze: replaces Analyzer.
func Install(a *analysis.Analyzer, rules map[string]Check) {
	for name := range rules {
		Want(name)
		buildir.NeedsCallers(a, name)
	}
	a.Requires = append(a.Requires, Index)
	a.Run = func(pass *analysis.Pass) (any, error) {
		return checkCalls(pass, rules)
	}
}

func checkCalls(pass *analysis.Pass, rules map[string]Check) (any, error) {
	cb := func(caller *ir.Function, site ir.CallInstruction, callee *ir.Function) {
		obj, ok := callee.Object().(*types.Func)
		if !ok {
			return
		}

		r, ok := rules[typeutil.FuncName(obj)]
		if !ok {
			return
		}
		var args []*Argument
		irargs := site.Common().Args
		if callee.Signature.Recv() != nil {
			irargs = irargs[1:]
		}
		for _, arg := range irargs {
			if iarg, ok := arg.(*ir.MakeInterface); ok {
				arg = iarg.X
			}
			args = append(args, &Argument{Value: Value{arg}})
		}
		call := &Call{
			Pass:   pass,
			Instr:  site,
			Args:   args,
			Parent: site.Parent(),
		}
		r(call)

		var astcall *ast.CallExpr
		switch source := site.Source().(type) {
		case *ast.CallExpr:
			astcall = source
		case *ast.DeferStmt:
			astcall = source.Call
		case *ast.GoStmt:
			astcall = source.Call
		case nil:
			// TODO(dh): I am not sure this can actually happen. If it
			// can't, we should remove this case, and also stop
			// checking for astcall == nil in the code that follows.
		default:
			panic(fmt.Sprintf("unhandled case %T", source))
		}

		for idx, arg := range call.Args {
			for _, e := range arg.invalids {
				if astcall != nil {
					if idx < len(astcall.Args) {
						report.Report(pass, astcall.Args[idx], e)
					} else {
						// this is an instance of fn1(fn2()) where fn2
						// returns multiple values. Report the error
						// at the next-best position that we have, the
						// first argument. An example of a check that
						// triggers this is checkEncodingBinaryRules.
						report.Report(pass, astcall.Args[0], e)
					}
				} else {
					report.Report(pass, site, e)
				}
			}
		}
		for _, e := range call.invalids {
			report.Report(pass, call.Instr, e)
		}
	}
	// golyze: the sites Index found, in the order eachCall visited them.
	sites := pass.ResultOf[Index].(*Sites)
	var todo []Site
	for name := range rules {
		todo = append(todo, sites.byName[name]...)
	}
	slices.SortFunc(todo, func(a, b Site) int { return a.seq - b.seq })
	for _, s := range todo {
		cb(s.Caller, s.Instr, s.Callee)
	}
	return nil, nil
}

func ExtractConstExpectKind(v Value, kind constant.Kind) *ir.Const {
	k := extractConst(v.Value)
	if k == nil || k.Value == nil || k.Value.Kind() != kind {
		return nil
	}
	return k
}

func ExtractConst(v Value) *ir.Const {
	return extractConst(v.Value)
}

func extractConst(v ir.Value) *ir.Const {
	v = irutil.Flatten(v)
	switch v := v.(type) {
	case *ir.Const:
		return v
	case *ir.MakeInterface:
		return extractConst(v.X)
	default:
		return nil
	}
}

// wanted are the names in every installed check's rules, and wantedShort
// their last parts, which rule out most callees before their full name is
// built.
var wanted, wantedShort = map[string]bool{}, map[string]bool{}

func shortName(name string) string { return name[strings.LastIndexAny(name, ".")+1:] }

// Index collects the package's static call sites whose callee one of the
// installed checks' rules names. golyze: new.
var Index = &analysis.Analyzer{
	Name:       "callcheck_index",
	Doc:        "find the call sites of the functions callcheck rules name",
	Run:        index,
	Requires:   []*analysis.Analyzer{buildir.Analyzer},
	ResultType: reflect.TypeFor[*Sites](),
}

// Index needs the functions that its own readers do.
func init() {
	buildir.Needs(Index, func(*buildir.Func) (bool, func(ast.Node) bool) { return false, nil })
}

// Sites are the call sites Index found, by callee name.
type Sites struct {
	byName map[string][]Site
}

// Site is a call site, numbered in the order the upstream checks visit
// them.
type Site struct {
	Caller *ir.Function
	Instr  ir.CallInstruction
	Callee *ir.Function
	seq    int
}

func index(pass *analysis.Pass) (any, error) {
	names := map[*types.Func]string{}
	out := &Sites{byName: map[string][]Site{}}
	seq := 0
	for _, fn := range buildir.SrcFuncs(pass) {
		for _, b := range fn.Blocks {
			for _, instr := range b.Instrs {
				site, ok := instr.(ir.CallInstruction)
				if !ok {
					continue
				}
				callee := site.Common().StaticCallee()
				if callee == nil {
					continue
				}
				seq++
				obj, ok := callee.Object().(*types.Func)
				if !ok || !wantedShort[obj.Name()] {
					continue
				}
				name, ok := names[obj]
				if !ok {
					name = typeutil.FuncName(obj)
					names[obj] = name
				}
				if wanted[name] {
					out.byName[name] = append(out.byName[name], Site{Caller: fn, Instr: site, Callee: callee, seq: seq})
				}
			}
		}
	}
	return out, nil
}

// Want adds names to those Index looks for, for a check that reads
// Callers. golyze: new.
func Want(names ...string) {
	for _, name := range names {
		wanted[name] = true
		wantedShort[shortName(name)] = true
	}
}

// Callers returns the source functions with a static call to one of
// names, which Want must have added, in the order of buildir's SrcFuncs.
// golyze: new.
func Callers(pass *analysis.Pass, names ...string) []*ir.Function {
	sites := pass.ResultOf[Index].(*Sites)
	var todo []Site
	for _, name := range names {
		todo = append(todo, sites.byName[name]...)
	}
	slices.SortFunc(todo, func(a, b Site) int { return a.seq - b.seq })
	var out []*ir.Function
	for _, s := range todo {
		if len(out) == 0 || out[len(out)-1] != s.Caller {
			out = append(out, s.Caller)
		}
	}
	return out
}
