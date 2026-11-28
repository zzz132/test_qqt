"""Stage original DIMG geometry and separately keyed HD pixel planes.

Never installs assets. All input hashes and native source planes are checked.
Conflicting HD interpretations of an identical upload are excluded and reported.
Requires Pillow, numpy, and the independent DIMG parser's dependencies.
"""
import argparse
import csv
import hashlib
import importlib.util
import json
import shutil
import struct
from collections import defaultdict
from pathlib import Path

import numpy as np
from PIL import Image


def digest(data):
    return hashlib.sha256(data).hexdigest()


def child(root, relative):
    path = (root / relative).resolve()
    if root.resolve() not in path.parents:
        raise ValueError(f'Path outside input root: {relative}')
    return path


def csv_rows(path):
    with path.open(encoding='utf-8-sig', newline='') as stream:
        return list(csv.DictReader(stream))


def signed(value):
    return value if value < 0x80000000 else value - 0x100000000


def encoded_planes(rgba, mode):
    if mode == 8:
        return {'packed': rgba[:, :, [2, 1, 0, 3]].tobytes()}
    if mode == 16:
        if not np.all(rgba[:, :, 3] == 255):
            raise ValueError('BGR24 source must be opaque')
        return {'packed': rgba[:, :, [2, 1, 0]].tobytes()}
    if mode != 3:
        raise ValueError(f'Unsupported source mode: {mode}')
    pixels = rgba.astype(np.uint16)
    rgb = ((pixels[:, :, 0] >> 3) << 11) | ((pixels[:, :, 1] >> 2) << 5) | (pixels[:, :, 2] >> 3)
    return {'rgb565': rgb.astype('<u2').tobytes(),
            'alpha32': ((pixels[:, :, 3] * 32 + 127) // 255).astype(np.uint8).tobytes()}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--source-root', type=Path, required=True)
    p.add_argument('--batch', type=Path, action='append', required=True)
    p.add_argument('--resolutions', type=Path, help='Reviewed per-source-key HD hash selections; original variants remain preserved')
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args()
    resolutions = json.loads(a.resolutions.read_text(encoding='utf-8')) if a.resolutions else {}
    output = a.output.resolve()
    if output.exists():
        raise ValueError('Preserve previous outputs; choose a new directory')
    inputs = [a.source_root.resolve(), *(b.resolve() for b in a.batch)]
    if any(root == output or root in output.parents or output in root.parents for root in inputs):
        raise ValueError('Output and source trees must be separate')
    spec = importlib.util.spec_from_file_location('native_dimg', Path(__file__).with_name('test-client-dimg-loader.py'))
    parser = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(parser)
    records = []
    seen = set()
    for batch in a.batch:
        provenance = {}
        for row in csv_rows(batch / 'inventory.csv'):
            identity = row['category'], row['path']
            if identity in provenance:
                raise ValueError('Duplicate batch provenance')
            provenance[identity] = row
        source_rows = csv_rows(batch / 'source-inventory.csv')
        for row in source_rows:
            identity = row['类别'], row['原路径']
            if identity in seen:
                raise ValueError('Duplicate source identity across batches')
            seen.add(identity)
            if identity not in provenance:
                raise ValueError('Source frame missing provenance')
            records.append((batch, row, provenance[identity]))
        if set(provenance) != {(r['类别'], r['原路径']) for r in source_rows}:
            raise ValueError('Provenance and source inventories differ')
    resource_categories = defaultdict(set)
    for _, row, _ in records:
        resource_categories[row['原资源']].add(row['类别'])
    active = {resource: ('当前覆盖逐帧PNG' if '当前覆盖逐帧PNG' in categories else '原版逐帧PNG')
              for resource, categories in resource_categories.items()}
    selected = [(b, r, v) for b, r, v in records if r['类别'] == active[r['原资源']]]
    decoded = {}
    source_files = {}
    rows = []
    groups = defaultdict(list)
    output.mkdir(parents=True)
    pixel_root = output / 'payload/res/qqt-hd/pixels'
    pixel_root.mkdir(parents=True)
    for batch, row, provenance in selected:
        category, resource = row['类别'], row['原资源']
        if category not in ('原版逐帧PNG', '当前覆盖逐帧PNG'):
            raise ValueError('Unknown source category')
        if not resource.startswith('object/ui/') or not resource.endswith('.img'):
            raise ValueError('Only UI DIMG assets belong in this staging payload')
        if resource not in decoded:
            folder = '原始IMG' if category == '原版逐帧PNG' else '当前覆盖IMG'
            original = child(a.source_root, Path(folder) / resource)
            raw = original.read_bytes()
            decoded[resource] = parser.parse_direct(raw)
            source_files[resource] = dict(path=str(original), sha256=digest(raw), category=category)
            destination = child(output / 'payload', resource)
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(original, destination)
        document = decoded[resource]
        frame_index = int(row['帧序'])
        frame = document['frames'][frame_index]
        w, h, mode = frame['width'], frame['height'], frame['mode']
        if [w, h] != [int(row['帧数据宽']), int(row['帧数据高'])]:
            raise ValueError('Frame metadata disagrees with native file')
        if document['count'] != int(row['帧数']) * int(row['方向数']) or document['directions'] != int(row['方向数']):
            raise ValueError('Frame count or direction mismatch')
        source = child(batch / 'source', Path(category) / row['原路径'])
        hd = child(batch / 'HD_2x', Path(category) / row['原路径'])
        if digest(source.read_bytes()) != provenance['source_sha256'] or digest(hd.read_bytes()) != provenance['output2_sha256']:
            raise ValueError('Candidate bytes differ from batch provenance')
        with Image.open(source) as image:
            original_rgba = np.asarray(image.convert('RGBA'))
        with Image.open(hd) as image:
            hd_rgba = np.asarray(image.convert('RGBA')).copy()
        oh, ow = original_rgba.shape[:2]
        if (ow, oh) != (int(provenance['original_width']), int(provenance['original_height'])) or hd_rgba.shape != (oh * 2, ow * 2, 4):
            raise ValueError('Candidate is not an exact 2x source extent')
        if (signed(frame['x']), signed(frame['y'])) != (int(row['原x']), int(row['原y'])):
            raise ValueError('Frame offset metadata disagrees with native file')
        if row['放置'] == 'canvas':
            if (ow, oh) != tuple(document['canvas'][2:4]):
                raise ValueError('PNG canvas differs from original DIMG canvas')
            x, y = signed(frame['x']), signed(frame['y'])
            if (x, y) != (int(row['原x']), int(row['原y'])) or x < 0 or y < 0 or x + w > ow or y + h > oh:
                raise ValueError('Canvas source cannot contain full native frame')
            original_rgba = original_rgba[y:y+h, x:x+w]
            hd_rgba = hd_rgba[y*2:(y+h)*2, x*2:(x+w)*2].copy()
        elif row['放置'] != 'hotspot':
            raise ValueError('Unknown PNG placement')
        if original_rgba.shape != (h, w, 4) or hd_rgba.shape != (h*2, w*2, 4):
            raise ValueError('Cropped source does not cover native pixels')
        planes = encoded_planes(original_rgba, mode)
        if planes != frame['planes']:
            raise ValueError(f'Source PNG differs from original native planes: {resource}/{frame_index}')
        if mode == 16 and not np.all(hd_rgba[:, :, 3] == 255):
            raise ValueError('Opaque original was changed to transparent HD pixels')
        plane_bytes = planes['packed'] if mode in (8, 16) else planes['rgb565'] + planes['alpha32']
        key = digest(b'QQTHDS01' + struct.pack('<3I', mode, w, h) + plane_bytes)
        # Transparent RGB is invisible; canonicalize only the separate upload
        # blob, retaining the original PNGs and all candidate files unchanged.
        zero_alpha = hd_rgba[:, :, 3] == 0
        hidden_changed = int(np.count_nonzero(np.any(hd_rgba[zero_alpha, :3] != 0, axis=1)))
        hd_rgba[zero_alpha, :3] = 0
        physical_w, physical_h = w*2, h*2
        blob = b'QTHDPIX1' + struct.pack('<2I', physical_w, physical_h) + hd_rgba[:, :, [2, 1, 0, 3]].tobytes()
        if len(blob) > 64*1024*1024 or max(physical_w, physical_h) > 8192:
            raise ValueError('Candidate exceeds adapter bounds')
        blob_hash = digest(blob)
        target = pixel_root / (blob_hash + '.bin')
        if target.exists():
            if target.read_bytes() != blob:
                raise ValueError('Content hash collision')
        else:
            target.write_bytes(blob)
        result = dict(category=category, resource=resource, path=row['原路径'], frame=frame_index,
                      source_key=key, hd_file_sha256=blob_hash, logical_width=w, logical_height=h,
                      physical_width=physical_w, physical_height=physical_h, mode=mode,
                      native_x=signed(frame['x']), native_y=signed(frame['y']), canvas=document['canvas'],
                      placement=row['放置'], source_png_sha256=provenance['source_sha256'],
                      hd_png_sha256=provenance['output2_sha256'], batch=str(batch.resolve()),
                      method=provenance['method'], transparent_rgb_normalized_pixels=hidden_changed,
                      native_planes_verified=True, visual_accepted=False)
        rows.append(result)
        groups[key].append(result)
    for resource, document in decoded.items():
        indexes = [r['frame'] for r in rows if r['resource'] == resource]
        if sorted(indexes) != list(range(document['count'])):
            raise ValueError('Native resource has missing or duplicate frame records')
    conflicts = []
    index_records = []
    used_resolutions = set()
    for key, variants in sorted(groups.items()):
        hashes = {r['hd_file_sha256'] for r in variants}
        if len(hashes) != 1:
            selection = resolutions.get(key)
            if selection:
                if selection.get('hd_file_sha256') not in hashes or not selection.get('review_reason') or not selection.get('review_artifact_sha256'):
                    raise ValueError('Resolution must select a reviewed existing variant with evidence')
                used_resolutions.add(key)
                first = next(v for v in variants if v['hd_file_sha256'] == selection['hd_file_sha256'])
                conflicts.append(dict(source_key=key, resolved=True, selection=selection, variants=variants))
            else:
                conflicts.append(dict(source_key=key, resolved=False, variants=variants))
                for row in variants:
                    row['mapping_status'] = 'conflict_excluded_keep_original'
                continue
        else:
            first = variants[0]
        index_records.append(bytes.fromhex(key) + struct.pack('<4I', first['logical_width'], first['logical_height'],
                                                             first['physical_width'], first['physical_height']) + bytes.fromhex(first['hd_file_sha256']))
        for row in variants:
            row['mapping_status'] = 'staged_not_installed'
            row['mapped_hd_file_sha256'] = first['hd_file_sha256']
    if set(resolutions) != used_resolutions:
        raise ValueError('Resolution file contains unused keys')
    if not 1 <= len(index_records) <= 20000:
        raise ValueError('Index record count outside adapter limits')
    (output / 'payload/res/qqt-hd/index.bin').write_bytes(b'QQTHDIM1' + struct.pack('<I', len(index_records)) + b''.join(index_records))
    report = dict(input_frames=len(records), active_frames=len(rows), shadowed_frames=len(records)-len(rows),
                  original_resources=len(decoded), unique_source_keys=len(groups), index_records=len(index_records),
                  conflict_keys=len(conflicts), resolved_conflict_keys=sum(c['resolved'] for c in conflicts),
                  unresolved_conflict_keys=sum(not c['resolved'] for c in conflicts),
                  conflict_frames=sum(len(c['variants']) for c in conflicts),
                  native_planes_verified=len(rows), installed=False, full_visual_acceptance=False,
                  integration_ready=False, conflicts=conflicts, frames=rows, original_files=source_files,
                  limitations=['Staging only; no player installation.', 'Unresolved conflicting keys excluded; resolved variants require explicit review selection.',
                               'No real Client.exe page, hit-area, animation or reset verification.',
                               'Candidate enhancement is not full visual acceptance or faithful redraw proof.',
                               'Extra TGA checkbox is outside these DIMG batches.'])
    (output / 'verification.json').write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
    (output / 'README.md').write_text('# Logical HD staging — not installed\n\nOriginal DIMG bytes preserve canvas, offsets, directions and frame geometry. '
                                    'HD planes reside separately under res/qqt-hd. Source-key conflicts require explicit recorded review selections or are excluded. '
                                    'This payload needs the uninstalled HD adapter and further integration verification.\n', encoding='utf-8')
    paths = sorted(p for p in output.rglob('*') if p.is_file())
    (output / 'checksums.sha256').write_text(''.join(f'{digest(p.read_bytes())}  {p.relative_to(output).as_posix()}\n' for p in paths), encoding='utf-8')
    print(json.dumps({k: report[k] for k in ('input_frames', 'active_frames', 'shadowed_frames', 'original_resources',
                                             'unique_source_keys', 'index_records', 'conflict_keys', 'resolved_conflict_keys',
                                             'unresolved_conflict_keys', 'conflict_frames', 'installed')}, ensure_ascii=False))


if __name__ == '__main__':
    main()
