#!/usr/bin/env python3
"""Check mandatory runtime files independently of the generated manifest."""
import argparse
import configparser
import hashlib
import importlib.util
import json
import re
import stat
import struct
import sys
from pathlib import Path
from retired_login_art import check_absent, SOURCE_KEYS
from currency_atlas import MONEY_ATLAS, MONEY_ORIGINAL_SHA256


PRACTICE_RUNTIME_FILES = ('Client.exe', 'qqtfeatures.pyd', 'qqt-practice-rules.exe')
NETDIAG_FILES = ('qqt-netdiag.exe', 'qqt-socket-observation-read.exe',
                 '启动诊断工具.cmd', '普通模式-不启动游戏.cmd', 'README-玩家.txt')
NETDIAG_REQUIRED = tuple('tools/netdiag/' + name for name in (*NETDIAG_FILES, 'netdiag-build.json'))
FEATURE_UI_MODULES = ('uiRoom', 'uiMain', 'uiShop', 'uiGame', 'uiSelRoom',
                      'uiLogin', 'uiLogo', 'uiSelSect')
ADVENTURE_PATCH_NAMES = frozenset((
    'client-bubble-selfexplode.py', 'client-region-wall21.py',
    'client-trap-selfauthority.py', 'client-adventure-selfharm.py',
    'client-monster-smooth.py',
))


def composed_feature_payload(patcher, scripts):
    """Append only explicitly pinned fragments; retain the original suffix verifier."""
    original = patcher.payload_for
    manifest = scripts / 'feature-ui-appends.json'
    if not manifest.exists():
        return original
    appends = json.loads(manifest.read_text(encoding='utf-8'))
    if not isinstance(appends, dict) or not set(appends) <= set(FEATURE_UI_MODULES):
        raise ValueError('Unknown UI append module')
    suffixes = {}
    for name, entries in appends.items():
        if not isinstance(entries, list) or not 0 < len(entries) <= 16:
            raise ValueError('Invalid UI append list')
        seen, suffix = set(), b''
        for item in entries:
            if not isinstance(item, dict):
                raise ValueError('Invalid UI append entry')
            relative = item.get('input_path', '')
            pattern = r'feature-ui-appends/' + name + r'/[A-Za-z0-9_]+_fragment\.py'
            if not isinstance(relative, str) or not re.fullmatch(pattern, relative) or relative in seen:
                raise ValueError('Invalid or duplicate UI append path')
            seen.add(relative)
            path = scripts / relative
            if not path.resolve().is_relative_to(scripts.resolve()):
                raise ValueError('UI append escaped input directory')
            content = path.read_bytes()
            if hashlib.sha256(content).hexdigest() != item.get('sha256'):
                raise ValueError('UI append source hash mismatch')
            # Match the existing local fragment installers' encoding and order.
            text = content.decode('utf-8').replace('\r\n', '\n').replace('\r', '\n')
            suffix += b'\n' + patcher.ascii_gbk_source(text.replace('coding: utf-8', 'coding: ascii')).encode('ascii')
        suffixes[name] = suffix
    return lambda source: original(source) + suffixes.get(source.stem, b'')


def verify_feature_ui(client, feature_ui_source=None):
    """Compare the actual Python 2.3 execution suffix against this release's source."""
    scripts = Path(__file__).resolve().parent
    selected_scripts = Path(feature_ui_source) if feature_ui_source is not None else scripts
    helpers = scripts.parent / 'build-assets/pytools'
    # Use the same versioned parser as the builder; no global dependency install.
    old_path = list(sys.path)
    sys.path.insert(0, str(helpers))
    try:
        spec = importlib.util.spec_from_file_location('release_feature_ui',
            selected_scripts / 'patch-python23-feature-ui.py')
        patcher = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(patcher)
        patcher.payload_for = composed_feature_payload(patcher, selected_scripts)
        for name in FEATURE_UI_MODULES:
            patcher.verify(client / 'res/uiRes' / (name + '.pyc'),
                           selected_scripts / 'feature-ui' / (name + '.py'))
    finally:
        sys.path[:] = old_path
    return {'modules': list(FEATURE_UI_MODULES),
            'verification': 'actual Python 2.3 execution suffix equals selected source',
            'native_gameplay_tested': False}



FROZEN_PYC_NAMES = frozenset(('map/mapDesc.pyc', 'object/commodityCFG.pyc', 'object/itemCFG.pyc',
    *('res/uiRes/' + name + '.pyc' for name in (
        'levelCFG', 'uiConst', 'uiFunc', 'uiGame', 'uiLogin', 'uiLogo', 'uiMain',
        'uiRoom', 'uiSelRoom', 'uiSelSect', 'uiShop', 'uiTemplate', 'uiWeb'))))


def verify_frozen_feature_ui(client, review_path, review_sha256, manifest_rows):
    """Check the complete independently approved PYC bytes; never rebuild them."""
    if not isinstance(review_sha256, str) or not re.fullmatch('[0-9a-f]{64}', review_sha256):
        raise ValueError('Frozen UI requires a full external review SHA256')
    def regular(path):
        for item in (path, *path.parents):
            info = item.lstat()
            if stat.S_ISLNK(info.st_mode) or getattr(info, 'st_file_attributes', 0) & 0x400:
                raise ValueError('Frozen UI link/reparse path refused: ' + str(item))
        info = path.stat()
        if not stat.S_ISREG(info.st_mode) or info.st_ino <= 0 or info.st_nlink != 1:
            raise ValueError('Frozen UI input must be a regular file with its own known identity')
    path = Path(review_path)
    regular(path)
    if path.stat().st_size > 1024 * 1024:
        raise ValueError('Frozen UI review is too large')
    raw = path.read_bytes()
    if hashlib.sha256(raw).hexdigest() != review_sha256:
        raise ValueError('Frozen UI review pin changed')
    def unique(pairs):
        out = {}
        for key, value in pairs:
            if key in out:
                raise ValueError('Duplicate frozen UI review key')
            out[key] = value
        return out
    def invalid(value):
        raise ValueError('Nonfinite frozen UI review value: ' + value)
    review = json.loads(raw.decode('utf-8-sig'), object_pairs_hook=unique, parse_constant=invalid)
    if (review.get('schema') != 'qqt-frozen-approved-PYC-exact-rows/v1' or
            review.get('count') != 16 or
            review.get('resource_rows_relative_to') != 'runtime/client-patched' or
            review.get('source_compilation_or_PYC_rewrite_allowed') is not False):
        raise ValueError('Wrong frozen UI approval contract')
    rows = {}
    for item in review['rows']:
        name = item.get('relative_path')
        if (name not in FROZEN_PYC_NAMES or name in rows or
                type(item.get('bytes')) is not int or item['bytes'] <= 0 or
                not isinstance(item.get('sha256'), str) or
                not re.fullmatch('[0-9a-f]{64}', item['sha256'])):
            raise ValueError('Invalid or duplicate frozen UI identity')
        rows[name] = item
    actual_names = {p.relative_to(client).as_posix() for p in client.rglob('*')
                    if p.is_file() and p.suffix.lower() == '.pyc'}
    manifest_names = {name[len('runtime/client-patched/'):] for name in manifest_rows
                      if name.startswith('runtime/client-patched/') and name.lower().endswith('.pyc')}
    if set(rows) != FROZEN_PYC_NAMES or actual_names != set(rows) or manifest_names != set(rows):
        raise ValueError('Frozen UI actual/manifest inventory must equal the approved 16 PYC')
    for name, item in rows.items():
        file = client / name
        regular(file)
        before = file.stat()
        content = file.read_bytes()
        after = file.stat()
        expected = {'path': 'runtime/client-patched/' + name,
                    'size': item['bytes'], 'sha256': item['sha256']}
        if (any(getattr(before, k) != getattr(after, k) for k in
                ('st_dev', 'st_ino', 'st_mode', 'st_nlink', 'st_size', 'st_mtime_ns', 'st_ctime_ns')) or
                len(content) != item['bytes'] or hashlib.sha256(content).hexdigest() != item['sha256'] or
                manifest_rows.get(expected['path']) != expected):
            raise ValueError('Frozen UI bytes/manifest changed: ' + name)
    regular(path)
    if hashlib.sha256(path.read_bytes()).hexdigest() != review_sha256:
        raise ValueError('Frozen UI review changed during verification')
    return {'modules': sorted(rows), 'review_sha256': review_sha256, 'file_count': 16,
            'verification': 'complete actual PYC bytes equal pinned independent resource approval',
            'source_regenerated': False, 'native_gameplay_tested': False}


def verify_settlement_wallet(client, evidence):
    """Reject an old match-end addition, stale evidence or a mismatched continuation."""
    old_path = list(sys.path)
    sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'build-assets/pytools'))
    try:
        import pefile
    finally:
        sys.path[:] = old_path
    data = (client / 'Client.exe').read_bytes()
    digest = hashlib.sha256(data).hexdigest()
    if (evidence.get('path') != 'runtime/client-patched/Client.exe' or
            evidence.get('metadata_path') != 'runtime/client-patched/Client.tp-free.json' or
            evidence.get('hook_rva') != '0x1A2D98' or
            evidence.get('after_sha256') != digest or
            evidence.get('metadata_sha256') != digest):
        raise ValueError('Settlement wallet receipt does not match the final Client.exe')
    metadata = json.loads((client / 'Client.tp-free.json').read_text(encoding='utf-8'))
    if metadata.get('sha256') != digest:
        raise ValueError('Settlement wallet TP-free metadata has a stale executable hash')
    guards = {
        0x1A2D53: '83bed0070000000f84e100000083bee06e0500030f84d4000000',
        0x1A2D6D: '8b8ed4070000668b872803000003cb50e8411fe6ff84c00f84b7000000',
        0x1A2D8A: '8b8ed0070000ffb79c0300008b01',
        0x1A2D98: '83c404',
        0x1A2D9B: 'a104af7f0033db8d55e8895de88b08526808a9790050ff5114',
    }
    with pefile.PE(data=data, fast_load=True) as image:
        if (image.FILE_HEADER.Machine != 0x14c or image.OPTIONAL_HEADER.Magic != 0x10b
                or image.OPTIONAL_HEADER.ImageBase != 0x400000):
            raise ValueError('Settlement wallet requires the retail x86 Client.exe')
        for rva, expected in guards.items():
            expected = bytes.fromhex(expected)
            if image.get_data(rva, len(expected)) != expected:
                raise ValueError('Settlement wallet dispatch/continuation mismatch at 0x%X' % rva)
    return {'hook_rva': evidence['hook_rva'], 'final_client_sha256': digest,
            'verification': 'patched dispatch and all continuation signatures; no game started'}


def verify_adventure_runtime(client):
    """Require the complete binary payloads even if a manifest omits a patch."""
    spec = importlib.util.spec_from_file_location('adventure_release_audit',
        Path(__file__).with_name('audit-adventure-six.py'))
    audit = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(audit)
    report = audit.audit(client / 'Client.exe')
    missing = [name for name, installed in report['client_patch_checks'].items() if not installed]
    if missing:
        raise ValueError('Client.exe lacks required adventure payloads: ' + ', '.join(missing))
    spec = importlib.util.spec_from_file_location('secondary_route_release_audit',
        Path(__file__).with_name('audit-real-secondary-route-hooks.py'))
    routes = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(routes)
    routes.audit(client / 'Client.exe')
    features = (client / 'qqtfeatures.pyd').read_bytes()
    if b'real_secondary_status\0' not in features:
        raise ValueError('qqtfeatures.pyd lacks the real-secondary route interface')
    # The native installer owns a strict full-cave allowlist. Merely shipping
    # its route export is insufficient: an older module refuses the keyboard
    # timer layout and leaves all 90 practice/latency hooks uninstalled.
    bubble = audit.module('client-bubble-selfexplode')
    cave = (client / 'Client.exe').read_bytes()[bubble.CAVE_VA-bubble.IMAGE_BASE:
                                                bubble.CAVE_VA-bubble.IMAGE_BASE+bubble.CAVE_SPAN]
    cave_digest = hashlib.sha256(cave).hexdigest()
    if cave_digest.encode('ascii') + b'\0' not in features:
        raise ValueError('qqtfeatures.pyd does not recognize the installed bubble timer layout')
    return {'client_patch_checks': report['client_patch_checks'],
            'bubble_memory': report['bubble_memory'], 'route_hook_sites_compatible': True,
            'native_bubble_layout_sha256': cave_digest,
            'gameplay_acceptance': 'static payload and hook checks only'}


def verify_gameplay_evidence(evidence, client_digest):
    if evidence.get('client_sha256') != client_digest:
        raise ValueError('Client gameplay-patch evidence has a stale executable hash')
    patches = evidence.get('patches', [])
    names = [patch.get('name') for patch in patches]
    if len(names) != len(set(names)):
        raise ValueError('Duplicate gameplay-patch evidence')
    if not ADVENTURE_PATCH_NAMES <= set(names):
        raise ValueError('Missing required gameplay-patch evidence: ' +
                         ', '.join(sorted(ADVENTURE_PATCH_NAMES - set(names))))
    if any(patch.get('status') != 'applied_and_signature_verified' for patch in patches
           if patch.get('name') in ADVENTURE_PATCH_NAMES):
        raise ValueError('Unverified required gameplay-patch evidence')


def verify_practice_runtime(client):
    """Reject incomplete practice updates even when the manifest is consistent."""
    for name in PRACTICE_RUNTIME_FILES:
        path = client / name
        if not path.is_file() or not path.stat().st_size:
            raise ValueError('Missing or empty practice runtime file: ' + name)
    features = (client / 'qqtfeatures.pyd').read_bytes()
    helper_name = 'qqt-practice-rules.exe'.encode('utf-16-le')
    if b'QPR1' not in features or helper_name not in features:
        raise ValueError('qqtfeatures.pyd lacks the QPR1 practice recipe interface')
    script = Path(__file__).resolve().parents[1] / 'deployment/9yue15/runtime/patches/client-adventure-selfharm.py'
    spec = importlib.util.spec_from_file_location('practice_selfharm', script)
    selfharm = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(selfharm)
    data = (client / 'Client.exe').read_bytes()
    # Check full cave bodies before the hook readers, which require enough
    # bytes for their fixed offsets. A legacy JMP alone also accepts cave B's
    # crashing MOV; the current payload uses LEA and checks the rule pointer.
    if not (selfharm.has_current_caves(data) and selfharm.is_patched(data)
            and selfharm.is_patched_b(data) and selfharm.is_patched_c(data)):
        raise ValueError('Client.exe lacks the current adventure selfharm hooks/caves (cave B LEA fix)')
    return {'recipe_protocol': 'QPR1', 'selfharm_caves_current': True}


BUILTIN_HD_INDEXES = ('internal/game/adventureicons/resources/res/qqt-hd/index.bin',
                     'internal/game/staffbadges/resources/res/qqt-hd/index.bin',
                     'assets/events-ui/resources/res/qqt-hd/index.bin')


def verify_events_runtime(client, manifest_rows=None):
    """Require native artwork, HD mappings and their receipt in the final package."""
    spec = importlib.util.spec_from_file_location('events_release_assets',
        Path(__file__).with_name('install-events-assets.py'))
    events = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(events)
    receipt = events.verify(client)
    task_spec = importlib.util.spec_from_file_location('task_release_assets', Path(__file__).with_name('install-task-ui-assets.py'))
    task_assets = importlib.util.module_from_spec(task_spec)
    task_spec.loader.exec_module(task_assets)
    task_files = task_assets.stage(client, check=True)
    lucky_spec = importlib.util.spec_from_file_location('lucky_release_assets', Path(__file__).with_name('install-lucky-ui-assets.py'))
    lucky = importlib.util.module_from_spec(lucky_spec)
    lucky_spec.loader.exec_module(lucky)
    lucky_files = lucky.stage(client, check=True)
    expected = set(lucky_files) | set(receipt['files']) | {events.INDEX, events.RECEIPT, 'config/HDUI.ini'} | {'object/ui/task/' + name for name in task_files}
    if manifest_rows is not None:
        missing = sorted('runtime/client-patched/' + relative for relative in expected
                         if 'runtime/client-patched/' + relative not in manifest_rows)
        if missing:
            raise ValueError('Required events resource omitted from release manifest: ' + missing[0])
    return {'manifest_sha256': receipt['manifest_sha256'],
            'event_frames': receipt['event_frames'],
            'required_files': len(expected), 'logical_canvas': receipt['logical_canvas'],
            'runtime_acceptance': 'resource and index validation only'}


def hd_index_records(data):
    """Return the 80-byte records of a QQTHDIM1 index."""
    if len(data) < 12 or data[:8] != b'QQTHDIM1':
        raise ValueError('Invalid HD index header')
    count = int.from_bytes(data[8:12], 'little')
    if len(data) != 12 + count * 80:
        raise ValueError('Invalid HD index record count')
    records = [data[offset:offset + 80] for offset in range(12, len(data), 80)]
    if len({record[:32] for record in records}) != count:
        raise ValueError('Duplicate HD index source key')
    return set(records)


def authored_hd_records(workspace=None):
    """Read only hash-pinned authored item planes, never trust package extras."""
    import zipfile
    workspace = workspace or Path(__file__).resolve().parents[1]
    archive_root = (workspace / 'build-assets/resource-cache/item-zips').resolve()
    packs = json.loads((workspace / 'internal/game/authoreditemassets/manifest.json').read_text('utf-8'))
    records = set()
    for pack in packs:
        name = pack['archive']
        if '\\' in name or ':' in name or '..' in Path(name).parts or Path(name).is_absolute():
            raise ValueError('Unsafe authored archive path')
        archive = (archive_root / name).resolve()
        if not archive.is_relative_to(archive_root):
            raise ValueError('Authored archive escapes its source root')
        if hashlib.sha256(archive.read_bytes()).hexdigest() != pack['sha256']:
            raise ValueError('Authored archive checksum: ' + name)
        with zipfile.ZipFile(archive) as stream:
            data = stream.read('payload/HDIndex.bin')
        if hashlib.sha256(data).hexdigest() != pack['files']['HDIndex.bin']:
            raise ValueError('Authored HD index checksum: ' + name)
        records |= hd_index_records(data)
    return records


def builtin_hd_records():
    workspace = Path(__file__).resolve().parents[1]
    records = set()
    for relative in BUILTIN_HD_INDEXES:
        records |= hd_index_records((workspace / relative).read_bytes())
    spec = importlib.util.spec_from_file_location('original_pet_archives', Path(__file__).with_name('original_pet_archives.py'))
    assets = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(assets)
    read_resource, DEST = assets.read_resource, assets.DEST
    index = json.loads((DEST / 'index.json').read_text('utf-8'))
    records |= authored_hd_records(workspace)
    lucky_spec = importlib.util.spec_from_file_location('lucky_hd_assets', Path(__file__).with_name('install-lucky-ui-assets.py'))
    lucky = importlib.util.module_from_spec(lucky_spec)
    lucky_spec.loader.exec_module(lucky)
    records |= hd_index_records(lucky.plan()[1])
    for group in ('hellfire', 'camel', 'felines', 'starfleece'):
        for name in index.get(group, {}):
            if name == 'res/qqt-hd/index.bin' or name.startswith('feline-index-'):
                records |= hd_index_records(read_resource(group, name))
    return records


def verify_merged_hd(client, evidence, reviewed, builtin=None):
    """Require the pinned UI planes plus every embedded pet, badge and event plane."""
    check_absent(client)
    ui = set()
    for frame in reviewed['frames']:
        if bytes.fromhex(frame['source_key']) in SOURCE_KEYS:
            raise ValueError('Retired login art in reviewed HD manifest')
        if frame.get('hd_file_sha256'):
            ui.add(bytes.fromhex(frame['source_key']) + struct.pack('<4I',
                   *frame['logical_size'], *frame['physical_size']) +
                   bytes.fromhex(frame['hd_file_sha256']))
    original = b'QQTHDIM1' + struct.pack('<I', len(ui)) + b''.join(sorted(ui))
    original_sha = hashlib.sha256(original).hexdigest()
    if (original_sha != reviewed['index_sha256']
            or original_sha != evidence.get('source_index_sha256', evidence['index_sha256'])
            or len(ui) != evidence.get('source_index_records', evidence['index_records'])):
        raise ValueError('Original UI index differs from reviewed evidence')
    # Keep the original source evidence pinned; independently derive the
    # reviewed output change instead of accepting arbitrary extra HD records.
    spec = importlib.util.spec_from_file_location('lobby_billboard_cleanup',
                Path(__file__).with_name('clean-lobby-billboard.py'))
    cleaner = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(cleaner)
    old = [record for record in ui if record[:32].hex() == cleaner.OLD_KEY]
    if old:
        if len(old) != 1 or old[0][48:].hex() != cleaner.OLD_HD:
            raise ValueError('Unknown original lobby HD mapping')
        if hashlib.sha256((client / cleaner.RESOURCE).read_bytes()).hexdigest() != cleaner.NEW_NATIVE:
            raise ValueError('Unused lobby billboard cleanup is missing')
        ui.remove(old[0])
        ui.add(old[0][:48] + bytes.fromhex(cleaner.NEW_HD))
        ui.add(bytes.fromhex(cleaner.NEW_KEY) + old[0][32:48] + bytes.fromhex(cleaner.NEW_HD))
    output_ui = b'QQTHDIM1' + struct.pack('<I', len(ui)) + b''.join(sorted(ui))
    if (evidence['index_sha256'] != hashlib.sha256(output_ui).hexdigest()
            or evidence['files'].get('res/qqt-hd/index.bin') != evidence['index_sha256']
            or evidence['index_records'] != len(ui)):
        raise ValueError('Staged UI index differs from reviewed output changes')
    builtin = builtin_hd_records() if builtin is None else builtin
    expected = ui | builtin
    actual = hd_index_records((client / 'res/qqt-hd/index.bin').read_bytes())
    # Old releases remain valid. Once any retail gold key is installed, require
    # all three exact reviewed 4x mappings and their original native resource.
    spec = importlib.util.spec_from_file_location('native_gold_bubble_hd',
                Path(__file__).with_name('stage-native-gold-bubble-hd.py'))
    gold = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(gold)
    gold_records = set()
    if any(row[:32] in gold.SOURCE_KEYS for row in actual):
        gold.verify_native(client)
        gold_records = set(gold.art_records()[0].values())
        expected |= gold_records
    if actual != expected:
        raise ValueError('Merged HD index differs from reviewed UI and builtin records')
    pixel_names = set()
    for record in actual:
        lw, lh, width, height = struct.unpack_from('<4I', record, 32)
        scale = 4 if record in gold_records else 2
        if min(lw, lh) <= 0 or (width, height) != (lw * scale, lh * scale) or max(width, height) > 8192:
            raise ValueError('Invalid merged HD dimensions')
        digest = record[48:80].hex()
        pixel_names.add(digest + '.bin')
        path = client / 'res/qqt-hd/pixels' / (digest + '.bin')
        blob = path.read_bytes()
        if (len(blob) != 16 + width * height * 4 or blob[:8] != b'QTHDPIX1'
                or struct.unpack_from('<2I', blob, 8) != (width, height)
                or hashlib.sha256(blob).hexdigest() != digest):
            raise ValueError('Merged HD pixel checksum/size mismatch: ' + digest)
    master_index = client / 'res/qqt-hd/masters/index.bin'
    expected_names = set(pixel_names)
    if master_index.is_file():
        # compose(check=True) below independently rebuilds every master record
        # and verifies the corresponding shared plane from the reviewed inputs.
        expected_names.update(row[48:80].hex() + '.bin' for row in hd_index_records(master_index.read_bytes()))
    if {p.name for p in (client / 'res/qqt-hd/pixels').glob('*.bin')} != expected_names:
        raise ValueError('Unexpected merged HD pixel files')
    return {'combined_index_records': len(actual), 'combined_pixel_files': len(pixel_names)}


def verify_window_title(client):
    version = (Path(__file__).resolve().parents[1] / 'VERSION').read_text('utf-8').strip()
    title = '堂屿旧梦v' + version.removesuffix('.0').removesuffix('.0')
    features = (client / 'qqtfeatures.pyd').read_bytes()
    if (title + '\0').encode('utf-16-le') not in features:
        raise ValueError('Native window title does not match VERSION: ' + title)
    return {'window_title': title}


def verify_netdiag(root, source_revision, product_version):
    directory = root / 'tools/netdiag'
    receipt = json.loads((directory / 'netdiag-build.json').read_text(encoding='utf-8-sig'))
    if (receipt.get('schema_version') != 1 or receipt.get('source_revision') != source_revision
            or not re.fullmatch(r'[0-9a-f]{40}', source_revision)
            or receipt.get('version') != product_version):
        raise ValueError('Diagnostic build source/version differs from release')
    if set(receipt.get('files', {})) != set(NETDIAG_FILES):
        raise ValueError('Diagnostic receipt has missing or unexpected files')
    for name in NETDIAG_FILES:
        data = (directory / name).read_bytes()
        row = receipt['files'][name]
        if not data or len(data) != row['size'] or hashlib.sha256(data).hexdigest() != row['sha256']:
            raise ValueError('Diagnostic file mismatch: ' + name)
        if name.endswith('.exe'):
            offset = struct.unpack_from('<I', data, 0x3c)[0] if len(data) >= 64 else len(data)
            if (data[:2] != b'MZ' or offset + 6 > len(data)
                    or data[offset:offset + 4] != b'PE\0\0'
                    or struct.unpack_from('<H', data, offset + 4)[0] != 0x14c):
                raise ValueError('Diagnostic executable must be Windows x86: ' + name)
    helper_hash = receipt['files']['qqt-socket-observation-read.exe']['sha256']
    executable = (directory / 'qqt-netdiag.exe').read_bytes()
    if (receipt.get('helper_sha256') != helper_hash or helper_hash.encode('ascii') not in executable
            or source_revision.encode('ascii') not in executable):
        raise ValueError('Diagnostic executable is not bound to this reader/source')
    return {'source_revision': source_revision, 'version': product_version,
            'verified_files': len(NETDIAG_FILES), 'reader_bound': True}


def verify_required_files(root, required):
    for name in required:
        path = root / name
        if not path.is_file(): raise ValueError('Missing required client file: ' + name)
        if (not path.stat().st_size and path.suffix != '.log'
                and name != 'runtime/client-patched/playCG'):
            raise ValueError('Empty required client file: ' + name)
        if name == 'runtime/client-patched/playCG':
            with path.open('rb'):
                pass


def verify_expired_milk(client):
    spec = importlib.util.spec_from_file_location('expired_milk', Path(__file__).with_name('stage-expired-milk.py'))
    milk = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(milk)
    return milk.verify(client)


def verify_laxative_duration(client):
    spec = importlib.util.spec_from_file_location('laxative_duration',
        Path(__file__).with_name('stage-laxative-duration.py'))
    laxative = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(laxative)
    return laxative.verify(client)


def verify_mapelem_integrity(client):
    """Require the actual prop and QQTSection digest constant, not the manifest."""
    spec = importlib.util.spec_from_file_location('mapelem_integrity',
        Path(__file__).with_name('stage-mapelem-integrity.py'))
    integrity = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(integrity)
    return integrity.verify(client)


def verify(root, feature_ui_source=None, *, frozen_feature_ui_review=None,
           frozen_feature_ui_review_sha256=None):
    frozen = frozen_feature_ui_review is not None or frozen_feature_ui_review_sha256 is not None
    if frozen and (feature_ui_source is not None or frozen_feature_ui_review is None or
                   frozen_feature_ui_review_sha256 is None):
        raise ValueError('Select either complete frozen UI approval or source UI verification')
    check_absent(root / 'runtime/client-patched')
    required = ['QQTang-Client.exe', 'configs/network.json',
                'runtime/patches/client-gameplay-patches.json',
                'runtime/patches/client-settlement-wallet.json']
    required += ['runtime/bin/' + name for name in (
        'qqt-launcher-core.exe', 'qqt-launch-local.exe', 'qqt-login-immediate.exe')]
    required += ['runtime/client-patched/' + name for name in (
        *PRACTICE_RUNTIME_FILES, 'Core.dll', 'QQTEncoder.dll', 'QQTMsgData.bin', 'QQTDir.dll',
        'QQTSection.dll', 'gameUI.dll', 'python23.dll', 'd3d8.dll',
        'QQTLiveUpdateLogFile.log', 'Client.tp-free.json', 'playCG', 'config/GameCFG.ini', 'config/errorPPP.ini',
        'object/ui/login/qqt_native_background.img', 'object/ui/login/qqt_native_brand.img', MONEY_ATLAS)]
    required += ['runtime/client-patched/res/uiRes/' + name + '.pyc' for name in FEATURE_UI_MODULES]
    required += NETDIAG_REQUIRED
    verify_required_files(root, required)
    practice_runtime = verify_practice_runtime(root / 'runtime/client-patched')
    adventure_runtime = verify_adventure_runtime(root / 'runtime/client-patched')
    expired_milk = verify_expired_milk(root / 'runtime/client-patched')
    laxative_duration = verify_laxative_duration(root / 'runtime/client-patched')
    mapelem_integrity = verify_mapelem_integrity(root / 'runtime/client-patched')
    currency = root / 'runtime/client-patched' / MONEY_ATLAS
    if hashlib.sha256(currency.read_bytes()).hexdigest() != MONEY_ORIGINAL_SHA256:
        raise ValueError('Loose currency atlas is incompatible with the native 9x13 label')
    spec = importlib.util.spec_from_file_location('stage_currency', Path(__file__).with_name('stage-currency-atlas.py'))
    currency_module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(currency_module)
    currency_module.archive_atlas(root / 'runtime/client-patched')
    protocol = root / 'runtime/client-patched/QQTMsgData.bin'
    if protocol.stat().st_size != 407316:
        raise ValueError('Unsupported/truncated QQTMsgData.bin; expected the verified legacy protocol registry')
    manifest = json.loads((root / 'release-manifest.json').read_text(encoding='utf-8'))
    rows = {row['path']: row for row in manifest['files']}
    for name in required:
        if name not in rows: raise ValueError('Required file omitted from manifest: ' + name)
    for name, row in rows.items():
        file = (root / name).resolve()
        if not file.is_relative_to(root.resolve()): raise ValueError('Unsafe manifest path: ' + name)
        content = file.read_bytes()
        if len(content) != row['size'] or hashlib.sha256(content).hexdigest() != row['sha256']:
            raise ValueError('Manifest mismatch: ' + name)
    result = {'required_files': len(required), 'verified_manifest_files': len(rows),
              'protocol_bytes': protocol.stat().st_size, 'practice_runtime': practice_runtime,
              'adventure_runtime': adventure_runtime, 'expired_milk': expired_milk,
              'laxative_duration': laxative_duration, 'mapelem_integrity': mapelem_integrity}
    result['netdiag'] = verify_netdiag(root, manifest['source_revision'], manifest['product_version'])
    client = root / 'runtime/client-patched'
    wallet = json.loads((root / 'runtime/patches/client-settlement-wallet.json').read_text(encoding='utf-8'))
    result['display_version'] = verify_window_title(client)
    result['settlement_wallet'] = verify_settlement_wallet(client, wallet)
    result['feature_ui'] = (verify_frozen_feature_ui(client, frozen_feature_ui_review,
                            frozen_feature_ui_review_sha256, rows) if frozen else
                            verify_feature_ui(client, feature_ui_source))
    result['events_ui'] = verify_events_runtime(client, rows)
    if any((client/'config'/('battlefield_map%d.dat' % mid)).is_file() for mid in range(1800, 1805)):
        spec = importlib.util.spec_from_file_location('forest', Path(__file__).with_name('install-lost-forest.py'))
        forest = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(forest)
        result['lost_forest_battlefield_sizes'] = forest.verify_battlefield_sizes(client)
    hd_evidence_path = root / 'runtime/patches/dot-hd-assets.json'
    hd_index_path = root / 'runtime/client-patched/res/qqt-hd/index.bin'
    if hd_index_path.is_file() and not hd_evidence_path.is_file():
        # 宠物、徽章和赛事自带已核验的高清记录；额外 UI 仍须提供发布凭据。
        if not hd_index_records(hd_index_path.read_bytes()) <= builtin_hd_records():
            raise ValueError('HD client package is missing its release evidence')
    hd_config_path = root / 'runtime/client-patched/config/HDUI.ini'
    if hd_config_path.is_file():
        config = configparser.ConfigParser()
        config.read(hd_config_path, encoding='ascii')
        if config.getint('HDUI', 'enabled', fallback=0) == 1 and not hd_evidence_path.is_file():
            # Events has its own mandatory receipt, checked above. A package
            # containing only verified builtin planes need not carry the
            # optional complete UI atlas. Unreviewed UI planes still fail.
            if (not hd_index_path.is_file() or
                    not hd_index_records(hd_index_path.read_bytes()) <= builtin_hd_records()):
                raise ValueError('Enabled HD release is missing its resource verification evidence')
    if hd_evidence_path.is_file():
        hd = json.loads(hd_evidence_path.read_text(encoding='utf-8'))
        client = root / 'runtime/client-patched'
        config = configparser.ConfigParser()
        config.read(client / 'config/HDUI.ini', encoding='ascii')
        if config.getint('HDUI', 'enabled') != 1 or not hd['logical_geometry_preserved']:
            raise ValueError('HD release is missing its enabled native-geometry adapter')
        if hd['renderer_sha256'] != rows['runtime/client-patched/d3d8.dll']['sha256']:
            raise ValueError('HD evidence has a stale renderer hash')
        for relative, digest in hd['files'].items():
            if relative == 'res/qqt-hd/index.bin':
                continue  # The exact UI + builtin union is verified below.
            record = rows.get('runtime/client-patched/' + relative)
            if record is None or record['sha256'] != digest:
                raise ValueError('HD resource is missing or differs from evidence: ' + relative)
        reviewed_path = Path(__file__).resolve().parents[1] / 'assets/dot-hd-20261001/manifest.json'
        reviewed_bytes = reviewed_path.read_bytes()
        if hashlib.sha256(reviewed_bytes).hexdigest() != hd['manifest_sha256']:
            raise ValueError('HD evidence does not match the pinned UI manifest')
        merged = verify_merged_hd(client, hd, json.loads(reviewed_bytes))
        result['hd_ui'] = {key: hd[key] for key in ('hd_frames', 'index_records', 'retained_frames',
                                                  'logical_geometry_preserved', 'full_gameplay_acceptance')}
        result['hd_ui'].update(merged)
    master_art = client / 'res/qqt-hd/masters'
    if not master_art.exists():
        master_art = client / 'res/qqt-hd-masters'
    if master_art.is_dir():
        from build_hd_masters import compose
        result['hd_master_frames'] = compose(client, master_art, check=True)
    scale_evidence_path = root / 'runtime/patches/client-clear-scale.json'
    if scale_evidence_path.is_file():
        scale = json.loads(scale_evidence_path.read_text(encoding='utf-8'))
        if scale['client_sha256'] != rows['runtime/client-patched/Client.exe']['sha256']:
            raise ValueError('Client scale-patch evidence has a stale executable hash')
        if scale['dll_sha256'] != rows['runtime/client-patched/d3d8.dll']['sha256']:
            raise ValueError('Client scale-patch evidence has a stale renderer hash')
        result['scale_hashes_current'] = True
    evidence_path = root / 'runtime/patches/client-gameplay-patches.json'
    evidence = json.loads(evidence_path.read_text(encoding='utf-8'))
    verify_gameplay_evidence(evidence, rows['runtime/client-patched/Client.exe']['sha256'])
    result['bubble_memory'] = adventure_runtime['bubble_memory']
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('root', type=Path)
    parser.add_argument('--feature-ui-source', type=Path,
                        help='Pinned UI source inputs prepared by the local snapshot packager; all other checks stay current')
    parser.add_argument('--frozen-feature-ui-review', type=Path,
                        help='Exact independently approved 16-PYC resource review; requires its SHA256')
    parser.add_argument('--frozen-feature-ui-review-sha256')
    args = parser.parse_args()
    print(json.dumps(verify(args.root, args.feature_ui_source,
        frozen_feature_ui_review=args.frozen_feature_ui_review,
        frozen_feature_ui_review_sha256=args.frozen_feature_ui_review_sha256), ensure_ascii=False))
