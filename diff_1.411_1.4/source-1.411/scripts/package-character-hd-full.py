#!/usr/bin/env python3
"""Assemble the full client stage for the complete xBRZ 4x character/monster HD set.

prepare  verify the reviewed 20190-leaf baseline manifest leaf by leaf, add only
         the three approved replacements plus the 39315 locked 4x blobs, verify
         the merged 43819-record index and every referenced blob, scan the whole
         stage, then run the strict 47-module check.
verify   re-check the finished stage and receipts without assembling anything.
compile  build the single Inno Setup installer from that stage. Never automatic.
         Optional --build-tag TAG writes one fresh run under RELEASE/rebuilds/<TAG>/
         (artifacts/build/receipts) so an earlier delivery is never overwritten.

Only reviewed sources are read. Writes stay inside this task's release folder.
Nothing here installs, starts the game, pushes or publishes. Baseline leaves may
be hardlinked, so replacements copy to temp+replace and never write in place.
"""
from pathlib import Path
from datetime import datetime, timezone
from collections import Counter
import argparse
import hashlib
import json
import os
import re
import shutil
import struct
import subprocess
import time

SRC = Path(__file__).resolve().parents[1]
WORK = SRC.parent
RELEASE = WORK / 'release-character-hd-full-20261108'
STAGE = RELEASE / 'stage'
RECEIPTS = RELEASE / 'receipts'
BASELINE = Path(r'E:\QQ堂\工作区\对局检测降载-20261108\release-admission-20261108')
DETECTION = Path(r'E:\QQ堂\工作区\高清资源检测降载-20261108')
CHECKER = DETECTION / 'candidate-r1/qqt-module-check.exe'
D3D8 = WORK / 'candidate-renderer/d3d8.dll'
CORE = DETECTION / 'candidate-r1/qqt-launcher-core.exe'
PAYLOAD = WORK / 'staging/character-xbrz4/payload/res/qqt-hd/pixels'
INDEX = WORK / 'staging/character-xbrz4/merged-4x-priority/res/qqt-hd/index.bin'
ISCC = Path(r'E:\QQ堂\工作区\综合返修-20261102\src\build-assets\inno-setup\6.7.3\ISCC.exe')
ROOT_REVIEW = WORK / 'ROOT-REVIEW.json'
DELIVERY = SRC / 'assets/art/character-monster-hd/xbrz4-20261108/delivery.json'

BASE_STAGE_SHA = 'cee86fd10717a44dd5c60c4f14bb0612ae007e0eb8f1e92bad98fdc86abe3d64'
BASE_MANIFEST_SHA = '15414d347f7aa777e75aab64cff411a2f9ea81125468fe5d1ddbac9e733cd594'
BASE_FILES, BASE_BYTES = 20190, 1310368194
ROOT_REVIEW_SHA = '843c1fb9eae07ce671a4ccb44133d80c57920d843fc1eed591c3bdfa15ec9c24'
DELIVERY_SHA = '5a743cb50dee22211e44404679fba43fec6ca8459f1ad0a29bfe6b6d926f01c0'
CHECKER_SHA = '54d363554ff9413c0af2d07166a6dbf781061251fc6aa268a1505928d74343f9'
INDEX_SHA = '20bdaf71c8c7da46d8e746fe38af4412d1701591d503987aa46d6038c4e7fb90'
INDEX_RECORDS, FOUR_X_RECORDS, LEGACY_RECORDS = 43819, 39352, 4467
NEW_FILES, NEW_BYTES = 39315, 5476222768
PAYLOAD_SET_SHA = 'a7ac1b10c1d344b173698c975f93811d3b64d961fa5802e86e6b07a4e3bc4be6'
FILE_TOTAL = BASE_FILES + NEW_FILES
MODULE_BYTES, MODULE_COUNT = 66890635, 47
EXPECTED_BYTES = 6789689282
OUTPUT = 'QQTang-Client-Setup-20261108-character-monster-HD'
APP_VERSION, APP_DISPLAY = '1.3.0.0', '1.3'
REPLACEMENTS = {
    'runtime/client-patched/d3d8.dll': (str(D3D8), '270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d89b1f3abcfa'),
    'runtime/bin/qqt-launcher-core.exe': (str(CORE), '60d945e65a9e2e9e5f3195bfcd1bf2b10cfce6ed81cec9778a2c511b34418f64'),
    'runtime/client-patched/res/qqt-hd/index.bin': (str(INDEX), INDEX_SHA),
}
ASSET_SOURCES = {
    'scripts/ChineseSimplified.isl': 'e0b0b350e2245f3c5e65586dfe43d574f6e7f06f2261149aba284954b3fc9a8d',
    'scripts/QQTang-Client-Setup-20261104.iss': 'b2c66ec7bad01b7fbd06b2604c75e6ac5a126395f190032de842ac39f1adf1e0',
    'scripts/release-version.iss': '9861953f99720c8750fc822d68fe3fcb92e45e1e7dbc48bda9b588ae3e267f73',
    'build-assets/installer/welcome.png': '49d01c5d492f70765a6ab197133cfe14840103b0866ad0e0eceaf25257f7d520',
    'build-assets/installer/欢聚一堂.ico': 'dcf44cd7b4fa25842fce68e152fe1c5e0c6577bcdc7f70c212823963200afae4',
    'build-assets/installer/许可.txt': 'f6646716bb2541fa78e085d5fa0149b8d2e9ed7f01e9df032cf626e0fcde5923',
}
MUTABLE = ('.ini', '.cfg', '.xml', '.json', '.tpf', '.txt', '.log', '.dat')
FLAGS = subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS
BLOB_NAME = re.compile(r'^[0-9a-f]{64}\.bin$')
BUILD_TAG = re.compile(r'[a-z0-9-]{1,32}')
PIXELS = 'runtime/client-patched/res/qqt-hd/pixels/'
REPARSE = 0x400


def sha(path):
    digest = hashlib.sha256()
    with Path(path).open('rb') as stream:
        for block in iter(lambda: stream.read(1 << 20), b''):
            digest.update(block)
    return digest.hexdigest()


def read(path):
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def write(path, value):
    """Atomic receipt write; receipts may be refreshed, stage files may not."""
    data = (json.dumps(value, ensure_ascii=False, indent=2) + '\n').encode('utf-8')
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + '.new')
    assert not temporary.exists(), temporary
    temporary.write_bytes(data)
    temporary.replace(path)


def lock(path, expected, label):
    path = Path(path)
    assert path.is_file(), label
    actual = sha(path)
    assert actual == expected, '%s changed: %s != %s' % (label, actual, expected)
    return actual


def detection_review():
    review_path = DETECTION / 'ROOT-REVIEW.json'
    lock(review_path, '61b95eaf76a23ddb2d878ff5abcf760036b47d3d994ea71bf7979b99d7797050',
         'latest detection review')
    review = read(review_path)
    assert review['status'] == 'ACCEPTED_HD_MEDIA_STARTUP_FIX'
    assert review['source_commit'] == '934e4997c68a29fdd473f5ca1c78c14c761876f4'
    assert review['core_sha256'] == REPLACEMENTS['runtime/bin/qqt-launcher-core.exe'][1]
    lock(CORE, review['core_sha256'], 'latest detection controller')
    return {'source_commit': review['source_commit'], 'core_sha256': review['core_sha256'],
            'classification': review['classification'], 'native_modules': 47}


def relative(rel):
    assert rel and '\\' not in rel and ':' not in rel, rel
    assert not rel.startswith('/'), rel
    parts = rel.split('/')
    assert all(part not in ('', '.', '..') for part in parts), rel
    return rel


CHECKED_DIRS = set()


def guarded(path, root):
    resolved = path.resolve()
    assert resolved.is_relative_to(root.resolve()), 'path escapes stage: %s' % path
    parent = str(path.parent.resolve())
    if parent not in CHECKED_DIRS:
        attributes = getattr(os.stat(path.parent, follow_symlinks=False), 'st_file_attributes', 0)
        assert not attributes & REPARSE, 'reparse parent: %s' % path
        CHECKED_DIRS.add(parent)
    return path


def place(source, rel, sha256, size, link, root=STAGE):
    """Keep an already verified leaf; otherwise create it. Never deletes."""
    path = root / relative(rel)
    if path.exists():
        guarded(path, root)
        assert path.stat().st_size == size and sha(path) == sha256, 'existing leaf changed: ' + rel
        return 'kept'
    path.parent.mkdir(parents=True, exist_ok=True)
    guarded(path.parent, root)
    temporary = path.with_name(path.name + '.hd-new')
    if temporary.exists():
        assert temporary.stat().st_size == size and sha(temporary) == sha256, \
            'stale temporary: ' + str(temporary)
    else:
        if link:
            os.link(source, temporary)
        else:
            shutil.copy2(source, temporary)
    temporary.replace(path)
    assert path.stat().st_size == size, rel
    if link:
        assert os.stat(path).st_ino == os.stat(source).st_ino, 'link identity: ' + rel
    else:
        assert sha(path) == sha256, rel
    return 'linked' if link else 'copied'


def copy_asset(rel):
    """Independent reviewed asset copy: RELEASE root only, locked SHA, no STAGE."""
    expected = ASSET_SOURCES[rel]
    source = BASELINE / rel
    lock(source, expected, 'reviewed asset ' + rel)
    path = RELEASE / relative(rel)
    if path.exists():
        assert path.stat().st_size == source.stat().st_size and sha(path) == expected, \
            'release asset changed: ' + rel
        return 'kept'
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + '.hd-new')
    assert not temporary.exists(), temporary
    shutil.copy2(source, temporary)
    temporary.replace(path)
    assert sha(path) == expected, rel
    return 'copied'


def baseline_rows():
    lock(BASELINE / 'receipts/stage.json', BASE_STAGE_SHA, 'baseline stage receipt')
    rows = read(BASELINE / 'receipts/stage-leaves.json')
    lock(BASELINE / 'receipts/stage-leaves.json', BASE_MANIFEST_SHA, 'baseline manifest')
    receipt = read(BASELINE / 'receipts/stage.json')
    assert receipt['status'] == 'PASS'
    assert receipt['files'] == BASE_FILES and receipt['bytes'] == BASE_BYTES
    assert len(rows) == BASE_FILES and len({row['path'] for row in rows}) == BASE_FILES
    assert sum(row['bytes'] for row in rows) == BASE_BYTES
    return rows


def payload_names():
    names = sorted(entry for entry in os.listdir(PAYLOAD) if entry.endswith('.bin'))
    assert len(names) == NEW_FILES, len(names)
    assert all(BLOB_NAME.match(name) for name in names)
    digest = hashlib.sha256(('\n'.join(names) + '\n').encode('ascii')).hexdigest()
    assert digest == PAYLOAD_SET_SHA, 'payload set changed: %s' % digest
    return names


def assemble_assets():
    for name in ('build', 'artifacts', 'receipts'):
        (RELEASE / name).mkdir(parents=True, exist_ok=True)
    return {rel: copy_asset(rel) for rel in ASSET_SOURCES}


def assemble_baseline(rows):
    count = Counter()
    for row in rows:
        rel, expected = relative(row['path']), row['sha256']
        source = BASELINE / 'stage' / rel
        assert source.is_file() and sha(source) == expected, 'baseline leaf changed: ' + rel
        if rel in REPLACEMENTS:
            # apply_replacements owns these three targets; a resume may already
            # hold the candidate, so never force the baseline size/hash here.
            count['deferred'] += 1
            continue
        mutable = rel.startswith('configs/') or Path(rel).suffix.lower() in MUTABLE
        count[place(source, rel, expected, row['bytes'], link=not mutable)] += 1
    assert sum(count.values()) == BASE_FILES
    return dict(count)


def assemble_pixels(names):
    count, total = Counter(), 0
    for name in names:
        source = PAYLOAD / name
        size = source.stat().st_size
        digest = sha(source)
        assert digest + '.bin' == name, 'payload blob changed: ' + name
        with source.open('rb') as stream:
            head = stream.read(16)
        assert head[:8] == b'QTHDPIX1' and size >= 16, name
        width, height = struct.unpack('<2I', head[8:16])
        assert width and height and width <= 32768 and height <= 32768, name
        assert size == 16 + width * height * 4, name
        count[place(source, PIXELS + name, digest, size, link=True)] += 1
        total += size
    assert total == NEW_BYTES, total
    return dict(count)


def apply_replacements(rows):
    before = {row['path']: row['sha256'] for row in rows}
    applied = []
    for rel, (source, expected) in REPLACEMENTS.items():
        assert sha(source) == expected, 'candidate changed: ' + rel
        size = Path(source).stat().st_size
        path = target_path(rel)
        if path.exists():
            current = sha(path)
            if current == expected:
                assert path.stat().st_size == size, rel
                action = 'kept'
            else:
                assert current == before[rel], 'unknown replacement state: ' + rel
                temporary = path.with_name(path.name + '.hd-new')
                assert not temporary.exists(), temporary
                shutil.copy2(source, temporary)
                temporary.replace(path)
                assert sha(path) == expected, rel
                action = 'copied'
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            guarded(path.parent, STAGE)
            temporary = path.with_name(path.name + '.hd-new')
            assert not temporary.exists(), temporary
            shutil.copy2(source, temporary)
            temporary.replace(path)
            assert sha(path) == expected, rel
            action = 'copied'
        applied.append({'path': rel, 'before': before[rel], 'after': expected,
                        'bytes': size, 'source': source, 'action': action})
    return applied


def target_path(rel):
    path = STAGE / relative(rel)
    parent = path.parent.resolve()
    assert parent.is_relative_to(STAGE.resolve()), 'path escapes stage: %s' % rel
    path.parent.mkdir(parents=True, exist_ok=True)
    assert not getattr(os.stat(parent, follow_symlinks=False), 'st_file_attributes', 0) & REPARSE
    if path.exists():
        assert not getattr(os.stat(path, follow_symlinks=False), 'st_file_attributes', 0) & REPARSE
    return path


def scan_stage(expected):
    assert not getattr(os.stat(STAGE, follow_symlinks=False), 'st_file_attributes', 0) & REPARSE
    leaves = {}
    for root, dirs, files in os.walk(STAGE, followlinks=False):
        for name in dirs:
            attributes = getattr(os.stat(Path(root) / name, follow_symlinks=False),
                                 'st_file_attributes', 0)
            assert not attributes & REPARSE, 'reparse directory: ' + name
        for name in files:
            path = Path(root) / name
            rel = relative(path.relative_to(STAGE).as_posix())
            attributes = getattr(os.stat(path, follow_symlinks=False), 'st_file_attributes', 0)
            assert not attributes & REPARSE, 'reparse file: ' + rel
            leaves[rel] = {'path': rel, 'bytes': path.stat().st_size, 'sha256': sha(path)}
    missing, extra = set(expected) - set(leaves), set(leaves) - set(expected)
    assert not missing, 'missing leaves: %d %s' % (len(missing), sorted(missing)[:3])
    assert not extra, 'unexpected leaves: %d %s' % (len(extra), sorted(extra)[:3])
    assert len(leaves) == FILE_TOTAL, len(leaves)
    return [leaves[key] for key in sorted(leaves)]


def verify_index(rows, new_set):
    path = STAGE / 'runtime/client-patched/res/qqt-hd/index.bin'
    data = path.read_bytes()
    assert sha(path) == INDEX_SHA, 'merged index changed'
    assert data[:8] == b'QQTHDIM1'
    count = struct.unpack_from('<I', data, 8)[0]
    assert count == INDEX_RECORDS and len(data) == 12 + count * 80
    sizes = {row['path']: row['bytes'] for row in rows}
    digests = {row['path']: row['sha256'] for row in rows}
    keys, referenced, blob_names, scales = set(), set(), set(), Counter()
    for index in range(count):
        entry = data[12 + index * 80:12 + (index + 1) * 80]
        key = entry[:32].hex()
        assert key not in keys, 'duplicate index key'
        keys.add(key)
        logical_w, logical_h, width, height = struct.unpack_from('<4I', entry, 32)
        assert logical_w and logical_h and width and height
        assert max(logical_w, logical_h, width, height) <= 8192
        blob = entry[48:80].hex() + '.bin'
        rel = PIXELS + blob
        assert rel in sizes, 'index blob missing: ' + blob
        assert width % logical_w == 0 and height % logical_h == 0, 'non-integral scale: ' + blob
        factor = (width // logical_w, height // logical_h)
        assert factor[0] == factor[1], 'anisotropic scale: ' + blob
        if blob in new_set:
            assert factor == (4, 4), 'new blob is not exact 4x: ' + blob
            referenced.add(blob)
        else:
            assert factor == (2, 2), 'legacy blob scale changed: ' + blob
        scales[factor] += 1
        assert sizes[rel] == 16 + width * height * 4, 'blob size mismatch: ' + blob
        assert digests[rel] == blob[:-4], 'blob digest mismatch: ' + blob
        with (STAGE / rel).open('rb') as stream:
            head = stream.read(16)
        assert head[:8] == b'QTHDPIX1'
        assert struct.unpack('<2I', head[8:16]) == (width, height), 'blob header mismatch: ' + blob
        blob_names.add(blob)
    assert referenced == new_set, 'unreferenced new blobs: %d' % len(new_set - referenced)
    assert scales == Counter({(4, 4): FOUR_X_RECORDS, (2, 2): LEGACY_RECORDS}), scales
    return {'status': 'PASS', 'records': count, 'index_sha256': INDEX_SHA,
            'unique_source_keys': len(keys), 'referenced_blobs': len(blob_names),
            'scale_counts': {'4x': scales[(4, 4)], '2x_legacy': scales[(2, 2)]},
            'new_blobs_referenced': len(referenced), 'new_blobs_unreferenced': 0,
            'blob_header_geometry_and_sha_checked': True}


def verify_config():
    path = STAGE / 'runtime/client-patched/config/GameCFG.ini'
    data = path.read_bytes()
    assert data.count(b'limitfps=256') == 1, 'default frame limit changed'
    assert data.count(b'limitfps=') == 1, 'unexpected extra frame limit key'
    assert b'highResolutionClock=1' in data, 'high resolution clock changed'
    assert (STAGE / 'runtime/client-patched/QQTMsgData.bin').is_file()
    options = read(BASELINE / 'receipts/stage.json')['options']
    assert options == [64, 128, 256]
    return {'default_fps': 256, 'options_from_reviewed_baseline': options,
            'gamecfg_sha256': sha(path), 'high_resolution_clock': 1}


def module_check():
    lock(CHECKER, CHECKER_SHA, 'module checker')
    result = subprocess.run([str(CHECKER), '-client-root',
                             str(STAGE / 'runtime/client-patched')],
                            capture_output=True, timeout=900, creationflags=FLAGS)
    (RECEIPTS / 'stage-module-check.txt').write_bytes(result.stdout + result.stderr)
    parsed = json.loads(result.stdout.decode('utf-8-sig'))
    assert result.returncode == 0 and parsed['allowed'], parsed
    assert parsed['modules'] == MODULE_COUNT and parsed['hashed_bytes'] == MODULE_BYTES, parsed
    assert not parsed['sample_execution'] and parsed['files'] <= 65536, parsed
    return parsed


def prepare():
    detection = detection_review()
    lock(ROOT_REVIEW, ROOT_REVIEW_SHA, 'root review')
    lock(DELIVERY, DELIVERY_SHA, 'art delivery receipt')
    rows, names = baseline_rows(), payload_names()
    assemble_assets()
    write(RECEIPTS / 'source-lock.json', {
        'status': 'LOCKED', 'baseline_stage': str(BASELINE / 'stage'),
        'baseline_manifest_sha256': BASE_MANIFEST_SHA, 'baseline_stage_receipt_sha256': BASE_STAGE_SHA,
        'root_review_sha256': ROOT_REVIEW_SHA, 'delivery_sha256': DELIVERY_SHA,
        'replacement_sources': {rel: {'source': src, 'sha256': digest}
                                for rel, (src, digest) in REPLACEMENTS.items()},
        'payload_root': str(PAYLOAD), 'payload_files': NEW_FILES, 'payload_bytes': NEW_BYTES,
        'payload_set_sha256': PAYLOAD_SET_SHA, 'index_records': INDEX_RECORDS,
        'module_checker_sha256': CHECKER_SHA, 'module_hashed_bytes': MODULE_BYTES,
        'detection': detection})
    baseline_count, pixel_count = assemble_baseline(rows), assemble_pixels(names)
    applied = apply_replacements(rows)
    expected = expected_from_locks(rows, names)
    leaves = scan_stage(list(expected))
    actual = {row['path']: (row['bytes'], row['sha256']) for row in leaves}
    assert actual == expected, 'stage differs from locked baseline/candidates/payload'
    baseline = {row['path']: row['sha256'] for row in rows}
    changed = [row['path'] for row in leaves
               if row['path'] in baseline and row['sha256'] != baseline[row['path']]]
    assert sorted(changed) == sorted(REPLACEMENTS), changed
    old_bytes = {row['path']: row['bytes'] for row in rows}
    expected_bytes = BASE_BYTES + NEW_BYTES + sum(
        row['bytes'] - old_bytes[row['path']] for row in applied)
    assert sum(row['bytes'] for row in leaves) == expected_bytes == EXPECTED_BYTES
    index = verify_index(leaves, set(names))
    config = verify_config()
    new_set = {PIXELS + name for name in names}
    root = root_expected(leaves)
    write(RECEIPTS / 'root-expected.json', root)
    write(RECEIPTS / 'base-leaves.json', rows)
    write(RECEIPTS / 'new-leaves.json', [row for row in leaves if row['path'] in new_set])
    write(RECEIPTS / 'diff-leaves.json', applied)
    write(RECEIPTS / 'index-verify.json', index)
    write(RECEIPTS / 'stage-leaves.json', leaves)
    stage = {'status': 'STAGE_READY', 'files': len(leaves), 'bytes': sum(row['bytes'] for row in leaves),
             'baseline_files': BASE_FILES, 'baseline_bytes': BASE_BYTES,
             'unchanged_baseline_leaves': BASE_FILES - len(REPLACEMENTS),
             'new_pixel_files': NEW_FILES, 'new_pixel_bytes': NEW_BYTES,
             'only_changes_vs_baseline': sorted(changed),
             'baseline_assembly': baseline_count, 'pixel_assembly': pixel_count,
             'index_records': INDEX_RECORDS, 'index_sha256': INDEX_SHA,
             'scale_counts': index['scale_counts'], 'config': config,
             'root_expected_manifest': root['status'],
             'module_check': 'pending', 'installer_built': False, 'installed': False,
             'game_started': False, 'at_utc': datetime.now(timezone.utc).isoformat()}
    write(RECEIPTS / 'stage.json', stage)
    print('STAGE-READY files=%d bytes=%d index=%d pixels=%d stage=%s' %
          (len(leaves), stage['bytes'], INDEX_RECORDS, NEW_FILES, STAGE), flush=True)
    strict = module_check()
    stage['status'] = 'PASS'
    stage['module_check'] = 'PASS'
    stage['strict_policy'] = strict
    write(RECEIPTS / 'stage.json', stage)
    write_digests()
    print(json.dumps({'status': 'STAGE_PASS', 'stage': str(STAGE), 'files': stage['files'],
                      'bytes': stage['bytes'], 'index_records': INDEX_RECORDS,
                      'pixel_files': NEW_FILES, 'strict_policy': strict,
                      'installer_built': False, 'installed': False},
                     ensure_ascii=False, indent=2), flush=True)


def write_digests():
    entries = {}
    for path in sorted(RECEIPTS.glob('*.json')):
        if path.name != 'digests.json':
            entries[path.name] = {'bytes': path.stat().st_size, 'sha256': sha(path)}
    for path in sorted(RECEIPTS.glob('*.txt')):
        entries[path.name] = {'bytes': path.stat().st_size, 'sha256': sha(path)}
    write(RECEIPTS / 'digests.json', {'files': entries})


def expected_from_locks(rows, names):
    """Independent expectation: pinned baseline, three candidates, locked payload."""
    expected = {}
    for row in rows:
        rel = row['path']
        if rel in REPLACEMENTS:
            source, digest = REPLACEMENTS[rel]
            expected[rel] = (Path(source).stat().st_size, digest)
        else:
            expected[rel] = (row['bytes'], row['sha256'])
    for name in names:
        with (PAYLOAD / name).open('rb') as stream:
            head = stream.read(16)
        assert head[:8] == b'QTHDPIX1', name
        width, height = struct.unpack('<2I', head[8:16])
        expected[PIXELS + name] = (16 + width * height * 4, name[:-4])
    assert len(expected) == FILE_TOTAL
    return expected


def root_expected(leaves):
    path = WORK / 'audit/hd-installer-inputs/ROOT-EXPECTED-LEAVES.json'
    if not path.is_file():
        return {'status': 'ABSENT', 'path': str(path)}
    rows = read(path)
    assert len(rows) == FILE_TOTAL, len(rows)
    theirs = {row['path']: (row['bytes'], row['sha256']) for row in rows}
    mine = {row['path']: (row['bytes'], row['sha256']) for row in leaves}
    differing = [key for key in set(theirs) | set(mine) if theirs.get(key) != mine.get(key)]
    assert not differing, 'root expected manifest differs: %s' % differing[:3]
    assert sum(row['bytes'] for row in rows) == EXPECTED_BYTES
    return {'status': 'MATCH', 'path': str(path), 'files': len(rows),
            'bytes': EXPECTED_BYTES, 'sha256': sha(path)}


def verify():
    detection_review()
    rows, names = baseline_rows(), payload_names()
    expected = expected_from_locks(rows, names)
    actual = scan_stage(list(expected))
    found = {row['path']: (row['bytes'], row['sha256']) for row in actual}
    differing = [key for key in expected if found.get(key) != expected[key]]
    assert not differing, 'stage differs from locked inputs: %s' % differing[:3]
    receipt = {row['path']: (row['bytes'], row['sha256'])
               for row in read(RECEIPTS / 'stage-leaves.json')}
    assert receipt == expected, 'stage-leaves receipt no longer matches locked inputs'
    index, config, strict = verify_index(actual, set(names)), verify_config(), module_check()
    result = {'status': 'PASS', 'files': len(actual), 'bytes': sum(row['bytes'] for row in actual),
              'index': index, 'config': config, 'strict_policy': strict,
              'baseline_manifest_sha256': BASE_MANIFEST_SHA,
              'payload_set_sha256': PAYLOAD_SET_SHA,
              'stage_leaves_sha256': sha(RECEIPTS / 'stage-leaves.json'),
              'at_utc': datetime.now(timezone.utc).isoformat()}
    write(RECEIPTS / 'verify.json', result)
    write_digests()
    print(json.dumps(result, ensure_ascii=False, indent=2), flush=True)


def installer_assets():
    """The frozen copies this compile reads; verified before a new run dir exists."""
    locked_assets = {}
    for rel, expected in ASSET_SOURCES.items():
        locked_assets[rel] = lock(RELEASE / relative(rel), expected, 'frozen installer asset ' + rel)
    assert ISCC.is_file(), ISCC
    return locked_assets


def compile_installer(tag=None):
    if tag is not None and (not isinstance(tag, str) or not BUILD_TAG.fullmatch(tag)):
        raise ValueError('build tag must be 1-32 ASCII lowercase letters, digits or hyphens: %r'
                         % (tag,))
    detection_review()
    stage = read(RECEIPTS / 'stage.json')
    assert stage['status'] == 'PASS' and stage['files'] == FILE_TOTAL
    assert stage.get('module_check') == 'PASS', 'run prepare/verify before compiling'
    assert stage['strict_policy']['allowed'] is True
    assert stage['strict_policy']['modules'] == MODULE_COUNT
    assert stage['strict_policy']['hashed_bytes'] == MODULE_BYTES
    index_verify = read(RECEIPTS / 'index-verify.json')
    assert index_verify['scale_counts'] == {'4x': FOUR_X_RECORDS, '2x_legacy': LEGACY_RECORDS}
    assert sha(STAGE / 'runtime/client-patched/res/qqt-hd/index.bin') == INDEX_SHA
    locked_assets = installer_assets()
    if tag is None:
        # Unchanged default: the original artifacts/build/receipts paths and name.
        artifacts, build, receipts, base = (RELEASE / 'artifacts', RELEASE / 'build',
                                            RECEIPTS, OUTPUT)
        run = None
    else:
        # Every input lock and stage check passed; open one fresh, never reused run.
        run = RELEASE / 'rebuilds' / tag
        assert not run.exists(), 'refuse to reuse an existing build tag: ' + str(run)
        artifacts, build, receipts = run / 'artifacts', run / 'build', run / 'receipts'
        for path in (artifacts, build, receipts):
            path.mkdir(parents=True)
        base = OUTPUT + '-' + tag
    output = artifacts / (base + '.exe')
    assert not output.exists(), 'never overwrite a built installer'
    arguments = [str(ISCC), '/DStageDir=' + str(STAGE), '/DArtifactDir=' + str(artifacts),
                 '/DChineseMessages=' + str(RELEASE / 'scripts/ChineseSimplified.isl'),
                 '/DAppVersion=' + APP_VERSION, '/DAppDisplayVersion=' + APP_DISPLAY,
                 '/DOutputBaseFilename=' + base, '/DInstallerCompression=lzma2/max',
                 '/DInstallerDictionarySize=32768', '/DInstallerBlockThreads=1',
                 str(RELEASE / 'scripts/QQTang-Client-Setup-20261104.iss')]
    write(build / 'compiler-args.json', arguments)
    started = time.monotonic()
    with (build / 'iscc.log').open('wb') as log, (build / 'iscc.err').open('wb') as err:
        process = subprocess.Popen(arguments, cwd=RELEASE, stdout=log, stderr=err, creationflags=FLAGS)
        (build / 'iscc.pid').write_text(str(process.pid), encoding='ascii')
        code = process.wait()
    size = output.stat().st_size if output.exists() else 0
    if size:
        with output.open('rb') as stream:
            assert stream.read(2) == b'MZ'
    result = {'exit_code': code, 'elapsed_s': round(time.monotonic() - started, 3),
              'output': str(output), 'bytes': size,
              'sha256': sha(output) if size else None, 'installer_executed': False,
              'single_file': size > 0,
              'note': 'No size cap is applied; report the real compressed size for review.'}
    if tag is not None:
        result.update({'build_tag': tag, 'run': str(run),
                       'log': str(build / 'iscc.log'), 'stderr_log': str(build / 'iscc.err'),
                       'compiler_args': str(build / 'compiler-args.json'),
                       'receipt': str(receipts / 'compiler.json'),
                       'stage_receipt_sha256': sha(RECEIPTS / 'stage.json'),
                       'stage_files': stage['files'], 'installer_assets': locked_assets})
    write(receipts / 'compiler.json', result)
    assert code == 0 and size > 0
    print(json.dumps(result, ensure_ascii=False), flush=True)


if __name__ == '__main__':
    raise SystemExit(
        'withdrawn 2026-11-08: the full character/monster HD set was rolled back; '
        'this packager must not build a withdrawn HD installer. '
        'See docs/qa/character-hd-withdrawal-20261108.md.')
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=('prepare', 'verify', 'compile'))
    parser.add_argument('--build-tag', default=None, metavar='TAG',
                        help='compile only: build into RELEASE/rebuilds/<TAG>/')
    arguments = parser.parse_args()
    if arguments.build_tag is not None:
        if arguments.action != 'compile':
            parser.error('--build-tag is only valid for compile')
        if not BUILD_TAG.fullmatch(arguments.build_tag):
            parser.error('build tag must be 1-32 ASCII lowercase letters, digits or hyphens')
    if arguments.action == 'prepare':
        prepare()
    elif arguments.action == 'verify':
        verify()
    else:
        compile_installer(arguments.build_tag)
