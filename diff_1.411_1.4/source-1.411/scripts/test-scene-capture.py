"""Isolated original-GFX scene capture. Never installs into a player client."""
import argparse, hashlib, json, pathlib, shutil, struct, subprocess
from PIL import Image

ROOT = pathlib.Path(__file__).resolve().parents[1]
GFX_SHA = 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386'

def dimg_jobs(path):
    data = path.read_bytes()
    if len(data)<40 or data[:8]!=b'QQF\x1aDIMG': raise ValueError(f'Unsupported resource: {path}')
    version, info, count = struct.unpack_from('<III', data, 8)
    if version not in (65536,65537) or info!=24 or not 1<=count<=1024: raise ValueError('DIMG header')
    offset=40
    for frame in range(count):
        magic,x,y,mode=struct.unpack_from('<IiiI',data,offset);offset+=16
        if magic: raise ValueError('DIMG frame magic')
        if not mode: continue
        w,h,_=struct.unpack_from('<III',data,offset);offset+=12
        if mode==0x11000000: mode=3
        if mode not in (3,8,16) or w>4096 or h>4096: raise ValueError(f'DIMG mode {mode}')
        bpp={3:2,8:4,16:3}[mode];size=w*h*bpp
        plane=data[offset:offset+size];offset+=size
        alpha=data[offset:offset+w*h] if mode==3 else b''
        if mode==3: offset+=w*h
        if not w or not h: continue
        if len(plane)!=size or (mode==3 and len(alpha)!=w*h): raise ValueError('DIMG truncated')
        stride=(w*bpp+7)&~7
        packed=b''.join(plane[r*w*bpp:(r+1)*w*bpp]+bytes(stride-w*bpp) for r in range(h))
        if mode==3: packed+=b''.join(alpha[r*w:(r+1)*w]+bytes(stride//2-w) for r in range(h))
        yield frame,struct.pack('<IIII',mode,w,h,stride)+packed
    if offset!=len(data): raise ValueError(f'DIMG trailing bytes: {path}')

def synthetic(w,h,color):
    return struct.pack('<IIII',8,w,h,w*4)+bytes((color[2],color[1],color[0],color[3]))*(w*h)

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client-root',type=pathlib.Path,required=True)
    p.add_argument('--compiler',type=pathlib.Path,required=True)
    p.add_argument('--output',type=pathlib.Path,required=True)
    p.add_argument('--resources',nargs='*',default=['object/ui/bg/bg_game.img','object/pet/pet1_stand.img','map/water12_8.img'])
    p.add_argument('--frames-per-resource',type=int,default=2)
    args=p.parse_args();out=args.output.resolve();client=args.client_root.resolve()
    if out.exists() or client==out or client in out.parents: raise ValueError('Use a new isolated output directory')
    if hashlib.sha256((client/'GFX.dll').read_bytes()).hexdigest()!=GFX_SHA: raise ValueError('Unknown GFX version')
    out.mkdir(parents=True)
    for name in ['GFX.dll','msvcp60.dll','zlib1.dll','res/GBK12.bmp']:
        dest=out/name;dest.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(client/name,dest)
    (out/'config').mkdir();shutil.copy2(ROOT/'assets/client-config/GFX.ini',out/'config/GFX.ini')
    native=ROOT/'native/qqt-scale';common=[str(args.compiler),'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static']
    subprocess.run(common+['-shared','-DUNICODE','-D_UNICODE','-I',str(native/'third_party'),str(native/'scene_capture_fixture.cpp'),str(native/'window.cpp'),'-luser32','-lgdi32','-lole32','-luuid','-lbcrypt','-lwindowscodecs',str(native/'qqt-scale-mingw.def'),'-Wl,--kill-at','-o',str(out/'d3d8.dll')],check=True)
    subprocess.run(common+[str(native/'scene_capture_fixture_test.cpp'),'-luser32','-lole32','-luuid','-o',str(out/'scene-test.exe')],check=True)
    jobs=[synthetic(800,600,(27,47,66,255)),synthetic(160,500,(24,140,199,255))];inventory=[]
    for resource in args.resources:
        path=(client/resource).resolve(strict=True)
        if client not in path.parents: raise ValueError('Resource leaves client root')
        for frame,job in list(dimg_jobs(path))[:args.frames_per_resource]:
            inventory.append({'resource':resource,'frame':frame,'source_sha256':hashlib.sha256(path.read_bytes()).hexdigest()});jobs.append(job)
    if len(jobs)>128: raise ValueError('Use separate bounded fixture batches')
    (out/'jobs.bin').write_bytes(struct.pack('<I',len(jobs))+b''.join(jobs))
    (out/'inputs.json').write_text(json.dumps(inventory,ensure_ascii=False,indent=2),encoding='utf-8')
    run=subprocess.run([str(out/'scene-test.exe')],cwd=out,capture_output=True,text=True,timeout=60)
    (out/'engine.log').write_text(run.stdout+'\n'+run.stderr,encoding='utf-8');print(run.stdout)
    receipt={'original_gfx_sha256':GFX_SHA,'exit_code':run.returncode,'assets':len(list((out/'scene-assets').glob('*.z'))),'frames':len(list(out.glob('scene-*.z'))),'real_game_tested':False}
    (out/'capture-receipt.json').write_text(json.dumps(receipt,indent=2),encoding='utf-8');print(receipt)
    if run.returncode: raise SystemExit(run.returncode)
    # Verify actual GPU readback against the reference, including the legacy
    # fallback crop and the new full-screen, aspect-preserving JPEG canvas.
    for frame in range(3):
        reference=Image.open(out/f'captures/reference-{frame}.png').convert('RGB')
        w,h=reference.size
        for whole in (False,True):
            raw=(out/f'captures/pc-{"full" if whole else "crop"}-{frame}.bgra').read_bytes()
            if len(raw)!=600*520*4: raise AssertionError('PC spectator dimensions')
            pixels=Image.frombytes('RGBA',(600,520),raw,'raw','BGRA').convert('RGB')
            for y in range(520):
                for x in range(600):
                    if whole and (y<35 or y>=485): expected=(0,0,0)
                    else:
                        sx=(2*x+1)*w//1200 if whole else (2*(x+8)+1)*w//1600
                        sy=(2*(y-35)+1)*h//900 if whole else (2*(y+20)+1)*h//1200
                        expected=reference.getpixel((sx,sy))
                    if pixels.getpixel((x,y))!=expected: raise AssertionError(f'PC spectator sample: {frame}, {whole}, {x}, {y}')
            pixels.save(out/f'captures/pc-{"full" if whole else "crop"}-{frame}.png')
    receipt['pc_full_and_legacy_crop_frames']=3
    receipt['pc_readback_mismatches']=0
    (out/'capture-receipt.json').write_text(json.dumps(receipt,indent=2),encoding='utf-8')
    print('PASS: three full PC frames retain the right HUD; legacy crop sampling unchanged')

if __name__=='__main__':main()
