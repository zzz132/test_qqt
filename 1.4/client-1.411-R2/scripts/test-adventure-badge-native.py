"""Verify retained-source badge geometry through the pinned native image wrapper.

GFX draw calls are recorded, not GPU rendered. Does not claim chat line layout
or the in-game HUD has been exercised. No live client files are modified.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--gameui', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    spec = importlib.util.spec_from_file_location('layout', root/'scripts/test-gameui-image-layout.py')
    layout = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(layout)
    probe = layout.Probe(args.gameui)
    assets = root/'internal/game/adventureicons/resources'
    index = (assets/'res/qqt-hd/index.bin').read_bytes()
    records = {index[p:p+32]: index[p:p+80] for p in range(12,len(index),80)}
    results = []
    for level in range(31,41):
        raw = (assets/('object/ui/level/adventure/%03d.img'%level)).read_bytes()
        canvas = struct.unpack_from('<2I',raw,32)
        count = struct.unpack_from('<I',raw,16)[0]
        # 31..38 keep one frame; the approved 39/40 tops cycle through eight.
        assert count == (8 if level >= 39 else 1), (level, count)
        at, actual = 40, None
        for index in range(count):
            marker,x,y,mode,w,h,stride = struct.unpack_from('<Iii4I',raw,at)
            assert (marker,x,y,mode,w,h,stride)==(0,0,0,3,25,25,50)
            at += 28
            plane = raw[at:at+w*h*2+w*h]
            at += w*h*2+w*h
            key = hashlib.sha256(b'QQTHDS01'+struct.pack('<3I',mode,w,h)+plane).digest()
            record = records[key]
            assert struct.unpack_from('<4I',record,32)==(25,25,50,50)
            pixels = (assets/('res/qqt-hd/pixels/'+record[48:].hex()+'.bin')).read_bytes()
            assert hashlib.sha256(pixels).digest()==record[48:]
            assert len(pixels)==16+50*50*4
            drawn = probe.draw([(x,y,w,h,0,level)],canvas=canvas,
                               dest=(0,0,25,25),source=(0,0,25,25),frame=index,x=38,y=0)
            assert layout.close(drawn['logical_bounds'],[38,0,25,25]),drawn
            assert layout.close(drawn['pixel_uv_bounds'],[0,0,25.5,25.5]),drawn
            if actual is not None:
                assert drawn['logical_bounds']==actual['logical_bounds'],'frame moved'
                assert drawn['pixel_uv_bounds']==actual['pixel_uv_bounds'],'uv moved'
            actual = actual or drawn
        assert at == len(raw), (level, at, len(raw))
        results.append(dict(level=level,native=actual,frames=count,hd=[50,50]))
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_text(json.dumps(dict(cases=results,scope=__doc__),indent=2),encoding='utf-8')
    print('PASS: 24 native 25px frame bounds on one geometry, all HD hashes and independent 50px planes')


if __name__=='__main__': main()
