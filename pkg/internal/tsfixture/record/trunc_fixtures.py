import json,sys,os,glob
# Only fixtures over 1 MB are cut (the google interactions image-output base64
# files, ~22 MB, incompressible): the TS tests that read them still pass. A
# smaller fixture is left whole because tests read it back and snapshot it.
MAX=3000; KEEP=300; MINFILE=1_000_000
def tr(v):
    if isinstance(v,str):
        return v[:KEEP] if len(v)>MAX else v
    if isinstance(v,list): return [tr(x) for x in v]
    if isinstance(v,dict): return {k:tr(x) for k,x in v.items()}
    return v
n=0
for f in glob.glob('packages/*/src/**/__fixtures__/*',recursive=True):
    if os.path.getsize(f)<MINFILE: continue
    raw=open(f).read()
    out=[]
    changed=False
    if f.endswith('.json'):
        try:
            d=json.loads(raw); new=json.dumps(tr(d)); out=[new]; changed=True
        except Exception as e: continue
    else:
        for line in raw.split('\n'):
            try:
                d=json.loads(line); out.append(json.dumps(tr(d),separators=(',',':')) if True else line); changed=True
            except Exception: out.append(line)
    if changed:
        open(f,'w').write('\n'.join(out)+('\n' if not f.endswith('.json') else ''))
        print(f, os.path.getsize(f)); n+=1
print(n)
