"""Compare the shipped enlarged camel with its 25% reduction in hidden GFX at 1200x900.
No game process, account, installed files or desktop resolution is modified.
"""
import argparse, hashlib, importlib.util, json, shutil, struct, subprocess
from pathlib import Path
import numpy as np
from PIL import Image, ImageChops
ROOT=Path(__file__).resolve().parents[1]
def digest(p): return hashlib.sha256(p.read_bytes()).hexdigest()
def decode(path):
 d=path.read_bytes();count=struct.unpack_from('<I',d,16)[0];p=40;out=[]
 if d[:8]!=b'QQF\x1aDIMG' or count!=24: raise ValueError('Unexpected pet resource')
 for i in range(count):
  _,x,y,mode=struct.unpack_from('<IiiI',d,p);p+=16
  w,h,stride=struct.unpack_from('<3I',d,p);p+=12;n=w*h
  if not 0<w<=160 or not 0<h<=160: raise ValueError('Unexpected pet dimensions')
  if mode==3:
   rgb=np.frombuffer(d,dtype='<u2',count=n,offset=p).astype(np.uint32)
   a=np.frombuffer(d,dtype=np.uint8,count=n,offset=p+n*2).astype(np.uint32)
   pix=np.stack(((rgb>>11)*255//31,((rgb>>5)&63)*255//63,(rgb&31)*255//31,(np.minimum(a,32)*255+16)//32),1).astype(np.uint8);p+=n*3
  elif mode==8:
   pix=np.frombuffer(d,dtype=np.uint8,count=n*4,offset=p).reshape(n,4)[:,[2,1,0,3]];p+=n*4
  else: raise ValueError(mode)
  out.append((Image.fromarray(pix.reshape(h,w,4)),x,y))
 return out

def main():
 ap=argparse.ArgumentParser(description=__doc__);ap.add_argument('--client',type=Path,required=True);ap.add_argument('--compiler',type=Path,required=True);ap.add_argument('--output',type=Path,required=True);args=ap.parse_args()
 out=args.output.resolve();client=args.client.resolve(strict=True)
 if out.exists() or client==out or client in out.parents: raise ValueError('Fresh isolated output required')
 if digest(client/'GFX.dll')!='a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386': raise ValueError('Unpinned GFX')
 out.mkdir(parents=True);source=ROOT/'native/qqt-scale';payload=out/'pet-source'
 from original_pet_archives import materialize
 materialize('camel',payload)
 common=[str(args.compiler),'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static','-DUNICODE','-D_UNICODE','-I',str(source/'third_party')]
 subprocess.run(common+['-shared',str(source/'gfx_asset_capture_test.cpp'),str(source/'window.cpp'),str(source/'qqt-scale-mingw.def'),'-Wl,--kill-at','-luser32','-lole32','-luuid','-lbcrypt','-lwindowscodecs','-o',str(out/'d3d8.dll')],check=True)
 subprocess.run(common+[str(source/'gfx_pet_scale_test.cpp'),'-luser32','-lole32','-luuid','-o',str(out/'gfx-pet-scale.exe')],check=True)
 # Rebuild only the shipped enlarged reference HD from unchanged approved
 # source, checking every digest against the preserved shipped index. Do not
 # keep dead production planes or enlarge old native pixels for comparison.
 spec=importlib.util.spec_from_file_location('camel_builder',ROOT/'scripts/build-desert-camel-pet-assets.py')
 builder=importlib.util.module_from_spec(spec);spec.loader.exec_module(builder)
 previous=(ROOT/'internal/game/camelpetassets/previous-enlarged-index.bin').read_bytes()
 old_entries={previous[i:i+32]:previous[i:i+80] for i in range(12,len(previous),80)}
 stable_hd=out/'stable-hd';stable_hd.mkdir()
 job=bytearray(b'QQTPET01'+struct.pack('<I',16));stats=[]
 for stage,model in [('growth',129),('adult',130)]:
  for action in ['stand','walk']:
   old=decode(ROOT/f'internal/game/camelpetassets/testdata/previous-enlarged/object/pet/pet{model}_{action}.img')
   new=decode(payload/f'object/pet/pet{model}_{action}.img')
   source_frames=builder.slice_frames(ROOT/f'assets/desert-camel-pet-20261004/source/{stage}_{action}.png')
   for n,(old_image,_,_) in enumerate(old):
    frame=source_frames[n][0];w,h=old_image.size
    regenerated=builder.normalize(frame,(w,h))
    if regenerated.tobytes()!=old_image.tobytes():raise ValueError('Approved source no longer reproduces shipped enlarged frame')
    plane=np.asarray(old_image)[:,:,[2,1,0,3]].tobytes()
    key=hashlib.sha256(b'QQTHDS01'+struct.pack('<3I',8,w,h)+plane).digest()
    physical=builder.normalize(frame,(w*2,h*2))
    blob=b'QTHDPIX1'+struct.pack('<2I',w*2,h*2)+np.asarray(physical)[:,:,[2,1,0,3]].tobytes()
    sha=hashlib.sha256(blob).digest()
    if old_entries[key][48:80]!=sha:raise ValueError('Shipped enlarged HD digest differs')
    (stable_hd/(sha.hex()+'.bin')).write_bytes(blob)
   for direction in range(4):
    job+=struct.pack('<I',12)
    for n in range(6):
     index=direction*6+n;before=old[index][0];after=new[index][0]
     if after.size!=tuple((v*75+50)//100 for v in before.size):raise ValueError('Not 75 percent of shipped size per axis')
     for side,(im,x,y) in enumerate([old[index],new[index]]):
      # Six pairs per page: each row shares one unshifted world foot baseline.
      px=(n%2)*400+side*180+30+x;py=(n//2)*200+84+y
      if px<0 or py<0 or px+im.width>800 or py+im.height>600:raise ValueError('Clipped comparison')
      job+=struct.pack('<5I',im.width,im.height,px,py,1 if side else 2)+np.asarray(im)[:,:,[2,1,0,3]].tobytes()
    stats.append(dict(model=model,action=action,direction=builder.DIRECTIONS[direction],frames=6,scale_percent=75))
 (out/'jobs.bin').write_bytes(job)
 for mode in ['native','hd']:
  run=out/mode;(run/'config').mkdir(parents=True)
  for name in ['GFX.dll','msvcp60.dll','res/GBK12.bmp']:
   dest=run/name;dest.parent.mkdir(exist_ok=True);shutil.copyfile(client/name,dest)
  for name in ['jobs.bin','d3d8.dll','gfx-pet-scale.exe']:shutil.copyfile(out/name,run/name)
  shutil.copyfile(ROOT/'assets/client-config/GFX.ini',run/'config/GFX.ini')
  (run/'config/HDUI.ini').write_text('[HDUI]\nenabled='+str(int(mode=='hd'))+'\n')
  shutil.copytree(payload/'res/qqt-hd',run/'res/qqt-hd')
  current=(run/'res/qqt-hd/index.bin').read_bytes()
  entries={b[i:i+32]:b[i:i+80] for b in [previous,current] for i in range(12,len(b),80)}
  (run/'res/qqt-hd/index.bin').write_bytes(b'QQTHDIM1'+struct.pack('<I',len(entries))+b''.join(entries[k] for k in sorted(entries)))
  for plane in stable_hd.glob('*.bin'):shutil.copyfile(plane,run/'res/qqt-hd/pixels'/plane.name)
  result=subprocess.run([str(run/'gfx-pet-scale.exe'),mode],cwd=run,capture_output=True,timeout=90)
  (run/'engine.log').write_bytes(result.stdout+result.stderr)
  if result.returncode:raise ValueError(f'{mode}: original GFX failed {result.returncode}')
 for page in range(16):
  a=Image.open(out/f'native/captures/page-{page}.png').convert('RGB');b=Image.open(out/f'hd/captures/page-{page}.png').convert('RGB')
  if a.size!=(1200,900) or b.size!=a.size or ImageChops.difference(a,b).getbbox() is None: raise ValueError('Missing actual 1200x900 HD draw')
  stats[page]['hd_capture_sha256']=digest(out/f'hd/captures/page-{page}.png')
 report=dict(passed=True,frames=96,hd_lookups=96,scale_percent=75,baseline='shipped enlarged 175-percent revision',previous_frames_also_hd=True,actual_framebuffer=[1200,900],pages=stats,client_modified=False,limitations='Original GFX uploads/HD lookup/draw tested; no in-game follow movement or human multiplayer acceptance.')
 (out/'verification.json').write_text(json.dumps(report,indent=2)+'\n');print(json.dumps(report))
if __name__=='__main__':main()
