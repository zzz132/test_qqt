#!/usr/bin/env python3
"""Convert reviewed 1.3 PNG sequences with game-size cosmetic calibration.

Bubble animations are fitted by one shared visible bound per sequence.
Archives use the existing FilePath.ini resource restoration format; HD keys
are merged separately by qqt-authored-items. Rebuild needs the original ZIPs;
ordinary release builds use the checked-in normalized archives.
"""
import argparse
import hashlib
import io
import json
from pathlib import Path
import struct
import zipfile

from PIL import Image, ImageOps
import cosmetic_layout
from set_quality_icons import QUALITY_STYLES, quality_icon, quality_frame

ROOT = Path(__file__).resolve().parents[1]


def sha(data):
    return hashlib.sha256(data).hexdigest()


def archive(path):
    result = {}
    with zipfile.ZipFile(path) as source:
        for member in source.infolist():
            name = member.filename
            try:
                name = name.encode('cp437').decode('utf8')
            except UnicodeError:
                pass
            if member.is_dir() or name.startswith('__MACOSX/') or '/._' in name:
                continue
            result[name] = source.read(member)
    return result


def select(files, suffix):
    rows = [value for name, value in files.items() if name.endswith(suffix)]
    if len(rows) != 1:
        raise ValueError(f'expected exactly one {suffix}, got {len(rows)}')
    return rows[0]


def image(data):
    return Image.open(io.BytesIO(data)).convert('RGBA')


def encode(frames, offset=(0, 0)):
    w, h = frames[0].size
    data = bytearray(b'QQF\x1aDIMG' + struct.pack('<4I2i2I', 65537, 24, len(frames), 1, *offset, w, h))
    for frame in frames:
        assert frame.size == (w, h)
        data += struct.pack('<Iii4I', 0, *offset, 8, w, h, (w*4+7)&~7)
        data += frame.tobytes('raw', 'BGRA')
    return bytes(data)


def keys(data):
    assert data[:8] == b'QQF\x1aDIMG'
    count = struct.unpack_from('<I', data, 16)[0]
    offset, result = 40, []
    for _ in range(count):
        _, x, y, mode, w, h, stride = struct.unpack_from('<Iii4I', data, offset)
        assert mode == 8  # HD keys identify pixels; placement comes from DIMG offsets.
        plane = data[offset+28:offset+28+w*h*4]
        assert len(plane) == w*h*4
        result.append((sha(b'QQTHDS01'+struct.pack('<3I', mode, w, h)+plane), (w,h)))
        offset += 28+w*h*4
    assert offset == len(data)
    return result


def fitted(frame, size):
    # Keep every source edge and alpha; transparent padding retains the canvas.
    out = Image.new('RGBA', size)
    part = ImageOps.contain(frame, size, Image.Resampling.LANCZOS)
    out.alpha_composite(part, ((size[0]-part.width)//2, (size[1]-part.height)//2))
    return out


def build(source, output):
    items = json.loads((ROOT/'internal/game/authoreditems/catalog.json').read_text(encoding='utf8'))
    paths = [source/'背景/万圣场景背景.zip',
             source/'泡泡/剑魄鎏睿_白玉PP_20261020_v1_完整素材包.zip',
             source/'泡泡/幻月幽灵_四帧完整素材包_v1.zip',
             source/'泡泡/水晶南瓜_扁平绑扣修正版_v6.zip',
             source/'对局收集道具.zip', source/'对局收集道具.zip']
    packs = []
    for item, path in zip([i for i in items if 32001 <= i['item_id'] <= 32006], paths, strict=True):
        files = archive(path)
        category, number = item['category'], item['resource_id']
        if category == 'bomb':
            size = (56,57) if number == 1002 else (44,57)
            native = select(files, f'游戏尺寸{size[0]}x{size[1]}/stand.img')
            originals = [image(select(files, f'原尺寸{size[0]*2}x{size[1]*2}/frames/frame_{i:03d}.png')) for i in range(4)]
            # Icons retain the approved pre-resize artwork; only scene size changes.
            _, icon_frames = cosmetic_layout.expanded_bubble_frames(originals, number)
            normalized, originals = cosmetic_layout.bubble_frames(originals, number)
            native = encode(normalized, cosmetic_layout.bubble_scene_offset(number))
            # The source jade folder is named 母版原尺寸, matched by suffix above.
            icon_source = icon_frames[0]
        else:
            size = (100,100) if category == 'bg' else (50,50)
            originals = [image(select(files, f'PNG序列帧/frame_{i:03d}.png' if category == 'bg' else
                                      f"{item['name']}/PNG序列-512/{item['name']}_{i:02d}.png")) for i in range(6)]
            native = encode([fitted(frame, size) for frame in originals])
            originals = [fitted(frame, (size[0]*2,size[1]*2)) for frame in originals]
            icon_source = originals[0]
        members, records = {}, {}

        def add(relative, data, physical):
            members[relative] = data
            source_keys = keys(data)
            assert len(source_keys) == len(physical)
            for (key, logical), frame in zip(source_keys, physical):
                assert frame.size == (logical[0]*2, logical[1]*2)
                blob = b'QTHDPIX1'+struct.pack('<2I', *frame.size)+frame.tobytes('raw','BGRA')
                digest = sha(blob)
                record = bytes.fromhex(key)+struct.pack('<4I', *logical, *frame.size)+bytes.fromhex(digest)
                if key in records and records[key] != record:
                    raise ValueError('conflicting HD source key')
                records[key] = record
                members[f'res/qqt-hd/pixels/{digest}.bin'] = blob

        add(f'object/{category}/{category}{number}_stand.img', native, originals)
        # Backpacks use the first frame; appearance/stand keeps the whole loop.
        icon = fitted(icon_source, (50,50))
        icon_high = fitted(icon_source, (100,100))
        if item['item_id'] in QUALITY_STYLES:
            icon, icon_high = quality_icon(icon, icon_high, item['item_id'])
        add(f'res/uiRes/icon/{category}/{category}{number}.img', encode([icon]), [icon_high])
        members['HDIndex.bin'] = b'QQTHDIM1'+struct.pack('<I', len(records))+b''.join(records[k] for k in sorted(records))
        mapped = sorted(name for name in members if name != 'HDIndex.bin')
        ini = '[batch]\r\n'+''.join(f'src{i}={name}\r\ndst{i}={name}\r\n\r\n' for i,name in enumerate(mapped,1))+f'count={len(mapped)}\r\n'
        packpath = f'{category}/{category}{number}.zip'
        dest = output/'build-assets/resource-cache/item-zips'/packpath
        dest.parent.mkdir(parents=True, exist_ok=True)
        with zipfile.ZipFile(dest, 'w', compression=zipfile.ZIP_DEFLATED, compresslevel=9) as z:
            for name, data in sorted({**members,'FilePath.ini':ini.encode('ascii')}.items()):
                entry = zipfile.ZipInfo('payload/'+name, date_time=(2026,10,21,0,0,0))
                entry.compress_type = zipfile.ZIP_DEFLATED
                entry.external_attr = 0o100644 << 16
                z.writestr(entry, data)
        packs.append({'item_id':item['item_id'], 'archive':packpath, 'sha256':sha(dest.read_bytes()),
                      'source_archive':path.relative_to(source).as_posix(), 'source_sha256':sha(path.read_bytes()),
                      'files':{name:sha(data) for name,data in sorted(members.items())}})
        if item['item_id'] in QUALITY_STYLES:
            packs[-1]['icon_frame'] = quality_frame(item['item_id'])
    dest = output/'internal/game/authoreditemassets/manifest.json'
    dest.parent.mkdir(parents=True, exist_ok=True)
    baseline = dest if dest.exists() else ROOT/'internal/game/authoreditemassets/manifest.json'
    merged = {p['item_id']: p for p in json.loads(baseline.read_text(encoding='utf8'))}
    merged.update({p['item_id']: p for p in packs})
    dest.write_text(json.dumps([merged[i['item_id']] for i in items], ensure_ascii=False, indent=2)+'\n', encoding='utf8')
    print(f'built {len(packs)} GM-only item archives')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-root', type=Path)
    parser.add_argument('--output-root', type=Path, default=ROOT)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    if args.check:
        manifest = json.loads((ROOT/'internal/game/authoreditemassets/manifest.json').read_text(encoding='utf8'))
        catalog = json.loads((ROOT/'internal/game/authoreditems/catalog.json').read_text(encoding='utf8'))
        assert [p['item_id'] for p in manifest] == [i['item_id'] for i in catalog]
        for pack in manifest:
            data = (ROOT/'build-assets/resource-cache/item-zips'/pack['archive']).read_bytes()
            assert sha(data) == pack['sha256'], pack['archive']
            with zipfile.ZipFile(io.BytesIO(data)) as z:
                for name, digest in pack['files'].items():
                    assert sha(z.read('payload/'+name)) == digest, name
        print(f'{len(manifest)} pinned authored item archives verified')
    else:
        if not args.source_root:
            parser.error('--source-root is required for rebuilding')
        build(args.source_root, args.output_root)


if __name__ == '__main__':
    main()
