import sys,os,shutil
sys.path.insert(0,'/tmp/w/golyze/exp'); import synth
# usage: mk.py repo rules-kind ; kinds: none, mix100 (no facts), real100 (40 syntax,45 types,10 ssa,5 facts)
root,kind=sys.argv[1:3]
d=root+'/.golyze/rules'
shutil.rmtree(root+'/.golyze',ignore_errors=True)
if kind=='none': synth.config(root,0,True); sys.exit()
os.makedirs(d)
if kind=='real100':
    old=synth.kind
    synth.kind=lambda c,i: 'facts' if i%20==1 else old(c,i)
synth.module(d,'mix',100); synth.config(root,100,True)
