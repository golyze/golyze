import os,sys,json,time,shutil,subprocess,resource,statistics as st,re
sys.path.insert(0,os.path.dirname(os.path.abspath(__file__)));import gen,itertools
NO=itertools.count()
S=os.environ['EXP_DIR'];B=os.environ['EXP_BENCH']
env0=dict(os.environ,GOTOOLCHAIN='go1.27.5',GOFLAGS='',CGO_ENABLED='0',GOWORK='off',GOCACHE=S+'/gocache')
GR=subprocess.run(['go','env','GOROOT'],env=env0,capture_output=True,text=True).stdout.strip()
env0.pop('GOTOOLDIR',None);env0.update(GOROOT=GR,PATH=GR+'/bin:'+env0['PATH'],GOTOOLCHAIN='local',GOMODCACHE=B+'/gomodcache')
def sh(cmd,cwd,env):
    t=time.time();p=subprocess.Popen(cmd,cwd=cwd,env=env,stdout=subprocess.PIPE,stderr=open(cwd+'/../err','w'))
    out=p.stdout.read();_,s,ru=os.wait4(p.pid,0);w=time.time()-t
    return w,ru.ru_utime+ru.ru_stime,ru.ru_maxrss/1e3,os.waitstatus_to_exitcode(s),out
class Repo:
    def __init__(s,name,bin):
        s.name=name;s.bin=bin;s.d=f'{S}/w-{name}-{os.getpid()}-{next(NO)}';s.r=s.d+'/r';s.c=s.d+'/c'
        os.makedirs(s.d);subprocess.run(['cp','-R','--reflink=auto',f'{B}/repos/{name}',s.r],capture_output=True)
        s.env=dict(env0,GOLYZE_CACHE=s.c);s.target=s.pick()
    def pick(s):
        o=subprocess.run(['go','list','-e','-json=ImportPath,Dir,GoFiles,Imports','./...'],cwd=s.r,env=s.env,capture_output=True,text=True).stdout
        dec=json.JSONDecoder();P=[];i=0
        while i<len(o.rstrip()):
            x,i=dec.raw_decode(o,i);P.append(x);i+=1
        own={p['ImportPath']:p for p in P};n={}
        for p in P:
            for m in p.get('Imports') or []:
                if m in own:n[m]=n.get(m,0)+1
        for k in sorted((k for k in own if own[k].get('GoFiles')),key=lambda k:(-n.get(k,0),k)):
            for f in sorted(own[k]['GoFiles']):
                q=own[k]['Dir']+'/'+f
                if not re.search(r'(?m)^// Code generated .* DO NOT EDIT\.$',open(q).read()):return q
    def run(s,*a):
        r=sh([s.bin,'run','-format','json',*a,'./...'],s.r,s.env)
        assert r[3] in(0,1),open(s.d+'/err').read()[:1500]
        return r
    def save(s,p,t):
        open(p+'.tmp','w').write(t);os.rename(p+'.tmp',p)
    def cold(s):
        for x in os.listdir(s.c):
            if x!='worker':shutil.rmtree(s.c+'/'+x) if os.path.isdir(s.c+'/'+x) else os.remove(s.c+'/'+x)
    def close(s): shutil.rmtree(s.d)
def med(rs): return [round(st.median(x[i] for x in rs),3) for i in(0,1,2)]
def scen(R,cls,n,builtin,reps=3,only=None):
    rd=R.r+'/.golyze/rules';o={}
    if os.path.exists(R.r+'/.golyze'):shutil.rmtree(R.r+'/.golyze')
    if os.path.exists(R.c):shutil.rmtree(R.c)
    if n:gen.module(rd,cls,n)
    gen.config(R.r,n,builtin)
    want=lambda k:only is None or k in only
    o['first']=med([R.run()])
    if n:
        w=R.c+'/worker';o['binMB']=round(max(os.path.getsize(f'{w}/{x}/golyze') for x in os.listdir(w))/1e6,1)
    if want('dev-cold'):
        L=[]
        for _ in range(reps):R.cold();L.append(R.run())
        o['dev-cold']=med(L)
    if want('warm'):o['warm']=med([R.run() for _ in range(5)])
    orig=open(R.target).read();gm=open(R.r+'/go.mod').read()
    for k,p,base,f in(('edit',R.target,orig,lambda i:orig+f'\n// e{i} {time.time_ns()}\n'),('edit-api',R.target,orig,lambda i:orig+f'\nfunc GolyzeBench{time.time_ns()}() {{}}\n'),('go.mod',R.r+'/go.mod',gm,lambda i:gm+f'\n// e{time.time_ns()}\n')):
        if not want(k):continue
        L=[]
        for i in range(reps):
            R.save(p,base);R.run();R.save(p,f(i));L.append(R.run())
        R.save(p,base);o[k]=med(L)
    R.run()
    if n and want('rule-edit'):
        L=[];i=n//2;q=f'{rd}/r{i}/r{i}.go'
        for _ in range(reps):
            src=open(q).read();src=re.sub(r'"rule %d(\.\d+)?:'%i,'"rule %d.%d:'%(i,time.time_ns()),src);R.save(q,src);L.append(R.run())
        o['rule-edit']=med(L)
    if n and want('rule-add'):
        gen.rule(rd,cls,n);gen.index(rd,range(n+1));gen.config(R.r,n+1,builtin);o['rule-add']=med([R.run()])
    return o
if __name__=='__main__':
    repo,cls,builtin,ns=sys.argv[1],sys.argv[2],sys.argv[3]=='b',[int(x) for x in sys.argv[4].split(',')]
    bin=S+'/'+(sys.argv[5] if len(sys.argv)>5 else 'golyze-r0');out=S+'/rb/results.jsonl'
    R=Repo(repo,bin)
    try:
        for n in ns:
            load=os.getloadavg()[0];o=scen(R,cls,n,builtin)
            o.update(repo=repo,cls=cls,builtin=builtin,n=n,load=round(load,1),bin=os.path.basename(bin))
            open(out,'a').write(json.dumps(o)+'\n')
            print(repo,cls,'b' if builtin else '-',n,'load %.1f'%load,' '.join(f'{k} {v[0]:.2f}' if isinstance(v,list) else f'{k} {v}' for k,v in o.items() if isinstance(v,list) or k=='binMB'),'rss %d'%o['dev-cold'][2],flush=True)
    finally:R.close()
