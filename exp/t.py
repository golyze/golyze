import sys,subprocess,time,resource,shutil,tempfile,os
# t.py label repo [--gocache fresh] -- args
label,repo=sys.argv[1:3]; args=sys.argv[3:]
fresh='--fresh' in args; keepw='--worker' in args
args=[a for a in args if a not in('--fresh','--worker')]
C=tempfile.mkdtemp(prefix='cache.',dir='/tmp/w'); env=dict(os.environ,CGO_ENABLED='0',GOLYZE_CACHE=C)
if fresh: env['GOCACHE']=C+'/gocache'
W=os.environ.get('WC','/tmp/w/worker')
if keepw and os.path.isdir(W): shutil.copytree(W,C+'/worker',copy_function=shutil.copy2)
gol=os.environ.get('GOL','/tmp/w/bin/golyze')
o=open(f'/tmp/w/out.{label}.{repo}','w');e=open(f'/tmp/w/err.{label}.{repo}','w')
t=time.time();rc=subprocess.call([gol,'run']+args,cwd=f'/tmp/w/corpus/{repo}',env=env,stdout=o,stderr=e);w=time.time()-t
r=resource.getrusage(resource.RUSAGE_CHILDREN)
print(f'{label:18} {repo:11} rc={rc} wall={w:6.2f} user={r.ru_utime:6.1f} sys={r.ru_stime:5.1f} rssMB={r.ru_maxrss//1024} findings={sum(1 for _ in open(o.name))}',flush=True)
if '--savew' in os.environ.get('OPT',''): shutil.rmtree(W,ignore_errors=True); shutil.copytree(C+'/worker',W,copy_function=shutil.copy2)
shutil.rmtree(C)
