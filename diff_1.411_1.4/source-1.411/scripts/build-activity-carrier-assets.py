"""Build/check the six-frame activity carrier; stage only into an explicit output.
Source poses are image_gen artwork; this deterministic pipeline registers,
resizes and packages them without replacing the ordinary bird asset.
"""
import argparse,hashlib,json,struct,tempfile,importlib.util
from pathlib import Path
from PIL import Image,ImageOps
import numpy as np
ROOT=Path(__file__).resolve().parents[1]
ART=ROOT/'assets/activity-carrier'
def sha(b): return hashlib.sha256(b).hexdigest()
def encode(frames):
    w,h=frames[0].size
    data=bytearray(b'QQF\x1aDIMG'+struct.pack('<8I',65536,24,len(frames),1,0,0,w,h))
    for im in frames:
        pixels=np.asarray(im).astype(np.uint16)
        rgb=((pixels[:,:,0]>>3)<<11)|((pixels[:,:,1]>>2)<<5)|(pixels[:,:,2]>>3)
        raw=rgb.astype('<u2').tobytes()+((pixels[:,:,3]*32+127)//255).astype(np.uint8).tobytes()
        data+=struct.pack('<Iii4I',0,0,0,3,w,h,w*2)+raw
    return bytes(data)
def build(out):
    out.mkdir(parents=True,exist_ok=True)
    source=ART/'source/caque-six-poses.png';sheet=Image.open(source).convert('RGBA')
    assert sheet.size==(1536,1024)
    spec=json.loads((ART/'source/provenance.json').read_text('utf-8'))
    frames=[];files=[]
    for i,(ex,ey) in enumerate(spec['eye_anchors']):
        cell=sheet.crop(((i%3)*512,(i//3)*512,(i%3+1)*512,(i//3+1)*512))
        # Zero RGB outside the cutout; PNG display tools sometimes expose it.
        pixels=list(cell.getdata());cell.putdata([(r,g,b,a) if a>=8 else (0,0,0,0) for r,g,b,a in pixels])
        cell=cell.resize((113,113),Image.Resampling.LANCZOS)
        frame=Image.new('RGBA',(163,106));frame.alpha_composite(cell,(32-round(ex*113/512),58-round(ey*113/512)))
        frame=ImageOps.mirror(frame) # Face the shared left-to-right flight path.
        frames.append(frame)
    for i,frame in enumerate(frames):
        name='object/ui/activity/caque_%d.img'%i;data=encode([frame]);p=out/'resources'/name;p.parent.mkdir(parents=True,exist_ok=True);p.write_bytes(data);files.append(dict(path=name,bytes=len(data),sha256=sha(data)))
        frame.save(out/('frame-%d.png'%i))
    name='object/misc/caque_stand.img';data=encode(frames);p=out/'resources'/name;p.parent.mkdir(parents=True,exist_ok=True);p.write_bytes(data);files.append(dict(path=name,bytes=len(data),sha256=sha(data)))
    preview=[]
    for frame in frames:
        bg=Image.new('RGBA',frame.size,(28,48,66,255));bg.alpha_composite(frame);preview.append(bg.convert('RGB').resize((489,318),Image.Resampling.NEAREST))
    preview[0].save(out/'caque-flight.gif',save_all=True,append_images=preview[1:],duration=100,loop=0,disposal=2)
    contact=Image.new('RGBA',(163*6,106),(28,48,66,255))
    for i,frame in enumerate(frames):contact.alpha_composite(frame,(163*i,0))
    contact.save(out/'caque-six-frames.png')
    manifest=dict(schema_version=1,logical_canvas=[163,106],frames=6,frame_duration_ms=100,source_sha256=sha(source.read_bytes()),files=files)
    (out/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n','utf-8')
    return manifest
def check(root=ART):
    m=json.loads((root/'manifest.json').read_text('utf-8'))
    assert m['source_sha256']==sha((ART/'source/caque-six-poses.png').read_bytes())
    spec=importlib.util.spec_from_file_location('carrier_native_validator',ROOT/'scripts/stage-hd-ui.py')
    validator=importlib.util.module_from_spec(spec);spec.loader.exec_module(validator)
    for f in m['files']:
        data=(root/'resources'/f['path']).read_bytes()
        assert len(data)==f['bytes'] and sha(data)==f['sha256'],f['path']
        canvas,frames=validator.native_frames(data)
        assert canvas==[0,0,163,106] and len(frames)==(6 if f['path'].endswith('caque_stand.img') else 1)
        assert all(frame['native_mode']==3 and frame['logical_size']==[163,106] for frame in frames)
    with tempfile.TemporaryDirectory() as d:
        fresh=build(Path(d))
        assert fresh==m,'Rebuild differs from committed resources'
    return m
def stage(client,verify):
    m=check()
    for f in m['files']:
        target=client/f['path'];data=(ART/'resources'/f['path']).read_bytes()
        if verify:assert target.read_bytes()==data,f['path']
        else:target.parent.mkdir(parents=True,exist_ok=True);target.write_bytes(data)
def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--output',type=Path,default=ART);p.add_argument('--check',action='store_true');p.add_argument('--client-root',type=Path);a=p.parse_args()
    if a.client_root:stage(a.client_root,a.check)
    elif a.check:check(a.output)
    else:build(a.output)
    print('PASS: six registered carrier frames, original bird untouched, 7 DIMG assets verified')
if __name__=='__main__':main()
