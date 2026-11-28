"""Pixel comparison of full-scope original-plane/HD/logical-geometry probes."""
import argparse
import gc
import hashlib
import json
from pathlib import Path

import numpy as np
from PIL import Image

p = argparse.ArgumentParser()
p.add_argument('root', type=Path)
p.add_argument('--range', type=int, nargs=2, dest='subset', help='Bounded verification worker range')
p.add_argument('--output', type=Path, help='Separate partial report; never replaces existing results')
a = p.parse_args()
root = a.root.resolve(strict=True)
output = a.output or root/'verification.json'
assert not output.exists()
rows = json.loads((root/'inputs.json').read_text(encoding='utf-8'))
lines = (root/'engine.log').read_text(encoding='utf-8').splitlines()
records = [line.split() for line in lines if line.startswith('FRAME ')]
assert len(records) == len(rows) and f'DONE {len(rows)} 0' in lines
background = np.array([111, 117, 145], np.int16)


def compare(row, capture):
    # Use the checksummed upload plane directly, avoiding a second decoded HD
    # canvas in memory. Pixel comparison is unchanged, just performed in strips.
    blob=root/'res/qqt-hd/pixels'/(row['hd_file_sha256']+'.bin')
    source=np.memmap(blob,dtype=np.uint8,mode='r',offset=16,shape=(row['height'],row['width'],4))
    ow,oh=row['original_width'],row['original_height']
    left,top,right,bottom=12,12,(8+ow)*1.5,(8+oh)*1.5
    screen_x,screen_y=np.arange(1200),np.arange(900)
    valid_x=(np.abs(screen_x-left)>2)&(np.abs(screen_x-right)>2)
    valid_y=(screen_y>=2)&(np.abs(screen_y-top)>2)&(np.abs(screen_y-bottom)>2)
    inside_x=(screen_x>=left)&(screen_x<right)
    inside_y=(screen_y>=top)&(screen_y<bottom)
    xx=screen_x[valid_x&inside_x]
    fx=(xx-left)*(row['width']+.5)/(ow*1.5);xs=np.floor(fx).astype(int)
    outside_bad=inside_bad=compared=0;maximum=0.0
    for y0 in range(0,900,32):
        y1=min(y0+32,900)
        outside=(valid_y[y0:y1,None]&valid_x[None,:]) & ~(inside_y[y0:y1,None]&inside_x[None,:])
        background_bad=np.zeros(outside.shape,bool)
        for channel in range(3):
            difference=np.abs(capture[y0:y1,:,channel].astype(np.int16)-background[channel])
            background_bad |= difference>2
        outside_bad+=int(np.count_nonzero(background_bad&outside));compared+=int(outside.sum())
        yy=screen_y[y0:y1][valid_y[y0:y1]&inside_y[y0:y1]]
        if not len(xx) or not len(yy):continue
        fy=(yy-top)*(row['height']+.5)/(oh*1.5);ys=np.floor(fy).astype(int)
        sample=source[np.clip(ys,0,source.shape[0]-1)[:,None],np.clip(xs,0,source.shape[1]-1)[None,:]][:,:,[2,1,0,3]].astype(np.float32)
        alpha=sample[:,:,3:4]/255
        expected=np.rint(sample[:,:,:3]*alpha+background*(1-alpha))
        actual=capture[yy[:,None],xx[None,:],:3].astype(np.float32)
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
                alternative=source[np.clip(ys[ay]+oy,0,source.shape[0]-1),np.clip(xs[ax]+ox,0,source.shape[1]-1)][:,[2,1,0,3]].astype(np.float32)
                opacity=alternative[:,3:4]/255
                composed=np.rint(alternative[:,:3]*opacity+background*(1-opacity))
                error[ay,ax]=np.minimum(error[ay,ax],np.max(np.abs(composed-actual[ay,ax]),axis=1))
        inside_bad+=int(np.count_nonzero(error>2));compared+=error.size
        maximum=max(maximum,float(error.max()))
    source._mmap.close()
    return dict(compared_pixels=compared,outside_mismatch_pixels=outside_bad,inside_mismatch_pixels=inside_bad,
                maximum_inside_channel_error=maximum,passed=outside_bad==0 and inside_bad==0)


results = []
start, stop = a.subset or (0, len(rows))
assert 0 <= start < stop <= len(rows)
for row, fields in zip(rows[start:stop], records[start:stop]):
    _, number, ow, oh, handle, returned, mapped, w, h, hr = fields
    assert int(number) == row['number']
    assert (int(ow), int(oh), int(w), int(h)) == (row['original_width'], row['original_height'], row['width'], row['height'])
    assert int(handle) and int(mapped) == 1 and int(returned) == 1 and hr == '00000000'
    path = root/'captures'/f'{int(number):04}.png'
    with Image.open(path) as image, image.convert('RGBA') as converted:
        capture = np.array(converted)
    assert capture.shape == (900, 1200, 4)
    pixels = compare(row, capture)
    results.append(dict(number=int(number), source_key=row['source_key'], mode=row['mode'],
                        aliases=row['aliases'], pixel_check=pixels, passed=pixels['passed'],
                        capture_sha256=hashlib.sha256(path.read_bytes()).hexdigest()))
    if len(results)%100 == 0 or not pixels['passed']:
        print(json.dumps(dict(checked=len(results), failed=sum(not r['passed'] for r in results), last=row['resource']), ensure_ascii=False), flush=True)
    if len(results)%25 == 0:
        gc.collect()
negative = next(row for row in rows if row['original_width']<500 and row['original_height']<300)
with Image.open(root/'captures'/f"{negative['number']:04}.png") as image:
    corrupted = np.asarray(image.convert('RGBA')).copy()
corrupted[800:830, 900:930, :3] = 0
detected = compare(negative, corrupted)['outside_mismatch_pixels']
assert detected >= 900
provenance = json.loads((root/'provenance.json').read_text(encoding='utf-8'))
report = dict(verification_range=[start, stop], unique_uploads=len(results), logical_frames=sum(len(r['aliases']) for r in results),
              passed=sum(r['passed'] for r in results), failed=sum(not r['passed'] for r in results),
              compared_pixels=sum(r['pixel_check']['compared_pixels'] for r in results),
              padded_source_descriptors=True, black_block_negative_detected_pixels=detected,
              installed=False, full_visual_acceptance=False, provenance=provenance, results=results,
              limitations=['Original DIMG pixel planes and native row strides; isolated GFX process, not Client.exe resource loading.',
                           'Normal drawing only; logical frame extents preserved, native frame offsets not exercised in this probe.',
                           'Images larger than viewport clipped to viewport; off-screen regions not compared.',
                           'Each-channel tolerance <=2; integer-boundary tolerance <=0.002 texels.',
                           'Two-pixel raster edge bands and first two backdrop rows excluded.',
                           'No full-page hot areas, animation, reset, additional draw APIs or visual-quality acceptance.'])
output.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
print(json.dumps({k:report[k] for k in ('unique_uploads', 'logical_frames', 'passed', 'failed', 'compared_pixels', 'black_block_negative_detected_pixels')}, ensure_ascii=False))
if report['failed']:
    raise SystemExit(1)
