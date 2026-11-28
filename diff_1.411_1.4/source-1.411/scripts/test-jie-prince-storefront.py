"""Publish ticket offers into copied source/Python2.3 tables, never installation."""
from pathlib import Path
import argparse,hashlib,importlib.util,json,os,shutil,subprocess,sys
import jie_prince_registry as tickets
ROOT=Path(__file__).resolve().parents[1]
def main():
 ap=argparse.ArgumentParser();ap.add_argument('--client-root',required=True,type=Path);ap.add_argument('--output',required=True,type=Path);args=ap.parse_args()
 original=args.client_root.resolve();out=args.output.resolve()
 assert original!=out and original not in out.parents and out not in original.parents
 out.mkdir(parents=True,exist_ok=False)
 names=['object/'+stem+ext for stem in ['itemCFG','commodityCFG'] for ext in ['.py','.pyc']]
 digest=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()
 originals={n:digest(original/n) for n in names}
 for n in names:
  p=out/n;p.parent.mkdir(parents=True,exist_ok=True);shutil.copyfile(original/n,p)
 # Use existing approved icon bytes only to exercise registry synchronization.
 for resource in [90,91]:
  rel=Path('res/uiRes/icon/platform')/f'platform{resource}.img';p=out/rel;p.parent.mkdir(parents=True,exist_ok=True);shutil.copyfile(original/rel,p)
 tickets.ASSETS=out
 spec=importlib.util.spec_from_file_location('ticket_registry_test',ROOT/'scripts/patch-python23-item-registry.py');registry=importlib.util.module_from_spec(spec);sys.modules[spec.name]=registry;spec.loader.exec_module(registry)
 before={stem:registry.read_python23_data(out/f'object/{stem}.pyc') for stem in ['itemCFG','commodityCFG']}
 tickets.sync(registry,out)
 for stem,key in [('itemCFG','itemList'),('commodityCFG','commodityList')]:
  after=registry.read_python23_data(out/f'object/{stem}.pyc');expected=dict(before[stem]);expected[key]=dict(expected[key])
  for item,row in tickets.ENTRIES.items():expected[key][item]=tuple(v.encode('gbk') if isinstance(v,str) else v for v in (row if key=='itemList' else row[:4]))
  assert after==expected,'unrelated compiled binding changed'
  rows=registry.read_source_dictionary(out/f'object/{stem}.py',key)
  for item,row in tickets.ENTRIES.items():assert rows[item]==(row if key=='itemList' else row[:4])
 assert not tickets.sync(registry,out) and not tickets.sync(registry,out,check=True)
 assert originals=={n:digest(original/n) for n in names}
 script=out/'actual-python23-check.py'
 code='import marshal\n'
 for stem,key in [('itemCFG','itemList'),('commodityCFG','commodityList')]:
  code+="f=open(u%s,'rb');f.read(8);c=marshal.load(f);f.close();n={};exec c in n\n"%ascii(str(out/f'object/{stem}.pyc'))
  code+="assert n[%r][990][:2]==('platform',90) and n[%r][991][:2]==('platform',91)\n"%(key,key)
 code+="print 'PASS retail Python2.3 executed: tickets 990/991 listed in platform90/91'\n"
 script.write_text(code,encoding='ascii',newline='\n')
 subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(original/'python23.dll'),'-ScriptFile',str(script)],check=True)
 report=dict(ok=True,candidate=str(out),original_unchanged=True,idempotent=True,tickets=[990,991],source_and_bytecode=True,python23_executed=True)
 (out/'verified.json').write_text(json.dumps(report,indent=2),encoding='utf-8');print(json.dumps(report))
if __name__=='__main__':main()