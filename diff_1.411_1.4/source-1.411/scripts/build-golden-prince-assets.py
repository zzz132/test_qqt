"""Bind the original gold prince animations to independent role 202.

Original cloth20101 animations are read-only; dark cloth20102 is untouched.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / 'assets/golden-prince-boss'

def decode(data):
    assert data[:8] == b'QQF\x1aDIMG'
    version, _, count, directions, ox, oy, width, height = struct.unpack_from('<8I', data, 8)
    frames, at = [], 40
    for _ in range(count):
        _, x, y, mode, w, h, _ = struct.unpack_from('<7I', data, at)
        at += 28
        size = w*h
        if mode == 3:
            color = struct.unpack_from('<%dH' % size, data, at)
            alpha = data[at+size*2:at+size*3]
            rgba = bytes(v for c,a in zip(color,alpha) for v in (((c>>11)&31)*255//31,((c>>5)&63)*255//63,(c&31)*255//31,min(a*255//32,255)))
            frame = Image.frombytes('RGBA',(w,h),rgba)
        elif mode == 8:
            frame = Image.frombytes('RGBA',(w,h),data[at:at+size*4],'raw','BGRA')
        else:
            raise ValueError('unsupported source mode %d' % mode)
        canvas = Image.new('RGBA',(width,height))
        canvas.alpha_composite(frame,(x,y))
        frames.append(canvas)
        at += size*(4 if mode == 8 else 3)
    assert at == len(data)
    return frames, directions, (ox,oy)

def encode(frames,directions):
    w,h=frames[0].size
    out=bytearray(b'QQF\x1aDIMG'+struct.pack('<8I',65537,24,len(frames),directions,0,0,w,h))
    for f in frames:
        out+=struct.pack('<7I',0,0,0,8,w,h,w*4)+f.tobytes('raw','BGRA')
    return bytes(out)

def build(check=False):
    provenance=[];outputs={};previews=[]
    for action in ('stand','walk','birth','die'):
        path=ROOT/'assets/jie-prince-boss/object/cloth'/('cloth20101_'+action+'.img')
        data=path.read_bytes();frames,directions,_=decode(data)
        provenance.append(dict(action=action,resource=path.relative_to(ROOT).as_posix(),sha256=hashlib.sha256(data).hexdigest(),frames=len(frames),directions=directions))
        # Preserve all original pixels, frame rectangles, alpha and timing
        # slots. Only the new file name and player binding are different.
        outputs['object/cloth/cloth20201_'+action+'.img']=data
        if action in ('stand','walk'):
            per=len(frames)//directions
            previews.extend(frames[d*per] for d in range(4))
    outputs['object/player/player202.ini']=b'[walk]\ncloth=20201\n[stand]\ncloth=20201\n[die]\ncloth=20201\n'
    blood=Image.new('RGBA',(32,36));d=ImageDraw.Draw(blood)
    d.rounded_rectangle((3,6,29,32),radius=5,fill=(248,245,225),outline=(113,35,25),width=2)
    d.rectangle((12,10,20,28),fill=(220,35,35));d.rectangle((7,15,25,23),fill=(220,35,35))
    outputs['object/misc/golden_prince_blood.img']=encode([blood],1)
    negative=Image.new('RGBA',(32,36));d=ImageDraw.Draw(negative)
    d.ellipse((1,2,30,31),fill=(154,12,33),outline=(255,190,125),width=2)
    d.text((9,3),'?',font=ImageFont.load_default(size=25),fill=(255,244,210))
    d.rectangle((20,26,29,29),fill=(255,240,200))
    outputs['object/misc/golden_prince_negative.img']=encode([negative],1)
    # Preserve the original magic0092 DIMG copied to the Boss asset path.
    lightning='object/misc/golden_prince_lightning.img'
    outputs[lightning]=(OUT/lightning).read_bytes()
    manifest=dict(schema=1,role=202,map=218,cloth=20201,sources=provenance,
                  outputs=[dict(path=p,bytes=len(d),sha256=hashlib.sha256(d).hexdigest()) for p,d in outputs.items()])
    outputs['manifest.json']=(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n').encode()
    for relative,data in outputs.items():
        path=OUT/relative
        if check:
            if path.read_bytes()!=data:raise ValueError('stale golden resource: '+relative)
        else:path.parent.mkdir(parents=True,exist_ok=True);path.write_bytes(data)
    if not check:
        sheet=Image.new('RGBA',(400,200),(40,45,55,255))
        for i,f in enumerate(previews):sheet.alpha_composite(f,((i%4)*100,(i//4)*100))
        sheet.save(OUT/'preview.png')
    print('PASS: independent role202 gold warrior, %d resources verified' % len(outputs))

if __name__=='__main__':
    p=argparse.ArgumentParser();p.add_argument('--check',action='store_true')
    args=p.parse_args();build(args.check)
