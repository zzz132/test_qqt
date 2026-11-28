"""Exercise project identity staging against a disposable original client copy."""
import argparse
import hashlib
import importlib.util
from pathlib import Path
import shutil
import struct
import subprocess
import sys

ROOT=Path(__file__).resolve().parents[1]

def load(name):
    spec=importlib.util.spec_from_file_location(name.replace('-','_'),ROOT/'scripts'/(name+'.py'))
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
    return module

def digest(path): return hashlib.sha256(path.read_bytes()).hexdigest()

def snapshot(root,branding):
    package=(root/'data/object.pkg').read_bytes()
    return {name:(expanded,package[start:start+size]) for name,start,expanded,size in branding.archive_rows(root)}

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-client',required=True,type=Path)
    parser.add_argument('--output',required=True,type=Path)
    args=parser.parse_args()
    source=args.source_client.resolve();target=args.output.resolve()
    if target.exists(): raise ValueError('Use a new disposable output directory')
    target.mkdir(parents=True)
    for path in source.iterdir():
        if path.suffix.lower() in ('.exe','.dll','.pyd','.url'):
            shutil.copy2(path,target/path.name)
    shutil.copytree(source/'res/uiRes',target/'res/uiRes')
    (target/'data').mkdir()
    for name in ('object.idx','object.pkg'):shutil.copy2(source/'data'/name,target/'data'/name)
    branding=load('stage-client-branding');publisher=load('set-client-publisher')
    original=snapshot(target,branding)
    archived_retired={name for name in original if branding.retired.is_retired(name.decode('ascii'))}
    untouched={name:digest(target/name) for name in ('Atl.dll','python23.dll','fmodex.dll','zlib1.dll')}
    executables={p.name:publisher.inspect(p,allow_signed=True)[0] for p in publisher.native_paths(target)}
    # Exercise all retired HD mappings, loose copies and orphan known pixels.
    hd=target/'res/qqt-hd';(hd/'pixels').mkdir(parents=True)
    other_pixel=hashlib.sha256(b'other-hd').digest()
    other_record=bytes([7])*32+struct.pack('<4I',40,40,80,80)+other_pixel
    logo_records=[]; logo_pixels=[]
    for i,(relative,(key,old_pixel_hash)) in enumerate(branding.retired.RETIRED.items()):
        pixel=hashlib.sha256(('logo-hd-%d'%i).encode()).digest()
        logo_pixels.append(pixel)
        logo_records.append(bytes.fromhex(key)+struct.pack('<4I',40,40,80,80)+pixel)
        (hd/'pixels'/(pixel.hex()+'.bin')).write_bytes(b'logo-hd')
        (hd/'pixels'/(old_pixel_hash+'.bin')).write_bytes(b'orphan-old-pixels')
        loose=target/relative;loose.parent.mkdir(parents=True,exist_ok=True)
        loose.write_bytes(b'old-loose-image')
    (hd/'index.bin').write_bytes(b'QQTHDIM1'+struct.pack('<I',4)+b''.join(logo_records)+other_record)
    (hd/'pixels'/(other_pixel.hex()+'.bin')).write_bytes(b'other-hd')
    subprocess.run([sys.executable,str(ROOT/'scripts/patch-python23-feature-ui.py'),str(target/'res/uiRes'),
                    '--pytools',str(ROOT/'build-assets/pytools')],check=True)
    section=target/'res/uiRes/uiSelSect.pyc'
    assert branding.SECTION_TEASER.encode('gbk') in section.read_bytes()
    counts=branding.stage(target)
    assert branding.SECTION_TEASER.encode('gbk') not in section.read_bytes()
    assert counts['python_strings']>0 and counts['native_strings']>0,counts
    assert counts['logo_resources_removed']==len(archived_retired),counts
    for name in ('Client.exe','QQTSection.dll','QQTModules.dll','QQTLiveUpdate.exe','QQTTempDll.dll'):
        assert b'qqtang.qq.com' not in (target/name).read_bytes().lower(),name
        assert 'QQ号'.encode('gbk') not in (target/name).read_bytes(),name
    assert (hd/'index.bin').read_bytes()==b'QQTHDIM1'+struct.pack('<I',1)+other_record
    assert all(not (hd/'pixels'/(pixel.hex()+'.bin')).exists() for pixel in logo_pixels)
    branding.retired.check_absent(target)
    assert (hd/'pixels'/(other_pixel.hex()+'.bin')).read_bytes()==b'other-hd'
    after=snapshot(target,branding)
    assert set(after)==set(original)-archived_retired
    assert all(original[name]==data for name,data in after.items())
    paths=publisher.native_paths(target)
    assert any(p.name=='Core.dll' for p in paths)
    for path in paths:
        publisher.patch(path,strip_signature=True)
        publisher.patch(path,check=True)
        code,_,versions=publisher.inspect(path)
        assert code==executables[path.name],path.name
        def values(node):
            result={}
            for c in node['children']:
                if c['key'] in ('CompanyName','LegalCopyright'):
                    result[c['key']]=c['value'].decode('utf-16le').rstrip('\0')
                result.update(values(c))
            return result
        for data in versions.values():
            props=values(publisher.parse_block(data)[0])
            assert props.get('CompanyName')==publisher.COMPANY,(path.name,props)
            assert props.get('LegalCopyright')==publisher.COMPANY,(path.name,props)
    assert all(digest(target/name)==value for name,value in untouched.items())
    branding.stage(target,True)
    subprocess.run([sys.executable,str(ROOT/'scripts/patch-python23-feature-ui.py'),str(target/'res/uiRes'),
                    '--pytools',str(ROOT/'build-assets/pytools'),'--check'],check=True)
    before={p.relative_to(target):digest(p) for p in target.rglob('*') if p.is_file()}
    assert branding.stage(target)=={'python_strings':0,'native_strings':0,'logo_resources_removed':0}
    for path in paths:publisher.patch(path,strip_signature=True)
    assert before=={p.relative_to(target):digest(p) for p in target.rglob('*') if p.is_file()}
    # Patcher idempotence includes complete replacement of the retired splash.
    subprocess.run([sys.executable,str(ROOT/'scripts/patch-python23-feature-ui.py'),str(target/'res/uiRes'),
                    '--pytools',str(ROOT/'build-assets/pytools')],check=True)
    assert before=={p.relative_to(target):digest(p) for p in target.rglob('*') if p.is_file()}
    print('PASS:',counts,'native_metadata_modules=',len(paths),
          'retained_native_resources=',len(after),
          'all executable code/third-party libraries retained; old signed metadata replaced; HD/loose/archive cleanup; repeated staging byte-identical')

if __name__=='__main__':main()
