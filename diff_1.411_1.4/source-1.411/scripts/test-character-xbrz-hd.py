"""Audit a full xBRZ character batch and exercise real source planes in GFX.

This is a read-only asset check plus an isolated hidden-window rendering probe.
It does not install files or claim live Client.exe gameplay acceptance.
"""
import argparse
from collections import Counter, defaultdict
import gzip
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess


def digest(data):
    return hashlib.sha256(data).hexdigest()


def file_digest(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def write(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def index(path):
    raw = path.read_bytes()
    assert raw[:8] == b'QQTHDIM1'
    count, = struct.unpack_from('<I', raw, 8)
    assert len(raw) == 12 + count * 80 and count <= 65536
    rows = [raw[p:p + 80] for p in range(12, len(raw), 80)]
    result = {row[:32].hex(): row for row in rows}
    assert len(result) == count
    return result


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--staging', required=True, type=Path)
    p.add_argument('--frames', required=True, type=Path)
    p.add_argument('--client', required=True, type=Path)
    p.add_argument('--capture-proxy', required=True, type=Path)
    p.add_argument('--compiler', required=True, type=Path)
    p.add_argument('--output', required=True, type=Path)
    a = p.parse_args()
    repo = Path(__file__).resolve().parents[1]
    out = a.output.resolve()
    assert not out.exists()
    for source in (a.client.resolve(), a.staging.resolve()):
        assert source != out and source not in out.parents and out not in source.parents
    out.mkdir(parents=True)
    spec = importlib.util.spec_from_file_location('character_batch', repo / 'scripts/build-character-xbrz-hd.py')
    builder = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(builder)
    fs = builder.ObjectArchive(a.client)
    manifest = json.loads((a.staging / 'manifest.json').read_text('utf-8'))
    frame_manifest = json.loads(gzip.decompress(a.frames.read_bytes()))
    frames = frame_manifest['frames']
    resources = {r['resource']: r for r in frame_manifest['resources']}
    assert set(resources) == set(builder.enumerate_effective(fs))
    assert fs.index_sha256 == manifest['client']['object_idx_sha256']
    assert fs.package_sha256 == manifest['client']['object_pkg_sha256']
    by_resource, aliases = defaultdict(list), defaultdict(list)
    for row in frames:
        by_resource[row['resource']].append(row)
        if row['status'] == 'upload':
            aliases[row['source_key']].append(row)
    old = index(a.client / 'res/qqt-hd/index.bin')
    batch = index(a.staging / 'payload/res/qqt-hd/index.bin')
    merged = index(a.staging / 'merged-4x-priority/res/qqt-hd/index.bin')
    assert set(batch) == set(aliases)
    expected = dict(old)
    expected.update(batch)
    assert merged == expected
    conflicts = {k for k in set(old) & set(batch) if old[k] != batch[k]}
    assert len(conflicts) == manifest['merge']['conflict_count']
    preserved = set(old) - set(batch)
    assert all(merged[k] == old[k] for k in preserved)
    # Check every original file and every frame identity against the retained table.
    checked_frames = Counter()
    for resource, record in resources.items():
        raw, source_kind, _ = fs.read(resource)
        assert digest(raw) == record['source_sha256'] and len(raw) == record['bytes']
        parsed = builder.parse_dimg(raw)
        assert (parsed['count'], parsed['directions'], parsed['canvas']) == (
            record['count'], record['directions'], record['canvas'])
        rows = by_resource[resource]
        assert len(rows) == parsed['count']
        for frame, row in zip(parsed['frames'], rows):
            assert (frame['index'], frame['x'], frame['y'], frame['width'], frame['height'],
                    frame['mode'], frame['file_stride']) == (
                row['frame'], row['x'], row['y'], row['width'], row['height'], row['mode'], row['file_stride'])
            checked_frames[row['status']] += 1
            if row['status'] == 'upload':
                key = builder.source_key(frame)
                assert key == row['source_key']
                entry = batch[key]
                assert struct.unpack_from('<4I', entry, 32) == (
                    frame['width'], frame['height'], frame['width'] * 4, frame['height'] * 4)
                assert entry[48:].hex() == row['hd_blob_sha256']
    print('All original resources and frame identities verified.', flush=True)
    blob_dir = a.staging / 'payload/res/qqt-hd/pixels'
    checked_blobs = set()
    blob_bytes = 0
    for key, entry in batch.items():
        name = entry[48:].hex()
        if name in checked_blobs:
            continue
        raw = (blob_dir / (name + '.bin')).read_bytes()
        lw, lh, w, h = struct.unpack_from('<4I', entry, 32)
        assert raw[:8] == b'QTHDPIX1' and struct.unpack_from('<2I', raw, 8) == (w, h)
        assert len(raw) == 16 + w * h * 4 and digest(raw) == name
        assert (w, h) == (lw * 4, lh * 4)
        checked_blobs.add(name)
        blob_bytes += len(raw)
    # Source-key matching is global. Check other object groups for shared target
    # keys before replacing the 623 old 2x pet mappings.
    extra_names = {name for name in fs.entries if name.endswith('.img')}
    extra_names.update(builder.normalize_resource(p.relative_to(a.client).as_posix())
                       for p in (a.client / 'object').rglob('*.img'))
    extra_aliases, unparsed = [], []
    for name in sorted(extra_names - set(resources)):
        try:
            raw, _, _ = fs.read(name)
            parsed = builder.parse_dimg(raw)
        except (ValueError, KeyError) as error:
            unparsed.append(dict(resource=name, error=str(error)))
            continue
        for frame in parsed['frames']:
            if frame['kind'] == 'image' and builder.source_key(frame) in conflicts:
                extra_aliases.append(dict(resource=name, frame=frame['index'],
                                          source_key=builder.source_key(frame)))
    assert not extra_aliases, 'A conflicting key also occurs outside target groups; review required'
    audit = dict(resources=len(resources), frames=dict(checked_frames),
                 source_planes=len(batch), unique_blobs=len(checked_blobs), blob_bytes=blob_bytes,
                 old_index_records=len(old), merged_index_records=len(merged),
                 replaced_target_records=len(conflicts), preserved_other_records=len(preserved),
                 conflicting_alias_groups=dict(Counter(r['resource'].split('/')[1]
                     for key in conflicts for r in aliases[key])),
                 outside_group_conflict_aliases=extra_aliases,
                 outside_group_unparsed=unparsed,
                 merged_index_sha256=file_digest(a.staging / 'merged-4x-priority/res/qqt-hd/index.bin'),
                 frame_manifest_sha256=file_digest(a.frames),
                 full_source_and_blob_check=True, installed=False,
                 limitations=['Reuses the reviewed DIMG parser; native decoder anomaly checks are separate.',
                              'Cross-group alias scan covers object resources, not every UI/map package.',
                              'No exhaustive visual or live-game acceptance.'])
    write(out / 'FULL-AUDIT.json', audit)
    print(json.dumps({k: v for k, v in audit.items() if k not in ('outside_group_unparsed', 'limitations')}), flush=True)
    # Each appearance group, native pixel mode, all directions of the pilot
    # monsters and layered player inputs, largest geometry, and prior 2x conflicts.
    selected = set()
    def take(rows):
        if rows:
            selected.add(rows[0]['source_key'])
    uploads = [r for r in frames if r['status'] == 'upload']
    for group in builder.GROUPS:
        take([r for r in uploads if r['resource'].split('/')[1] == group])
    for mode in sorted({r['mode'] for r in uploads}):
        take([r for r in uploads if r['mode'] == mode])
    for name in ('cloth18502_stand.img', 'cloth18503_stand.img', 'cloth18605_walk.img',
                 'cloth18606_walk.img', 'pet107_stand.img', 'pet108_stand.img'):
        for direction in range(4):
            take([r for r in uploads if r['resource'].endswith('/' + name) and r['direction'] == direction])
    selected.update(k for k, _ in sorted(batch.items(), key=lambda kv:
        struct.unpack_from('<I', kv[1], 32)[0] * struct.unpack_from('<I', kv[1], 36)[0], reverse=True)[:4])
    selected.update(sorted(conflicts)[:4])
    gfx = out / 'native'
    gfx.mkdir()
    for relative in ('GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp'):
        target = gfx / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(a.client / relative, target)
    shutil.copy2(a.capture_proxy, gfx / 'd3d8.dll')
    (gfx / 'config').mkdir()
    shutil.copy2(repo / 'assets/client-config/GFX.ini', gfx / 'config/GFX.ini')
    (gfx / 'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n', encoding='ascii')
    target_hd = gfx / 'res/qqt-hd'
    (target_hd / 'pixels').mkdir(parents=True)
    shutil.copy2(a.staging / 'merged-4x-priority/res/qqt-hd/index.bin', target_hd / 'index.bin')
    rows = []
    with (gfx / 'jobs.bin').open('wb') as jobs:
        jobs.write(b'QQTHDG02' + struct.pack('<I', len(selected)))
        for number, key in enumerate(sorted(selected)):
            row = aliases[key][0]
            parsed = builder.parse_dimg(fs.read(row['resource'])[0])
            frame = parsed['frames'][row['frame']]
            ow, oh, mode = frame['width'], frame['height'], frame['mode']
            name = batch[key][48:].hex()
            target = target_hd / 'pixels' / (name + '.bin')
            if not target.exists():
                os.link(blob_dir / target.name, target)
            vertices = [[-392, 292-oh, 1, 0, oh+.5], [-392, 292, 1, 0, 0],
                        [-392+ow, 292, 1, ow+.5, 0], [-392+ow, 292-oh, 1, ow+.5, oh+.5]]
            jobs.write(struct.pack('<6I', ow, oh, mode, 0, 0xffffffff, 0))
            jobs.write(struct.pack('<20f', *(v for vertex in vertices for v in vertex)))
            jobs.write(builder.frame_plane_bytes(frame))
            rows.append(dict(number=number, source_key=key, resource=row['resource'], mode=mode,
                             original_width=ow, original_height=oh, width=ow*4, height=oh*4,
                             hd_file_sha256=name,
                             aliases=[dict(resource=r['resource'], frame=r['frame']) for r in aliases[key]]))
    write(gfx / 'inputs.json', rows)
    write(gfx / 'provenance.json', dict(full_audit_sha256=file_digest(out / 'FULL-AUDIT.json'),
          capture_proxy_sha256=file_digest(a.capture_proxy),
          header_sha256=file_digest(repo / 'native/qqt-scale/hd_image_adapter.h'),
          production_factory_wiring=True, installed=False))
    flags = subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS
    subprocess.run([str(a.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
                    '-I', str(repo / 'native/qqt-scale'), str(repo / 'native/qqt-scale/gfx_hd_sidecar_test.cpp'),
                    '-luser32', '-lole32', '-luuid', '-lbcrypt', '-o', str(gfx / 'probe.exe')],
                   check=True, creationflags=flags)
    with (gfx / 'engine.log').open('w', encoding='utf-8') as log:
        subprocess.run([str(gfx / 'probe.exe'), '--runtime'], cwd=gfx, stdout=log,
                       stderr=subprocess.STDOUT, timeout=120, check=True, creationflags=flags)
    subprocess.run([os.sys.executable, '-X', 'utf8', str(repo / 'scripts/verify-logical-hd-sidecars.py'),
                    str(gfx)], check=True, creationflags=flags)


if __name__ == '__main__':
    main()
