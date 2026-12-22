"""Measures custom rules on a CI runner: python3 exp/ci.py <mode> <repo>."""
import sys,os,re,json,time,shutil,statistics as st,collections
sys.path.insert(0,os.path.dirname(os.path.abspath(__file__)));import meas,gen,fuzz
BIN=meas.S+'/golyze-rx';OUT=meas.S+'/results.jsonl';sh=meas.sh
P={'GOLYZE_EXP_PURE':'1'};W={'GOLYZE_EXP_NODWARF':'1'};C={'GOLYZE_EXP_RULECACHE':'1'};L={'GOLYZE_EXP_SLIM':'1'}
def emit(**k):
    open(OUT,'a').write(json.dumps(k)+'\n')
    print(' '.join('%s=%s'%(a,round(st.median(x[0] for x in b),3) if a=='raw' else b) for a,b in k.items()),flush=True)
def touch(R,i):
    q=f'{R.r}/.golyze/rules/r{i}/r{i}.go';R.save(q,re.sub(r'"rule %d(\.\d+)?:'%i,'"rule %d.%d:'%(i,time.time_ns()),open(q).read()))
def edits(R,sc,i):
    """Primes R and applies the edit of a scenario."""
    t=time.time_ns();gm=R.r+'/go.mod'
    if sc=='dev-cold':R.cold()
    elif sc=='edit':R.save(R.target,R.orig+f'\n// a{t}\n')
    elif sc=='edit-api':R.save(R.target,R.orig+f'\nfunc GolyzeBench{t}() {{}}\n')
    elif sc=='go.mod':R.save(gm,R.gm+f'\n// a{t}\n')
def prime(R,sc,run):
    R.save(R.target,R.orig);R.save(R.r+'/go.mod',R.gm);run()
def setup(R,cls,n,builtin):
    shutil.rmtree(R.r+'/.golyze',ignore_errors=True);shutil.rmtree(R.c,ignore_errors=True)
    if n:gen.module(R.r+'/.golyze/rules',cls,n)
    gen.config(R.r,n,builtin);R.orig=R.orig if hasattr(R,'orig') else open(R.target).read();R.gm=R.gm if hasattr(R,'gm') else open(R.r+'/go.mod').read()
SC=['dev-cold','warm','edit','edit-api','go.mod','rule-edit','rule-add']
def series(repo,cases,reps):
    R=meas.Repo(repo,BIN);build(R)
    for cls,n,b in cases:
        setup(R,cls,n,b);R.run();k=dict(repo=repo,tool='golyze',cls=cls,n=n,builtin=b)
        if n:k['binMB']=round(max(os.path.getsize(f'{R.c}/worker/{x}/golyze') for x in os.listdir(R.c+'/worker'))/1e6,1)
        for sc in SC:
            if n==0 and sc.startswith('rule'):continue
            raw=[]
            for i in range(1 if sc=='rule-add' else reps):
                if sc!='dev-cold':prime(R,sc,R.run)
                edits(R,sc,i)
                if sc=='rule-edit':touch(R,n//2)
                if sc=='rule-add':gen.rule(R.r+'/.golyze/rules',cls,n);gen.index(R.r+'/.golyze/rules',range(n+1));gen.config(R.r,n+1,b)
                raw.append(R.run()[:3])
            emit(**k,sc=sc,raw=raw)
    R.close()
def build(R):
    """Warms the Go build cache with golyze's packages."""
    setup(R,'facts',1,True);R.run();setup(R,'mix',10,True);R.run()
def ab(repo,ns,reps):
    V={'main':{},'main-again':{},'cutoffs':P,'cutoffs+cache':{**P,**W,**C},'cutoffs+small':{**P,**W,**L},'cutoffs+cache+small':{**P,**W,**C,**L}}
    Rs=[]
    for v,e in V.items():R=meas.Repo(repo,BIN);R.env.update(e);R.v=v;Rs.append(R)
    build(Rs[0])
    for n in ns:
        for R in Rs:setup(R,'mix',n,True);R.run()
        for sc in SC[:-1]:
            raw=collections.defaultdict(list);bad=0
            for i in range(reps):
                outs=set()
                for j in range(len(Rs)):
                    R=Rs[(i+j)%len(Rs)]
                    if sc!='dev-cold':prime(R,sc,R.run)
                    edits(R,sc,i)
                    if sc=='rule-edit':touch(R,n//2)
                    r=R.run();raw[R.v].append(r[:3])
                    outs.add(re.sub(rb'rule (\d+)\.\d+:',rb'rule \1:',r[4]).replace(R.d.encode(),b''))
                bad+=len(outs)>1
            for v in V:emit(repo=repo,tool='golyze',mode='ab',variant=v,n=n,sc=sc,differs=bad,raw=raw[v])
    for R in Rs:R.close()
def nocache(repo):
    """Everything cold: empty golyze cache, no binary, empty Go build cache."""
    for n in(0,10):
        for v,e in(('main',{}),('light-link',W),('small',{**P,**W,**L})):
            if n==0 and e:continue
            R=meas.Repo(repo,BIN);R.env.update(e);setup(R,'mix',n,True)
            for gc in('empty','rules-only'):
                raw=[]
                for i in range(3):
                    shutil.rmtree(R.c,ignore_errors=True)
                    if gc=='empty':R.env['GOCACHE']=R.d+f'/gc{i}'
                    raw.append(R.run()[:3])
                emit(repo=repo,tool='golyze',mode='nocache',variant=v,n=n,sc='ci-'+gc,raw=raw)
            if n and not e:
                rd=R.r+'/.golyze/rules';os.makedirs(rd+'/cmd');open(rd+'/cmd/main.go','w').write(MC);raw=[]
                for i in range(3):raw.append(sh(['go','build','-ldflags=-w','-o',R.d+'/mc','./cmd'],rd,dict(R.env,GOCACHE=R.d+f'/gm{i}'))[:3])
                emit(repo=repo,tool='multichecker',mode='nocache',n=n,sc='build-empty',raw=raw)
            R.close()
MC='package main\n\nimport (\n\t"golang.org/x/tools/go/analysis/multichecker"\n\n\trules "example.com/rules"\n)\n\nfunc main() { multichecker.Main(rules.Analyzers...) }\n'
PLUG='package plugin\n\nimport (\n\t"github.com/golangci/plugin-module-register/register"\n\t"golang.org/x/tools/go/analysis"\n\n\trules "example.com/rules"\n)\n\nfunc init() { register.Plugin("rules", New) }\n\ntype plugin struct{}\n\nfunc New(any) (register.LinterPlugin, error) { return plugin{}, nil }\n\nfunc (plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) { return rules.Analyzers, nil }\nfunc (plugin) GetLoadMode() string                            { return register.LoadModeTypesInfo }\n'
def explain(R,x,G):
    f,l,a=x;src=open(R.r+'/'+f,errors='replace').read();L=src.split('\n')
    if re.search(r'(?m)^// Code generated .* DO NOT EDIT\.$',src):return 'generated'
    if any('nolint' in y for y in L[max(0,l-2):l]):return 'nolint'
    return 'same line' if any(g[:2]==(f,l) for g in G) else 'UNEXPLAINED'
def tools(repo,ns,reps,gcl):
    R=meas.Repo(repo,BIN);build(R);rd=R.r+'/.golyze/rules';mcb=R.d+'/mc';dec=json.JSONDecoder()
    for n in ns:
        setup(R,'mix',n,False)
        # multichecker: the binary, then the whole run; it has no cache
        os.makedirs(rd+'/cmd');open(rd+'/cmd/main.go','w').write(MC)
        def b():
            r=sh(['go','build','-ldflags=-w','-o',mcb,'./cmd'],rd,R.env);assert r[3]==0;return r
        b();raw=[];sh([mcb,'./...'],R.r,R.env)
        for i in range(reps):R.save(R.target,R.orig+f'\n// a{time.time_ns()}\n');raw.append(sh([mcb,'-json','./...'],R.r,R.env))
        R.save(R.target,R.orig)
        emit(repo=repo,tool='multichecker',n=n,sc='any-edit',raw=[x[:3] for x in raw])
        M=set();o=raw[-1][4].decode();i=0
        while i<len(o.rstrip()):
            x,i=dec.raw_decode(o,i);i+=1
            for v in x.values():
                for a,ds in v.items():
                    for d in ds:
                        f,l,_=d['posn'].rsplit(':',2);M.add((os.path.relpath(f,R.r),int(l),a))
        raw=[]
        for i in range(reps):
            touch(R,n//2);x=b();y=sh([mcb,'./...'],R.r,R.env);raw.append([x[0]+y[0],x[1]+y[1],y[2]])
        emit(repo=repo,tool='multichecker',n=n,sc='rule-edit',raw=raw)
        shutil.rmtree(rd+'/cmd');G=set()
        for x in json.loads(R.run()[4])['Issues'] or []:G.add((os.path.relpath(x['Pos']['Filename'],R.r),x['Pos']['Line'],x['Rule'].split('/')[1]))
        print('findings: golyze',len(G),'multichecker',len(M),'only golyze',len(G-M),'only multichecker',dict(collections.Counter(explain(R,x,G) for x in M-G)),flush=True)
        if gcl and n in(1,50,200):golangci(R,repo,n,reps)
        if not repo:continue
    # the same convention as YAML patterns and as Go rules
    for n in ns:
        for kind in('pattern','go'):
            setup(R,'types',n if kind=='go' else 0,False)
            if kind=='pattern':
                os.makedirs(rd)
                for i in range(n):open(f'{rd}/p{i}.yaml','w').write('options:\n  functions: { type: "[]string", default: [%s] }\nmessage: "rule %d: do not call {f}"\nhint: use something else\npattern: $f($*_)\nwhere:\n  f: { object: { in: $options.functions } }\n'%(gen.CALLEES[i%16],i))
                open(R.r+'/golyze.yaml','w').write('rules:\n'+''.join(f'  local/p{i}: error\n' for i in range(n)))
            R.run()
            for sc in SC[:-1]:
                raw=[]
                for i in range(reps):
                    if sc!='dev-cold':prime(R,sc,R.run)
                    edits(R,sc,i)
                    if sc=='rule-edit':
                        if kind=='go':touch(R,n//2)
                        else:
                            q=f'{rd}/p{n//2}.yaml';R.save(q,re.sub(r'"rule (\d+)[^:]*:',r'"rule \1.%d:'%time.time_ns(),open(q).read()))
                    raw.append(R.run()[:3])
                emit(repo=repo,tool='golyze',mode='kinds',variant=kind,n=n,sc=sc,raw=raw)
    R.close()
def golangci(R,repo,n,reps):
    v='v2.16.0' # `golangci-lint custom` clones a tag
    d=R.d+'/plug';shutil.rmtree(d,ignore_errors=True);shutil.copytree(R.r+'/.golyze/rules',d);os.makedirs(d+'/plugin',exist_ok=True)
    open(d+'/plugin/plugin.go','w').write(PLUG)
    g=meas.S+'/golangci-lint';e=dict(R.env,GOLANGCI_LINT_CACHE=R.d+'/gcl',GOFLAGS='-mod=mod')
    if not os.path.exists(g):r=sh(['go','install',f'github.com/golangci/golangci-lint/v2/cmd/golangci-lint@{v}'],R.d+'/r',dict(e,GOBIN=meas.S));assert r[3]==0,open(R.d+'/err').read()
    assert sh(['go','get','github.com/golangci/plugin-module-register@v0.1.2'],d,e)[3]==0,open(R.d+'/err').read()
    open(d+'/.custom-gcl.yml','w').write(f'version: {v}\nname: custom\ndestination: .\nplugins:\n  - module: example.com/rules\n    import: example.com/rules/plugin\n    path: {d}\n')
    open(R.d+'/gcl.yml','w').write('version: "2"\nlinters:\n  default: none\n  enable: [rules]\n  settings:\n    custom:\n      rules:\n        type: module\nissues:\n  max-issues-per-linter: 0\n  max-same-issues: 0\n')
    def custom():r=sh([g,'custom'],d,e);assert r[3]==0,open(R.d+'/err').read()[-1500:];return r
    def run():
        r=sh([d+'/custom','run','-c',R.d+'/gcl.yml','--allow-parallel-runners','./...'],R.r,e);assert r[3] in(0,1),open(R.d+'/err').read()[-1500:];return r
    custom();run()
    for sc in('dev-cold','warm','edit','edit-api','rule-edit'):
        raw=[]
        for i in range(reps if sc!='rule-edit' else 2):
            if sc=='dev-cold':shutil.rmtree(R.d+'/gcl',ignore_errors=True)
            else:prime(R,sc,run)
            if sc!='dev-cold':edits(R,sc,i)
            if sc=='rule-edit':
                q=f'{d}/r{n//2}/r{n//2}.go';R.save(q,open(q).read()+f'// {time.time_ns()}\n');b=custom()
                y=run();raw.append([b[0]+y[0],b[1]+y[1],y[2]]);continue
            raw.append(run()[:3])
        emit(repo=repo,tool='golangci-custom',n=n,sc=sc,raw=raw)
if __name__=='__main__':
    mode,repo=sys.argv[1:3];small=os.environ.get('EXP_QUICK')=='1'
    if mode=='scale':
        series(repo,[('mix',n,True) for n in((0,1,10) if small else(0,1,10,50,100,200))],3)
    elif mode=='classes':
        series(repo,[('mix',n,False) for n in(1,50,200)]+[(c,n,True) for c in('syntax','types','ssa') for n in(100,)]+[('facts',n,True) for n in(1,10,50)],3)
    elif mode=='ab':ab(repo,(1,) if small else (10,) if repo=='tailscale' else (10,100),2 if small else 5 if repo=='tailscale' else 7)
    elif mode=='nocache':nocache(repo)
    elif mode=='tools':tools(repo,(1,) if small else(1,10,50,100,200),3,True)
    elif mode=='fuzz':
        n=6 if small else 40;f=0
        for v,y in(('cache',True),('cache+pure',False),('slim+pure',False),('slim+cache+pure',False)):
            for s in((1,) if small else range(1,4)):f+=fuzz.main(v,'',y,n,s+10*len(v))
        print('correct variants: %d mismatches'%f)
        for b,v,y in(('level','cache',False),('closure','cache',False),('deps','cache',True),('','cache+pure',True)):
            print('broken on purpose (%s): %s'%(b or 'by-name rule declared local','detected' if any(fuzz.main(v,b,y,n,30+s) for s in range(3)) else 'NOT DETECTED'),flush=True)
        sys.exit(f>0)
