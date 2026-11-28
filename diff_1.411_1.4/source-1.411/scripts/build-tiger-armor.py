#!/usr/bin/env python3
"""Normalize the twelve reviewed v33 tiger assets and their supplied icons."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import runpy
import struct
import zipfile

from PIL import Image
from tiger_bubble_layout import align_retail_shadow

ROOT = Path(__file__).resolve().parents[1]
keys = runpy.run_path(str(Path(__file__).with_name('build-authored-items-1.3.py')))['keys']
CACHE = Path('build-assets/resource-cache/item-zips')
CATALOG = Path('internal/game/authoreditems/catalog.json')
MANIFEST = Path('internal/game/authoreditemassets/manifest.json')
INPUTS = Path('configs/build-inputs-manifest.json')
PREVIOUS_TEXT = Path('internal/game/authoreditems/previous-text.json')
EQUIPMENT = {'头盔': ('cap', 32990), '衣甲': ('cladorn', 32992),
             '白披风': ('fpack', 32994), '背负长枪': ('npack', 32996)}


def sha(data):
    return hashlib.sha256(data).hexdigest()


def read_image(archive, name):
    return Image.open(io.BytesIO(archive.read(name))).convert('RGBA')


def normalize_bubble(native, high_frames):
    """Fit the reviewed 58px artwork into the retail 46x57 canvas.

    Tighten the shared near-transparent border before fitting, so the opaque
    bubble stays near retail size instead of shrinking with all 58 pixels.
    A shared crop/transform prevents animation jitter in native/HD frames.
    Icons and unrelated equipment are deliberately outside this function.
    """
    if (native[:8] != b'QQF\x1aDIMG' or
            struct.unpack_from('<2I', native, 32) != (58, 57) or
            struct.unpack_from('<I', native, 16)[0] != 4 or len(high_frames) != 4):
        raise ValueError('expected four reviewed 58x57 tiger bubble frames')
    logical, high = [], []
    p = 40
    for i in range(4):
        _, x, y, mode, w, h, stride = struct.unpack_from('<Iii4I', native, p)
        if (x, y, mode, w, h, stride) != (0, 0, 8, 58, 57, 232):
            raise ValueError('unexpected tiger bubble source layout')
        frame = Image.frombytes('RGBA', (w, h), native[p+28:p+28+w*h*4], 'raw', 'BGRA')
        canvas = Image.new('RGBA', (46, 57))
        canvas.paste(frame.crop((5, 7, 55, 54)).resize((46, 46), Image.Resampling.LANCZOS), (0, 6))
        logical.append(canvas)
        canvas_hd = Image.new('RGBA', (92, 114))
        reviewed_hd = high_frames[i].resize((116, 114), Image.Resampling.LANCZOS)
        # The reviewed HD plane includes extra internal padding. Its own
        # shared crop matches the native body's scale and ground baseline.
        canvas_hd.paste(reviewed_hd.crop((15, 18, 105, 103)).resize((92, 92), Image.Resampling.LANCZOS), (0, 12))
        high.append(canvas_hd)
        p += 28+w*h*4
    if p != len(native):
        raise ValueError('unexpected tiger bubble trailing bytes')
    logical, high = align_retail_shadow(logical, high)
    encode = runpy.run_path(str(Path(__file__).with_name('build-authored-items-1.3.py')))['encode']
    return encode(logical), high


def build(source, output):
    catalog = json.loads((ROOT/CATALOG).read_text(encoding='utf8'))
    existing = {row['item_id']: row for row in catalog}
    old_packs = {row['item_id']: row for row in json.loads((ROOT/MANIFEST).read_text(encoding='utf8'))}
    packs, items, writes = [], [], {}
    previous_text = json.loads((ROOT/PREVIOUS_TEXT).read_text(encoding='utf8'))
    source_data = source.read_bytes()
    with zipfile.ZipFile(io.BytesIO(source_data)) as archive:
        prefix, = {name.split('/')[0] for name in archive.namelist()}
        prefix += '/'
        bundle = json.loads(archive.read(prefix+'资产清单.json'))
        if bundle['bundle_version'] != 'v33' or len(bundle['items']) != 12:
            raise ValueError('expected the twelve reviewed v33 assets')
        for asset in bundle['items']:
            color = ('金红', '银紫').index(asset['theme'])
            kind = asset['kind']
            origin = '黄金甲'+('内城' if color == 0 else '外城')+' BOSS 掉落。'
            if kind == 'equipment':
                category, first_id = EQUIPMENT[asset['name']]
                item = dict(existing[first_id+color])
                item['storefront'] = False
                details = {'cap': '虎纹凝于盔面，白缨随行，尽显武将锋芒。',
                           'cladorn': '虎纹护甲与环绕雷光相映，举手投足尽显威势。',
                           'npack': '长枪斜负于背，锋芒蓄势，随你驰骋征战。',
                           'fpack': '白披风外侧饰有'+('红色“光”字。' if color == 0 else '紫色“暗”字。')}
                item['description'] = asset['theme']+'虎魂套系，'+origin+details[category]
                if item != existing[item['item_id']] and existing[item['item_id']] not in previous_text:
                    previous_text.append(existing[item['item_id']])
            else:
                category, item_id = ('bomb', 32998+color) if kind == 'bubble' else ('bg', 34000+color)
                name = asset['theme']+'虎魂·游走雷电' if kind == 'bubble' else asset['name']
                description = (asset['theme']+'虎魂套系，'+origin+'虎纹与游走雷电相伴，随糖泡起伏变幻。'
                               if kind == 'bubble' else asset['theme']+'虎魂套系，'+origin+'虎魂殿两侧闪电缓缓流动。')
                item = dict(item_id=item_id, category=category, resource_id=1500+color,
                            name=name, description=description,
                            frames=4 if kind == 'bubble' else 6, storefront=False)
                if item_id in existing and item != existing[item_id]:
                    old = existing[item_id]
                    if old['category'] != category or old['resource_id'] != item['resource_id']:
                        raise ValueError('item ID already in use')
                    if old not in previous_text:
                        previous_text.append(old)
                if any(row['item_id'] != item_id and row['category'] == category
                       and row['resource_id'] == item['resource_id'] for row in catalog):
                    raise ValueError('resource ID already in use')
            stem = category+str(item['resource_id'])
            members, records = {}, {}

            def add(relative, native, high_frames):
                members[relative] = native
                source_keys = keys(native)
                if len(source_keys) != len(high_frames):
                    raise ValueError('HD and native frame counts differ')
                for (key, logical), frame in zip(source_keys, high_frames):
                    high = frame.resize((logical[0]*2, logical[1]*2), Image.Resampling.LANCZOS)
                    blob = b'QTHDPIX1'+struct.pack('<2I', *high.size)+high.tobytes('raw', 'BGRA')
                    digest = sha(blob)
                    record = bytes.fromhex(key)+struct.pack('<4I', *logical, *high.size)+bytes.fromhex(digest)
                    if key in records and records[key] != record:
                        raise ValueError('conflicting HD source pixels')
                    records[key] = record
                    members['res/qqt-hd/pixels/'+digest+'.bin'] = blob

            for action, definition in asset['actions'].items():
                native = archive.read(prefix+definition['IMG'])
                if native[:8] != b'QQF\x1aDIMG' or struct.unpack_from('<I', native, 16)[0] != definition['frame_count']:
                    raise ValueError('unexpected source image or frame count')
                relative = 'object/'+category+'/'+stem+'_'+action+'.img'
                if kind == 'equipment':
                    if definition['direction_order'] != ['右向', '背向', '左向', '正向']:
                        raise ValueError('unexpected equipment direction order')
                    native = native[:20]+struct.pack('<I', 4)+native[24:]
                    if old_packs[item['item_id']]['files'][relative] != sha(native):
                        raise ValueError('v33 unexpectedly changes approved equipment animation')
                    members[relative] = native
                else:
                    frames = [read_image(archive, prefix+definition['HD_pattern'].format(index=i))
                              for i in range(definition['frame_count'])]
                    if kind == 'bubble':
                        native, frames = normalize_bubble(native, frames)
                    add(relative, native, frames)
            icon = asset['icon']
            native = archive.read(prefix+icon['IMG'])
            if struct.unpack_from('<2I', native, 32) != (56, 53) or len(keys(native)) != 1:
                raise ValueError('unexpected supplied icon canvas')
            if native[68:] != read_image(archive, prefix+icon['PNG']).tobytes('raw', 'BGRA'):
                raise ValueError('supplied icon IMG and PNG differ')
            add('res/uiRes/icon/'+category+'/'+stem+'.img', native,
                [read_image(archive, prefix+icon['PNG_HD'])])
            members['HDIndex.bin'] = (b'QQTHDIM1'+struct.pack('<I', len(records))
                                      + b''.join(records[k] for k in sorted(records)))
            mapped = sorted(name for name in members if name != 'HDIndex.bin')
            ini = '[batch]\r\n'+''.join('src%d=%s\r\ndst%d=%s\r\n\r\n' % (i, name, i, name)
                                        for i, name in enumerate(mapped, 1))+'count=%d\r\n' % len(mapped)
            data = io.BytesIO()
            with zipfile.ZipFile(data, 'w') as pack:
                for name, value in sorted({**members, 'FilePath.ini': ini.encode('ascii')}.items()):
                    entry = zipfile.ZipInfo('payload/'+name, date_time=(2026, 11, 5, 0, 0, 0))
                    entry.external_attr = 0o100644 << 16
                    pack.writestr(entry, value, zipfile.ZIP_DEFLATED, compresslevel=9)
            relative = category+'/'+stem+'.zip'
            writes[CACHE/relative] = data.getvalue()
            row = dict(item_id=item['item_id'], archive=relative, sha256=sha(data.getvalue()),
                       source_archive=source.name, source_sha256=sha(source_data),
                       files={name: sha(value) for name, value in sorted(members.items())})
            if kind == 'bubble':
                row['bubble_layout'] = {'profile': 'tiger-retail-shadow-v2',
                                        'profile_sha256': sha((ROOT/'assets/cosmetic-layout/tiger-retail-shadow/source.json').read_bytes())}
            if kind == 'equipment':
                row['native_models'] = True
            packs.append(row)
            items.append(item)

    for row in packs:
        dest = ROOT/CACHE/row['archive']
        old = old_packs.get(row['item_id'])
        if dest.exists() and (not old or sha(dest.read_bytes()) != old['sha256']):
            raise ValueError('unreviewed resource collision: '+str(dest))
    merged = {**existing, **{row['item_id']: row for row in items}}
    order = list(existing)+[row['item_id'] for row in items if row['item_id'] not in existing]
    writes[CATALOG] = ('[\n'+',\n'.join('  '+json.dumps(merged[i], ensure_ascii=False, separators=(',', ':'))
                                       for i in order)+'\n]\n').encode('utf8')
    merged_packs = {**old_packs, **{row['item_id']: row for row in packs}}
    writes[MANIFEST] = (json.dumps([merged_packs[i] for i in order], ensure_ascii=False, indent=2)+'\n').encode('utf8')
    writes[PREVIOUS_TEXT] = (json.dumps(previous_text, ensure_ascii=False, indent=2)+'\n').encode('utf8')
    inputs = json.loads((ROOT/INPUTS).read_text(encoding='utf8'))
    input_rows = {row['path']: row for row in inputs['files']}
    for row in packs:
        path = (CACHE/row['archive']).as_posix()
        input_rows[path] = dict(path=path, bytes=len(writes[Path(path)]), sha256=row['sha256'],
                               origin='authored-tiger-v33-20261105')
    inputs['files'] = list(input_rows.values())
    writes[INPUTS] = (json.dumps(inputs, ensure_ascii=False, indent=2)+'\n').encode('utf8')
    for relative, data in writes.items():
        dest = output/relative
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(data)
    print('Built twelve v33 assets; eight existing equipment identities preserved.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=Path)
    parser.add_argument('--output-root', type=Path, default=ROOT)
    args = parser.parse_args()
    build(args.source, args.output_root)
