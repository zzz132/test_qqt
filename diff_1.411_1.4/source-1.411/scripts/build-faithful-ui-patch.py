"""Replace existing loose UI pixels while preserving every installed DIMG header.

Does not create larger sprites or alter logical/crop/hotspot geometry. Login,
cursor, missing overrides, and incompatible frames are retained untouched.
"""
from __future__ import annotations
import argparse
import collections
import csv
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import struct
from PIL import Image


def sha(data):
    return hashlib.sha256(data).hexdigest()


def frames(data):
    if data[:8] != b'QQF\x1aDIMG' or len(data) < 40:
        raise ValueError('Unsupported image header')
    fields = struct.unpack_from('<8I', data, 8)
    if fields[1] != 24 or not 1 <= fields[2] <= 80 or not fields[3] or fields[2] % fields[3]:
        raise ValueError('Unsupported frame count')
    result, pos = [], 40
    for i in range(fields[2]):
        header = data[pos:pos+28]
        marker, x, y, mode, w, h, stride = struct.unpack('<7I', header)
        if marker or mode not in (3, 8, 16) or not (0 < w <= 2048 and 0 < h <= 2048) or stride != w * (4 if mode == 8 else 3 if mode == 16 else 2):
            raise ValueError(f'Unsupported frame {i}')
        pos += 28 + w*h*(4 if mode == 8 else 3)
        result.append((header, x, y, mode, w, h))
    if pos != len(data):
        raise ValueError('Image length mismatch')
    return fields, result


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--candidate', type=Path, required=True)
    p.add_argument('--source-inventory', type=Path, required=True)
    p.add_argument('--client-root', type=Path, required=True)
    p.add_argument('--out', type=Path, required=True)
    p.add_argument('--allow-subset', action='store_true', help='Skip whole resource groups absent from a reviewed smaller candidate batch')
    args = p.parse_args()
    client, candidate, out = args.client_root.resolve(), args.candidate.resolve(), args.out.resolve()
    if out.exists():
        raise ValueError('Use a new output directory')
    if client in out.parents or out in client.parents or client == out:
        raise ValueError('Staging must be separate from the installed client')
    spec = importlib.util.spec_from_file_location('encoder', Path(__file__).with_name('build-hd-ui-overrides.py'))
    encoder = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(encoder)
    with (candidate/'inventory.csv').open(encoding='utf-8-sig', newline='') as f:
        outputs = {(r['category'], r['path']): r for r in csv.DictReader(f)}
    with args.source_inventory.open(encoding='utf-8-sig', newline='') as f:
        source = list(csv.DictReader(f))
    groups = collections.defaultdict(list)
    for row in source:
        groups[row['原资源']].append(row)
    files, skipped, checks = [], [], []
    for path, rows in sorted(groups.items()):
        installed = (client/path).resolve()
        if client not in installed.parents or not path.startswith('object/ui/'):
            raise ValueError(f'Invalid resource path: {path}')
        reason = None
        if '/login/' in path or '/cursor/' in path:
            reason = 'preserve_current_login_and_cursor'
        elif not installed.is_file():
            reason = 'no_existing_loose_override'
        if any(r['类别'] == '当前覆盖逐帧PNG' for r in rows):
            rows = [r for r in rows if r['类别'] == '当前覆盖逐帧PNG']
        rows.sort(key=lambda r: int(r['帧序']))
        if any(r['放置'] != 'canvas' for r in rows):
            reason = 'preserve_hotspot_geometry'
        available = [(r['类别'], r['原路径']) in outputs for r in rows]
        if not reason and not all(available):
            if not args.allow_subset or any(available):
                raise ValueError(f'Candidate is missing frames: {path}')
            reason = 'not_in_candidate_batch'
        if reason:
            skipped.append({'path': path, 'reason': reason})
            continue
        previous = installed.read_bytes()
        try:
            fields, frame_data = frames(previous)
        except ValueError as error:
            skipped.append({'path': path, 'reason': str(error)})
            continue
        if len(rows) != len(frame_data) or [int(r['帧序']) for r in rows] != list(range(len(rows))):
            skipped.append({'path': path, 'reason': 'frame_count_or_order_mismatch'})
            continue
        if (fields[2], fields[3]) != (int(rows[0]['帧数']), int(rows[0]['方向数'])):
            skipped.append({'path': path, 'reason': 'animation_or_direction_mismatch'})
            continue
        # Candidate 1.5x must already match the live override's canvas size.
        # Do not alter dimensions to make a candidate fit.
        if (fields[6], fields[7]) != (int(rows[0]['宽_1_5x']), int(rows[0]['高_1_5x'])):
            skipped.append({'path': path, 'reason': 'canvas_size_mismatch'})
            continue
        data = bytearray(previous[:40])
        for row, (header, x, y, mode, w, h) in zip(rows, frame_data):
            original_w, original_h = int(row['画布原宽']), int(row['画布原高'])
            left = round(int(row['原x']) * fields[6] / original_w)
            top = round(int(row['原y']) * fields[7] / original_h)
            right = round((int(row['原x']) + int(row['帧数据宽'])) * fields[6] / original_w)
            bottom = round((int(row['原y']) + int(row['帧数据高'])) * fields[7] / original_h)
            if (x, y, w, h) != (left, top, right-left, bottom-top):
                raise ValueError(f'Installed frame geometry differs from the original mapping: {path}')
            png = candidate/'HD_1_5x'/row['类别']/row['原路径']
            record = outputs[(row['类别'], row['原路径'])]
            if sha(png.read_bytes()) != record['output15_sha256']:
                raise ValueError(f'Candidate PNG changed: {png}')
            with Image.open(png) as opened:
                if opened.mode != 'RGBA' or opened.size != (fields[6], fields[7]):
                    raise ValueError(f'Candidate dimensions changed: {png}')
                data += header
                data += encoder.encode_pixels(opened.crop((x,y,x+w,y+h)), mode)
        encoder.validate_resource(bytes(data), len(rows))
        new_fields, new_frames = frames(bytes(data))
        if new_fields != fields or [f[0] for f in new_frames] != [f[0] for f in frame_data]:
            raise ValueError(f'Image geometry changed: {path}')
        target = out/'payload'/path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
        files.append({'path': path, 'sha256': sha(data), 'previous_sha256': sha(previous)})
        checks.append({'path': path, 'frames': len(rows), 'canvas': [fields[6],fields[7]], 'all_headers_preserved': True})
    if not files:
        raise ValueError('No compatible existing overrides')
    manifest = {'schema_version': 1, 'source_revision': 'waifu2x faithful UI candidate 20260928; installed DIMG headers preserved', 'anchor': {'client_exe_sha256': sha((client/'Client.exe').read_bytes()), 'qqtsection_sha256': sha((client/'QQTSection.dll').read_bytes())}, 'files': files}
    (out/'manifest.json').write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding='utf-8')
    (out/'compatibility.json').write_text(json.dumps({'resources': len(files), 'frames': sum(x['frames'] for x in checks), 'checks': checks, 'skipped': skipped, 'runtime_visual_qa': False}, ensure_ascii=False, indent=2), encoding='utf-8')
    shutil.copy2(Path(__file__).with_name('install-incremental-client-patch.ps1'), out/'install.ps1')
    print(json.dumps({'resources': len(files), 'frames': sum(x['frames'] for x in checks), 'skipped': len(skipped), 'headers_preserved': True}))


if __name__ == '__main__':
    main()
