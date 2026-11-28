"""Make native-size review pages without altering source or candidate PNGs.

Each source canvas is nearest-scaled to the candidate's 1.5x target for
comparison. Large canvases are tiled, never shrunk to thumbnails; every pixel
is represented. Pages are review aids, not automatic semantic acceptance.
"""
import argparse
import csv
import hashlib
import json
from pathlib import Path

from PIL import Image, ImageDraw


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def inside(root, relative):
    path = (root/relative).resolve()
    if root not in path.parents:
        raise ValueError(f'Unsafe path {relative}')
    return path


def checker(size):
    image = Image.new('RGBA', size, '#e6e6e6')
    draw = ImageDraw.Draw(image)
    for y in range(0,size[1],16):
        for x in range(0,size[0],16):
            if (x//16+y//16) & 1:
                draw.rectangle((x,y,x+15,y+15),fill='#c8c8c8')
    return image


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--batch', type=Path, required=True,
                        help='snapshot with inventory.csv, source/, HD_1_5x/')
    parser.add_argument('--baseline', type=Path,
                        help='optional prior candidate root containing HD_1_5x/')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    batch = args.batch.resolve(strict=True)
    baseline = args.baseline.resolve(strict=True) if args.baseline else None
    if args.output.exists():
        raise ValueError('Use a new output directory; prior review artifacts are preserved')
    args.output.mkdir(parents=True)
    with (batch/'inventory.csv').open(encoding='utf-8-sig',newline='') as file:
        records = list(csv.DictReader(file))
    tile_w,tile_h,padding,header,rows_per_page = 512,192,12,42,8
    columns = 3 if baseline else 2
    page_w = columns*tile_w+(columns+1)*padding
    index, page_files, tiles = [], [], []
    region = None

    def flush():
        nonlocal tiles
        if not tiles:
            return
        page_number = len(page_files)
        page_name = f'{page_number:03d}-{region}.png'
        sheet = Image.new('RGB',(page_w,40+len(tiles)*(header+tile_h+padding)),'#26323e')
        draw = ImageDraw.Draw(sheet)
        labels = ['Original: nearest 1.5x','Prior waifu candidate','Returned 1.5x candidate'] if baseline else ['Original: nearest 1.5x','Current 1.5x candidate']
        for col,label in enumerate(labels):
            draw.text((padding+col*(tile_w+padding),12),label,fill='white')
        for row,(record,box,images) in enumerate(tiles):
            top = 40+row*(header+tile_h+padding)
            draw.text((padding,top),record['path'],fill='white')
            draw.text((padding,top+16),f'pixel tile {box}; no thumbnail reduction',fill='#adbfd2')
            for col,image in enumerate(images):
                crop = image.crop(box)
                back = checker(crop.size)
                back.alpha_composite(crop)
                sheet.paste(back.convert('RGB'),(padding+col*(tile_w+padding),top+header))
            index.append(dict(category=record['category'],path=record['path'],
                              source_sha256=record['source_sha256'],
                              candidate_sha256=record['output15_sha256'],
                              page=page_name,row=row,tile=list(box),visual_review='pending'))
        target = args.output/page_name
        sheet.save(target)
        page_files.append(dict(page=page_name,sha256=sha(target),tiles=len(tiles)))
        tiles = []

    for record in records:
        components = Path(record['path']).parts
        next_region = components[2] if len(components)>2 else 'other'
        if region != next_region:
            flush()
            region = next_region
        relative = Path(record['category'])/record['path']
        source = inside(batch/'source',relative)
        candidate = inside(batch/'HD_1_5x',relative)
        if sha(source) != record['source_sha256'] or sha(candidate) != record['output15_sha256']:
            raise ValueError(f'Inventory SHA differs for {relative}')
        with Image.open(source) as image:
            original = image.convert('RGBA')
        with Image.open(candidate) as image:
            if image.mode != 'RGBA':
                raise ValueError(f'Candidate is not RGBA: {relative}')
            current = image.copy()
        images = [original.resize(current.size,Image.Resampling.NEAREST)]
        if baseline:
            with Image.open(inside(baseline/'HD_1_5x',relative)) as image:
                if image.size != current.size:
                    raise ValueError(f'Prior candidate target size differs: {relative}')
                images.append(image.convert('RGBA'))
        images.append(current)
        for y in range(0,current.height,tile_h):
            for x in range(0,current.width,tile_w):
                box = (x,y,min(x+tile_w,current.width),min(y+tile_h,current.height))
                tiles.append((record,box,images))
                if len(tiles) == rows_per_page:
                    flush()
    flush()
    coverage = {(row['category'],row['path']) for row in index}
    if len(coverage) != len(records):
        raise ValueError('Review pages do not cover every unique source record')
    (args.output/'index.json').write_text(json.dumps(index,indent=2)+'\n',encoding='utf-8')
    report = dict(frames=len(records),tiles=len(index),pages=len(page_files),
                  all_source_pixels_represented=True,native_target_pixel_scale=True,
                  visual_acceptance=False,page_files=page_files)
    (args.output/'coverage.json').write_text(json.dumps(report,indent=2)+'\n',encoding='utf-8')
    print(json.dumps({key:report[key] for key in ['frames','tiles','pages','visual_acceptance']}))


if __name__ == '__main__':
    main()
