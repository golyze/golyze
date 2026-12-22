"""Synthetic Go rule modules: one package per rule, as repositories lay them out."""
import os
CALLEES=['fmt.Println','os.Exit','time.Sleep','log.Fatal','os.Getenv','errors.New','strings.Title','time.Now','fmt.Printf','os.Setenv','log.Printf','context.TODO','context.Background','reflect.DeepEqual','sync.OnceFunc','strconv.Itoa']
H='package r{i}\n\nimport (\n{imp})\n\nvar Analyzer = &analysis.Analyzer{{\n\tName: "r{i}",\n\tDoc:  "synthetic rule {i}",\n{req}\tRun:  run,\n}}\n\n'
def imp(*xs):
    std=[x for x in xs if '.' not in x.split('/')[0]];o=[x for x in xs if x not in std]
    return ''.join('\t"%s"\n'%x for x in std)+('\n' if std and o else '')+''.join('\t"%s"\n'%x for x in o)
X='golang.org/x/tools/go/'
def syntax(i):
    p,f=CALLEES[i%16].split('.')
    return H.format(i=i,req='',imp=imp('go/ast',X+'analysis'))+f'''func run(pass *analysis.Pass) (any, error) {{
	for _, f := range pass.Files {{
		ast.Inspect(f, func(n ast.Node) bool {{
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) <= {i%3} {{
				return true
			}}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "{f}" {{
				return true
			}}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "{p}" {{
				pass.Reportf(call.Pos(), "rule {i}: do not call {p}.{f}")
			}}
			return true
		}})
	}}
	return nil, nil
}}
'''
def types(i):
    c=CALLEES[i%16]
    return H.format(i=i,req='\tRequires: []*analysis.Analyzer{inspect.Analyzer},\n',imp=imp('go/ast',X+'analysis',X+'analysis/passes/inspect',X+'ast/inspector',X+'types/typeutil'))+f'''func run(pass *analysis.Pass) (any, error) {{
	ins := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	ins.Preorder([]ast.Node{{(*ast.CallExpr)(nil)}}, func(n ast.Node) {{
		call := n.(*ast.CallExpr)
		fn := typeutil.StaticCallee(pass.TypesInfo, call)
		if fn != nil && len(call.Args) > {i%3} && fn.FullName() == "{c}" {{
			pass.Reportf(call.Pos(), "rule {i}: do not call {c}")
		}}
	}})
	return nil, nil
}}
'''
def ssa(i):
    c=CALLEES[i%16]
    return H.format(i=i,req='\tRequires: []*analysis.Analyzer{buildssa.Analyzer},\n',imp=imp(X+'analysis',X+'analysis/passes/buildssa',X+'ssa'))+f'''func run(pass *analysis.Pass) (any, error) {{
	for _, fn := range pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA).SrcFuncs {{
		for _, b := range fn.Blocks {{
			for _, in := range b.Instrs {{
				call, ok := in.(ssa.CallInstruction)
				if !ok {{
					continue
				}}
				if c := call.Common().StaticCallee(); c != nil && len(b.Preds) > {i%3} && c.String() == "{c}" {{
					pass.Reportf(in.Pos(), "rule {i}: {c} in a branch")
				}}
			}}
		}}
	}}
	return nil, nil
}}
'''
def facts(i):
    c=CALLEES[i%16]
    return H.format(i=i,req='\tRequires:  []*analysis.Analyzer{inspect.Analyzer},\n\tFactTypes: []analysis.Fact{new(Calls)},\n',imp=imp('go/ast','go/types',X+'analysis',X+'analysis/passes/inspect',X+'ast/inspector',X+'types/typeutil'))+f'''// Calls marks a function that calls {c}.
type Calls struct{{ N int }}

func (*Calls) AFact() {{}}

func run(pass *analysis.Pass) (any, error) {{
	ins := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	ins.Preorder([]ast.Node{{(*ast.FuncDecl)(nil)}}, func(n ast.Node) {{
		decl := n.(*ast.FuncDecl)
		if decl.Body == nil {{
			return
		}}
		count := 0
		ast.Inspect(decl.Body, func(n ast.Node) bool {{
			if call, ok := n.(*ast.CallExpr); ok {{
				if fn := typeutil.StaticCallee(pass.TypesInfo, call); fn != nil {{
					var f Calls
					if fn.FullName() == "{c}" {{
						count++
					}} else if fn.Pkg() != pass.Pkg && pass.ImportObjectFact(fn, &f) && len(call.Args) > {4+i%3} {{
						pass.Reportf(call.Pos(), "rule {i}: %s calls {c}", fn.Name())
					}}
				}}
			}}
			return true
		}})
		if fn, ok := pass.TypesInfo.Defs[decl.Name].(*types.Func); ok && count > 0 {{
			pass.ExportObjectFact(fn, &Calls{{count}})
		}}
	}})
	return nil, nil
}}
'''
K={'syntax':syntax,'types':types,'ssa':ssa,'facts':facts}
# 40% syntax, 50% types, 10% SSA; facts apart
MIX=['syntax','types','types','syntax','types','ssa','syntax','types','types','syntax']
def kind(cls,i): return MIX[i%10] if cls=='mix' else cls
SUM=''.join(l+'\n' for l in open(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))+'/go.sum').read().split('\n') if l.startswith('golang.org/x/'))
def index(d,ids):
    open(d+'/rules.go','w').write('package rules\n\nimport (\n\t"golang.org/x/tools/go/analysis"\n\n'+''.join(f'\t"example.com/rules/r{i}"\n' for i in ids)+')\n\nvar Analyzers = []*analysis.Analyzer{\n'+''.join(f'\tr{i}.Analyzer,\n' for i in ids)+'}\n')
def rule(d,cls,i,src=None):
    os.makedirs(f'{d}/r{i}',exist_ok=True);open(f'{d}/r{i}/r{i}.go','w').write(src or K[kind(cls,i)](i))
def module(d,cls,n):
    os.makedirs(d,exist_ok=True)
    open(d+'/go.mod','w').write('module example.com/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n\nrequire (\n\tgolang.org/x/mod v0.44.0 // indirect\n\tgolang.org/x/sync v0.25.0 // indirect\n)\n')
    open(d+'/go.sum','w').write(SUM)
    for i in range(n): rule(d,cls,i)
    index(d,range(n))
def config(root,n,builtin):
    s='extends:\n  - golyze:recommended\n' if builtin else ''
    s+='rules:\n'+''.join(f'  local/r{i}: error\n' for i in range(n)) if n else ''
    open(root+'/golyze.yaml','w').write(s)
