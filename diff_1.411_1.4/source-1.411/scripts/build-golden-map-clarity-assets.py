"""Encode the approved map art into its original native envelopes.

--capture-source refreshes the pinned originals and audits shared map references.
Normal builds/checks use only versioned originals and reviewed PNGs.
"""
import argparse
import importlib.util
import json
from pathlib import Path
import re
import struct

from PIL import Image

from golden_map_resources import ASSETS,IDS,ROOT,planes,sha,source_keys,verify_envelope

PINS=ROOT/'native/qqt-scale/map_pixel_pins.h'


def capture(client):
    spec=importlib.util.spec_from_file_location('source_reader',ROOT/'scripts/stage-hd-ui.py')
    reader=importlib.util.module_from_spec(spec);spec.loader.exec_module(reader)
    read=reader.archive_reader(client)
    source = json.loads((ASSETS / 'sources.json').read_text(encoding='utf-8'))
    originals = {}
    for row in source['resources']:
        resource = row['resource']
        raw = read(resource)
        if sha(raw) != row['original_sha256']:
            raise ValueError('Reviewed original changed: ' + resource)
        originals[resource] = raw
    for resource, raw in originals.items():
        original = ASSETS / 'original' / resource
        if not original.is_file() or original.read_bytes() != raw:
            original.parent.mkdir(parents=True, exist_ok=True)
            original.write_bytes(raw)
    audit_maps(client)


def audit_maps(client):
    text=(client/'map/mapDesc.py').read_bytes().decode('gbk')
    catalog={}
    for match in re.finditer(r"^\((\d+),\s*'([^']*)',\s*'([^']*)'.*?'([^']+\.map)'",text,re.M):
        catalog.setdefault(match[4].lower(),[]).append(dict(id=int(match[1]),name=match[3]))
    affected=[]
    for path in sorted((client/'map').glob('*.map')):
        raw=path.read_bytes()
        if len(raw)<12:continue
        version=struct.unpack_from('<I',raw)[0]
        if version not in (3,4):continue
        width,height=(15,13) if version==3 else struct.unpack_from('<2I',raw,12)
        offset=12 if version==3 else 20
        if len(raw)<offset+width*height*12:raise ValueError('Truncated map: '+path.name)
        elements=set(struct.unpack_from('<%di'%(width*height*3),raw,offset))
        shared=sorted(elements&set(IDS))
        if shared:
            affected.append(dict(file=path.name,sha256=sha(raw),resource_ids=shared,catalog=catalog.get(path.name.lower(),[])))
    result=dict(schema_version=1,resource_ids=list(IDS),map_files=len(affected),catalog_entries=sum(len(m['catalog']) for m in affected),maps=affected)
    (ASSETS/'affected-maps.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print('Shared resource audit: %d map files, %d catalog entries'%(result['map_files'],result['catalog_entries']))


def encode(original,row):
    output=bytearray(original)
    frames=planes(original)
    if [f['frame'] for f in frames]!=[f['frame'] for f in row['reviewed_frames']]:
        raise ValueError('Reviewed animation frames changed')
    for frame,approved in zip(frames,row['reviewed_frames']):
        png=ASSETS/approved['png']
        if sha(png.read_bytes())!=approved['sha256']:raise ValueError('Reviewed PNG changed')
        with Image.open(png) as image:
            image=image.convert('RGBA')
            if image.size!=(frame['width'],frame['height']):raise ValueError('PNG geometry changed')
            colors=bytearray()
            start,n=frame['offset'],frame['pixels']
            alpha=original[start+n*2:start+n*3]
            rgba=image.tobytes()
            for index in range(n):
                r,g,b,a=rgba[index*4:index*4+4]
                if a!=min(255,(alpha[index]*255+16)//32):raise ValueError('Reviewed alpha changed')
                # Nearest native palette color, retaining hidden RGB bytes verbatim.
                color=(((r*31+127)//255)<<11)|(((g*63+127)//255)<<5)|((b*31+127)//255)
                colors+=struct.pack('<H',color) if alpha[index] else original[start+index*2:start+index*2+2]
            output[start:start+n*2]=colors
    verify_envelope(original,bytes(output))
    return bytes(output)


def pin_text(keys):
    text=PINS.read_text(encoding='utf-8')
    start=text.index('static constexpr unsigned char SharpMapSourcePins[][32] = {')
    end=text.index('\n};',start)
    previous={bytes(int(v,16) for v in re.findall(r'0x([0-9a-f]{2})',line)).hex()
              for line in text[start:end].splitlines() if line.strip().startswith('{0x')}
    lines=['    {'+','.join('0x'+key[i:i+2] for i in range(0,64,2))+'},' for key in sorted(previous|set(keys))]
    header=text[:text.index('\n',start)+1]
    return header+'\n'.join(lines)+text[end:]


def build(check=False):
    source=json.loads((ASSETS/'sources.json').read_text(encoding='utf-8'))
    if [r['id'] for r in source['resources']]!=list(IDS):raise ValueError('Unexpected asset scope')
    result=[];keys=[]
    for row in source['resources']:
        original=(ASSETS/'original'/row['resource']).read_bytes()
        if sha(original)!=row['original_sha256']:raise ValueError('Original checksum changed')
        modified=encode(original,row)
        target=ASSETS/row['resource']
        if check:
            if target.read_bytes()!=modified:raise ValueError('Native resource is stale: '+str(target))
        else:
            target.parent.mkdir(parents=True,exist_ok=True);target.write_bytes(modified)
        row=dict(row,sha256=sha(modified),bytes=len(modified),source_keys=source_keys(modified))
        keys.extend(row['source_keys']);result.append(row)
    manifest=dict(schema_version=1,style=source['style'],resources=result)
    encoded=json.dumps(manifest,ensure_ascii=False,indent=2)+'\n'
    pins=pin_text(keys)
    if check:
        if (ASSETS/'manifest.json').read_text(encoding='utf-8')!=encoded:raise ValueError('Asset manifest is stale')
        if PINS.read_text(encoding='utf-8')!=pins:raise ValueError('Native map renderer lacks clarity pins')
    else:
        (ASSETS/'manifest.json').write_text(encoded,encoding='utf-8')
        PINS.write_text(pins,encoding='utf-8')
    print(f'PASS: {len(result)} reviewed map DIMG resources, {len(keys)} pinned RGB565 planes; native envelope/alpha retained')


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--capture-source',action='store_true')
    parser.add_argument('--client-root',type=Path)
    parser.add_argument('--check',action='store_true')
    args=parser.parse_args()
    if args.capture_source:
        if args.check or not args.client_root:parser.error('capture requires --client-root and cannot use --check')
        capture(args.client_root)
    build(args.check)
