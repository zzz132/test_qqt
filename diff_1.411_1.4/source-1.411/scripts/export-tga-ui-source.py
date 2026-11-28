"""Export a TGA stored under .img without treating it as a broken DIMG.

This preserves the raw file and exports a lossless RGBA source plus nearest
pixel-art candidates. It does not install an override or alter game geometry.
"""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import struct

import numpy as np
from PIL import Image


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source',type=Path,required=True)
    parser.add_argument('--resource',default='object/ui/guideBar/btn_check.img')
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args()
    relative=Path(args.resource)
    if relative.is_absolute() or '..' in relative.parts or not args.resource.startswith('object/ui/'):
        raise ValueError('Invalid UI relative resource path')
    data=args.source.read_bytes()
    if len(data)<18 or data[1]!=0 or data[2]!=2 or data[16]!=32:
        raise ValueError('Only uncompressed, unmapped, 32-bit TGA is supported')
    width,height=struct.unpack_from('<HH',data,12)
    start=18+data[0]
    if not width or not height or start+width*height*4>len(data):
        raise ValueError('Truncated or empty TGA image')
    with Image.open(args.source) as opened:
        if opened.format!='TGA':
            raise ValueError('Unexpected image decoder')
        image=opened.convert('RGBA')
    # Independent header/pixel decoding verifies orientation and channel order.
    direct=np.frombuffer(data[start:start+width*height*4],np.uint8).reshape(height,width,4)[:,:,[2,1,0,3]]
    if not data[17]&0x20:
        direct=direct[::-1]
    if data[17]&0x10:
        direct=direct[:,::-1]
    if not np.array_equal(direct,np.asarray(image)):
        raise ValueError('TGA decoder differs from direct pixel data')
    if args.output.exists():
        raise ValueError('Use a new output folder, preserving previous images')
    raw=args.output/'raw'/relative
    raw.parent.mkdir(parents=True)
    shutil.copy2(args.source,raw)
    if sha(raw)!=sha(args.source):
        raise ValueError('Raw copy changed')
    frame=relative.with_suffix('').as_posix()+'__frame00.png'
    records=[]
    for variant,size in [('source',(width,height)),('HD_2x',(width*2,height*2)),
                         ('HD_1_5x',((width*3+1)//2,(height*3+1)//2))]:
        dest=args.output/variant/frame
        dest.parent.mkdir(parents=True,exist_ok=True)
        image.resize(size,Image.Resampling.NEAREST).save(dest)
        with Image.open(dest) as saved:
            assert saved.mode=='RGBA' and saved.size==size
            saved.verify()
        records.append(dict(variant=variant,path=dest.relative_to(args.output).as_posix(),width=size[0],height=size[1],sha256=sha(dest)))
    report=dict(resource=args.resource,source_format='TGA stored with .img extension',source_sha256=sha(args.source),
                frames=1,source_width=width,source_height=height,alpha_bits=data[17]&15,
                tga_x_origin=struct.unpack_from('<H',data,8)[0],tga_y_origin=struct.unpack_from('<H',data,10)[0],
                independent_source_pixel_decode=True,method='nearest_pixel_art_preserves_original_tick',
                geometry_integration_verified=False,installed=False,outputs=records)
    (args.output/'verification.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(report,ensure_ascii=False))


if __name__=='__main__':
    main()
