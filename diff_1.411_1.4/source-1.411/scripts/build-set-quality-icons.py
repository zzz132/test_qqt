#!/usr/bin/env python3
"""Apply supplied quality frames to authored inventory icons."""
import argparse
import io
import json
from pathlib import Path
import runpy
import struct
import zipfile

from PIL import Image, ImageDraw, ImageFont
from set_quality_icons import black_icon, FRAME_PROVENANCE, ITEM_IDS
from set_quality_icons import HALLOWEEN_STYLES, REWARD_STYLES, quality_icon, quality_frame

ROOT = Path(__file__).resolve().parents[1]
helper = runpy.run_path(str(Path(__file__).with_name('build-authored-items-1.3.py')))
sha, encode, keys = (helper[name] for name in ('sha', 'encode', 'keys'))
CACHE = Path('build-assets/resource-cache/item-zips')
MANIFEST = Path('internal/game/authoreditemassets/manifest.json')
INPUTS = Path('configs/build-inputs-manifest.json')


def decode(raw):
    count, = struct.unpack_from('<I', raw, 16)
    _, _, _, mode, width, height, stride = struct.unpack_from('<Iii4I', raw, 40)
    if count != 1 or mode != 8:
        raise ValueError('expected a single BGRA inventory icon')
    return Image.frombytes('RGBA', (width, height), raw[68:], 'raw', 'BGRA', stride)


def index_rows(raw):
    if raw[:8] != b'QQTHDIM1' or len(raw) != 12+80*struct.unpack_from('<I', raw, 8)[0]:
        raise ValueError('invalid HD index')
    return {raw[i:i+32].hex(): raw[i:i+80] for i in range(12, len(raw), 80)}


def build(output, preview, group='sets'):
    item_ids = {'sets': ITEM_IDS, 'halloween': HALLOWEEN_STYLES, 'rewards': REWARD_STYLES}[group]
    manifest_bytes = (ROOT/MANIFEST).read_bytes()
    input_bytes = (ROOT/INPUTS).read_bytes()
    packs = json.loads(manifest_bytes)
    inputs = json.loads(input_bytes)
    input_rows = {row['path']: row for row in inputs['files']}
    writes, examples = {}, []
    for pack in packs:
        if pack['item_id'] not in item_ids:
            continue
        original = (ROOT/CACHE/pack['archive']).read_bytes()
        if sha(original) != pack['sha256']:
            raise ValueError('resource archive checksum mismatch')
        with zipfile.ZipFile(io.BytesIO(original)) as archive:
            members = {name.removeprefix('payload/'): archive.read(name) for name in archive.namelist()}
        icon_path, = [name for name in pack['files'] if '/icon/' in name and name.endswith('.img')]
        old = members[icon_path]
        provenance = quality_frame(pack['item_id']) if group != 'sets' else FRAME_PROVENANCE
        if pack.get('icon_frame') == provenance:
            continue
        rows = index_rows(members['HDIndex.bin'])
        (old_key, _), = keys(old)
        row = rows[old_key]
        blob = members['res/qqt-hd/pixels/'+row[48:80].hex()+'.bin']
        width, height = struct.unpack_from('<2I', blob, 8)
        high = Image.frombytes('RGBA', (width, height), blob[16:], 'raw', 'BGRA')
        icon = decode(old)
        if group != 'sets':
            native, physical = quality_icon(icon, high, pack['item_id'])
        else:
            native, physical = black_icon(icon, high, pack['item_id'] not in (32008, 32010),
                                          center_bubble=pack['item_id'] == 32008)
        members[icon_path] = encode([native])
        (key, logical), = keys(members[icon_path])
        blob = b'QTHDPIX1'+struct.pack('<2I', *physical.size)+physical.tobytes('raw', 'BGRA')
        digest = sha(blob)
        rows[key] = bytes.fromhex(key)+struct.pack('<4I', *logical, *physical.size)+bytes.fromhex(digest)
        members['res/qqt-hd/pixels/'+digest+'.bin'] = blob
        # Preserve records shared with any scene animation, even if an icon
        # happened to use the same pixels before this change.
        used = {key for name, raw in members.items() if name.endswith('.img') for key, _ in keys(raw)}
        rows = {key: row for key, row in rows.items() if key in used}
        members['HDIndex.bin'] = b'QQTHDIM1'+struct.pack('<I', len(rows))+b''.join(rows[k] for k in sorted(rows))
        planes = {'res/qqt-hd/pixels/'+row[48:80].hex()+'.bin' for row in rows.values()}
        members = {name: value for name, value in members.items()
                   if not name.startswith('res/qqt-hd/pixels/') or name in planes}
        mapped = sorted(name for name in members if name not in ('HDIndex.bin', 'FilePath.ini'))
        members['FilePath.ini'] = ('[batch]\r\n'+''.join('src%d=%s\r\ndst%d=%s\r\n\r\n' % (i, n, i, n)
                                       for i, n in enumerate(mapped, 1))+'count=%d\r\n' % len(mapped)).encode('ascii')
        for name, digest in pack['files'].items():
            if name.startswith('object/'):
                if sha(members[name]) != digest:
                    raise ValueError('scene animation changed: '+name)
        data = io.BytesIO()
        with zipfile.ZipFile(data, 'w') as archive:
            for name, value in sorted(members.items()):
                entry = zipfile.ZipInfo('payload/'+name, date_time=(2026, 11, 5, 0, 0, 0))
                entry.external_attr = 0o100644 << 16
                archive.writestr(entry, value, zipfile.ZIP_DEFLATED, compresslevel=9)
        relative = CACHE/pack['archive']
        writes[relative] = data.getvalue()
        pack['sha256'] = sha(data.getvalue())
        pack['files'] = {name: sha(value) for name, value in sorted(members.items()) if name != 'FilePath.ini'}
        pack['icon_frame'] = provenance
        input_rows[relative.as_posix()].update(bytes=len(data.getvalue()), sha256=pack['sha256'])
        examples.append((pack['item_id'], high, physical))
    if not writes:
        print('Selected icons already use the pinned quality frames.')
        return
    if len(writes) != len(item_ids):
        raise ValueError('expected all selected icons to update together')
    if (ROOT/MANIFEST).read_bytes() != manifest_bytes or (ROOT/INPUTS).read_bytes() != input_bytes:
        raise ValueError('catalog changed while preparing icon replacement')
    writes[MANIFEST] = (json.dumps(packs, ensure_ascii=False, indent=2)+'\n').encode('utf8')
    writes[INPUTS] = (json.dumps(inputs, ensure_ascii=False, indent=2)+'\n').encode('utf8')
    for relative, raw in writes.items():
        dest = output/relative
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(raw)
    if preview:
        preview.parent.mkdir(parents=True, exist_ok=True)
        sheet = Image.new('RGB', (100+len(examples)*148, 410), '#26313f')
        draw = ImageDraw.Draw(sheet)
        font = ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', 20)
        names = {'halloween': ('万圣背景', '幻月幽灵', '水晶南瓜'),
                 'rewards': ('剑魄鎏睿', '单身贵族'),
                 'sets': ('内测背景', '极光漫舞', '内测名片', '撒旦泡泡', '撒旦背景', '撒旦名片')}[group]
        draw.text((16, 18), '修改前', font=font, fill='white')
        draw.text((16, 218), 'S 黑框' if group == 'sets' else '新效果', font=font, fill='white')
        for i, ((_, before, after), name) in enumerate(zip(examples, names, strict=True)):
            x = 100+i*148
            draw.text((x, 18), name, font=font, fill='white')
            sheet.paste(before, (x+6, 60), before)
            sheet.paste(after, (x, 260), after)
        sheet.save(preview)
    print('Updated %d quality-frame icons; all scene animation bytes preserved.' % len(item_ids))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output-root', type=Path, default=ROOT)
    parser.add_argument('--preview', type=Path)
    parser.add_argument('--group', choices=('sets', 'halloween', 'rewards'), default='sets')
    args = parser.parse_args()
    build(args.output_root, args.preview, args.group)
