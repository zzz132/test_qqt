"""Rasterize owned SVG badges; encode retail DIMG and independent 2x HD planes."""
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import struct
import numpy as np
from PIL import Image
import resvg_py

ROOT=Path(__file__).resolve().parents[1]
ART=ROOT/'assets/art/staff-badges'
OUT=ROOT/'internal/game/staffbadges/resources'
spec=importlib.util.spec_from_file_location('encoder',ROOT/'scripts/build-hellfire-pet-assets.py')
encoder=importlib.util.module_from_spec(spec);spec.loader.exec_module(encoder)

def main():
    files,records={},[]
    def write(path,data):
        dest=OUT/path;dest.parent.mkdir(parents=True,exist_ok=True);dest.write_bytes(data)
        files[path]=hashlib.sha256(data).hexdigest()
    roles=('admin','patrol','streamer','referee','captain')
    preview=Image.new('RGBA',(len(roles)*72,72),(26,43,56,255))
    for i,role in enumerate(roles):
        svg=ART/(role+'.svg')
        images=[Image.open(io.BytesIO(resvg_py.svg_to_bytes(svg_path=str(svg),width=18*f,height=18*f))).convert('RGBA') for f in (1,2)]
        # Retail color-key fallback: remove low-alpha fringes that can look black.
        native=np.asarray(images[0]).copy();native[native[:,:,3]<96]=0;native[native[:,:,3]>=96,3]=255
        images[0]=Image.fromarray(native)
        images[0].save(ART/(role+'.png'))
        raw,keys=encoder.encode([images[0]],mode=3,canvas=(18,18),directions=1)
        write('object/ui/level/staff/'+role+'.img',raw)
        blob=b'QTHDPIX1'+struct.pack('<2I',36,36)+np.asarray(images[1])[:,:,[2,1,0,3]].tobytes()
        digest=hashlib.sha256(blob).digest();write('res/qqt-hd/pixels/'+digest.hex()+'.bin',blob)
        records.append(bytes.fromhex(keys[0])+struct.pack('<4I',18,18,36,36)+digest)
        preview.alpha_composite(images[1],(i*72+18,18))
    write('res/qqt-hd/index.bin',b'QQTHDIM1'+struct.pack('<I',len(roles))+b''.join(sorted(records)))
    (OUT/'manifest.json').write_text(json.dumps(dict(files=files,roles=roles,provenance='Owned SVG geometry; original images untouched'),indent=2)+'\n',encoding='utf-8')
    preview.save(ART/'preview.png')
    print('Built %d 18px badge images with 36px HD planes; SVG sources retained'%len(roles))

if __name__=='__main__':main()
