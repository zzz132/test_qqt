"""Stage the reviewed retail gold bubble without changing DIMG geometry or timing.

The three PNGs are pinned, as are the original four-frame resource and its
upload keys. Existing atlases are merged locally; unrelated rows survive.
"""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import struct
import tempfile

from PIL import Image


RESOURCE = 'object/bomb/bomb1_stand.img'
NATIVE_SHA256 = 'df6280ed7ad2463d870db7744b8fa08b514b4263a4ba4cc1ee191cdaf7a2339d'
ART = Path(__file__).resolve().parents[1] / 'assets/art/native-gold-bubble'
FRAME_SPECS = (
    (0, 'f1b91c353b0a1411b79fecd4951c648af67fb5d9978d0a220d1ea80b7a6b5acb',
     (38, 37), (3, 18), '7a34eae57fb2385f5d0c8adf9a9e30c947802c18fa5e8f77ce91b4fe3ea67932'),
    (1, '5df77c2f21fd8274456bc5677fc61d804bb3cabeb8f9b5c19fe81c4cfd1b561b',
     (36, 42), (3, 13), 'a7c3d9b2368b9326ebfa7cccbf213b4fa34026e465a29bf0724a8c60c0b7eabc'),
    (3, '2bb7cb80ec49ed587c514126833e042bf471adcccf9d04025f80cee6bbed18af',
     (44, 35), (0, 20), '8eb371c24837883c98944244e90264793ce67af93a6e0bad3703d3212ea9ca00'),
)
SOURCE_KEYS = {bytes.fromhex(row[1]) for row in FRAME_SPECS}
RECORD = struct.Struct('<32s4I32s')
PREFIX = 'runtime/client-patched/res/qqt-hd/'


def sha(data):
    return hashlib.sha256(data).hexdigest()


def encode(table):
    if not 0 <= len(table) <= 65536:
        raise ValueError('HD index exceeds renderer capacity')
    return struct.pack('<8sI', b'QQTHDIM1', len(table)) + b''.join(table[k] for k in sorted(table))


def decode(data):
    if len(data) < 12 or data[:8] != b'QQTHDIM1':
        raise ValueError('Invalid HD index header')
    count, = struct.unpack_from('<I', data, 8)
    if count > 65536 or len(data) != 12 + RECORD.size * count:
        raise ValueError('Invalid HD index record count')
    rows = [data[p:p+80] for p in range(12, len(data), 80)]
    table = {row[:32]: row for row in rows}
    if len(table) != count:
        raise ValueError('Duplicate HD index source key')
    return table


def art_records(master=False, art=ART):
    records, blobs = {}, {}
    for frame, key, logical, _, digest in FRAME_SPECS:
        path = art / ('frame-%d.png' % frame)
        if sha(path.read_bytes()) != digest:
            raise ValueError('Unreviewed gold bubble PNG: ' + path.name)
        with Image.open(path) as source:
            if source.mode != 'RGBA' or source.size != tuple(n*4 for n in logical):
                raise ValueError('Gold bubble PNG must be the approved RGBA 4x extent')
            image = source.copy()
        if master:
            size = tuple((3*n+1)//2 for n in logical)
            image = image.convert('RGBa').resize(size, Image.Resampling.LANCZOS).convert('RGBA')
        data = struct.pack('<8s2I', b'QTHDPIX1', *image.size) + image.tobytes('raw', 'BGRA')
        blob = hashlib.sha256(data).digest()
        key = bytes.fromhex(key)
        records[key] = RECORD.pack(key, *logical, *image.size, blob)
        blobs[blob.hex()+'.bin'] = data
    return records, blobs


def verify_native(client):
    spec = importlib.util.spec_from_file_location('gold_native_reader', Path(__file__).with_name('stage-hd-ui.py'))
    native = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(native)
    data = native.archive_reader(client)(RESOURCE)
    if sha(data) != NATIVE_SHA256:
        raise ValueError('Gold bubble source resource differs from reviewed retail DIMG')
    canvas, frames = native.native_frames(data)
    expected = [FRAME_SPECS[0], FRAME_SPECS[1], FRAME_SPECS[0], FRAME_SPECS[2]]
    if canvas != [0, 13, 44, 42] or len(frames) != 4:
        raise ValueError('Gold bubble canvas/frame count changed')
    for frame, (_, key, size, offset, _) in zip(frames, expected):
        if (frame is None or frame['source_key'] != key or frame['native_mode'] != 3
                or frame['logical_size'] != list(size) or frame['native_offset'] != list(offset)):
            raise ValueError('Gold bubble upload key or native geometry changed')
    return NATIVE_SHA256


def json_bytes(value):
    return (json.dumps(value, ensure_ascii=False, indent=2) + '\n').encode('utf-8')


def plan(client, update_manifest=False):
    client = client.resolve(strict=True)
    root = client.parent.parent
    verify_native(client)
    snapshots, output, indexes = {}, {}, {}

    def read(relative, required=True):
        data = (root / relative).read_bytes() if (root / relative).is_file() else None
        snapshots[relative] = data
        if data is None and required:
            raise ValueError('Missing gold bubble staging dependency: ' + relative)
        return data

    regular, pixels = art_records()
    masters, master_pixels = art_records(master=True)
    # Every present catalog must be a bound generation before updating it.
    base = read(PREFIX+'index.bin')
    old_master = read(PREFIX+'masters/index.bin', False)
    old_stretch = read(PREFIX+'stretch/index.bin', False)
    if old_master is not None:
        if read(PREFIX+'masters/base.sha256') != hashlib.sha256(base).digest():
            raise ValueError('Master atlas is not bound to the current base index')
    if old_stretch is not None:
        if old_master is None or read(PREFIX+'stretch/base.sha256') != hashlib.sha256(old_master).digest():
            raise ValueError('Stretch atlas is not bound to the current master index')
    for group, old, selected in (('', base, regular), ('masters/', old_master, masters),
                                  ('stretch/', old_stretch, regular)):
        if old is None:
            continue
        table = decode(old)
        for key, row in selected.items():
            previous = table.get(key)
            if previous is not None and previous != row:
                raise ValueError('Unreviewed existing gold bubble mapping: ' + key.hex())
            table[key] = row
        name = PREFIX+group+'index.bin'
        output[name] = encode(table)
        indexes[group] = dict(sha256=sha(output[name]), records=len(table))
    if old_master is not None:
        output[PREFIX+'masters/base.sha256'] = hashlib.sha256(output[PREFIX+'index.bin']).digest()
        pixels.update(master_pixels)
    if old_stretch is not None:
        output[PREFIX+'stretch/base.sha256'] = hashlib.sha256(output[PREFIX+'masters/index.bin']).digest()
    for name, data in pixels.items():
        relative = PREFIX+'pixels/'+name
        existing = read(relative, False)
        if existing is not None and existing != data:
            raise ValueError('Gold bubble content-addressed pixel collision: ' + name)
        output[relative] = data
    receipt = dict(schema_version=1, resource=RESOURCE, native_sha256=NATIVE_SHA256,
                   frame_aliases=[0, 1, 0, 3], unique_planes=3, native_geometry_preserved=True,
                   indexes=indexes, gameplay_acceptance=False)
    for name in ('dot-hd-assets.json', 'client-clear-scale.json'):
        relative = 'runtime/patches/'+name
        raw = read(relative, False)
        if raw is None:
            continue
        evidence = json.loads(raw.decode('utf-8-sig'))
        if old_stretch is not None:
            evidence['stretch_high_resolution'] = {
                'base_master_sha256': indexes['masters/']['sha256'],
                'index_sha256': indexes['stretch/']['sha256'],
                'index_records': indexes['stretch/']['records'],
            }
        evidence['native_gold_bubble_hd'] = receipt
        # dot-hd's index_sha256 remains the reviewed UI-only evidence.
        output[relative] = json_bytes(evidence)
    if update_manifest:
        raw = read('release-manifest.json')
        manifest = json.loads(raw.decode('utf-8-sig'))
        rows = manifest['files']
        by_name = {row['path']: row for row in rows}
        if len(by_name) != len(rows):
            raise ValueError('Duplicate release-manifest path')
        for relative, data in output.items():
            row = dict(path=relative, size=len(data), sha256=sha(data))
            if relative in by_name:
                by_name[relative].update(row)
            else:
                rows.append(row)
        manifest['native_gold_bubble_hd'] = receipt
        output['release-manifest.json'] = json_bytes(manifest)
    return root, snapshots, output, receipt


def atomic_write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(prefix='.gold-hd-', dir=path.parent, delete=False) as stream:
        temp = Path(stream.name)
        stream.write(data)
        stream.flush()
        os.fsync(stream.fileno())
    try:
        os.replace(temp, path)
    finally:
        temp.unlink(missing_ok=True)


def assert_snapshot(root, snapshots):
    for relative, old in snapshots.items():
        path = root / relative
        actual = path.read_bytes() if path.is_file() else None
        if actual != old:
            raise ValueError('Concurrent resource change: ' + relative)


def install(client, backup, update_manifest=False):
    root = client.resolve(strict=True).parent.parent
    backup = backup.resolve()
    if backup.exists() or backup.is_relative_to(root):
        raise ValueError('Choose a fresh backup directory outside the release')
    lock = root / '.native-gold-bubble-hd.lock'
    with lock.open('x') as guard:
        guard.close()
        try:
            root, before, files, receipt = plan(client, update_manifest)
            changed = {}
            for name, data in files.items():
                if name not in before:
                    before[name] = (root/name).read_bytes() if (root/name).is_file() else None
                if before[name] != data:
                    changed[name] = data
            backup.mkdir(parents=True)
            for name in changed:
                if before[name] is not None:
                    atomic_write(backup/name, before[name])
            atomic_write(backup/'transaction.json', json_bytes({
                'root': str(root), 'files': {name: {'before_sha256': sha(before[name]) if before[name] is not None else None,
                                                   'after_sha256': sha(data)} for name, data in changed.items()}}))
            assert_snapshot(root, before)
            verify_native(client)
            written = []
            try:
                # Plan order publishes planes before indexes and the manifest last.
                ordered = sorted(changed, key=lambda n: (0 if '/pixels/' in n else
                                 3 if n == 'release-manifest.json' else 2 if '/patches/' in n else 1, n))
                for name in ordered:
                    path = root/name
                    old = path.read_bytes() if path.is_file() else None
                    if old != before[name]:
                        raise ValueError('Concurrent write before install: ' + name)
                    atomic_write(path, changed[name])
                    written.append(name)
                for name, data in files.items():
                    if (root/name).read_bytes() != data:
                        raise ValueError('Post-install checksum differs: ' + name)
                verify_native(client)
            except BaseException:
                for name in reversed(written):
                    path = root/name
                    if path.read_bytes() != changed[name]:
                        raise ValueError('Concurrent write blocks rollback: ' + name)
                    if before[name] is None:
                        path.unlink()
                    else:
                        atomic_write(path, before[name])
                raise
            return dict(receipt, changed_files=len(changed), backup=str(backup),
                        files={name: sha(data) for name, data in changed.items()})
        finally:
            lock.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, help='Fresh candidate directory, laid out as a release root')
    parser.add_argument('--backup', type=Path, help='Fresh backup outside the release; required for installation')
    parser.add_argument('--update-release-manifest', action='store_true')
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    if args.output and (args.backup or args.check):
        parser.error('--output cannot be combined with --backup or --check')
    if args.output or args.check:
        root, before, files, receipt = plan(args.client_root, args.update_release_manifest)
        if args.check:
            if any(not (root/name).is_file() or (root/name).read_bytes() != data for name, data in files.items()):
                raise ValueError('Gold bubble installation differs from approved plan')
        else:
            output = args.output.resolve()
            if output.exists() or output.is_relative_to(root) or root.is_relative_to(output):
                raise ValueError('Choose a new candidate directory outside the release')
            assert_snapshot(root, before)
            for name, data in files.items():
                atomic_write(output/name, data)
        receipt['files'] = {name: sha(data) for name, data in files.items()}
    else:
        if args.backup is None:
            parser.error('Installation requires --backup')
        receipt = install(args.client_root, args.backup, args.update_release_manifest)
    if args.report:
        atomic_write(args.report, json_bytes(receipt))
    print(json.dumps(receipt, ensure_ascii=False))


if __name__ == '__main__':
    main()
