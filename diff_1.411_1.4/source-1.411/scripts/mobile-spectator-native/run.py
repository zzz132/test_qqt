"""Verify a pinned, unchanged PC renderer with an isolated original-GFX producer.

Never loads Client.exe, replaces product files, sends keyboard/mouse input or
connects to the network. The test sink must never enter a release package.
"""
import argparse
import hashlib
import importlib.util
import json
import pathlib
import shutil
import subprocess

ROOT = pathlib.Path(__file__).resolve().parents[2]
GFX_SHA = 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386'

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client-root', type=pathlib.Path, required=True)
    p.add_argument('--expected-scale-sha256', required=True)
    p.add_argument('--compiler', type=pathlib.Path, required=True)
    p.add_argument('--output', type=pathlib.Path, required=True)
    a = p.parse_args()
    client, out = a.client_root.resolve(), a.output.resolve()
    if out.exists() or client == out or client in out.parents:
        raise ValueError('Use a new independent output directory')
    def digest(file): return hashlib.sha256(file.read_bytes()).hexdigest()
    if digest(client/'GFX.dll') != GFX_SHA or digest(client/'d3d8.dll') != a.expected_scale_sha256:
        raise ValueError('Unreviewed original-GFX/production-renderer pairing')
    out.mkdir(parents=True)
    for name in ('GFX.dll','d3d8.dll','zlib1.dll','msvcp60.dll','res/GBK12.bmp','config/GFX.ini','config/HDUI.ini'):
        target=out/name; target.parent.mkdir(parents=True,exist_ok=True); shutil.copy2(client/name,target)
    spec=importlib.util.spec_from_file_location('scene_jobs',ROOT/'scripts/test-scene-capture.py')
    jobs=importlib.util.module_from_spec(spec); spec.loader.exec_module(jobs)
    bodies=[jobs.synthetic(800,600,(27,47,66,255)),jobs.synthetic(160,500,(24,140,199,255))]
    inventory=[]
    for resource in ('object/ui/bg/bg_game.img','object/pet/pet1_stand.img','map/water12_8.img'):
        file=client/resource
        for frame,body in list(jobs.dimg_jobs(file))[:2]:
            bodies.append(body);inventory.append({'resource':resource,'frame':frame,'sha256':digest(file)})
    import struct
    (out/'jobs.bin').write_bytes(struct.pack('<I',len(bodies))+b''.join(bodies))
    common=[str(a.compiler),'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static']
    subprocess.run(common+['-shared',str(ROOT/'scripts/mobile-spectator-native/capture_sink.cpp'),'-Wl,--kill-at','-o',str(out/'qqtfeatures.pyd')],check=True)
    subprocess.run(common+[str(ROOT/'scripts/mobile-spectator-native/gfx_capture.cpp'),'-luser32','-lole32','-luuid','-o',str(out/'gfx-capture.exe')],check=True)
    run=subprocess.run([str(out/'gfx-capture.exe')],cwd=out,capture_output=True,text=True,timeout=40)
    (out/'engine.log').write_text(run.stdout+'\n'+run.stderr,encoding='utf-8')
    receipt={'scope':'Hidden original GFX drawing fixture with unchanged production d3d8.dll; no actual game session or Android device',
             'gfx_sha256':GFX_SHA,'production_d3d8_sha256':digest(out/'d3d8.dll'),'production_d3d8_unchanged':digest(out/'d3d8.dll')==digest(client/'d3d8.dll'),
             'assets':len(list((out/'scene-assets').glob('*.z'))),'frames':len(list(out.glob('scene-*.raw'))),'exit_code':run.returncode,
             'source_resources':inventory,'product_modules_replaced':False,'global_input_sent':False,'real_phone_tested':False}
    (out/'RESULT.json').write_text(json.dumps(receipt,ensure_ascii=False,indent=2),encoding='utf-8')
    print(run.stdout);print(json.dumps(receipt,ensure_ascii=False,indent=2))
    if run.returncode or receipt['frames']<3 or not receipt['production_d3d8_unchanged']:
        raise SystemExit(1)

if __name__=='__main__':main()
