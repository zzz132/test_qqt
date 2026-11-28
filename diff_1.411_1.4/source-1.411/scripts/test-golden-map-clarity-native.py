"""Validate staged native archives and hidden original-GFX rendering, no Client.exe.

Uses an isolated index/package copy and existing inert map-render fixtures.
"""
import argparse
import importlib.util
import json
from pathlib import Path
import re
import shutil
import struct
import subprocess

import numpy as np
from PIL import Image
from golden_map_resources import ROOT,load_assets,planes,sha


def module(name):
    spec=importlib.util.spec_from_file_location(name.replace('-','_'),ROOT/'scripts'/(name+'.py'))
    result=importlib.util.module_from_spec(spec);spec.loader.exec_module(result);return result


def entries(raw):
    version,count,at,size=struct.unpack_from('<4I',raw)
    if version!=100 or at+size!=len(raw):raise ValueError('Unexpected object index')
    result={}
    for _ in range(count):
        length=struct.unpack_from('<H',raw,at)[0];at+=2
        name=raw[at:at+length].decode('ascii').replace('\\','/').lower();at+=length
        number,start,expanded,compressed=struct.unpack_from('<4I',raw,at);at+=16
        if number or name in result:raise ValueError('Unsupported index entry')
        result[name]=(start,expanded,compressed)
    if at!=len(raw):raise ValueError('Trailing object index')
    return result


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--compiler',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args()
    client,out=args.client_root.resolve(),args.output.resolve()
    if out.exists() or out.is_relative_to(client) or client.is_relative_to(out):raise ValueError('Use a new isolated output directory')
    if sha((client/'GFX.dll').read_bytes())!='a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386':raise ValueError('Unknown original GFX')
    out.mkdir(parents=True)
    staged=out/'staged';(staged/'data').mkdir(parents=True)
    original={name:(client/'data'/name).read_bytes() for name in ('object.idx','object.pkg')}
    for name,raw in original.items():(staged/'data'/name).write_bytes(raw)
    stage=module('stage-golden-map-clarity')
    stage.stage(staged);stage.stage(staged,check=True)
    indexed=entries(original['object.idx']);updated=entries((staged/'data/object.idx').read_bytes())
    package=(staged/'data/object.pkg').read_bytes()
    changed=[]
    if indexed.keys()!=updated.keys():raise ValueError('Resource names changed')
    for name,(start,expanded,length) in indexed.items():
        other,other_expanded,other_length=updated[name]
        if original['object.pkg'][start:start+length]!=package[other:other+other_length]:changed.append(name)
    manifest,assets=load_assets()
    if sorted(changed)!=sorted(r['resource'].lower() for r,_,_ in assets):raise ValueError('Archive changes differ from reviewed map resources')
    edited_ids = {row['id'] for row, _, _ in assets}
    native=ROOT/'native/qqt-scale'
    common=[str(args.compiler),'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static','-DUNICODE','-D_UNICODE','-I',str(native)]
    commands=[common+['-shared',str(native/'gfx_asset_capture_test.cpp'),str(native/'window.cpp'),str(native/'qqt-scale-mingw.def'),'-Wl,--kill-at','-luser32','-lgdi32','-lole32','-luuid','-lbcrypt','-lwindowscodecs','-o',str(out/'d3d8.dll')],
              common+[str(native/'gfx_hero_occlusion_test.cpp'),'-luser32','-lole32','-luuid','-o',str(out/'golden-map-test.exe')]]
    for index,command in enumerate(commands):
        result=subprocess.run(command,capture_output=True,timeout=90)
        (out/('compile-%d.log'%index)).write_bytes(result.stdout+result.stderr)
        if result.returncode:raise ValueError('Native fixture compilation failed; see compile log')
    read=module('stage-hd-ui').archive_reader(client)
    inventory=json.loads((ROOT/'docs/qa/golden-map-clarity-20261105/source-inventory.json').read_text(encoding='utf-8'))
    rawmap=(client/'map/town17_8.map').read_bytes()
    if sha(rawmap)!=inventory['map_sha256']:raise ValueError('Golden map changed since review')
    base_layers=list(struct.unpack_from('<585i',rawmap,20))
    numbering={r['id']:{3053:1,3054:3,3055:4,3060:11}.get(r['id'],r['id']%1000) for r in inventory['resources']}
    keypins={bytes(int(v,16) for v in re.findall(r'0x([0-9a-f]{2})',line)).hex() for line in (native/'map_pixel_pins.h').read_text().splitlines() if line.strip().startswith('{0x')}
    if any(key not in keypins for row in manifest['resources'] for key in row['source_keys']):raise ValueError('Missing native palette pins')
    scenes=('swatches.png','gold-only.png','brick-only.png','composition.png','actual-hero-map.png','resize-800.png','resize-1200.png')
    checks=[]
    for style in ('original','clarity'):
        records=[];offsets={};extra=100
        for row in inventory['resources']:
            elem=row['id'];raw=read(row['path'])
            if sha(raw)!=row['source_sha256']:raise ValueError('Review source changed')
            if style=='clarity' and elem in edited_ids:
                raw=stage.archive.read_archive_resource(staged,row['path'])
            for index,frame in enumerate(planes(raw)):
                number=numbering[elem] if index==0 else extra
                if index:extra+=1
                w,h=frame['width'],frame['height'];start=frame['offset']
                records.append(struct.pack('<3I2i',12000+number,w,h,frame['x'],frame['y'])+raw[start:start+w*h*3])
                offsets[number]=(row['properties']['x'],row['properties']['y'])
        layers=[12000+numbering[value] if value>0 else value for value in base_layers]
        hero=b'QHEROQA1'+struct.pack('<I',len(records))+b''.join(records)+struct.pack('<585i',*layers)
        offset_data=struct.pack('<I',len(offsets))+b''.join(struct.pack('<3i',number,*offsets[number]) for number in sorted(offsets))
        for width in (800,1200,1600):
            for loading in ('sync','async'):
                run=out/('%s-%d-%s'%(style,width,loading))
                (run/'res/qqt-hd').mkdir(parents=True);(run/'config').mkdir()
                for relative in ('GFX.dll','msvcp60.dll','res/GBK12.bmp','config/GFX.ini','res/qqt-hd/index.bin'):
                    shutil.copy2(client/relative,run/relative)
                for name in ('d3d8.dll','golden-map-test.exe'):shutil.copy2(out/name,run/name)
                (run/'hero.bin').write_bytes(hero);(run/'map-offsets.bin').write_bytes(offset_data)
                (run/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n[Map]\npixel_edges=1\nhero_floor_lift=0\n')
                result=subprocess.run([str(run/'golden-map-test.exe'),str(width),loading],cwd=run,capture_output=True,timeout=45)
                (run/'engine.log').write_bytes(result.stdout+result.stderr)
                if result.returncode:raise ValueError('Original GFX rendering failed: '+run.name+' code='+str(result.returncode))
                for scene in scenes:
                    with Image.open(run/scene) as image:
                        expected=800 if scene=='resize-800.png' else 1200 if scene=='resize-1200.png' else width
                        if image.size!=(expected,expected*3//4):raise ValueError('Native output dimensions changed')
                checks.append(dict(style=style,width=width,loading=loading,passed=True,planes=len(records)))
    for style in ('original','clarity'):
        for width in (800,1200,1600):
            for scene in scenes:
                sync=np.array(Image.open(out/('%s-%d-sync'%(style,width))/scene))
                asynchronous=np.array(Image.open(out/('%s-%d-async'%(style,width))/scene))
                if not np.array_equal(sync,asynchronous):raise ValueError('Loader paths differ: '+scene)
    for width in (800,1200,1600):
        old=np.array(Image.open(out/('original-%d-sync'%width)/'actual-hero-map.png'))
        new=np.array(Image.open(out/('clarity-%d-sync'%width)/'actual-hero-map.png'))
        if np.array_equal(old,new):raise ValueError('Staged map changes did not render')
    for name,raw in original.items():
        if (client/'data'/name).read_bytes()!=raw:raise ValueError('Source client changed during fixture')
    # Validate the source release script's syntax without executing a build.
    report=dict(passed=True,indexed_resources=len(indexed),changed_resources=changed,checks=checks,source_client_unchanged=True,limits='Hidden original-GFX fixtures; no live match or installed-client update')
    (out/'verification.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(json.dumps(dict(passed=True,indexed_resources=len(indexed),changed_resources=len(changed),native_runs=len(checks),frames_per_run=checks[0]['planes']),ensure_ascii=False))


if __name__=='__main__':main()
