"""Compare HD pixels using observed GFX vertices and measured raster snapping.

The numerical tolerances are unchanged: channel error <=2, texel boundary <=.002.
This observes the original submission instead of assuming an unsnapped full quad.
"""
import argparse
from collections import defaultdict
import hashlib
import json
from pathlib import Path
import struct

import numpy as np
from PIL import Image

p = argparse.ArgumentParser(description=__doc__)
p.add_argument('root', type=Path)
p.add_argument('--range', type=int, nargs=2, dest='subset')
p.add_argument('--output', type=Path, required=True)
a = p.parse_args()
root = a.root.resolve(strict=True)
assert not a.output.exists()
rows = json.loads((root/'inputs.json').read_text(encoding='utf-8'))
lines = (root/'engine.log').read_text(encoding='utf-8').splitlines()
records = [line.split() for line in lines if line.startswith('FRAME ')]
assert len(records) == len(rows) and f'DONE {len(rows)} 0' in lines
packets = defaultdict(list)
for line in (root/'gfx-geometry-trace.jsonl').read_text(encoding='utf-8').splitlines():
    packet = json.loads(line)
    packets[packet['frame']].append(packet)
assert set(packets) == set(range(len(rows)))
background = np.array([111,117,145], np.float32)


def project(packet):
    assert packet['fvf'] == 258 and packet['stride'] == 20 and packet['stream_result'] == 0
    assert packet['type'] in (5,6) and packet['primitives'] == 2 and len(packet['vertices_hex']) == 4
    vertices = np.array([struct.unpack('<5f', bytes.fromhex(v)) for v in packet['vertices_hex']], np.float32)
    points = np.concatenate([vertices[:,:3], np.ones((4,1), np.float32)], axis=1)
    for stage in ('world','view','projection'):
        points = points @ np.array(packet[stage], np.float32).reshape(4,4)
    vx,vy,vw,vh,_,_ = packet['viewport']
    screen = np.column_stack((vx+(points[:,0]/points[:,3]+1)*(vw/2),
                              vy+(1-points[:,1]/points[:,3])*(vh/2)))
    # Measured in the independent trace: the 395.701171875 tile edge is
    # rasterized at 395.703125. This changes u=431.0020768 to u=430.9998778.
    snapped = np.rint(screen*256)/256
    left,top = snapped.min(axis=0)
    right,bottom = snapped.max(axis=0)
    assert right > left and bottom > top
    tl = next(i for i,(x,y) in enumerate(snapped) if x == left and y == top)
    tr = next(i for i,(x,y) in enumerate(snapped) if x == right and y == top)
    bl = next(i for i,(x,y) in enumerate(snapped) if x == left and y == bottom)
    tw,th = packet['texture']
    return dict(left=float(left),top=float(top),right=float(right),bottom=float(bottom),
                u=float(vertices[tl,3])*tw,v=float(vertices[tl,4])*th,
                uw=float(vertices[tr,3]-vertices[tl,3])*tw,
                vh=float(vertices[bl,4]-vertices[tl,4])*th)


def target_geometry(row):
    group = packets[row['number']]
    # The probe submits one unmapped 800x600 background (four 512px tiles)
    # before its HD image. The observed positions independently check that split.
    assert len(group) > 4
    backgrounds = [project(v) for v in group[:4]]
    assert min(v['left'] for v in backgrounds) < 0 and min(v['top'] for v in backgrounds) < 2
    geometries = [project(v) for v in group[4:]]
    column_lefts = sorted({v['left'] for v in geometries})
    row_tops = sorted({v['top'] for v in geometries})
    assert len(column_lefts) == (row['width']+511)//512
    assert len(row_tops) == (row['height']+511)//512
    assert len(geometries) == len(column_lefts)*len(row_tops)
    for item in geometries:
        item['offset_x'] = column_lefts.index(item['left'])*512
        item['offset_y'] = row_tops.index(item['top'])*512
        assert item['u'] == item['v'] == 0
        # The single-texture path retains the far half texel even at 512px;
        # the tiled path clips each tile against its 512px source boundary.
        expected_u=row['width']+.5 if len(geometries)==1 else min(512,row['width']-item['offset_x']+.5)
        expected_v=row['height']+.5 if len(geometries)==1 else min(512,row['height']-item['offset_y']+.5)
        assert abs(item['uw']-expected_u) < .0001
        assert abs(item['vh']-expected_v) < .0001
    return geometries


def compare(row,capture):
    geometry = target_geometry(row)
    blob = root/'res/qqt-hd/pixels'/(row['hd_file_sha256']+'.bin')
    source = np.memmap(blob,dtype=np.uint8,mode='r',offset=16,shape=(row['height'],row['width'],4))
    left,top = min(g['left'] for g in geometry),min(g['top'] for g in geometry)
    right,bottom = max(g['right'] for g in geometry),max(g['bottom'] for g in geometry)
    xx = np.arange(1200)
    yy_all = np.arange(900)
    valid_x = (np.abs(xx-left)>2)&(np.abs(xx-right)>2)
    valid_y = (yy_all>=2)&(np.abs(yy_all-top)>2)&(np.abs(yy_all-bottom)>2)
    mismatches=compared=inside_bad=outside_bad=0
    maximum=0.0
    for y0 in range(0,900,32):
        yy = yy_all[y0:min(y0+32,900)]
        valid = valid_y[y0:y0+len(yy),None]&valid_x[None,:]
        owned = np.zeros((len(yy),1200),bool)
        strip_error = np.max(np.abs(capture[yy,:,:3].astype(np.float32)-background),axis=2)
        for g in geometry:
            xids=np.where((xx>=g['left'])&(xx<g['right'])&valid_x)[0]
            yids=np.where((yy>=g['top'])&(yy<g['bottom'])&valid_y[y0:y0+len(yy)])[0]
            if not len(xids) or not len(yids):continue
            assert not np.any(owned[yids[:,None],xids[None,:]])
            fx=g['offset_x']+g['u']+(xx[xids]-g['left'])*g['uw']/(g['right']-g['left'])
            fy=g['offset_y']+g['v']+(yy[yids]-g['top'])*g['vh']/(g['bottom']-g['top'])
            xs,ys=np.floor(fx).astype(int),np.floor(fy).astype(int)
            sampled=source[np.clip(ys,0,row['height']-1)[:,None],np.clip(xs,0,row['width']-1)[None,:]][:,:,[2,1,0,3]].astype(np.float32)
            alpha=sampled[:,:,3:4]/255
            expected=np.rint(sampled[:,:,:3]*alpha+background*(1-alpha))
            actual=capture[yy[yids,None],xids[None,:],:3].astype(np.float32)
            error=np.max(np.abs(expected-actual),axis=2)
            by,bx=np.where(error>2)
            for oy in (-1,0,1):
                for ox in (-1,0,1):
                    if not ox and not oy:continue
                    allowed=np.ones(len(bx),bool)
                    if ox:allowed &= np.abs(fx[bx]-np.rint(fx[bx]))<.002
                    if oy:allowed &= np.abs(fy[by]-np.rint(fy[by]))<.002
                    ay,ax=by[allowed],bx[allowed]
                    if not len(ax):continue
                    adjacent=source[np.clip(ys[ay]+oy,0,row['height']-1),np.clip(xs[ax]+ox,0,row['width']-1)][:,[2,1,0,3]].astype(np.float32)
                    opacity=adjacent[:,3:4]/255
                    alternate=np.rint(adjacent[:,:3]*opacity+background*(1-opacity))
                    error[ay,ax]=np.minimum(error[ay,ax],np.max(np.abs(alternate-actual[ay,ax]),axis=1))
            strip_error[yids[:,None],xids[None,:]]=error
            owned[yids[:,None],xids[None,:]]=True
        bad=(strip_error>2)&valid
        inside_bad+=int(np.count_nonzero(bad&owned));outside_bad+=int(np.count_nonzero(bad&~owned))
        mismatches+=int(bad.sum());compared+=int(valid.sum())
        maximum=max(maximum,float(strip_error[valid].max()) if np.any(valid) else 0)
    source._mmap.close()
    return dict(compared_pixels=compared,inside_mismatch_pixels=inside_bad,outside_mismatch_pixels=outside_bad,
                maximum_channel_error=maximum,passed=mismatches==0,observed_target_packets=len(geometry))


results=[]
start,stop=a.subset or (0,len(rows))
assert 0 <= start < stop <= len(rows)
for row,fields in zip(rows[start:stop],records[start:stop]):
    _,number,ow,oh,handle,returned,mapped,w,h,hr=fields
    assert int(number)==row['number'] and int(mapped)==1 and int(handle) and int(returned)==1 and hr=='00000000'
    assert (int(ow),int(oh),int(w),int(h))==(row['original_width'],row['original_height'],row['width'],row['height'])
    capture_path=root/'captures'/f"{row['number']:04}.png"
    with Image.open(capture_path) as image,image.convert('RGBA') as converted:
        capture=np.array(converted)
    assert capture.shape==(900,1200,4)
    check=compare(row,capture)
    results.append(dict(number=row['number'],source_key=row['source_key'],aliases=row['aliases'],passed=check['passed'],
                        pixel_check=check,capture_sha256=hashlib.sha256(capture_path.read_bytes()).hexdigest()))
    if not check['passed']:print(json.dumps(results[-1]),flush=True)
negative=next(r for r in rows if r['original_width']<500 and r['original_height']<300)
with Image.open(root/'captures'/f"{negative['number']:04}.png") as image,image.convert('RGBA') as converted:
    altered=np.array(converted)
altered[800:830,900:930,:3]=0
detected=compare(negative,altered)['outside_mismatch_pixels']
assert detected>=900
report=dict(verification_range=[start,stop],unique_uploads=len(results),logical_frames=sum(len(r['aliases']) for r in results),
            passed=sum(r['passed'] for r in results),failed=sum(not r['passed'] for r in results),results=results,
            compared_pixels=sum(r['pixel_check']['compared_pixels'] for r in results),black_block_negative_detected_pixels=detected,
            installed=False,full_visual_acceptance=False,provenance=json.loads((root/'provenance.json').read_text(encoding='utf-8')),
            submission_trace_sha256=hashlib.sha256((root/'gfx-geometry-trace.jsonl').read_bytes()).hexdigest(),
            sampling_model='observed original GFX packets; projected vertices snapped to measured 1/256 pixel raster grid',
            limitations=['Isolated GFX, not real Client.exe UI or interaction.', 'Normal image draws only; source frame offsets not exercised.',
                         'Each-channel tolerance <=2; texel integer-boundary tolerance <=.002 unchanged.',
                         'Two-pixel outer edge bands and first two background rows excluded; offscreen pixels not covered.',
                         'Raster grid measured on this test renderer; other drivers require verification.'])
a.output.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
print(json.dumps({k:report[k] for k in ('unique_uploads','passed','failed','compared_pixels')}),flush=True)
if report['failed']:raise SystemExit(1)
