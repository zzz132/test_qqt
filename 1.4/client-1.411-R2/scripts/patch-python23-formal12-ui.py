#!/usr/bin/env python3
"""Reproduce the shipped 1.2 UI delta on eight explicitly reviewed parent PYCs.

This is an opt-in payload update, not the generic feature-UI source composer.
The input directory stays read-only. A new output directory contains only the
same eight modules; no original retail bytecode is distributed by this tool.
"""
from __future__ import annotations
import argparse
import hashlib
import io
import json
from pathlib import Path
import struct
import sys

ROOT = Path(__file__).resolve().parents[1]
MODULES = ('uiMain', 'uiSelRoom', 'uiRoom', 'uiLogin', 'uiLogo', 'uiShop', 'uiSelSect', 'uiGame')
PROFILE = ROOT / 'scripts/feature-ui/formal12-selected-delta.json'
COMPOSITION = '6602600dbfd3d23ebd6f8c9a8f75f56ddb7777349e19d0ec130517ecafeaf313'


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def source_payload(raw):
    from xdis.load import load_module_from_file_object
    version, _, _, code, *_ = load_module_from_file_object(io.BytesIO(raw))
    if version != (2, 3):
        raise ValueError('requires Python 2.3 PYC')
    values = [v.encode('latin1') if isinstance(v, str) else v for v in code.co_consts
              if isinstance(v, (str, bytes))]
    selected = [v for v in values if b'QQT_FEATURE_UI_V1' in v]
    if len(selected) != 1 or not selected[0].isascii():
        raise ValueError('requires one reviewed ASCII feature source constant')
    payload = selected[0]
    serialized = b's' + struct.pack('<i', len(payload)) + payload
    if raw.count(serialized) != 1:
        raise ValueError('ambiguous serialized feature source')
    return payload, serialized


def load_profile(path=PROFILE):
    profile = json.loads(Path(path).read_text(encoding='utf-8'))
    if (profile.get('schema') != 'qqt-formal12-selected-ui-delta/v1'
            or profile.get('release') != '1.2'
            or profile.get('composition_sha256') != COMPOSITION):
        raise ValueError('unknown selected UI profile')
    rows = profile.get('modules', [])
    if len(rows) != len(MODULES) or {r.get('module') for r in rows} != set(MODULES):
        raise ValueError('profile must name each of the eight modules exactly once')
    for row in rows:
        for stage in ('before', 'after'):
            pin = row[stage]
            for key, limit in (('size', 2 << 20), ('payload_size', 1 << 20)):
                if type(pin[key]) is not int or not 0 < pin[key] <= limit:
                    raise ValueError('invalid selected UI size')
            for key in ('sha256', 'payload_sha256'):
                value = pin[key]
                if not isinstance(value, str) or len(value) != 64 or any(c not in '0123456789abcdef' for c in value):
                    raise ValueError('invalid selected UI digest')
        if not 0 < len(row['edits']) <= 64 or row['before']['sha256'] == row['after']['sha256']:
            raise ValueError('invalid selected UI edit chain')
        for edit in row['edits']:
            for side in ('before', 'after'):
                block = edit[side + '_ascii'].encode('ascii')
                if not block or len(block) > 1 << 20 or digest(block) != edit[side + '_sha256']:
                    raise ValueError('selected UI edit hash mismatch')
    return {row['module']: row for row in rows}


def check_pin(raw, expected, label):
    if len(raw) != expected['size'] or digest(raw) != expected['sha256']:
        raise ValueError(label + ' PYC identity is not reviewed')
    payload, serialized = source_payload(raw)
    if len(payload) != expected['payload_size'] or digest(payload) != expected['payload_sha256']:
        raise ValueError(label + ' payload identity is not reviewed')
    return payload, serialized


def apply_entry(raw, entry):
    if digest(raw) == entry['after']['sha256']:
        check_pin(raw, entry['after'], 'final')
        return raw
    old, serialized = check_pin(raw, entry['before'], 'parent')
    current = old
    for edit in entry['edits']:
        before = edit['before_ascii'].encode('ascii')
        after = edit['after_ascii'].encode('ascii')
        if digest(before) != edit['before_sha256'] or digest(after) != edit['after_sha256']:
            raise ValueError('selected UI edit hash mismatch')
        if current.count(before) != 1:
            raise ValueError('selected UI edit is not unique in this step')
        current = current.replace(before, after, 1)
    if len(current) != entry['after']['payload_size'] or digest(current) != entry['after']['payload_sha256']:
        raise ValueError('final payload does not match selected profile')
    reverse = current
    for edit in reversed(entry['edits']):
        before = edit['before_ascii'].encode('ascii')
        after = edit['after_ascii'].encode('ascii')
        if reverse.count(after) != 1:
            raise ValueError('selected UI inverse edit is not unique')
        reverse = reverse.replace(after, before, 1)
    if reverse != old:
        raise ValueError('selected UI inverse does not restore parent source')
    replacement = b's' + struct.pack('<i', len(current)) + current
    result = raw.replace(serialized, replacement, 1)
    check_pin(result, entry['after'], 'final')
    if result.replace(replacement, serialized, 1) != raw:
        raise ValueError('non-payload PYC bytes changed')
    return result


def project(input_directory, output_directory=None, check=False, profile=PROFILE):
    rows = load_profile(profile)
    prepared = {}
    records = []
    identities = {}
    for module in MODULES:
        path = Path(input_directory) / (module + '.pyc')
        before = path.stat()
        raw = path.read_bytes()
        after = path.stat()
        key = lambda s: (s.st_dev, s.st_ino, s.st_size, s.st_mtime_ns)
        if key(before) != key(after):
            raise ValueError('input PYC changed while reading')
        identities[path] = key(after)
        if check:
            check_pin(raw, rows[module]['after'], 'final')
            result = raw
        else:
            result = apply_entry(raw, rows[module])
        prepared[module] = result
        records.append({'module': module, 'before_sha256': digest(raw),
                        'after_sha256': digest(result), 'size': len(result),
                        'already_final': raw == result})
    # Reject any changed input before creating output or copying a module.
    for path, expected in identities.items():
        if key(path.stat()) != expected:
            raise ValueError('input PYC changed during batch preflight')
    if not check:
        if output_directory is None:
            raise ValueError('an independent output directory is required')
        output = Path(output_directory)
        output.mkdir(parents=True, exist_ok=False)
        for module in MODULES:
            with (output / (module + '.pyc')).open('xb') as stream:
                stream.write(prepared[module])
    return records


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ui_directory', type=Path)
    parser.add_argument('--output', type=Path)
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--pytools', type=Path, default=ROOT / 'build-assets/pytools')
    args = parser.parse_args()
    if args.check and args.output is not None:
        parser.error('--check does not create output')
    sys.path.insert(0, str(args.pytools))
    records = project(args.ui_directory, args.output, args.check)
    print(json.dumps({'status': 'VERIFIED_FINAL' if args.check else 'PROJECTED_REVIEWED_UI_DELTA',
                      'composition_sha256': COMPOSITION, 'modules': records}, indent=2))


if __name__ == '__main__':
    main()
