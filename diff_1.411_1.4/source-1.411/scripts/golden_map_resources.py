"""Native RGB565 map-resource envelope helpers shared by build and staging."""
import hashlib
import json
from pathlib import Path
import struct

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT/'assets/golden-map-clarity'
IDS = (3050, 3051, 3053, 3054, 3055, 3056, 3058, 3059)


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def planes(raw):
    if raw[:8] != b'QQF\x1aDIMG' or len(raw)<40:
        raise ValueError('Not a native map DIMG')
    version,header,count,directions = struct.unpack_from('<4I',raw,8)
    if version!=65536 or header!=24 or not 0<directions<=count<=256 or count%directions:
        raise ValueError('Unexpected map frame table')
    at,result = 40,[]
    for index in range(count):
        marker,x,y,mode = struct.unpack_from('<IiiI',raw,at)
        at+=16
        if not mode:
            continue
        w,h,stride = struct.unpack_from('<3I',raw,at)
        at+=12
        if marker or mode!=3 or not 0<w<=8192 or not 0<h<=8192 or stride<w*2 or at+w*h*3>len(raw):
            raise ValueError('Map blitter requires original mode-3 RGB565/alpha32')
        result.append(dict(frame=index,x=x,y=y,width=w,height=h,offset=at,pixels=w*h))
        at+=w*h*3
    if at!=len(raw):
        raise ValueError('Trailing or truncated map image')
    return result


def verify_envelope(original,modified):
    if len(original)!=len(modified) or planes(original)!=planes(modified):
        raise ValueError('Map frame geometry changed')
    restored = bytearray(modified)
    for frame in planes(original):
        start=frame['offset'];end=start+frame['pixels']*2
        restored[start:end]=original[start:end]
    if bytes(restored)!=original:
        raise ValueError('Only the RGB565 color plane may change; alpha/envelope must match')


def source_keys(raw):
    return [sha(b'QQTHDS01'+struct.pack('<3I',3,p['width'],p['height'])+
                raw[p['offset']:p['offset']+p['pixels']*3]) for p in planes(raw)]


def load_assets():
    manifest=json.loads((ASSETS/'manifest.json').read_text(encoding='utf-8'))
    if manifest.get('schema_version')!=1 or [r['id'] for r in manifest['resources']]!=list(IDS):
        raise ValueError('Unexpected clarity asset scope')
    result=[]
    for row in manifest['resources']:
        relative='object/mapElem/town/elem%d_stand.img'%(row['id']%1000)
        if row['resource']!=relative:
            raise ValueError('Unexpected map resource path')
        original=(ASSETS/'original'/relative).read_bytes()
        modified=(ASSETS/relative).read_bytes()
        if sha(original)!=row['original_sha256'] or sha(modified)!=row['sha256']:
            raise ValueError('Map resource checksum mismatch: '+relative)
        verify_envelope(original,modified)
        if source_keys(modified)!=row['source_keys']:
            raise ValueError('Map source-plane pin mismatch')
        result.append((row,original,modified))
    return manifest,result
