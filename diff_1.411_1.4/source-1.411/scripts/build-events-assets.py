"""Build/check the committed native events skin from its authored SVG exports.

Default: deterministically build DIMG and a standalone HD index from PNG exports.
--render: update 2x exports using Inkscape, then build (records its version).
--check: verify source/export/output hashes, dimensions, frames and index, no writes.
--output: build into an isolated path; never installs into a running client.
"""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import struct
import subprocess

import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
ART = ROOT / 'assets/art/events-ui'
OUT = ROOT / 'assets/events-ui'
STATES = ['normal','disabled','hover','pressed']
FRAME_SCHEME = [0,0,2,2,3,3,1,1]


def sha(data):
    return hashlib.sha256(data).hexdigest()


def encode(frames):
    w,h=frames[0].size
    data=bytearray(b'QQF\x1aDIMG'+struct.pack('<8I',0x10000,24,len(frames),1,0,0,w,h))
    keys=[]
    for image in frames:
        pixels=np.asarray(image).astype(np.uint16).copy()
        pixels[pixels[:,:,3]==0]=0
        rgb=((pixels[:,:,0]>>3)<<11)|((pixels[:,:,1]>>2)<<5)|(pixels[:,:,2]>>3)
        plane=rgb.astype('<u2').tobytes()+((pixels[:,:,3]*32+127)//255).astype(np.uint8).tobytes()
        data.extend(struct.pack('<Iii4I',0,0,0,3,w,h,w*2));data.extend(plane)
        keys.append(sha(b'QQTHDS01'+struct.pack('<3I',3,w,h)+plane))
    return bytes(data),keys


def preserve_frame(spec, smalls):
    """Paint only the letter bed, retaining the original 1x native bevel pixels."""
    if 'frame_template' not in spec:
        return smalls
    w,h=spec['logical'];count=spec['frames']
    template=Image.open(ART/spec['frame_template']).convert('RGBA')
    box=spec['lettering_box']
    if template.size!=(w,h*count) or len(box)!=4 or not (0<=box[0]<box[2]<=w and 0<=box[1]<box[3]<=h):
        raise ValueError('Invalid native frame template/letter bed: '+spec['name'])
    result=[]
    for number,small in enumerate(smalls):
        frame=template.crop((0,number*h,w,(number+1)*h))
        frame.paste(small.crop(box),box)
        raised=spec.get('raised_letter_box')
        if raised:
            if not (box[0]<=raised[0]<raised[2]<=box[2] and 0<=raised[1]<raised[3]==box[1]):
                raise ValueError('Invalid raised letter area: '+spec['name'])
            frame.paste(small.crop(raised),raised)
        result.append(frame)
    return result


def build(output,render=False):
    sources=json.loads((ART/'sources.json').read_text(encoding='utf-8'))
    renderer=sources.get('renderer','Committed PNG exports')
    if render:
        program=shutil.which('inkscape')
        if not program:raise RuntimeError('--render requires Inkscape; ordinary build uses committed PNG exports')
        renderer=subprocess.check_output([program,'--version'],text=True).strip()
    files,components,index,frames={},[],{},[]
    def write(name,data):
        destination=output/'resources'/name;destination.parent.mkdir(parents=True,exist_ok=True);destination.write_bytes(data)
        files[name]=dict(path=name,sha256=sha(data),bytes=len(data))
    for spec in sources['components']:
        w,h=spec['logical'];count=spec['frames']
        source=ART/spec['source'];export=ART/spec['export']
        if render:
            export.parent.mkdir(parents=True,exist_ok=True)
            subprocess.run([program,str(source),'--export-type=png','--export-filename='+str(export),'--export-width='+str(w*2),'--export-height='+str(h*count*2)],check=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
        hd=Image.open(export).convert('RGBA')
        if hd.size!=(w*2,h*count*2):raise ValueError('Export dimensions do not match logical frame table: '+spec['name'])
        highs=[hd.crop((0,n*h*2,w*2,(n+1)*h*2)) for n in range(count)]
        smalls=[image.resize((w,h),Image.Resampling.LANCZOS) for image in highs]
        raw,keys=encode(preserve_frame(spec,smalls))
        path='object/ui/events/'+spec['name']+'.img';write(path,raw)
        for number,(key,image) in enumerate(zip(keys,highs)):
            p=np.asarray(image).copy();p[p[:,:,3]==0]=0
            blob=b'QTHDPIX1'+struct.pack('<2I',w*2,h*2)+p[:,:,[2,1,0,3]].tobytes()
            digest=sha(blob);write('res/qqt-hd/pixels/'+digest+'.bin',blob)
            record=bytes.fromhex(key)+struct.pack('<4I',w,h,w*2,h*2)+bytes.fromhex(digest)
            if key in index and index[key]!=record:raise ValueError('Conflicting HD key')
            index[key]=record
            frames.append(dict(resource=path,frame=number,logical_size=[w,h],physical_size=[w*2,h*2],native_offset=[0,0],source_key=key,hd_file_sha256=digest))
        components.append(dict(spec,resource=path,source_sha256=sha(source.read_bytes()),export_sha256=sha(export.read_bytes()),sha256=sha(raw),states=STATES if count==4 else ['static'],frame_scheme=FRAME_SCHEME if count==4 else None,hd_keys=keys))
        if 'frame_template' in spec:
            components[-1]['frame_template_sha256']=sha((ART/spec['frame_template']).read_bytes())
    write('res/qqt-hd/index.bin',b'QQTHDIM1'+struct.pack('<I',len(index))+b''.join(index[key] for key in sorted(index)))
    manifest=dict(schema_version=1,patch_type='qqt-events-ui',resource_root='resources',frames=frames,canvas=[800,600],panel=sources.get('layout',{}).get('panel',[36,42,728,550]),physical_scale='Use the existing client coordinate/HD adapter; never multiply widget coordinates.',provenance=sources['provenance'],renderer=renderer,source_manifest_sha256=sha((ART/'sources.json').read_bytes()),components=components,files=[files[k] for k in sorted(files)])
    (output/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n',encoding='utf-8',newline='\n')
    return manifest


def check(output):
    manifest=json.loads((output/'manifest.json').read_text(encoding='utf-8'))
    if sha((ART/'sources.json').read_bytes())!=manifest['source_manifest_sha256']:raise ValueError('SVG source table changed; rebuild exports and assets')
    for component in manifest['components']:
        if 'frame_template' in component and sha((ART/component['frame_template']).read_bytes())!=component['frame_template_sha256']:
            raise ValueError('Native frame template changed; rebuild assets')
        for field,digest in [('source','source_sha256'),('export','export_sha256')]:
            if sha((ART/component[field]).read_bytes())!=component[digest]:raise ValueError('Source/export changed: '+component[field])
        w,h=component['logical'];raw=(output/'resources'/component['resource']).read_bytes()
        if raw[:8]!=b'QQF\x1aDIMG' or struct.unpack_from('<8I',raw,8)!=(0x10000,24,component['frames'],1,0,0,w,h):raise ValueError('DIMG logical frame header mismatch')
        cursor=40
        for index in range(component['frames']):
            if struct.unpack_from('<Iii4I',raw,cursor)!=(0,0,0,3,w,h,w*2):raise ValueError('Frame anchor/geometry mismatch')
            cursor+=28
            plane=raw[cursor:cursor+w*h*3];cursor+=w*h*3
            if len(plane)!=w*h*3 or max(plane[w*h*2:])>32:raise ValueError('Malformed alpha plane')
            if sha(b'QQTHDS01'+struct.pack('<3I',3,w,h)+plane)!=component['hd_keys'][index]:raise ValueError('Native/HD key mismatch')
        if cursor!=len(raw):raise ValueError('Trailing DIMG bytes')
        hd=Image.open(ART/component['export'])
        if hd.size!=(w*2,h*component['frames']*2):raise ValueError('HD export dimensions mismatch')
    for item in manifest['files']:
        data=(output/'resources'/item['path']).read_bytes()
        if len(data)!=item['bytes'] or sha(data)!=item['sha256']:raise ValueError('Resource hash mismatch: '+item['path'])
    raw=(output/'resources/res/qqt-hd/index.bin').read_bytes()
    if raw[:8]!=b'QQTHDIM1' or len(raw)!=12+struct.unpack_from('<I',raw,8)[0]*80:raise ValueError('Malformed standalone HD index')
    for at in range(12,len(raw),80):
        w,h,pw,ph=struct.unpack_from('<4I',raw,at+32)
        if (pw,ph)!=(w*2,h*2):raise ValueError('Unexpected HD scale')
        digest=raw[at+48:at+80].hex();blob=(output/'resources'/('res/qqt-hd/pixels/'+digest+'.bin')).read_bytes()
        if blob[:8]!=b'QTHDPIX1' or len(blob)!=16+pw*ph*4 or struct.unpack_from('<2I',blob,8)!=(pw,ph):raise ValueError('Malformed HD pixels')
    return manifest


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output',type=Path,default=OUT)
    parser.add_argument('--render',action='store_true')
    parser.add_argument('--check',action='store_true')
    args=parser.parse_args()
    if args.check and args.render:parser.error('--check and --render are exclusive')
    manifest=check(args.output) if args.check else build(args.output,args.render)
    print(('Verified' if args.check else 'Built')+' %d native event resources; %d pinned files; all frames at logical size'%(len(manifest['components']),len(manifest['files'])))

if __name__=='__main__':main()
