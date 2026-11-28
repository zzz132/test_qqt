#!/usr/bin/env python3
"""One-off repack: verified full character/monster HD stage + movement32/AI64 natives.

prepare  hardlink the 59,503 unchanged leaves of the PASS full-HD stage, copy the
         two reviewed candidate natives, prove the resulting 59,505-leaf stage is
         exactly the locked old manifest with those two changes, then run the
         strict 47-module check with the candidate-r2 checker.
verify   re-derive the same expectation from the old locks and the candidates,
         scan the existing stage, match receipts and run the module check again.
compile  build the single new Inno Setup installer from the PASS stage and the six
         frozen installer assets. A fresh release path and basename are used.

Reads reviewed inputs only. Writes only under release-character-hd-npc32-20261108.
No install, game start, push or publish. Baseline leaves are hardlinked, never
written in place; mutable config leaves and the two replacements are copied.
"""
from pathlib import Path
from datetime import datetime, timezone
from collections import Counter
import argparse
import hashlib
import json
import os
import shutil
import struct
import subprocess
import time

SRC = Path(__file__).resolve().parents[1]
WORK = SRC.parent
RELEASE = WORK / 'release-character-hd-npc32-20261108'
STAGE = RELEASE / 'stage'
RECEIPTS = RELEASE / 'receipts'
BASELINE = WORK / 'release-character-hd-full-20261108'
NPC = WORK.parent / '怪物移动32帧-20261108'
DETECTION = WORK.parent / '高清资源检测降载-20261108'
CANDIDATES = NPC / 'candidate-r2'
CHECKER = CANDIDATES / 'qqt-module-check.exe'
ISCC = Path(r'E:\QQ堂\工作区\综合返修-20261102\src\build-assets\inno-setup\6.7.3\ISCC.exe')

BASE_STAGE_SHA = '6412187fd7835e9587e59a768156f22542b3cf31fb8722de77a360d1758c0a05'
BASE_LEAVES_SHA = '38b5ab531f16c6b5508d9652e88d22d68f624f3f5059f84e7fa77625a17c9924'
BASE_FILES, BASE_BYTES = 59505, 6789689282
BASE_PYD_SHA = '073f8184581d8a884d13e13ec2d450c547c9828601ba675c29118fb4a85ea379'
BASE_CORE_SHA = '60d945e65a9e2e9e5f3195bfcd1bf2b10cfce6ed81cec9778a2c511b34418f64'
PYD_SHA = '5db70cf258c3a6e6d70bec0bb024edcf9f92d2d650713ba90744b81d87392831'
CORE_SHA = '5a4ec6dc2368b80d7d6bca017f1fb8ee8bf3611672cef3f3486efcec582c16c9'
CHECKER_SHA = 'a3cca774b783522e107963ba9691ccf1a39474d089cb9b5d28d7bf93b8adc7d2'
NPC_REVIEW_SHA = '029d4e168c1362f23ba40177ea606f15b32efcc9a5d139a3bdeac9975a705a5d'
DETECTION_REVIEW_SHA = '61b95eaf76a23ddb2d878ff5abcf760036b47d3d994ea71bf7979b99d7797050'
PUBLICATION_SHA = 'c075951f5dc1207b34fb03702d244138dffc7dab582efe7d75a43d4d8fa79a49'
DEPLOY_SHA = '13ca3390ef62a5d966cc7da901f264b559792dd9143778df932efff6830dc201'
COMMIT = 'de9fadc407787a9ed786146f36f65d153c672b78'
DETECTION_COMMIT = '934e4997c68a29fdd473f5ca1c78c14c761876f4'
INDEX_SHA = '20bdaf71c8c7da46d8e746fe38af4412d1701591d503987aa46d6038c4e7fb90'
D3D8_SHA = '270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d89b1f3abcfa'
GAMECFG_SHA = 'cbf74d65dc0897ab83608c3775d281fcb9f96cb4ee20ffe22ed3f4f575b981a2'
INDEX_RECORDS, FOUR_X_RECORDS, LEGACY_RECORDS = 43819, 39352, 4467
REFERENCED_BLOBS, MODULE_COUNT = 43779, 47
ONLY_CHANGES = ['runtime/bin/qqt-launcher-core.exe',
                'runtime/client-patched/qqtfeatures.pyd']
REPLACEMENTS = {
    'runtime/client-patched/qqtfeatures.pyd':
        (str(CANDIDATES / 'qqtfeatures.pyd'), PYD_SHA, 3019264),
    'runtime/bin/qqt-launcher-core.exe':
        (str(CANDIDATES / 'qqt-launcher-core.exe'), CORE_SHA, 18301952),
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
PIXELS = 'runtime/client-patched/res/qqt-hd/pixels/'
REPARSE = 0x400
OUTPUT = 'QQTang-Client-Setup-20261108-character-monster-HD-NPC32'
APP_VERSION, APP_DISPLAY = '1.3.0.0', '1.3'


def sha(path):
    digest = hashlib.sha256()
    with Path(path).open('rb') as stream:
        for block in iter(lambda: stream.read(1 << 20), b''):
            digest.update(block)
    return digest.hexdigest()


def read(path):
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def write(path, value):
    """Atomic receipt write. Only new-release receipts use this path."""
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


def relative(rel):
    assert rel and '\\' not in rel and ':' not in rel, rel
    assert not rel.startswith('/'), rel
    parts = rel.split('/')
    assert all(part not in ('', '.', '..') for part in parts), rel
    return rel


DIRS = set()


def guard_dir(path):
    key = str(Path(path).resolve())
    if key not in DIRS:
        attributes = getattr(os.stat(path, follow_symlinks=False), 'st_file_attributes', 0)
        assert not attributes & REPARSE, 'reparse directory: %s' % path
        DIRS.add(key)


def no_reparse(path):
    attributes = getattr(os.stat(path, follow_symlinks=False), 'st_file_attributes', 0)
    assert not attributes & REPARSE, 'reparse file: %s' % path
    return path


def guard_target(path, root):
    path = Path(path)
    parent = path.parent
    parent.mkdir(parents=True, exist_ok=True)
    assert parent.resolve().is_relative_to(Path(root).resolve()), 'path escapes: %s' % path
    guard_dir(parent)
    if path.exists():
        no_reparse(path)
    return path


def copy_into(source, path, root, digest, size):
    source = no_reparse(Path(source))
    assert source.is_file() and source.stat().st_size == size, source
    path = guard_target(path, root)
    temporary = path.with_name(path.name + '.hd-new')
    assert not temporary.exists(), temporary
    shutil.copy2(source, temporary)
    temporary.replace(path)
    assert path.stat().st_size == size and sha(path) == digest, path


def place(source, rel, digest, size, link):
    """Keep or create one baseline leaf inside STAGE. Never writes the source."""
    source = no_reparse(Path(source))
    assert source.is_file() and source.stat().st_size == size, source
    path = guard_target(STAGE / relative(rel), STAGE)
    if path.exists():
        assert path.stat().st_size == size and sha(path) == digest, 'existing leaf: ' + rel
        return 'kept'
    temporary = path.with_name(path.name + '.hd-new')
    assert not temporary.exists(), temporary
    if link:
        os.link(source, temporary)
    else:
        shutil.copy2(source, temporary)
    temporary.replace(path)
    assert path.stat().st_size == size, rel
    if link:
        assert os.stat(path).st_ino == os.stat(source).st_ino, 'link identity: ' + rel
    else:
        assert sha(path) == digest, rel
    return 'linked' if link else 'copied'


def detection():
    path = DETECTION / 'ROOT-REVIEW.json'
    lock(path, DETECTION_REVIEW_SHA, 'HD detection review')
    review = read(path)
    assert review['status'] == 'ACCEPTED_HD_MEDIA_STARTUP_FIX'
    assert review['source_commit'] == DETECTION_COMMIT
    assert review['core_sha256'] == BASE_CORE_SHA
    assert review['classification'] == \
        'only res/qqt-hd/pixels/<64 lowercase hex>.bin added to existing media rule'
    return {'source_commit': DETECTION_COMMIT,
            'classification': review['classification'],
            'review_sha256': DETECTION_REVIEW_SHA, 'native_modules': MODULE_COUNT}


def publication():
    path = NPC / 'SOURCE-PUBLICATION.json'
    lock(path, PUBLICATION_SHA, 'source publication')
    value = read(path)
    assert value['status'] == 'PUSHED_AND_REMOTE_VERIFIED'
    assert value['branch'] == 'dev/dev_1.4'
    assert value['commit'] == value['remote_verified_commit'] == COMMIT
    assert value['force_push'] is False
    return {'commit': COMMIT, 'branch': value['branch'],
            'review_sha256': PUBLICATION_SHA}


def deploy():
    path = NPC / 'LOCAL-DEPLOY.json'
    lock(path, DEPLOY_SHA, 'local deployment record')
    value = read(path)
    assert value['status'] == 'LOCAL_CLIENT_UPDATED_MOVEMENT32_AI64'
    files = {row['path']: row for row in value['files']}
    for rel, (source, digest, size) in REPLACEMENTS.items():
        before = BASE_PYD_SHA if rel.endswith('.pyd') else BASE_CORE_SHA
        assert files[rel]['before'] == before, rel
        assert files[rel]['after'] == digest and files[rel]['bytes'] == size, rel
    protected = value['unchanged_protected_files']
    assert protected['runtime/client-patched/d3d8.dll'] == D3D8_SHA
    assert protected['runtime/client-patched/res/qqt-hd/index.bin'] == INDEX_SHA
    assert protected['runtime/client-patched/config/GameCFG.ini'] == GAMECFG_SHA
    assert value['latest_detection_scope_preserved'] is True
    assert value['default_fps_preserved'] == 256
    assert (value['movement_hz'], value['ai_dispatch_hz'],
            value['scene_actor_hz']) == (32, 64, 64)
    policy = value['strict_policy']
    assert policy['allowed'] is True and policy['modules'] == MODULE_COUNT
    assert policy['sample_execution'] is False
    assert policy['scope'] == 'local_game_directory_only'
    return {'review_sha256': DEPLOY_SHA, 'status': value['status'],
            'movement_hz': 32, 'ai_dispatch_hz': 64, 'scene_actor_hz': 64}


def candidates():
    path = NPC / 'ROOT-NATIVE-REVIEW.json'
    lock(path, NPC_REVIEW_SHA, 'NPC native review')
    review = read(path)
    assert review['status'] == 'ACCEPTED_MOVEMENT32_AI64_LOCAL_CANDIDATE'
    assert review['candidate'] == 'candidate-r2'
    assert review['source_base'] == '10abeb34d7c133d6d782ec83de53153f257de926'
    assert review['menu_caps_verified'] == [64, 128, 256]
    assert review['short_full_checkpoint']['passed'] is True
    rounds = review['normal_adventure_host_measurements']
    assert [round_['fps'] for round_ in rounds] == [64, 128, 256]
    for round_ in rounds:
        assert 31 <= round_['movement_hz'] <= 33, round_['fps']
        assert 63 <= round_['ai_dispatch_hz'] <= 65, round_['fps']
        assert 63 <= round_['scene_actor_hz'] <= 65, round_['fps']
        assert all(30 <= value <= 32 for value in
                   round_['coordinate_interval_medians_ms'].values()), round_['fps']
    for flag in ('actual_coordinates_checked', 'no_qa_bypass_in_product',
                 'runtime_admission60s_and_hd_media_policy_preserved',
                 'flame502ms_preserved'):
        assert review[flag] is True, flag
    for flag in ('formal_client_modified', 'installer_built', 'cloud_changed'):
        assert review[flag] is False, flag
    assert review['reviewed_source']['accepted'] is True
    assert review['reviewed_source']['candidate'] == 'candidate-r2'
    build = review['build']
    assert build['status'] == 'CANDIDATE_BUILT_AND_LAB_PINNED'
    assert build['latest_detection_policy_preserved'] is True
    assert build['catalog_only_change'] == ['qqtfeatures.pyd']
    policy = build['strict_policy']
    assert policy['allowed'] is True and policy['modules'] == MODULE_COUNT
    assert policy['sample_execution'] is False
    assert policy['scope'] == 'local_game_directory_only'
    for rel, (source, digest, size) in REPLACEMENTS.items():
        lock(source, digest, 'candidate ' + rel)
        assert Path(source).stat().st_size == size, rel
        assert build['identities'][rel] == {'bytes': size, 'sha256': digest}, rel
    lock(CHECKER, CHECKER_SHA, 'candidate module checker')
    return {'review_sha256': NPC_REVIEW_SHA, 'status': review['status'],
            'movement_hz': 32, 'ai_dispatch_hz': 64, 'scene_actor_hz': 64,
            'checkpoint_passed': True, 'candidate': review['candidate']}


def baseline():
    receipt_path = BASELINE / 'receipts/stage.json'
    lock(receipt_path, BASE_STAGE_SHA, 'baseline stage receipt')
    lock(BASELINE / 'ROOT-STAGE-REVIEW.json', BASE_STAGE_SHA, 'baseline root review')
    receipt = read(receipt_path)
    assert receipt['status'] == 'PASS' and receipt['module_check'] == 'PASS'
    assert receipt['files'] == BASE_FILES and receipt['bytes'] == BASE_BYTES
    assert receipt['only_changes_vs_baseline'] == [
        'runtime/bin/qqt-launcher-core.exe',
        'runtime/client-patched/d3d8.dll',
        'runtime/client-patched/res/qqt-hd/index.bin']
    assert receipt['index_records'] == INDEX_RECORDS
    assert receipt['index_sha256'] == INDEX_SHA
    assert receipt['scale_counts'] == {'4x': FOUR_X_RECORDS, '2x_legacy': LEGACY_RECORDS}
    assert receipt['default_fps'] == 256 and receipt['options'] == [64, 128, 256]
    assert receipt['config']['gamecfg_sha256'] == GAMECFG_SHA
    for flag in ('installer_built', 'installed', 'game_started'):
        assert receipt[flag] is False, flag
    policy = receipt['strict_policy']
    assert policy['allowed'] is True and policy['modules'] == MODULE_COUNT
    assert policy['sample_execution'] is False
    assert policy['scope'] == 'local_game_directory_only'
    leaves_path = BASELINE / 'receipts/stage-leaves.json'
    lock(leaves_path, BASE_LEAVES_SHA, 'baseline manifest')
    rows = read(leaves_path)
    assert len(rows) == BASE_FILES
    assert len({row['path'] for row in rows}) == BASE_FILES
    assert sum(row['bytes'] for row in rows) == BASE_BYTES
    by_path = {row['path']: row for row in rows}
    assert by_path['runtime/client-patched/qqtfeatures.pyd']['sha256'] == BASE_PYD_SHA
    assert by_path['runtime/client-patched/qqtfeatures.pyd']['bytes'] == \
        REPLACEMENTS['runtime/client-patched/qqtfeatures.pyd'][2]
    assert by_path['runtime/bin/qqt-launcher-core.exe']['sha256'] == BASE_CORE_SHA
    assert by_path['runtime/bin/qqt-launcher-core.exe']['bytes'] == \
        REPLACEMENTS['runtime/bin/qqt-launcher-core.exe'][2]
    assert by_path['runtime/client-patched/d3d8.dll']['sha256'] == D3D8_SHA
    assert by_path['runtime/client-patched/res/qqt-hd/index.bin']['sha256'] == INDEX_SHA
    return rows


def expected(rows):
    """Independent expectation: old manifest plus the two reviewed candidates."""
    result = {}
    for row in rows:
        rel = relative(row['path'])
        if rel in REPLACEMENTS:
            source, digest, size = REPLACEMENTS[rel]
            lock(source, digest, 'candidate ' + rel)
            assert Path(source).stat().st_size == size, rel
            result[rel] = (size, digest)
        else:
            result[rel] = (row['bytes'], row['sha256'])
    assert len(result) == BASE_FILES
    assert sum(size for size, _ in result.values()) == BASE_BYTES
    return result


def assemble_assets():
    result = {}
    for rel, digest in ASSET_SOURCES.items():
        source = BASELINE / relative(rel)
        lock(source, digest, 'installer asset ' + rel)
        target = RELEASE / relative(rel)
        if target.exists():
            lock(target, digest, 'frozen asset ' + rel)
            result[rel] = 'kept'
        else:
            copy_into(source, target, RELEASE, digest, source.stat().st_size)
            result[rel] = 'copied'
    return result


def apply_replacements(rows):
    before = {row['path']: row['sha256'] for row in rows}
    applied = []
    for rel in ONLY_CHANGES:
        source, digest, size = REPLACEMENTS[rel]
        lock(source, digest, 'candidate ' + rel)
        path = STAGE / relative(rel)
        if path.exists():
            no_reparse(path)
            current = sha(path)
            if current == digest:
                assert path.stat().st_size == size, rel
                action = 'kept'
            else:
                assert current == before[rel], 'unknown replacement state: ' + rel
                copy_into(source, path, STAGE, digest, size)
                action = 'copied'
        else:
            copy_into(source, path, STAGE, digest, size)
            action = 'copied'
        applied.append({'path': rel, 'before': before[rel], 'after': digest,
                        'bytes': size, 'source': source, 'action': action})
    return applied


def scan():
    leaves = {}
    for root, dirs, files in os.walk(STAGE, followlinks=False):
        for name in dirs:
            guard_dir(Path(root) / name)
        for name in files:
            path = Path(root) / name
            rel = relative(path.relative_to(STAGE).as_posix())
            no_reparse(path)
            leaves[rel] = {'path': rel, 'bytes': path.stat().st_size, 'sha256': sha(path)}
    return leaves


def compare(leaves, expected_map):
    missing = set(expected_map) - set(leaves)
    extra = set(leaves) - set(expected_map)
    assert not missing, 'missing leaves: %d %s' % (len(missing), sorted(missing)[:3])
    assert not extra, 'unexpected leaves: %d %s' % (len(extra), sorted(extra)[:3])
    wrong = [rel for rel, (size, digest) in expected_map.items()
             if (leaves[rel]['bytes'], leaves[rel]['sha256']) != (size, digest)]
    assert not wrong, 'changed leaves: %d %s' % (len(wrong), sorted(wrong)[:3])
    assert len(leaves) == BASE_FILES
    assert sum(row['bytes'] for row in leaves.values()) == BASE_BYTES


def changed_leaves(leaves, rows):
    old = {row['path']: row['sha256'] for row in rows}
    changed = sorted(rel for rel in old if leaves[rel]['sha256'] != old[rel])
    assert changed == ONLY_CHANGES, changed
    return changed


def index_check(leaves):
    path = STAGE / 'runtime/client-patched/res/qqt-hd/index.bin'
    data = path.read_bytes()
    assert sha(path) == INDEX_SHA, 'merged index changed'
    assert data[:8] == b'QQTHDIM1'
    count = struct.unpack_from('<I', data, 8)[0]
    assert count == INDEX_RECORDS and len(data) == 12 + count * 80
    table = {row['path']: (row['bytes'], row['sha256']) for row in leaves.values()}
    keys, blobs, scales = set(), set(), Counter()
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
        assert rel in table, 'index blob missing: ' + blob
        assert width % logical_w == 0 and height % logical_h == 0, 'non-integral scale'
        assert width // logical_w == height // logical_h, 'anisotropic scale'
        factor = width // logical_w
        assert factor in (2, 4), 'unknown scale: ' + blob
        scales[factor] += 1
        assert table[rel][0] == 16 + width * height * 4, 'blob size mismatch: ' + blob
        assert table[rel][1] == blob[:-4], 'blob digest mismatch: ' + blob
        blobs.add(blob)
    assert scales == Counter({4: FOUR_X_RECORDS, 2: LEGACY_RECORDS}), scales
    assert len(blobs) == REFERENCED_BLOBS, len(blobs)
    return {'status': 'PASS', 'records': count, 'index_sha256': INDEX_SHA,
            'unique_source_keys': len(keys), 'referenced_blobs': len(blobs),
            'scale_counts': {'4x': scales[4], '2x_legacy': scales[2]},
            'blob_geometry_and_sha_checked': True}


def config_check():
    path = STAGE / 'runtime/client-patched/config/GameCFG.ini'
    data = path.read_bytes()
    assert data.count(b'limitfps=256') == 1, 'default frame limit changed'
    assert data.count(b'limitfps=') == 1, 'unexpected extra frame limit key'
    assert b'highResolutionClock=1' in data, 'high resolution clock changed'
    assert sha(path) == GAMECFG_SHA, 'GameCFG.ini changed'
    old = read(BASELINE / 'receipts/stage.json')
    assert old['default_fps'] == 256 and old['options'] == [64, 128, 256]
    return {'default_fps': 256, 'options': [64, 128, 256],
            'gamecfg_sha256': GAMECFG_SHA, 'high_resolution_clock': 1}


def module_check():
    lock(CHECKER, CHECKER_SHA, 'module checker')
    result = subprocess.run([str(CHECKER), '-client-root',
                             str(STAGE / 'runtime/client-patched')],
                            capture_output=True, timeout=900, creationflags=FLAGS)
    (RECEIPTS / 'stage-module-check.txt').write_bytes(result.stdout + result.stderr)
    parsed = json.loads(result.stdout.decode('utf-8-sig'))
    assert result.returncode == 0 and parsed['allowed'], parsed
    assert parsed['modules'] == MODULE_COUNT, parsed
    assert parsed['sample_execution'] is False, parsed
    assert parsed['scope'] == 'local_game_directory_only', parsed
    assert parsed['files'] <= 65536, parsed
    return parsed


def write_digests():
    entries = {}
    for path in sorted(RECEIPTS.glob('*.json')):
        if path.name != 'digests.json':
            entries[path.name] = {'bytes': path.stat().st_size, 'sha256': sha(path)}
    for path in sorted(RECEIPTS.glob('*.txt')):
        entries[path.name] = {'bytes': path.stat().st_size, 'sha256': sha(path)}
    write(RECEIPTS / 'digests.json', {'files': entries})


def prepare():
    detection_info, npc_info = detection(), candidates()
    publication_info, deploy_info = publication(), deploy()
    rows = baseline()
    expected_map = expected(rows)
    for name in ('build', 'artifacts', 'receipts'):
        (RELEASE / name).mkdir(parents=True, exist_ok=True)
    write(RECEIPTS / 'source-lock.json', {
        'status': 'LOCKED',
        'baseline_stage': str(BASELINE / 'stage'),
        'baseline_files': BASE_FILES, 'baseline_bytes': BASE_BYTES,
        'baseline_stage_receipt_sha256': BASE_STAGE_SHA,
        'baseline_manifest_sha256': BASE_LEAVES_SHA,
        'npc_review_sha256': NPC_REVIEW_SHA,
        'npc_status': npc_info['status'],
        'publication': publication_info, 'local_deploy': deploy_info,
        'detection': detection_info,
        'replacement_sources': {rel: {'source': source, 'sha256': digest, 'bytes': size}
                                for rel, (source, digest, size) in REPLACEMENTS.items()},
        'module_checker_sha256': CHECKER_SHA,
        'index_sha256': INDEX_SHA, 'index_records': INDEX_RECORDS,
        'installer_assets': ASSET_SOURCES,
    })
    write(RECEIPTS / 'stage.json', {'status': 'PREPARING', 'files': 0, 'bytes': 0,
                                    'at_utc': datetime.now(timezone.utc).isoformat()})
    assets = assemble_assets()
    counts = Counter()
    for row in rows:
        rel = relative(row['path'])
        if rel in REPLACEMENTS:
            counts['deferred'] += 1
            continue
        source = BASELINE / 'stage' / rel
        assert source.is_file() and source.stat().st_size == row['bytes'], rel
        mutable = rel.startswith('configs/') or Path(rel).suffix.lower() in MUTABLE
        counts[place(source, rel, row['sha256'], row['bytes'], not mutable)] += 1
    applied = apply_replacements(rows)
    leaves = scan()
    compare(leaves, expected_map)
    changed = changed_leaves(leaves, rows)
    index, config = index_check(leaves), config_check()
    write(RECEIPTS / 'diff-leaves.json', applied)
    write(RECEIPTS / 'stage-leaves.json', [leaves[key] for key in sorted(leaves)])
    write(RECEIPTS / 'index-verify.json', index)
    stage = {
        'status': 'STAGE_READY', 'files': len(leaves),
        'bytes': sum(row['bytes'] for row in leaves.values()),
        'baseline_files': BASE_FILES, 'baseline_bytes': BASE_BYTES,
        'unchanged_baseline_leaves': BASE_FILES - len(ONLY_CHANGES),
        'only_changes_vs_baseline': changed,
        'replacements': applied, 'assembly': dict(counts), 'assets': assets,
        'index_records': INDEX_RECORDS, 'index_sha256': INDEX_SHA,
        'scale_counts': index['scale_counts'], 'config': config,
        'detection': detection_info, 'npc': npc_info,
        'stage_leaves_sha256': sha(RECEIPTS / 'stage-leaves.json'),
        'module_check': 'pending', 'installer_built': False,
        'installed': False, 'game_started': False,
        'at_utc': datetime.now(timezone.utc).isoformat(),
    }
    write(RECEIPTS / 'stage.json', stage)
    print('STAGE-READY files=%d bytes=%d index=%d stage=%s' %
          (stage['files'], stage['bytes'], INDEX_RECORDS, STAGE), flush=True)
    strict = module_check()
    stage['status'] = 'PASS'
    stage['module_check'] = 'PASS'
    stage['strict_policy'] = strict
    write(RECEIPTS / 'stage.json', stage)
    write_digests()
    print(json.dumps({'status': 'STAGE_PASS', 'stage': str(STAGE),
                      'files': stage['files'], 'bytes': stage['bytes'],
                      'only_changes': changed, 'index_records': INDEX_RECORDS,
                      'strict_policy': strict, 'installer_built': False,
                      'installed': False}, ensure_ascii=False, indent=2), flush=True)


def verify():
    detection(), candidates(), publication(), deploy()
    rows = baseline()
    expected_map = expected(rows)
    leaves = scan()
    compare(leaves, expected_map)
    changed = changed_leaves(leaves, rows)
    stage = read(RECEIPTS / 'stage.json')
    assert stage['status'] == 'PASS' and stage['module_check'] == 'PASS'
    assert stage['files'] == BASE_FILES and stage['bytes'] == BASE_BYTES
    assert stage['only_changes_vs_baseline'] == changed
    leaves_path = RECEIPTS / 'stage-leaves.json'
    assert stage['stage_leaves_sha256'] == sha(leaves_path)
    receipt = {row['path']: (row['bytes'], row['sha256']) for row in read(leaves_path)}
    assert receipt == expected_map, 'stage-leaves receipt does not match locked inputs'
    diff = read(RECEIPTS / 'diff-leaves.json')
    assert [row['path'] for row in diff] == ONLY_CHANGES
    old = {row['path']: row['sha256'] for row in rows}
    for row in diff:
        assert row['before'] == old[row['path']]
        assert row['after'] == REPLACEMENTS[row['path']][1]
        assert row['bytes'] == REPLACEMENTS[row['path']][2]
    index, config, strict = index_check(leaves), config_check(), module_check()
    result = {'status': 'PASS', 'files': len(leaves),
              'bytes': sum(row['bytes'] for row in leaves.values()),
              'index': index, 'config': config, 'strict_policy': strict,
              'baseline_manifest_sha256': BASE_LEAVES_SHA,
              'npc_review_sha256': NPC_REVIEW_SHA,
              'stage_leaves_sha256': stage['stage_leaves_sha256'],
              'at_utc': datetime.now(timezone.utc).isoformat()}
    write(RECEIPTS / 'verify.json', result)
    write_digests()
    print(json.dumps(result, ensure_ascii=False, indent=2), flush=True)


def frozen_assets():
    locked = {}
    for rel, digest in ASSET_SOURCES.items():
        locked[rel] = lock(RELEASE / relative(rel), digest, 'frozen installer asset ' + rel)
    assert ISCC.is_file(), ISCC
    return locked


def compile_installer():
    rows = baseline()
    expected_map = expected(rows)
    stage = read(RECEIPTS / 'stage.json')
    assert stage['status'] == 'PASS' and stage['module_check'] == 'PASS'
    assert stage['files'] == BASE_FILES and stage['bytes'] == BASE_BYTES
    assert stage['only_changes_vs_baseline'] == ONLY_CHANGES
    leaves_path = RECEIPTS / 'stage-leaves.json'
    assert stage['stage_leaves_sha256'] == sha(leaves_path)
    receipt = {row['path']: (row['bytes'], row['sha256']) for row in read(leaves_path)}
    assert receipt == expected_map, 'stage receipt no longer matches locked inputs'
    policy = stage['strict_policy']
    assert policy['allowed'] is True and policy['modules'] == MODULE_COUNT
    assert policy['sample_execution'] is False
    assert policy['scope'] == 'local_game_directory_only'
    for rel, (source, digest, size) in REPLACEMENTS.items():
        lock(STAGE / relative(rel), digest, 'staged ' + rel)
        assert (STAGE / relative(rel)).stat().st_size == size
    assert sha(STAGE / 'runtime/client-patched/res/qqt-hd/index.bin') == INDEX_SHA
    config_check()
    diff = read(RECEIPTS / 'diff-leaves.json')
    assert [row['path'] for row in diff] == ONLY_CHANGES
    assert (RECEIPTS / 'stage-module-check.txt').is_file()
    assets = frozen_assets()
    artifacts, build = RELEASE / 'artifacts', RELEASE / 'build'
    assert artifacts.is_dir() and build.is_dir(), 'run prepare before compile'
    output = artifacts / (OUTPUT + '.exe')
    targets = (output, build / 'compiler-args.json', build / 'iscc.log',
               build / 'iscc.err', build / 'iscc.pid', RECEIPTS / 'compiler.json')
    for target in targets:
        assert not target.exists(), 'refuse to overwrite: %s' % target
    arguments = [
        str(ISCC), '/DStageDir=' + str(STAGE), '/DArtifactDir=' + str(artifacts),
        '/DChineseMessages=' + str(RELEASE / 'scripts/ChineseSimplified.isl'),
        '/DAppVersion=' + APP_VERSION, '/DAppDisplayVersion=' + APP_DISPLAY,
        '/DOutputBaseFilename=' + OUTPUT, '/DInstallerCompression=lzma2/max',
        '/DInstallerDictionarySize=32768', '/DInstallerBlockThreads=1',
        str(RELEASE / 'scripts/QQTang-Client-Setup-20261104.iss'),
    ]
    write(build / 'compiler-args.json', arguments)
    started = time.monotonic()
    with (build / 'iscc.log').open('wb') as log, (build / 'iscc.err').open('wb') as err:
        process = subprocess.Popen(arguments, cwd=RELEASE, stdout=log, stderr=err,
                                   creationflags=FLAGS)
        (build / 'iscc.pid').write_text(str(process.pid), encoding='ascii')
        code = process.wait()
    size = output.stat().st_size if output.exists() else 0
    result = {
        'exit_code': code, 'elapsed_s': round(time.monotonic() - started, 3),
        'output': str(output), 'bytes': size,
        'sha256': sha(output) if size else None, 'installer_executed': False,
        'single_file': size > 0,
        'note': 'No size cap is applied; report the real compressed size for review.',
        'stage_receipt_sha256': sha(RECEIPTS / 'stage.json'),
        'stage_leaves_sha256': stage['stage_leaves_sha256'],
        'installer_assets': assets,
        'compiler_args': str(build / 'compiler-args.json'),
        'log': str(build / 'iscc.log'), 'stderr_log': str(build / 'iscc.err'),
        'pid': str(build / 'iscc.pid'),
        'at_utc': datetime.now(timezone.utc).isoformat(),
    }
    write(RECEIPTS / 'compiler.json', result)
    assert code == 0 and size > 0, 'ISCC failed: exit code %s' % code
    with output.open('rb') as stream:
        assert stream.read(2) == b'MZ'
    print(json.dumps(result, ensure_ascii=False), flush=True)


if __name__ == '__main__':
    raise SystemExit(
        'withdrawn 2026-11-08: the NPC32 full-HD package was rolled back with the '
        'full character/monster HD set; this packager must not build a withdrawn HD '
        'installer. See docs/qa/character-hd-withdrawal-20261108.md.')
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=('prepare', 'verify', 'compile'))
    action = parser.parse_args().action
    if action == 'prepare':
        prepare()
    elif action == 'verify':
        verify()
    else:
        compile_installer()
