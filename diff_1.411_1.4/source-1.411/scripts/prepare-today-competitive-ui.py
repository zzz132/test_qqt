"""Prepare two local PYC fragments without regenerating unrelated local UI."""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]

def sha(data): return hashlib.sha256(data).hexdigest()

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client',type=Path,required=True)
    p.add_argument('--output',type=Path,required=True)
    p.add_argument('--base-ref',required=True)
    p.add_argument('--xdis-path',type=Path)
    a=p.parse_args()
    if a.xdis_path: sys.path.insert(0,str(a.xdis_path))
    from xdis.load import load_module
    spec=importlib.util.spec_from_file_location('feature_ui_patch',ROOT/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    def ascii_source(text): return patch.ascii_gbk_source(text.replace('coding: utf-8','coding: ascii')).encode('ascii')
    a.output.mkdir(parents=True,exist_ok=True)
    records=[]
    for name in ('uiRoom','uiMain'):
        target=a.client/'res/uiRes'/(name+'.pyc')
        original=target.read_bytes()
        version,_,_,code,*_=load_module(str(target))
        assert version==(2,3),'unsupported retail PYC'
        payloads=[(i,c.encode('latin1') if isinstance(c,str) else c) for i,c in enumerate(code.co_consts)
                  if isinstance(c,(str,bytes)) and b'QQT_FEATURE_UI_V1' in (c.encode('latin1') if isinstance(c,str) else c)]
        assert len(payloads)==1,'ambiguous payload'
        index,old=payloads[0]
        assert b'QQT_COMPETITIVE_TODAY|' not in old,'already contains a competitive fragment; review instead of duplicating'
        if name=='uiRoom':
            new=old+b'\n'+ascii_source((ROOT/'scripts/feature-ui/today_competitive_fragment.py').read_text(encoding='utf-8'))
            assert new.startswith(old),'room local content not preserved'
        else:
            relative='scripts/feature-ui/adventure_progress_fragment.py'
            old_fragment=ascii_source(subprocess.check_output(['git','show',a.base_ref+':'+relative],cwd=ROOT).decode('utf-8'))
            new_fragment=ascii_source((ROOT/relative).read_text(encoding='utf-8'))
            assert old.count(old_fragment)==1,'local main fragment differs from reviewed base'
            new=old.replace(old_fragment,new_fragment,1)
        old_constant=b's'+struct.pack('<i',len(old))+old
        new_constant=b's'+struct.pack('<i',len(new))+new
        assert original.count(old_constant)==1,'ambiguous serialized constant'
        candidate=original.replace(old_constant,new_constant,1)
        dest=a.output/(name+'.pyc');backup=a.output/(name+'.before.pyc')
        assert not dest.exists() and not backup.exists(),'output exists; preserve it'
        backup.write_bytes(original);dest.write_bytes(candidate)
        _,_,_,after,*_=load_module(str(dest))
        assert code.co_code==after.co_code and code.co_names==after.co_names
        assert len(code.co_consts)==len(after.co_consts)
        assert candidate.replace(new_constant,old_constant,1)==original
        # Admission was explicitly deferred by the user. This update adds no
        # new admission payload, launcher change, or unrelated runtime hook.
        assert old.count(b'qqtRuntimeAdmission')==new.count(b'qqtRuntimeAdmission')
        records.append({'target':str(target),'candidate':str(dest),'backup':str(backup),
                        'before_sha256':sha(original),'after_sha256':sha(candidate),
                        'constant_index':index,'bytecode_and_other_serialized_bytes_preserved':True})
    (a.output/'manifest.json').write_text(json.dumps({'base_ref':a.base_ref,'files':records,'installed':False},ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(records,ensure_ascii=False))

if __name__=='__main__':main()
