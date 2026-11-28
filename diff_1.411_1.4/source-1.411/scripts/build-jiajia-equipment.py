#!/usr/bin/env python3
"""Package the supplied Jiajia character layers as four wearable items."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import runpy
import struct
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

from PIL import Image, ImageDraw
from set_quality_icons import framed_icon

ROOT = Path(__file__).resolve().parents[1]
CACHE = Path('build-assets/resource-cache/item-zips')
MANIFEST = Path('internal/game/authoreditemassets/manifest.json')
INPUTS = Path('configs/build-inputs-manifest.json')
helper = runpy.run_path(str(ROOT/'scripts/build-authored-items-1.3.py'))


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def frames(raw):
    if raw[:8] != b'QQF\x1aDIMG':
        raise ValueError('Expected a DIMG source')
    count = struct.unpack_from('<I', raw, 16)[0]
    offset, result = 40, []
    for _ in range(count):
        _, x, y, mode, width, height, stride = struct.unpack_from('<Iii4I', raw, offset)
        if (x, y, mode, stride) != (0, 0, 8, width*4):
            raise ValueError('Unexpected source frame layout')
        result.append(Image.frombytes('RGBA', (width, height), raw[offset+28:offset+28+stride*height],
                                      'raw', 'BGRA', stride))
        offset += 28+stride*height
    if offset != len(raw):
        raise ValueError('Unexpected source image length')
    return result


def repaired_expression(raw, hair_raw, action):
    """Reproduce the approved ear-free face mask, preserving canvas and anchors."""
    faces, hair = frames(raw), frames(hair_raw)
    if len(hair) == 4:
        hair = [frame for frame in hair for _ in range(6)]
    if len(faces) != 24 or len(hair) != 24:
        raise ValueError('Expected four directions with six expression phases')
    result, offset = bytearray(raw), 40
    for index, (face, foreground) in enumerate(zip(faces, hair, strict=True)):
        direction, phase = divmod(index, 6)
        allowed = Image.new('L', face.size)
        if direction != 1:
            shift = 0 if action == 'stand' else (
                [0, 1, 2, 0, -1, -2] if direction == 0 else [0, -1, -2, 0, 1, 2])[phase]
            x = (53 if direction == 0 else 33 if direction == 2 else 36)+shift
            width = 28 if direction == 3 else 14
            polygon = ([(x+2, 43), (x+width-3, 43), (x+width-1, 47),
                        (x+width-1, 57), (x+width-5, 61), (x+4, 61), (x, 57), (x, 47)]
                       if direction == 3 else
                       [(x+1, 43), (x+width-2, 43), (x+width-1, 47),
                        (x+width-1, 58), (x+width-4, 61), (x+3, 61), (x, 57), (x, 47)])
            ImageDraw.Draw(allowed).polygon(polygon, fill=255)
        pixels = face.load()
        for y in range(face.height):
            for x in range(face.width):
                if not allowed.getpixel((x, y)) or foreground.getpixel((x, y))[3]:
                    pixels[x, y] = (0, 0, 0, 0)
        size = face.width*face.height*4
        result[offset+28:offset+28+size] = face.tobytes('raw', 'BGRA')
        offset += 28+size
    return bytes(result)


def build(source, output):
    if not (source/'00_独立装备IMG').is_dir():
        source, = [path for path in source.iterdir() if (path/'00_独立装备IMG').is_dir()]
    catalog = json.loads((ROOT/'internal/game/authoreditems/catalog.json').read_text(encoding='utf-8'))
    items = [row for row in catalog if row['item_id'] in range(34010, 34014)]
    if len(items) != 4:
        raise ValueError('Expected the four registered Jiajia items')
    independent = source/'00_独立装备IMG'
    glasses = source/'02_眼睛_最初冒险男脸_v04/试装/006_火影'
    paths = {
        'hair': [independent/'头发/hair_black_jiajia_stand.img',
                 independent/'头发/hair_black_jiajia_walk.img', independent/'头发/hair_black_jiajia.img'],
        'mouth': [independent/'眼睛/待机/通用表情.img', independent/'眼睛/移动/通用表情.img',
                  independent/'眼睛/图标/图标.img'],
        'cladorn': [independent/'衣服/stand/cladorn_jiajia_stand.img',
                    independent/'衣服/walk/cladorn_jiajia_walk.img', independent/'衣服/icon.img'],
        'eye': [glasses/'待机/佳佳眼镜层/表情适配层.img', glasses/'移动/佳佳眼镜层/表情适配层.img'],
    }
    packs = []
    for item in items:
        category, number = item['category'], item['resource_id']
        stem = f'{category}{number}'
        members, sources = {}, {}
        for action, path, count in zip(('stand', 'walk'), paths[category][:2],
                                       (item['frames'], item['walk_frames']), strict=True):
            raw = path.read_bytes()
            decoded = frames(raw)
            if (len(decoded) != count or any(frame.size != (100, 100) for frame in decoded)
                    or struct.unpack_from('<I', raw, 20)[0] != 4):
                raise ValueError(f'Unexpected four-direction model: {path}')
            sources[path.relative_to(source).as_posix()] = digest(raw)
            if category == 'mouth':
                hair_path = paths['hair'][0 if action == 'stand' else 1]
                sources[hair_path.relative_to(source).as_posix()] = digest(hair_path.read_bytes())
                raw = repaired_expression(raw, hair_path.read_bytes(), action)
            members[f'object/{category}/{stem}_{action}.img'] = raw
        icon_path = paths[category][-1]
        if category == 'eye':
            artwork = frames(paths[category][0].read_bytes())[-1]
        else:
            raw = icon_path.read_bytes()
            artwork, = frames(raw)
            sources[icon_path.relative_to(source).as_posix()] = digest(raw)
        bounds = artwork.getchannel('A').getbbox()
        if bounds is None:
            raise ValueError('Empty inventory icon')
        artwork = artwork.crop(bounds)
        high = artwork.resize((artwork.width*2, artwork.height*2), Image.Resampling.LANCZOS)
        icon, high = framed_icon(artwork, high, 'orange')
        native = helper['encode']([icon])
        members[f'res/uiRes/icon/{category}/{stem}.img'] = native
        (key, logical), = helper['keys'](native)
        blob = b'QTHDPIX1'+struct.pack('<2I', *high.size)+high.tobytes('raw', 'BGRA')
        blob_hash = digest(blob)
        members[f'res/qqt-hd/pixels/{blob_hash}.bin'] = blob
        members['HDIndex.bin'] = (b'QQTHDIM1'+struct.pack('<I', 1)+bytes.fromhex(key)
                                  +struct.pack('<4I', *logical, *high.size)+bytes.fromhex(blob_hash))
        mapped = sorted(name for name in members if name != 'HDIndex.bin')
        ini = '[batch]\r\n'+''.join(f'src{i}={name}\r\ndst{i}={name}\r\n\r\n'
                                     for i, name in enumerate(mapped, 1))+f'count={len(mapped)}\r\n'
        data = io.BytesIO()
        with ZipFile(data, 'w', compression=ZIP_DEFLATED) as archive:
            for name, raw in sorted({**members, 'FilePath.ini': ini.encode('ascii')}.items()):
                entry = ZipInfo('payload/'+name, date_time=(2026, 11, 19, 0, 0, 0))
                entry.compress_type = ZIP_DEFLATED
                entry.external_attr = 0o100644 << 16
                archive.writestr(entry, raw, compresslevel=9)
        relative = f'{category}/{stem}.zip'
        target = output/CACHE/relative
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data.getvalue())
        packs.append(dict(item_id=item['item_id'], archive=relative, sha256=digest(data.getvalue()),
                          source_archive=source.name, source_files=sources, native_models=True,
                          **({'model_repair': 'approved-20261119-ear-free-face-interior-mofeng-hair-mask'}
                             if category == 'mouth' else {}),
                          files={name: digest(raw) for name, raw in sorted(members.items())},
                          icon_frame={'style': 'orange', 'source': 'assets/shop-icon-frames/orange-source.json'}))
    for relative, merge in ((MANIFEST, lambda rows: [row for row in rows if row['item_id'] not in range(34010, 34014)]+packs),
                            (INPUTS, None)):
        data = json.loads((ROOT/relative).read_text(encoding='utf-8'))
        if relative == MANIFEST:
            data = merge(data)
        else:
            added = [{'path': (CACHE/pack['archive']).as_posix(), 'bytes': (output/CACHE/pack['archive']).stat().st_size,
                      'sha256': pack['sha256'], 'origin': 'reviewed-jiajia-equipment-20261119'} for pack in packs]
            names = {row['path'] for row in added}
            data['files'] = [row for row in data['files'] if row['path'] not in names]+added
        target = output/relative
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(json.dumps(data, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
    print('Built four Jiajia equipment packs with orange native/HD icons')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', required=True, type=Path)
    parser.add_argument('--output-root', type=Path, default=ROOT)
    args = parser.parse_args()
    build(args.source.resolve(), args.output_root.resolve())
