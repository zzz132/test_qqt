#!/usr/bin/env python3
"""Run the downloaded-data loader under the real Python 2.3 runtime and build a PNG pack."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import subprocess
from PIL import Image

ROOT=Path(__file__).resolve().parents[1]
def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args();out=args.output.resolve();out.mkdir(parents=True,exist_ok=False)
    spec=importlib.util.spec_from_file_location('activitypack',ROOT/'scripts/build-activity-content-pack.py');pack=importlib.util.module_from_spec(spec);spec.loader.exec_module(pack)
    image=Image.new('RGBA',(31,35),(80,120,210,200));image.save(out/'frame.png')
    entries=[]
    for i,category in enumerate(pack.CATEGORIES):
        entry={'id':33000+i,'category':category,'name':'资源测试','description':'动态资源测试','frames':['frame.png'],'icon':'frame.png'}
        if category not in pack.STILL:
            actions=['stand','walk']
            if category=='cloth':actions+='slow wait cry die faint lose sit trigger win'.split()
            entry['action_frames']={a:['frame.png']*4 for a in actions}
        if category=='petcard':entry['pet']={'skills':[1,3,8],'sell_price':800,'idle_ms':125,'walk_ms':100,'stages':[{'stand':['frame.png']*4,'walk':['frame.png']*4} for _ in range(3)]}
        entries.append(entry)
    descriptor={'schema':1,'items':entries,'bundles':[{'id':'version-test','name':'固定内容测试礼包','items':[{'item_id':33000,'quantity':2}]}]}
    path=out/'descriptor.json';path.write_text(json.dumps(descriptor,ensure_ascii=False),encoding='utf8');pack.build(path,out/'content.zip')
    fragment=(ROOT/'scripts/feature-ui/dynamic_item_registry_fragment.py').read_text(encoding='utf8')
    source="import sys\nmodule=type(sys)('itemCFG');module.itemList={1:('original',)};sys.modules['itemCFG']=module\n"
    source+="class Source:\n def read(self, limit): return data[:limit]\n def close(self): pass\ndef fakeOpen(path, mode):\n assert path=='config/activity-content/items.tsv' and mode=='rb'\n return Source()\n"
    data=''.join('%d\t%s\t%d\tb2e2cad4\tb2e2cad4\n'%(x['id'],x['category'],x['id']) for x in entries)
    source+='data=%r\n'%data
    source+="scope={'open':fakeOpen}\nexec %r in scope\nassert len(module.itemList)==26\nassert module.itemList[33000]==('platform',33000,'\\xb2\\xe2\\xca\\xd4','\\xb2\\xe2\\xca\\xd4','',0)\n" % fragment
    source+="scope['qqtLoadActivityItemRegistry']();assert len(module.itemList)==26\n"
    source+="invalid=['33003\\tplatform\\t33003\\tb2e2cad4\\tb2e2cad4\\nmalformed', '1\\tplatform\\t1\\tb2e2cad4\\tb2e2cad4\\n','33000\\tbg\\t33000\\tb2e2cad4\\tb2e2cad4\\n','33004\\tpet\\t33004\\tb2e2cad4\\tb2e2cad4\\n']\n"
    source+="for data in invalid:\n try: scope['qqtLoadActivityItemRegistry']()\n except ValueError: pass\n else: raise AssertionError('bad registry accepted')\n assert len(module.itemList)==26 and module.itemList[33003][0]=='cap'\n"
    source+="print 'PASS: Python 2.3 activity registry, idempotence, collision and atomic rejection'\n"
    native=out/'native-python23.py';native.write_bytes(source.encode('ascii'))
    ps=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(x) for x in (ps,'-NoProfile','-ExecutionPolicy','Bypass','-File',ROOT/'scripts/run-python23.ps1','-PythonDll',args.client_root/'python23.dll','-ScriptFile',native)],check=True)
    result={'native_python23':True,'loader_atomic_validation':True,'generated_pack':str(out/'content.zip'),'items':len(entries),'bundles':1}
    (out/'result.json').write_text(json.dumps(result,indent=2),encoding='utf8');print(json.dumps(result))

if __name__=='__main__':main()
