"""Prepare a lobby-only addition, preserving local UI and pending daily-mode UI."""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import subprocess
import sys

ROOT=Path(__file__).resolve().parents[1]
def sha(data):return hashlib.sha256(data).hexdigest()

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client',type=Path,required=True);p.add_argument('--output',type=Path,required=True)
    p.add_argument('--pending-ui',type=Path,required=True);p.add_argument('--base-ref',required=True)
    p.add_argument('--xdis-path',type=Path,required=True);a=p.parse_args()
    sys.path.insert(0,str(a.xdis_path));from xdis.load import load_module
    spec=importlib.util.spec_from_file_location('patch_ui',ROOT/'scripts/patch-python23-feature-ui.py');patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    def ascii_source(text):return patch.ascii_gbk_source(text.replace('coding: utf-8','coding: ascii')).encode('ascii')
    pending=json.loads((a.pending_ui/'manifest.json').read_text(encoding='utf-8'))
    previous={Path(f['target']).stem:f for f in pending['files']}
    a.output.mkdir(parents=True,exist_ok=False)
    records=[]
    for name in ('uiRoom','uiMain','uiSelRoom'):
        target=a.client/'res/uiRes'/(name+'.pyc');installed=target.read_bytes()
        original=installed
        input_path=target
        if name in previous:
            entry=previous[name]
            assert sha(installed)==entry['before_sha256'],'local UI drift: '+name
            input_path=Path(entry['candidate']);original=input_path.read_bytes()
            assert sha(original)==entry['after_sha256'],'pending candidate drift: '+name
        version,_,_,code,*_=load_module(str(input_path));assert version==(2,3)
        payloads=[c.encode('latin1') if isinstance(c,str) else c for c in code.co_consts if isinstance(c,(str,bytes)) and b'QQT_FEATURE_UI_V1' in (c.encode('latin1') if isinstance(c,str) else c)]
        assert len(payloads)==1
        old=payloads[0];new=old
        if name=='uiMain':
            relative='scripts/feature-ui/adventure_progress_fragment.py'
            before=ascii_source(subprocess.check_output(['git','show',a.base_ref+':'+relative],cwd=ROOT).decode('utf-8'))
            after=ascii_source((ROOT/relative).read_text(encoding='utf-8'))
            assert old.count(before)==1,'unreviewed main fragment'
            new=old.replace(before,after,1)
        elif name=='uiSelRoom':
            assert b'QQT_ROOM_PREVIEW|' not in old,'already amended; inspect instead of duplicating'
            new=old+b'\n'+ascii_source((ROOT/'scripts/feature-ui/room_preview_fragment.py').read_text(encoding='utf-8'))
        before=b's'+struct.pack('<i',len(old))+old;after=b's'+struct.pack('<i',len(new))+new
        assert original.count(before)==1
        candidate=original.replace(before,after,1)
        dest=a.output/(name+'.pyc');dest.write_bytes(candidate)
        backup=a.output/(name+'.before.pyc');backup.write_bytes(installed)
        _,_,_,updated,*_=load_module(str(dest))
        assert updated.co_code==code.co_code and updated.co_names==code.co_names and len(updated.co_consts)==len(code.co_consts)
        assert candidate.replace(after,before,1)==original
        assert new.count(b'qqtRuntimeAdmission')==old.count(b'qqtRuntimeAdmission')
        records.append({'target':str(target),'candidate':str(dest),'backup':str(backup),'before_sha256':sha(installed),'input_candidate_sha256':sha(original),'after_sha256':sha(candidate),'other_serialized_bytes_preserved':True})
    (a.output/'manifest.json').write_text(json.dumps({'base_ref':a.base_ref,'previous_ui':str(a.pending_ui),'files':records,'installed':False},ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(records,ensure_ascii=False))

if __name__=='__main__':main()
