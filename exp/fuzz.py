"""Random rule, configuration and Go file edits; every step must match an uncached run."""
import sys,os,re,random,json,time;sys.path.insert(0,os.path.dirname(os.path.abspath(__file__)));import meas,gen
E={'pure':{'GOLYZE_EXP_PURE':'1'},'cache':{'GOLYZE_EXP_RULECACHE':'1'},'slim':{'GOLYZE_EXP_SLIM':'1'}}
BYNAME='''package r90

import "golang.org/x/tools/go/analysis"

var Analyzer = &analysis.Analyzer{Name: "r90", Doc: "looks names up in imports", Run: run}

func run(pass *analysis.Pass) (any, error) {
	for _, p := range pass.Pkg.Imports() {
		for _, n := range p.Scope().Names() {
			if len(n) > 4 && n[:4] == "Fuzz" {
				pass.Reportf(pass.Files[0].Package, "%s has %s", p.Name(), n)
			}
		}
	}
	return nil, nil
}
'''
def helper(v): return f'package helper\n\nfunc Suffix() string {{ return "v{v}" }}\n'
def usesh(i):
    s=gen.types(i).replace('"golang.org/x/tools/go/types/typeutil"\n','"golang.org/x/tools/go/types/typeutil"\n\n\t"example.com/rules/helper"\n')
    s=s.replace(f'"rule {i}: do not call','"rule %d: "+helper.Suffix()+prefix+" do not call'%i)
    # a callee zap does call, so that the helper's text shows in findings
    s=s.replace(gen.CALLEES[i%16],'fmt.Sprintf' if i==1 else 'fmt.Errorf').replace(f'len(call.Args) > {i%3} && ','')
    return s+'\nvar prefix string\n\nfunc init() { Analyzer.Flags.StringVar(&prefix, "prefix", "", "") }\n'
def main(variant,brk,byname,steps,seed):
    rnd=random.Random(seed);env={'GOLYZE_EXP_NODWARF':'1'}
    for v in variant.split('+'):env.update(E.get(v,{}))
    if brk:env['GOLYZE_EXP_BREAK']=brk
    A=meas.Repo('zap',meas.S+'/golyze-rx');A.env['GOLYZE_EXP_NODWARF']='1';base=dict(A.env);refc=A.d+'/ref'
    rd=A.r+'/.golyze/rules';os.makedirs(rd);gen.module(rd,'mix',0);os.makedirs(rd+'/helper')
    st={'ids':list(range(6)),'v':0,'lvl':{},'pre':'','built':True,'n':0}
    def src(i,t=0):
        s=BYNAME if i==90 else gen.facts(i) if i==5 else usesh(i) if i in(1,4) else gen.K[gen.kind('mix',i)](i)
        return s.replace(f'"rule {i}:',f'"rule {i}.{t}:') if t else s
    if byname:st['ids'].append(90)
    for i in st['ids']:gen.rule(rd,'mix',i,src(i))
    def flush():
        open(rd+'/helper/helper.go','w').write(helper(st['v']));gen.index(rd,st['ids'])
        s='extends:\n  - golyze:recommended\n' if st['built'] else '';s+='rules:\n'
        for i in st['ids']:
            l=st['lvl'].get(i,'error');s+=f'  local/r{i}:\n    level: {l}\n'+(f'    options:\n      prefix: "{st["pre"]}"\n' if i==1 and st['pre'] else '')
        open(A.r+'/golyze.yaml','w').write(s)
    def op():
        k=rnd.choice(['rule','rule','add','del','helper','level','option','body','body','api','api','builtin','call','revert','gomod','gomod','none']);st['n']+=1;n=st['n']
        ids=[i for i in st['ids'] if i not in(90,)]
        if k=='rule':i=rnd.choice(ids);gen.rule(rd,'mix',i,src(i,n));k+=str(i)
        elif k=='add':i=max(ids)+1;gen.rule(rd,'mix',i,src(i));st['ids'].append(i)
        elif k=='del' and len(ids)>3:st['ids'].remove(rnd.choice([i for i in ids if i not in(1,)]))
        elif k=='helper':st['v']=n
        elif k=='level':i=rnd.choice(ids);st['lvl'][i]=rnd.choice(['warn','error','off'])
        elif k=='option':st['pre']=rnd.choice(['','a','b'])
        elif k=='body':A.save(A.target,cur()+f'\nfunc fuzzb{n}() {{ println(os.Getenv("x")) }}\n' if 0 else cur()+f'\n// c{n}\n')
        elif k=='api':A.save(A.target,cur()+f'\nfunc Fuzz{n}() {{}}\n')
        elif k=='builtin':st['built']=not st['built']
        elif k=='call':
            q=A.d+'/r/fuzzcall.go';open(q,'w').write(f'package zap\n\nimport "fmt"\n\nfunc fuzzCall{n}() {{\n\tfmt.Println({n})\n\tfmt.Printf("%d", {n}, {n})\n}}\n')
        elif k=='gomod':
            q=A.r+'/go.mod';t=open(q).read();A.save(q,t+f'\n// g{n}\n' if rnd.random()<.5 else re.sub(r'(?m)^go 1\.\d+.*$','go 1.%d'%rnd.choice([23,24,25]),t))
        elif k=='revert':A.save(A.target,orig)
        return k
    cur=lambda:open(A.target).read()
    orig=cur();flush();t0=time.time();log=[]
    for s in range(steps):
        k=op() if s else 'start';flush();log.append(k)
        A.env=dict(base,**env);a=A.run()
        A.env=dict(base,GOLYZE_CACHE=refc);A.c,c=refc,A.c;os.makedirs(refc,exist_ok=True);A.cold();b=A.run();A.c=c
        if a[4]!=b[4]:
            x={json.dumps(i,sort_keys=True) for i in json.loads(a[4])['Issues'] or []};y={json.dumps(i,sort_keys=True) for i in json.loads(b[4])['Issues'] or []}
            print(f'{variant} break={brk} byname={byname} seed={seed}: MISMATCH at step {s} ({k}): {len(x-y)} stale, {len(y-x)} missing');A.close();return 1
    print(f'{variant} break={brk} byname={byname} seed={seed}: {steps} steps match, last {len(json.loads(b[4])["Issues"])} issues, {time.time()-t0:.0f}s',flush=True);A.close();return 0
a=sys.argv
if __name__=='__main__':main(a[1],a[2] if a[2]!='-' else '',a[3]=='y',int(a[4]),int(a[5]))
