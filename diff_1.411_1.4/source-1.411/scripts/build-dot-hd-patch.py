"""Verify every returned dot frame and stage native geometry with HD textures."""
import argparse
from retired_login_art import is_retired
from collections import defaultdict, Counter
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import struct
import zlib

import numpy as np
from PIL import Image, ImageDraw, ImageFont

KEEP_NATIVE = {
    'object/ui/selSect/netspeed_unknown.img': 'Small outlined text lost stroke coverage in the returned redraw',
    'object/ui/guideBar/player/img_sculpture.img': 'Small robot icon lost native color/detail in the returned redraw',
}

def sha(data):
    return hashlib.sha256(data).hexdigest()


def module(name, file):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(file))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def beneath(root, relative):
    target = (root / relative).resolve()
    if not target.is_relative_to(root.resolve()):
        raise ValueError('Image path escapes return directory')
    return target


def archive(client):
    idx = (client / 'data/object.idx').read_bytes()
    package = (client / 'data/object.pkg').read_bytes()
    version, count, offset, size = struct.unpack_from('<4I', idx)
    assert version == 100 and offset == 16 and len(idx) == offset + size
    files = {}
    for _ in range(count):
        length, = struct.unpack_from('<H', idx, offset)
        offset += 2
        path = idx[offset:offset+length].decode('ascii').replace('\\', '/').lower()
        offset += length
        number, start, expanded, compressed = struct.unpack_from('<4I', idx, offset)
        offset += 16
        assert number == 0 and start + compressed <= len(package) and path not in files
        files[path] = (start, expanded, compressed)
    assert offset == len(idx)
    return package, files


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--returned', type=Path, required=True)
    p.add_argument('--prototype', type=Path, required=True)
    p.add_argument('--client', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args()
    out = a.output.resolve()
    if out.exists():
        raise ValueError('Choose a fresh output directory')
    for source in (a.returned.resolve(), a.prototype.resolve(), a.client.resolve()):
        if out.is_relative_to(source) or source.is_relative_to(out):
            raise ValueError('Keep staging separate from source directories')
    returned = json.loads((a.returned / 'metadata/manifest.json').read_text('utf8'))
    prior = json.loads((a.prototype / 'verification.json').read_text('utf8'))
    parse = module('dimg', 'test-client-dimg-loader.py').parse_direct
    native = {(r['resource'], r['frame']): r for r in prior['frames']}
    frames = returned['frames']
    assert len(frames) == 1438 and len(native) == len(frames)
    assert {(r['resource'], r['frame']) for r in frames} == set(native)
    frames = [row for row in frames if not is_retired(row['resource'])]
    package, archived = archive(a.client)
    out.mkdir(parents=True)
    payload = out / 'payload'
    pixel_root = payload / 'res/qqt-hd/pixels'
    pixel_root.mkdir(parents=True)
    decoded, compatible, originals = {}, {}, {}
    reviewed = []
    groups = defaultdict(list)
    sheets = out / 'review'
    sheets.mkdir()
    previews = []
    for number, item in enumerate(frames):
        resource, index = item['resource'], item['frame']
        row = native[(resource, index)]
        assert row['source_key'] == item['source_key']
        assert row['source_png_sha256'] == item['source_png_sha256']
        if resource not in decoded:
            raw = beneath(a.prototype / 'payload', resource).read_bytes()
            assert sha(raw) == prior['original_files'][resource]['sha256'] == item['original_dimg_sha256']
            decoded[resource] = parse(raw)
            loose = beneath(a.client, resource)
            if loose.is_file():
                current = loose.read_bytes()
            elif resource.lower() in archived:
                start, expanded, compressed = archived[resource.lower()]
                current = zlib.decompress(package[start:start+compressed])
                assert len(current) == expanded
            else:
                current = b''
            compatible[resource] = sha(current) == sha(raw)
            originals[resource] = {'sha256': sha(raw), 'category': row['category'],
                                   'path': str(a.prototype / 'payload' / resource),
                                   'target_sha256': sha(current) if current else None}
            if compatible[resource]:
                dest = beneath(payload, resource)
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(raw)
        document = decoded[resource]
        frame = document['frames'][index]
        w, h, mode = frame['width'], frame['height'], frame['mode']
        assert (w, h, mode) == (item['logical_width'], item['logical_height'], item['native_mode'])
        assert document['count'] == item['directions'] * item['frames_per_direction']
        assert document['directions'] == item['directions'] and list(document['canvas']) == item['canvas']
        signed = lambda value: value if value < 0x80000000 else value - 0x100000000
        x, y = signed(frame['x']), signed(frame['y'])
        assert (x, y) == (item['native_x'], item['native_y'])
        returned_images = {}
        for scale, factor in [('2x', 2), ('1.5x', 1.5)]:
            entry = item['outputs'][scale]
            path = beneath(a.returned, entry['path'])
            data = path.read_bytes()
            assert sha(data) == entry['sha256'] and len(data) == entry['bytes']
            with Image.open(path) as image:
                image.load()
                assert image.size == (entry['width'], entry['height'])
                returned_images[scale] = image.convert('RGBA')
        high = returned_images['2x']
        if item['placement'] == 'canvas':
            ow, oh = document['canvas'][2:4]
            assert high.size == (ow*2, oh*2) and x >= 0 and y >= 0 and x+w <= ow and y+h <= oh
            high = high.crop((x*2, y*2, (x+w)*2, (y+h)*2))
        else:
            assert item['placement'] == 'hotspot' and high.size == (w*2, h*2)
            ow, oh = w, h
        assert returned_images['1.5x'].size == ((ow*3+1)//2, (oh*3+1)//2)
        pixels = np.asarray(high).copy()
        if mode == 16:
            assert np.all(pixels[:, :, 3] == 255), 'Opaque BGR source became transparent'
        actual_planes = frame['planes']
        plane = actual_planes['packed'] if mode in (8, 16) else actual_planes['rgb565'] + actual_planes['alpha32']
        key = sha(b'QQTHDS01' + struct.pack('<3I', mode, w, h) + plane)
        assert key == item['source_key']
        pixels[pixels[:, :, 3] == 0, :3] = 0
        blob = b'QTHDPIX1' + struct.pack('<2I', w*2, h*2) + pixels[:, :, [2, 1, 0, 3]].tobytes()
        blob_hash = sha(blob)
        # Functional atlases retain their logical cell grid. Currency additionally
        # stays original until the actual digit/GPU path is accepted independently.
        status = 'candidate' if compatible[resource] else 'keep_current_login_resource'
        if resource.endswith('/numberMoney.img'):
            status = 'keep_original_currency_cells'
        elif resource in KEEP_NATIVE:
            status = 'keep_original_visual_review'
        result = dict(row)
        result.update(return_number=number, processing=item['processing'], hd_png_sha256=item['outputs']['2x']['sha256'],
                      hd_file_sha256=blob_hash, mapped_hd_file_sha256=blob_hash,
                      mapping_status=status, visual_accepted=False, batch=str(a.returned.resolve()),
                      return_1_5x_sha256=item['outputs']['1.5x']['sha256'], native_planes_verified=True,
                      alpha_pixels=int(np.count_nonzero(pixels[:, :, 3] < 255)),
                      review_note=KEEP_NATIVE.get(resource))
        reviewed.append(result)
        if status == 'candidate':
            (pixel_root / (blob_hash + '.bin')).write_bytes(blob)
            groups[key].append(result)
        # Native-scale overview of every frame; large pages also receive a
        # separate image so visual inspection need not rely on tiny thumbnails.
        thumb = high.copy()
        thumb.thumbnail((200, 100), Image.Resampling.LANCZOS)
        cell = Image.new('RGB', (220, 145), '#d9e1e7')
        cell.paste(thumb, ((220-thumb.width)//2, 18), thumb)
        draw = ImageDraw.Draw(cell)
        draw.text((4, 2), f'{number:04} {item["processing"][:20]}', fill='black')
        draw.text((4, 119), resource.split('/')[-1][:27], fill='black')
        draw.text((4, 132), f'frame {index} / {w}x{h} / {status[:15]}', fill='black')
        previews.append(cell)
        if max(w, h) > 400 or item['processing'] == 'moderate_redraw':
            high.save(sheets / f'{number:04}-detail.png')
    selected, conflicts = [], []
    inherited = {r['source_key']: r['mapped_hd_file_sha256'] for r in prior['frames']}
    for key, variants in sorted(groups.items()):
        unique = {v['hd_file_sha256'] for v in variants}
        if len(unique) > 1:
            # Follow the previously reviewed alias selection by source frame,
            # not by an obsolete candidate pixel hash from before dot's return.
            preferred = next((v for v in variants if native[(v['resource'],v['frame'])]['hd_file_sha256'] == inherited[key]), None)
            if preferred is None:
                raise ValueError('Unresolved returned alias conflict: ' + key)
            conflicts.append({'source_key':key, 'selected_resource':preferred['resource'],
                              'selected_frame':preferred['frame'], 'variants':len(variants),
                              'reason':'Retained previously reviewed original alias choice; review returned variants'})
        else:
            preferred = variants[0]
        chosen = preferred['hd_file_sha256']
        selected.append(bytes.fromhex(key) + struct.pack('<4I', preferred['logical_width'],preferred['logical_height'],preferred['logical_width']*2,preferred['logical_height']*2) + bytes.fromhex(chosen))
        for variant in variants:
            variant['mapped_hd_file_sha256'] = chosen
            variant['mapping_status'] = 'mapped_logical_geometry_retained'
    index_data = b'QQTHDIM1' + struct.pack('<I', len(selected)) + b''.join(selected)
    (payload / 'res/qqt-hd/index.bin').write_bytes(index_data)
    for start in range(0, len(previews), 60):
        canvas = Image.new('RGB', (1320, 1450), 'white')
        for i, preview in enumerate(previews[start:start+60]):
            canvas.paste(preview, ((i%6)*220,(i//6)*145))
        canvas.save(sheets / f'sheet-{start//60:02}.jpg', quality=93)
    report = dict(active_frames=len(reviewed), original_resources=sum(compatible.values()),
                  unique_source_keys=len(groups), index_records=len(selected), unresolved_conflict_keys=0,
                  input_frames=len(frames), native_planes_verified=len(reviewed), conflicts=conflicts,
                  processing=dict(Counter(item['processing'] for item in frames)),
                  frames=reviewed, original_files=originals, installed=False,
                  full_visual_acceptance=False, integration_ready=False,
                  returned_manifest_sha256=sha((a.returned/'metadata/manifest.json').read_bytes()),
                  kept_original=[{'resource':r['resource'],'frame':r['frame'],'reason':r['mapping_status']} for r in reviewed if r['mapping_status'].startswith('keep_')])
    (out / 'verification.json').write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf8')
    print(json.dumps({k:report[k] for k in ['active_frames','original_resources','unique_source_keys','index_records','unresolved_conflict_keys']},ensure_ascii=True))


if __name__ == '__main__':
    main()
