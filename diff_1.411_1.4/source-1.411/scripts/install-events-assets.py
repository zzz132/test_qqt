"""Validate and stage the native events skin without replacing other HD artwork.

The release builders call this only for a staged client or incremental payload.
An optional installed client is an input for its index/configuration, never an
output. No game process, server or account store is opened by this module.
"""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
from pathlib import Path, PurePosixPath
import re
import struct
import tempfile

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT / 'assets/events-ui'
INDEX = 'res/qqt-hd/index.bin'
RECEIPT = 'config/events-ui-assets.json'
MAX_INDEX_RECORDS = 20000


def sha(data):
    return hashlib.sha256(data).hexdigest()


def beneath(root, relative):
    parts = PurePosixPath(relative)
    if not relative or '\\' in relative or ':' in relative or parts.is_absolute() or any(p in ('.', '..') for p in parts.parts):
        raise ValueError('Invalid event resource path: ' + relative)
    if parts.as_posix() != relative:
        raise ValueError('Noncanonical event resource path: ' + relative)
    target = root.joinpath(*parts.parts)
    if not target.resolve().is_relative_to(root.resolve()):
        raise ValueError('Event resource escapes its root: ' + relative)
    for parent in (target, *target.parents):
        if parent == root:
            break
        if parent.is_symlink() or (parent.exists() and getattr(parent.lstat(), 'st_file_attributes', 0) & 0x400):
            raise ValueError('Event resource traverses a link: ' + relative)
    return target


def parse_index(data):
    if len(data) < 12 or data[:8] != b'QQTHDIM1':
        raise ValueError('Invalid HD index header')
    count, = struct.unpack_from('<I', data, 8)
    if count > MAX_INDEX_RECORDS or len(data) != 12 + count * 80:
        raise ValueError('Invalid HD index size')
    rows = {}
    for offset in range(12, len(data), 80):
        row = data[offset:offset + 80]
        key = row[:32]
        dimensions = struct.unpack_from('<4I', row, 32)
        if key in rows or min(dimensions) <= 0 or max(dimensions) > 8192:
            raise ValueError('Duplicate or invalid HD index record')
        rows[key] = row
    return rows


def merge_indices(*indices):
    merged = {}
    for index in indices:
        for key, row in parse_index(index).items():
            if key in merged and merged[key] != row:
                raise ValueError('HD source key has a conflicting pixel mapping: ' + key.hex())
            merged[key] = row
    if len(merged) > MAX_INDEX_RECORDS:
        raise ValueError('Merged HD index exceeds the renderer record limit')
    return b'QQTHDIM1' + struct.pack('<I', len(merged)) + b''.join(merged[key] for key in sorted(merged))


def resource_plan(asset_root=ASSETS):
    asset_root = Path(asset_root).resolve(strict=True)
    manifest_bytes = (asset_root / 'manifest.json').read_bytes()
    manifest = json.loads(manifest_bytes)
    if manifest.get('schema_version') != 1 or manifest.get('patch_type') != 'qqt-events-ui' or manifest.get('resource_root') != 'resources':
        raise ValueError('Unsupported events skin manifest')
    resource_root = asset_root / 'resources'
    files = {}
    for row in manifest['files']:
        relative = row['path']
        allowed = relative == INDEX or re.fullmatch(r'object/ui/events/[a-z0-9_]+\.img', relative) or re.fullmatch(r'res/qqt-hd/pixels/[a-f0-9]{64}\.bin', relative)
        if not allowed or relative in files:
            raise ValueError('Duplicate or unsupported event resource: ' + relative)
        data = beneath(resource_root, relative).read_bytes()
        if len(data) != row['bytes'] or sha(data) != row['sha256']:
            raise ValueError('Event resource checksum differs from manifest: ' + relative)
        files[relative] = data
    if INDEX not in files or not manifest.get('frames'):
        raise ValueError('Events skin has no verified frame/index mapping')
    index = parse_index(files[INDEX])
    spec = importlib.util.spec_from_file_location('events_native_frames', ROOT / 'scripts/stage-hd-ui.py')
    native = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(native)
    native_resources = {}
    identities, expected_keys, expected_pixels = set(), {}, set()
    for row in manifest['frames']:
        relative, number = row['resource'], row['frame']
        identity = relative, number
        if identity in identities or relative not in files or not relative.startswith('object/ui/events/'):
            raise ValueError('Duplicate or unregistered event frame')
        identities.add(identity)
        if relative not in native_resources:
            native_resources[relative] = native.native_frames(files[relative])[1]
        frames = native_resources[relative]
        if not isinstance(number, int) or not 0 <= number < len(frames) or frames[number] is None:
            raise ValueError('Event frame index is outside its DIMG')
        frame = frames[number]
        for key in ('logical_size', 'native_offset', 'source_key'):
            if frame[key] != row[key]:
                raise ValueError('Event DIMG geometry/source key differs: ' + relative)
        logical, physical = row['logical_size'], row['physical_size']
        if physical != [logical[0] * 2, logical[1] * 2]:
            raise ValueError('Events HD planes must use the existing 2x pixel path')
        key, pixel = bytes.fromhex(row['source_key']), row['hd_file_sha256']
        expected = key + struct.pack('<4I', *logical, *physical) + bytes.fromhex(pixel)
        if index.get(key) != expected or (key in expected_keys and expected_keys[key] != expected):
            raise ValueError('Event frame differs from its native HD index entry')
        expected_keys[key] = expected
        pixel_path = 'res/qqt-hd/pixels/' + pixel + '.bin'
        expected_pixels.add(pixel_path)
        blob = files.get(pixel_path, b'')
        if blob[:8] != b'QTHDPIX1' or len(blob) != 16 + physical[0] * physical[1] * 4 or struct.unpack_from('<2I', blob, 8) != tuple(physical) or sha(blob) != pixel:
            raise ValueError('Event HD pixel plane is missing or malformed: ' + pixel_path)
    if set(index) != set(expected_keys):
        raise ValueError('Events HD index contains an unregistered frame')
    all_frames = {(name, i) for name, frames in native_resources.items() for i, frame in enumerate(frames) if frame is not None}
    if identities != all_frames:
        raise ValueError('Events DIMG contains an unmapped frame')
    if set(files) != {INDEX, *native_resources, *expected_pixels}:
        raise ValueError('Events manifest contains an unreferenced resource')
    return manifest, files, sha(manifest_bytes)


def read_optional(root, relative):
    if root is None:
        return None
    path = beneath(root, relative)
    return path.read_bytes() if path.is_file() else None


def staged_plan(client, source_client=None, asset_root=ASSETS):
    client = Path(client).resolve(strict=True)
    source = Path(source_client).resolve(strict=True) if source_client is not None else None
    assets = Path(asset_root).resolve(strict=True)
    if client.is_relative_to(assets) or assets.is_relative_to(client):
        raise ValueError('Keep staged client separate from source artwork')
    if source is not None and (client == source or source.is_relative_to(client) or client.is_relative_to(source)):
        raise ValueError('Keep the read-only source client separate from the incremental payload')
    manifest, resources, digest = resource_plan(assets)
    existing = [data for data in (read_optional(source, INDEX), read_optional(client, INDEX)) if data is not None]
    resources[INDEX] = merge_indices(*existing, resources[INDEX])
    config = read_optional(client, 'config/HDUI.ini')
    if config is None:
        config = read_optional(source, 'config/HDUI.ini')
    resources['config/HDUI.ini'] = b'[HDUI]\nenabled=1\n' if config is None else config
    receipt = dict(schema_version=1, patch_type='qqt-events-ui', manifest_sha256=digest,
                   logical_canvas=[800, 600], source_pixel_scale=2,
                   event_frames=len(manifest['frames']), index_records=len(parse_index(resources[INDEX])),
                   files={row['path']: row['sha256'] for row in manifest['files'] if row['path'] != INDEX})
    resources[RECEIPT] = (json.dumps(receipt, ensure_ascii=False, sort_keys=True, indent=2) + '\n').encode('utf-8')
    return client, resources, receipt


def install(client, source_client=None, asset_root=ASSETS):
    client, resources, receipt = staged_plan(client, source_client, asset_root)
    # Verify every source, index and destination before replacing the first file.
    old = {relative: read_optional(client, relative) for relative in resources}
    changed = [relative for relative, data in resources.items() if old[relative] != data]
    with tempfile.TemporaryDirectory(prefix='events-assets-', dir=client) as directory:
        prepared = Path(directory)
        for relative in changed:
            path = beneath(prepared, relative)
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(resources[relative])
        replaced = []
        try:
            for relative in changed:
                target = beneath(client, relative)
                target.parent.mkdir(parents=True, exist_ok=True)
                beneath(prepared, relative).replace(target)
                replaced.append(relative)
            verify(client, asset_root)
        except Exception:
            for relative in reversed(replaced):
                target = beneath(client, relative)
                if old[relative] is None:
                    target.unlink(missing_ok=True)
                else:
                    restore = beneath(prepared, relative)
                    restore.parent.mkdir(parents=True, exist_ok=True)
                    restore.write_bytes(old[relative])
                    restore.replace(target)
            raise
    return dict(receipt, changed_files=len(changed))


def verify(client, asset_root=ASSETS):
    client = Path(client).resolve(strict=True)
    manifest, resources, digest = resource_plan(asset_root)
    for relative, data in resources.items():
        if relative != INDEX and read_optional(client, relative) != data:
            raise ValueError('Staged client is missing or changed events artwork: ' + relative)
    merged = parse_index(beneath(client, INDEX).read_bytes())
    for key, row in parse_index(resources[INDEX]).items():
        if merged.get(key) != row:
            raise ValueError('Staged client lost an event HD mapping: ' + key.hex())
    receipt = json.loads(beneath(client, RECEIPT).read_bytes())
    expected_files = {row['path']: row['sha256'] for row in manifest['files'] if row['path'] != INDEX}
    if receipt.get('manifest_sha256') != digest or receipt.get('files') != expected_files:
        raise ValueError('Staged events artwork receipt does not match the source')
    return receipt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--source-client', type=Path)
    parser.add_argument('--asset-root', type=Path, default=ASSETS)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    report = verify(args.client_root, args.asset_root) if args.check else install(args.client_root, args.source_client, args.asset_root)
    print(json.dumps({key: value for key, value in report.items() if key != 'files'}, ensure_ascii=False, sort_keys=True))


if __name__ == '__main__':
    main()
