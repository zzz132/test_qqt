#!/usr/bin/env python3
"""Test 1.3 registration, collision handling and real Python 2.3 imports."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0,str(ROOT/'scripts'))
import authored_item_registry
import weekly_background_registry


def literal23(value):
    if isinstance(value,bytes): return repr(value)[1:]
    if isinstance(value,str): return literal23(value.encode('gbk'))
    if isinstance(value,tuple): return '('+','.join(literal23(v) for v in value)+(',)' if value else ')')
    if isinstance(value,dict): return '{'+','.join(literal23(k)+':'+literal23(v) for k,v in value.items())+'}'
    return repr(value)


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args()
    original,output=args.client_root.resolve(),args.output.resolve()
    if output==original or original in output.parents or output in original.parents:
        raise RuntimeError('test client must be separate from original')
    output.mkdir(parents=True,exist_ok=False)
    client=output/'client'
    names=[f'object/{stem}{suffix}' for stem in ('itemCFG','commodityCFG') for suffix in ('.py','.pyc')]
    names += ['config/'+n for n in ('PetCfg.ini','propdescrip.xml','DealProp2.xml')]
    names += [p.relative_to(original).as_posix() for p in (original/'res/uiRes/icon/item').glob('item24*.img')]
    names += [item[key] for item in weekly_background_registry.load_plan()['items']
              for key in ('source_art', 'source_icon')]
    hashfile=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()
    original_hashes={n:hashfile(original/n) for n in names}
    for name in names:
        dest=client/name;dest.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(original/name,dest)
    spec=importlib.util.spec_from_file_location('authored_registry_test',ROOT/'scripts/patch-python23-item-registry.py')
    registry=importlib.util.module_from_spec(spec)
    sys.modules[spec.name]=registry
    spec.loader.exec_module(registry)
    registry.configure_xdis(ROOT/'build-assets/pytools')
    pyc=client/'object/itemCFG.pyc'
    before=registry.read_python23_data(pyc)
    stamp=pyc.read_bytes()[:8]
    snapshots=lambda:{n:hashfile(client/n) for n in names}
    def rejected(action):
        hashes=snapshots()
        try:action()
        except RuntimeError:pass
        else:raise AssertionError('invalid authored registry accepted')
        assert snapshots()==hashes,'rejected operation changed files'
    # Seed the documented previous release in the isolated copy, so migration
    # coverage works with either an old or an already-updated installed client.
    def reviewed_rows(path):
        return {r['item_id']:(r['category'],r['resource_id'],r['name'],r['description'],'',0)
                for r in json.loads(path.read_text(encoding='utf8'))}
    # Accept every explicitly shipped description, including multiple versions
    # for one item, without accepting arbitrary edits to source or bytecode.
    commodity_pyc=client/'object/commodityCFG.pyc'
    commodity_before=registry.read_python23_data(commodity_pyc)
    authored_item_registry.sync(registry,client)
    retired=set(range(32990,33000))|{34000,34001}
    commodity_after=registry.read_python23_data(commodity_pyc)
    reviewed=set(authored_item_registry.rows(authored_item_registry.PLAN))
    for key,value in commodity_before.items():
        if key!='commodityList':assert commodity_after[key]==value
    assert all(commodity_after['commodityList'][key]==value
               for key,value in commodity_before['commodityList'].items() if key not in reviewed), 'unrelated compiled offers changed'
    assert not retired.intersection(commodity_after['commodityList'])
    assert not retired.intersection(registry.read_source_dictionary(client/'object/commodityCFG.py','commodityList'))
    previous_variants=authored_item_registry.previous_variants()
    assert len(previous_variants)==len(json.loads(authored_item_registry.PREVIOUS.read_text(encoding='utf8')))
    for variant in previous_variants:
        authored_item_registry.reviewed_item_registry.sync(registry,client,
            variant,reviewed_rows(authored_item_registry.PLAN))
        rejected(lambda:authored_item_registry.sync(registry,client,True))
        assert authored_item_registry.sync(registry,client)
    authored_item_registry.reviewed_item_registry.sync(registry,client,
        reviewed_rows(authored_item_registry.LEGACY),reviewed_rows(authored_item_registry.PLAN))
    rejected(lambda:authored_item_registry.sync(registry,client,True))
    assert authored_item_registry.sync(registry,client)
    assert not authored_item_registry.sync(registry,client)
    assert not authored_item_registry.sync(registry,client,True)
    after=registry.read_python23_data(pyc)
    assert pyc.read_bytes()[:8]==stamp
    for key,value in before.items():
        if key!='itemList':assert after[key]==value
    reviewed_ids = {row['item_id'] for row in json.loads(authored_item_registry.PLAN.read_text(encoding='utf8'))}
    assert all(after['itemList'][key]==value for key,value in before['itemList'].items() if key not in reviewed_ids),'unrelated compiled overrides changed'
    items=json.loads(authored_item_registry.PLAN.read_text(encoding='utf8'))
    source=client/'object/itemCFG.py'
    rows=registry.read_source_dictionary(source,'itemList')
    for row in items:
        key=row['item_id']
        assert rows[key][:4]==(row['category'],row['resource_id'],row['name'],row['description'])
        assert after['itemList'][key]==tuple(v.encode('gbk') if isinstance(v,str) else v for v in rows[key])
    # Neither registry may silently overwrite an unknown description for any
    # of the revised items, even when the other registry still has approved text.
    for item_id in (32002,32010,32011,32012,32013):
        current=rows[item_id]
        unknown=(current[3]+' [unreviewed]').encode('gbk')
        saved_source=source.read_bytes()
        description=current[3].encode('gbk')
        assert saved_source.count(description)==1
        source.write_bytes(saved_source.replace(description,unknown))
        rejected(lambda:authored_item_registry.sync(registry,client))
        source.write_bytes(saved_source)
        saved_pyc=pyc.read_bytes()
        namespace=registry.read_python23_data(pyc)
        edited=list(namespace['itemList'][item_id]);edited[3]=unknown
        registry.rewrite_final_dictionary_rows(pyc,'itemList',namespace,
            {item_id:tuple(edited)},saved_pyc,(source,saved_source))
        rejected(lambda:authored_item_registry.sync(registry,client))
        pyc.write_bytes(saved_pyc)
    # Conflicting ownership and accidental commodity publication are rejected
    # without modifying either source or compiled registries.
    saved=source.read_bytes()
    source.write_bytes(saved.replace(items[0]['name'].encode('gbk'),b'collision'))
    rejected(lambda:authored_item_registry.sync(registry,client))
    source.write_bytes(saved)
    commodity=client/'object/commodityCFG.py'
    saved=commodity.read_bytes()
    text=saved.decode('gbk');close=text.rfind('}');line=text.rfind('\n',0,close)+1
    commodity.write_bytes((text[:line]+"\t\t32001:('bg',1001,'GM-only',''),\n"+text[line:]).encode('gbk'))
    rejected(lambda:authored_item_registry.sync(registry,client))
    commodity.write_bytes(saved)
    # Complete normal build-time registration must still pass its own check.
    command=[sys.executable,ROOT/'scripts/patch-python23-item-registry.py','--client-root',client,'--xdis-root',ROOT/'build-assets/pytools']
    subprocess.run([str(a) for a in command],cwd=ROOT,check=True)
    subprocess.run([str(a) for a in command]+['--check'],cwd=ROOT,check=True)
    hashes=snapshots()
    subprocess.run([str(a) for a in command],cwd=ROOT,check=True)
    assert snapshots()==hashes,'full patcher is not idempotent'
    native='import marshal\n'
    for stem,dictionary in [('itemCFG','itemList'),('commodityCFG','commodityList')]:
        path=client/f'object/{stem}.pyc'
        namespace=registry.read_python23_data(path)
        native+="f=open(%s,'rb');f.read(8);c=marshal.load(f);f.close();n={};exec c in n\n" % literal23(str(path))
        for key,value in namespace.items():
            native+='assert n[%s]==%s\n' % (literal23(key),literal23(value))
    native+="print 'PASS: %d authored items imported in native Python 2.3'\n" % len(items)
    nativepath=output/'native-python23.py'
    nativepath.write_bytes(native.encode('ascii'))
    powershell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(a) for a in [powershell,'-NoProfile','-ExecutionPolicy','Bypass','-File',ROOT/'scripts/run-python23.ps1','-PythonDll',original/'python23.dll','-ScriptFile',nativepath]],cwd=ROOT,check=True)
    assert original_hashes=={n:hashfile(original/n) for n in names},'original client changed'
    result={'passed':True,'ids':[r['item_id'] for r in items],'native_python23':True,'existing_compiled_rows_preserved':True,'idempotent':True,'collision_rejected_without_writes':True,'commodity_publication_rejected':True,'historical_text_variants_verified':len(previous_variants),'unknown_text_rejected_in_source_and_bytecode':True}
    (output/'result.json').write_text(json.dumps(result,indent=2)+'\n',encoding='utf8')
    print(json.dumps(result))


if __name__=='__main__':main()
