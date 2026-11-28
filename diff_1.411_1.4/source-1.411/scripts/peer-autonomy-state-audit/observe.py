"""Read-only observer for the frozen V2 NPC autonomy state (QA V2 cap256).

Purpose
-------
The QA V2 cap256 case shows ``mode0 + NoPath`` while the native actor keeps
walking, with a display delta above 30.  The existing 96-byte QA ring cannot be
extended (old readers reject another ``kind``), so this tool reads the *existing*
``real_turn::autonomyEntries[256]`` array of the frozen V2 module instead.  No
product code, no QA ring and no source file is modified.

Hard boundaries of this script
------------------------------
* It attaches only to the guest process pinned by
  ``<case>/clients/guest/process.json`` (exact ``native-lab/guest/runtime/
  client-patched/Client.exe`` path + creation time + dd27 Client SHA + 61da pyd
  SHA + actual image header/code + five native hooks + live non-practice PVE
  1800 scene).  It never enumerates or touches a formal client.
* ``ReadProcessMemory``/handle queries only.  No write, no activation, no input,
  no process creation, no kill, no lab file write.
* Output goes only to the fresh ``--output`` directory under ``T/audit``.
* Every value is an asynchronous read-only snapshot, ``relation=
  asynchronous_readonly_native_state``.  Equal ``authorityTick``/``nativeTick``
  is *never* treated as a fresh witness: ``autonomyReset`` assigns the same
  value to clock/nativeTick/authorityTick.
"""
from __future__ import annotations

import argparse
import ctypes
import hashlib
import json
import math
import struct
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from ctypes import wintypes

sys.path.insert(0, str(Path(__file__).resolve().parent))
import decode  # noqa: E402  (pure module, no Win32)

TREE = decode.TREE
LIVE_ROOT = TREE / 'audit' / 'nopath-live'
AUDIT_ROOT = TREE / 'audit'
GUEST_ROOT = TREE / 'native-lab' / 'guest'
GUEST_CLIENT_ROOT = GUEST_ROOT / 'runtime' / 'client-patched'
ROOT_RUN = TREE / 'src' / 'scripts' / 'peer-nopath-live' / 'run.py'
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
PIPELINE_PYD_SHA = decode.PINNED_PYD_SHA256
QA_INPUT_PYD_SHA = 'e16eadd64097b1ea9858f06150488b9b15233ecf683fa5447445e41da8ecadd9'
QA_INPUT_ABI_PATH = TREE / 'audit/root-autonomy-entry-abi-qa-input-r1/LAYOUT.json'
QA_INPUT_ABI_SHA = 'cff22ccc03881e48d2e63d0864069be1a270b6abdbb611acf72a8b60116e8f2b'
SUPPORTED_PYDS = (PIPELINE_PYD_SHA, QA_INPUT_PYD_SHA)
SCENE_MAP_ID = 1800
SCENE_STATE_LIVE = 1
SCENE_CLOCK_MIN_MS = 2000
MIN_SECONDS, MAX_SECONDS, DEFAULT_SECONDS = 20, 60, 30
MIN_INTERVAL_MS, MAX_SAMPLES = 10, 6000
MAX_INTERVAL_MS = 1000
COORD_Q = 1024
MAX_SECONDS_DEFAULT_WAIT = 90          # bounded wait for a usable scene
JSONL_LIMIT_BYTES = 16 * 1024 * 1024
HARD_DEADLINE_UTC = '2026-11-14T04:51:06Z'
NATIVE_JUMP_PX_DEFAULT = 512.0
NATIVE_SLOT_CAP = 16
ENTITY_POSITION_OFFSET = 0x338
LAYER_SCENE_MODE_ADDRESS = 0x806a78 + 0x56ee0
SCENE_RECHECK_SECONDS = 1.0
ROLE = 'guest'
RELATION = 'asynchronous_readonly_native_state'


class ObserverError(RuntimeError):
    """Refused before or during attachment; the message is the reason."""


class OutputLimit(ObserverError):
    pass


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for block in iter(lambda: stream.read(1 << 20), b''):
            digest.update(block)
    return digest.hexdigest()


def read_json(path):
    with open(path, 'r', encoding='utf-8') as stream:
        return json.load(stream)


def parse_utc(text):
    stamp = datetime.strptime(text, '%Y-%m-%dT%H:%M:%SZ')
    return stamp.replace(tzinfo=timezone.utc)


def utc_now():
    return datetime.now(timezone.utc)


def resolve_case(path):
    case = Path(path).resolve()
    if not case.is_dir():
        raise ObserverError('case directory is missing: %s' % case)
    live = LIVE_ROOT.resolve()
    if case != live and live not in case.parents:
        raise ObserverError('case must stay under %s' % live)
    return case


def prepare_output(path, case=None):
    out = Path(path).resolve()
    audit = AUDIT_ROOT.resolve()
    if out.parent != audit:
        raise ObserverError('output must be a direct child of %s' % audit)
    if out.exists():
        raise ObserverError('output already exists: %s' % out)
    if case is not None:
        case = Path(case).resolve()
        if out == case or case in out.parents:
            raise ObserverError('output must not live inside the observed case')
    out.mkdir(parents=False)
    return out


def check_role(case):
    """Guest-only admission: the pinned role directory and any declared role."""
    clients = Path(case) / 'clients'
    if not clients.is_dir():
        raise ObserverError('case has no clients directory')
    if not (clients / ROLE).is_dir():
        raise ObserverError('case has no %s role directory' % ROLE)
    sample = clients / ROLE / 'sample.json'
    if sample.is_file():
        declared = str(read_json(sample).get('role', ''))
        if declared and declared != ROLE:
            raise ObserverError('case declares role %r, observer is guest-only'
                                % declared)
    return clients / ROLE


def load_pinned(role_dir, client_root=GUEST_CLIENT_ROOT, client_sha=CLIENT_SHA,
                pyd_sha=None):
    """Validate the guest process pin without opening any process handle."""
    process_file = Path(role_dir) / 'process.json'
    if not process_file.is_file():
        raise ObserverError('guest process.json is missing: %s' % process_file)
    pinned = read_json(process_file)
    for key in ('pid', 'created_filetime', 'executable', 'client_sha256'):
        if key not in pinned:
            raise ObserverError('process.json misses %s' % key)
    if pinned['client_sha256'] != client_sha:
        raise ObserverError('process.json Client SHA is not the frozen dd27a8')
    expected_exe = (Path(client_root) / 'Client.exe').resolve()
    executable = Path(str(pinned['executable'])).resolve()
    if executable != expected_exe:
        raise ObserverError('process.json executable is not the owned guest '
                            'client-patched Client.exe')
    if not executable.is_file():
        raise ObserverError('pinned Client.exe is missing on disk')
    if sha256_file(executable) != client_sha:
        raise ObserverError('pinned Client.exe SHA does not match dd27a8')
    pyd = Path(client_root) / 'qqtfeatures.pyd'
    if not pyd.is_file():
        raise ObserverError('guest qqtfeatures.pyd is missing')
    pyd_digest = sha256_file(pyd)
    allowed = (pyd_sha,) if pyd_sha is not None else SUPPORTED_PYDS
    if pyd_digest not in allowed:
        raise ObserverError('guest qqtfeatures.pyd is not an exact reviewed V2 '
                            '(found %s)' % pyd_digest[:12])
    return {
        'role': ROLE, 'pid': int(pinned['pid']),
        'created_filetime': int(pinned['created_filetime']),
        'executable': str(executable), 'client_sha256': client_sha,
        'pyd_sha256': pyd_digest, 'pyd': str(pyd),
        'process_json': str(process_file),
    }


def load_root_module(path=ROOT_RUN):
    """Import the Root read-only harness (WindowsProcess lives there)."""
    import importlib.util
    path = Path(path)
    if not path.is_file():
        raise ObserverError('root harness is missing: %s' % path)
    spec = importlib.util.spec_from_file_location('root_peer_nopath_live', path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def build_observation_layout(root, pyd, nm_path=None):
    """Resolve the autonomy array RVA from the real pyd plus the proved ABI."""
    import pefile
    pyd = Path(pyd).resolve(strict=True)
    digest = sha256_file(pyd)
    if digest not in SUPPORTED_PYDS:
        raise ObserverError('pyd SHA changed before layout build')
    abi = decode.load_abi()
    if digest == QA_INPUT_PYD_SHA:
        # An actual second full-translation-unit AST build, with the QA macro
        # enabled, proved every field identical to the original decoder ABI.
        if sha256_file(QA_INPUT_ABI_PATH) != QA_INPUT_ABI_SHA:
            raise ObserverError('QA input compiler ABI proof changed')
        proof = read_json(QA_INPUT_ABI_PATH)
        original = read_json(decode.LAYOUT_PATH)
        if not (proof.get('pyd_sha256') == digest
                and proof.get('field_layout_matches_original') is True
                and proof.get('original_layout_sha256') == decode.ROOT_LAYOUT_SHA256
                and proof.get('sizeof') == original['sizeof']
                and proof.get('alignof') == original['alignof']
                and proof.get('fields') == original['fields']
                and '-DQQT_PRIVATE_INPUT_QA=1' in proof.get('argv', [])):
            raise ObserverError('QA input field layout is not the proved V2 ABI')
    nm = Path(nm_path or root.DEFAULT_NM)
    data = pyd.read_bytes()
    with pefile.PE(data=data, fast_load=True) as pe:
        if pe.FILE_HEADER.Machine != 0x14c or pe.OPTIONAL_HEADER.Magic != 0x10b:
            raise ObserverError('pyd must be a 32-bit PE32 image')
        image_base = pe.OPTIONAL_HEADER.ImageBase
        image_size = pe.OPTIONAL_HEADER.SizeOfImage
        header_size = min(pe.OPTIONAL_HEADER.SizeOfHeaders, 4096)
        if header_size < 256:
            raise ObserverError('pyd headers are unexpectedly short')
        image_base_field = pe.OPTIONAL_HEADER.get_field_absolute_offset('ImageBase')
        address, text = root.resolve_symbol(nm, pyd, abi['symbol'])
        rva = address - image_base
        total = abi['array_bytes']
        if not 0 <= rva <= image_size - total:
            raise ObserverError('autonomy array RVA 0x%X + %d exceeds image '
                                'size 0x%X' % (rva, total, image_size))
        sections = [section for section in pe.sections
                    if section.VirtualAddress <= rva
                    and rva + total <= section.VirtualAddress
                    + max(section.Misc_VirtualSize, section.SizeOfRawData)]
        if len(sections) != 1:
            raise ObserverError('autonomy array must fit one PE section')
        flags = sections[0].Characteristics
        if not flags & 0x40000000 or not flags & 0x80000000:
            raise ObserverError('autonomy array section is not readable/writable')
        bridges = {}
        for role in ('receive', 'tick', 'advance', 'align'):
            symbol = root.DEFAULT_BRIDGE_SYMBOLS[role]
            addr, nm_text = root.resolve_symbol(nm, pyd, symbol)
            bridges[role] = {'symbol': symbol, 'address': addr,
                             'rva': addr - image_base, 'nm_text': nm_text}
            if not 0 <= bridges[role]['rva'] < image_size:
                raise ObserverError('bridge %s lies outside the pyd image' % role)
        frame_addr, frame_text = root.resolve_symbol(nm, pyd, root.FRAME_STATE_SYMBOL)
        frame_rva = frame_addr - image_base
        if not 0 <= frame_rva <= image_size - root.FRAME_STATE_BYTES:
            raise ObserverError('frame state symbol lies outside the pyd image')
        draw_addr, draw_text = root.resolve_symbol(nm, pyd, root.DRAW_SYMBOL)
        draw_rva = draw_addr - image_base
        if not 0 <= draw_rva < image_size:
            raise ObserverError('draw symbol lies outside the pyd image')
        header_sha = hashlib.sha256(data[:header_size]).hexdigest()
    return {
        'module': str(pyd), 'sha256': digest, 'image_base': image_base,
        'image_size': image_size, 'header_probe_bytes': header_size,
        'header_probe_sha256': header_sha,
        'image_base_field_offset': image_base_field,
        'symbol': abi['symbol'], 'symbol_text': text, 'symbol_rva': rva,
        'entry_bytes': abi['sizeof'], 'count': abi['count'],
        'array_bytes': total, 'abi': abi,
        'bridge_rvas': {role: item['rva'] for role, item in bridges.items()},
        'bridge_symbols': {role: item['symbol'] for role, item in bridges.items()},
        'frame_symbol': root.FRAME_STATE_SYMBOL, 'frame_rva': frame_rva,
        'frame_state_bytes': root.FRAME_STATE_BYTES,
        'draw_symbol': root.DRAW_SYMBOL, 'draw_rva': draw_rva,
    }


def recheck_identity(process, expected_path, expected_created):
    """Re-query image path and creation time on the existing read-only handle."""
    try:
        buffer = ctypes.create_unicode_buffer(32768)
        size = wintypes.DWORD(32768)
        if not process.k.QueryFullProcessImageNameW(process.handle, 0, buffer,
                                                    ctypes.byref(size)):
            return False, 'image_query_failed'
        current = Path(buffer.value).resolve()
        if current != Path(expected_path).resolve():
            return False, 'source_changed'
        times = [wintypes.FILETIME() for _ in range(4)]
        if not process.k.GetProcessTimes(process.handle,
                                         *[ctypes.byref(item) for item in times]):
            return False, 'times_query_failed'
        created = (times[0].dwHighDateTime << 32) | times[0].dwLowDateTime
        if created != expected_created:
            return False, 'creationtime_changed'
        return True, None
    except OSError:
        return False, 'identity_query_failed'


def stable_read(read, address, size, attempts=3):
    """Bounded double-read: identical consecutive copies or ``None`` (race)."""
    for _ in range(max(1, attempts)):
        first = read(address, size)
        if first is None or len(first) != size:
            continue
        second = read(address, size)
        if second == first:
            return first
    return None


def read_u32_stable(read, address, attempts=3):
    raw = stable_read(read, address, 4, attempts)
    if raw is None:
        return None
    return int.from_bytes(raw, 'little')


def scene_ok(scene):
    """Live, non-practice PVE 1800 with a running scene clock."""
    if scene.get('status') != 'sampled_async':
        return False, 'scene_%s' % scene.get('status')
    if scene.get('map_id') != SCENE_MAP_ID:
        return False, 'map_%s' % scene.get('map_id')
    if scene.get('scene_state') != SCENE_STATE_LIVE:
        return False, 'scene_state_%s' % scene.get('scene_state')
    if scene.get('practice') != 0:
        return False, 'practice_%s' % scene.get('practice')
    if scene.get('layer_scene_mode') != 1:
        return False, 'layer_scene_mode_%s' % scene.get('layer_scene_mode')
    if int(scene.get('scene_clock_ms') or 0) <= SCENE_CLOCK_MIN_MS:
        return False, 'scene_clock_%s' % scene.get('scene_clock_ms')
    return True, None


def guest_flag_ok(scene):
    return scene.get('hostflag') == 0


class JsonlBudget:
    """Bounded JSONL writer: stops instead of growing past the byte limit."""

    def __init__(self, path, limit_bytes=JSONL_LIMIT_BYTES):
        self.path = Path(path)
        self.limit = int(limit_bytes)
        self.written = 0
        self.lines = 0
        self.stream = self.path.open('x', encoding='utf-8')

    def write(self, row):
        line = json.dumps(row, ensure_ascii=False) + '\n'
        payload = len(line.encode('utf-8'))
        if self.written + payload > self.limit:
            raise OutputLimit('samples.jsonl would exceed %d bytes' % self.limit)
        self.stream.write(line)
        self.written += payload
        self.lines += 1

    def flush(self):
        if not self.stream.closed:
            self.stream.flush()

    def close(self):
        if not self.stream.closed:
            self.stream.flush()
            self.stream.close()


def native_position(process, entity, previous, jump_limit):
    """Read entity+0x338/+0x33C twice; asynchronous, unknown when implausible."""
    raw = stable_read(process.read, entity + ENTITY_POSITION_OFFSET, 8)
    pose, note = decode.native_pose(raw)
    if pose is None:
        return None, note
    if not decode.pose_jump_ok(previous, pose, jump_limit):
        return None, 'implausible_jump'
    return {'x': round(pose[0], 3), 'y': round(pose[1], 3)}, None


def display_delta_px(native, cursor_q):
    """Native pose is pixels; private cursor fields are Q10 fixed point."""
    return math.hypot(native['x'] - cursor_q[0] / float(COORD_Q),
                      native['y'] - cursor_q[1] / float(COORD_Q))


def attach(root, pinned, layout, process_factory=None):
    """Open the pinned guest and run every admission guard exactly once."""
    factory = process_factory or root.diagnostics.WindowsProcess
    process = factory(pinned['pid'])
    admitted = {'pid': pinned['pid'], 'role': ROLE, 'hooks': 0}
    try:
        if process.path != Path(pinned['executable']).resolve():
            raise ObserverError('live process image path is not the pinned guest')
        if process.created_filetime != pinned['created_filetime']:
            raise ObserverError('live process creation time changed')
        modules = process.modules()
        pyd_path = Path(pinned['pyd']).resolve()
        matched = [(base, size) for path, base, size in modules
                   if path == pyd_path]
        if len(matched) != 1:
            raise ObserverError('pinned pyd is not loaded exactly once')
        pyd_base, pyd_size = matched[0]
        if pyd_size != layout['image_size']:
            raise ObserverError('loaded pyd size does not match the disk image')
        clients = [(base, size) for path, base, size in modules
                   if path == Path(pinned['executable'])]
        if len(clients) != 1 or clients[0][0] != root.CLIENT_BASE:
            raise ObserverError('Client.exe must be loaded once at 0x400000')
        header = process.read(pyd_base, layout['header_probe_bytes'])
        if not root.autonomy.normalized_header_matches(header, pyd_base, layout):
            raise ObserverError('loaded pyd header differs from the pinned disk image')
        code = root.autonomy.verify_runtime_code(process.read, pyd_base, layout)
        hooks = root.verify_hooks(process, GUEST_CLIENT_ROOT, pyd_base, layout)
        if len(hooks) != 5:
            raise ObserverError('exactly five native hooks are required')
        array_address = pyd_base + layout['symbol_rva']
        if not 0x10000 <= array_address + layout['array_bytes'] < 0x100000000:
            raise ObserverError('autonomy array address is outside the x86 space')
        scene = root.scene_sample_ext(process.read,
                                      pyd_base + layout['frame_rva'], layout)
        scene['layer_scene_mode'] = read_u32_stable(
            process.read, LAYER_SCENE_MODE_ADDRESS)
        ok, why = scene_ok(scene)
        if not ok:
            raise ObserverError('scene is not a live non-practice 1800 PVE (%s)' % why)
        if not guest_flag_ok(scene):
            raise ObserverError('pinned process reports host authority, not guest')
        game = read_u32_stable(process.read, root.GAME_SLOT)
        if game is None or not 0x10000 <= game < 0x100000000:
            raise ObserverError('scene game pointer is unreadable')
        if read_u32_stable(process.read, root.GAME_SLOT) != game:
            raise ObserverError('scene game pointer is not stable')
        admitted.update({
            'pyd_symbol_rva': layout['symbol_rva'],
            'pyd_image_size': layout['image_size'],
            'header_probe_sha256': layout['header_probe_sha256'],
            'runtime_code': code, 'hooks': hooks,
            'scene': {key: scene.get(key) for key in
                      ('map_id', 'scene_state', 'scene_clock_ms', 'practice',
                       'hostflag', 'global_mode_flag', 'layer_scene_mode')},
        })
        addresses = {'pyd_base': pyd_base, 'array': array_address,
                     'frame': pyd_base + layout['frame_rva']}
        return process, addresses, game, admitted
    except BaseException:
        process.close()
        raise


def summarize(rows_by_token, meta):
    """Per-token aggregates plus the pass/fail verdict and its evidence."""
    tokens = {}
    for token, state in rows_by_token.items():
        item = {
            'samples': state['samples'],
            'first_clock': state['first_clock'], 'last_clock': state['last_clock'],
            'clock_regressions': state['clock_regressions'],
            'authority_tick_regressions': state['authority_tick_regressions'],
            'native_tick_regressions': state['native_tick_regressions'],
            'authority_age_ms_min': state['age_min'],
            'authority_age_ms_max': state['age_max'],
            'reasons': sorted(state['reasons']),
            'reason_transitions': state['reason_transitions'],
            'mode_changes_delta': ((state['mode_changes_last'] - state['mode_changes_first'])
                                   if state['mode_changes_last'] is not None else None),
            'finder_calls_delta': ((state['finder_calls_last'] - state['finder_calls_first'])
                                   if state['finder_calls_last'] is not None else None),
            'cursor_max_one_sample_dx_px': state['cursor_x_span'] / float(COORD_Q),
            'cursor_max_one_sample_dy_px': state['cursor_y_span'] / float(COORD_Q),
            'native_max_one_sample_dx_px': state['native_x_span'],
            'native_max_one_sample_dy_px': state['native_y_span'],
            'cursor_displacement_samples': state['cursor_moves'],
            'native_displacement_samples': state['native_moves'],
            'unknown_native_samples': state['native_unknown'],
            'invalid_samples': state['invalid_samples'],
            'samples_with_display_delta_gt_30': state['display_gt30'],
            'max_display_delta_px': state['display_max'],
        }
        tokens[token] = item
    moved = [tok for tok, item in tokens.items()
             if (item['native_displacement_samples'] > 0
                 or item['cursor_displacement_samples'] > 0)]
    meta = dict(meta)
    meta['tokens'] = tokens
    meta['tokens_observed'] = len(tokens)
    meta['tokens_with_displacement'] = len(moved)
    meta['relation'] = RELATION
    meta['claims'] = (
        'asynchronous read-only scalar snapshot of the frozen V2 autonomy array; '
        'ages/deltas are cross-sample observations, not per-frame authority '
        'booleans; tick equality is not proof of a fresh witness')
    reasons = list(meta.get('fail_reasons') or [])
    if meta.get('status') in ('completed', 'duration_reached', 'sample_cap') \
            and not moved:
        reasons.append('no_displacement_samples')
    if meta.get('rows', 0) == 0 and not reasons:
        reasons.append('no_active_slots')
    meta['fail_reasons'] = reasons
    meta['passed'] = (meta.get('status') in ('completed', 'duration_reached',
                                             'sample_cap')
                      and bool(moved) and meta.get('rows', 0) > 0
                      and not reasons)
    return meta


def main(argv=None):
    parser = argparse.ArgumentParser(
        description='Read-only observer of the frozen V2 autonomy array '
                    '(no input, no writes, guest only).')
    parser.add_argument('--case', required=True,
                        help='case directory under audit/nopath-live (nested ok)')
    parser.add_argument('--output', required=True,
                        help='fresh output directory directly under audit/')
    parser.add_argument('--seconds', type=float, default=DEFAULT_SECONDS,
                        help='sampling seconds, %d..%d' % (MIN_SECONDS, MAX_SECONDS))
    parser.add_argument('--deadline-utc', default=HARD_DEADLINE_UTC,
                        help='absolute cap, never later than %s' % HARD_DEADLINE_UTC)
    parser.add_argument('--interval-ms', type=int, default=20,
                        help='sample interval in ms (>= %d)' % MIN_INTERVAL_MS)
    parser.add_argument('--max-samples', type=int, default=MAX_SAMPLES,
                        help='hard sample cap (<= %d)' % MAX_SAMPLES)
    parser.add_argument('--attach-wait', type=float, default=MAX_SECONDS_DEFAULT_WAIT,
                        help='bounded wait for a usable scene (<= %d s)'
                             % MAX_SECONDS_DEFAULT_WAIT)
    parser.add_argument('--native-jump-px', type=float,
                        default=NATIVE_JUMP_PX_DEFAULT,
                        help='one-interval native jump above which the pose is unknown')
    args = parser.parse_args(argv)

    if not MIN_SECONDS <= args.seconds <= MAX_SECONDS:
        parser.error('--seconds must stay in %d..%d' % (MIN_SECONDS, MAX_SECONDS))
    if not MIN_INTERVAL_MS <= args.interval_ms <= MAX_INTERVAL_MS:
        parser.error('--interval-ms must stay in %d..%d'
                     % (MIN_INTERVAL_MS, MAX_INTERVAL_MS))
    if not 1 <= args.max_samples <= MAX_SAMPLES:
        parser.error('--max-samples must stay in 1..%d' % MAX_SAMPLES)
    if not 1 <= args.attach_wait <= MAX_SECONDS_DEFAULT_WAIT:
        parser.error('--attach-wait must stay in 1..%d' % MAX_SECONDS_DEFAULT_WAIT)
    if not math.isfinite(args.native_jump_px) or args.native_jump_px <= 0:
        parser.error('--native-jump-px must be positive')
    hard = parse_utc(HARD_DEADLINE_UTC)
    deadline = parse_utc(args.deadline_utc)
    if deadline > hard:
        parser.error('--deadline-utc must not be later than %s' % HARD_DEADLINE_UTC)
    now = utc_now()
    if deadline <= now:
        parser.error('--deadline-utc is already in the past')

    started_wall = time.monotonic()
    started_utc = now
    remaining = (deadline - now).total_seconds()
    budget_seconds = min(args.seconds, remaining)
    deadline_monotonic = started_wall + remaining
    attach_deadline = min(started_wall + args.attach_wait,
                          deadline_monotonic - min(1.0, remaining / 4))

    case = resolve_case(args.case)
    out = prepare_output(args.output, case)
    role_dir = check_role(case)
    rooted = load_root_module()

    summary = {
        'schema': 'qqt-peer-autonomy-state-audit-v1', 'relation': RELATION,
        'scope': 'read-only asynchronous scalars of real_turn::autonomyEntries[256]',
        'case': str(case), 'output': str(out), 'role': ROLE,
        'started_utc': started_utc.strftime('%Y-%m-%dT%H:%M:%SZ'),
        'deadline_utc': deadline.strftime('%Y-%m-%dT%H:%M:%SZ'),
        'hard_deadline_utc': HARD_DEADLINE_UTC,
        'requested_seconds': args.seconds, 'sampling_seconds': None,
        'interval_ms': args.interval_ms, 'max_samples': args.max_samples,
        'abi': {'proof': decode.LAYOUT_PATH.as_posix(),
                'proof_sha256': decode.ROOT_LAYOUT_SHA256,
                'sizeof': decode.EXPECTED_SIZEOF, 'alignof': decode.EXPECTED_ALIGNOF,
                'count': decode.EXPECTED_COUNT, 'symbol': decode.EXPECTED_SYMBOL,
                'supported_pyd_sha256': list(SUPPORTED_PYDS),
                'source_sha256': dict(decode.PINNED_SOURCE_SHA256)},
        'status': 'refused', 'fail_reasons': [], 'samples': 0, 'rows': 0,
        'coordinate_units': {'cursor_fields': 'Q10; divide by 1024 for pixels',
                             'native_pose': 'pixels',
                             'displayDeltaPx': 'pixels; asynchronous pose/cursor comparison'},
        'attach': {'admitted': False, 'attempts': 0, 'errors': []},
    }

    if (case / 'summary.json').exists():
        summary['status'] = 'refused_case_finished'
        summary['fail_reasons'] = ['case already has summary.json (finished)']
        summary['passed'] = False
        (out / 'SUMMARY.json').write_text(
            json.dumps(summary, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
        print(json.dumps({'status': summary['status'],
                          'fail_reasons': summary['fail_reasons']}, ensure_ascii=False))
        return 1

    def finish(status, extra=None):
        summary['status'] = status
        summary['elapsed_s'] = round(time.monotonic() - started_wall, 3)
        if extra:
            summary.update(extra)
        final = summarize(summary.pop('_tokens', {}), summary)
        (out / 'SUMMARY.json').write_text(
            json.dumps(final, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
        print(json.dumps({'status': final['status'], 'passed': final['passed'],
                          'samples': final['samples'], 'rows': final['rows'],
                          'tokens': final['tokens_observed'],
                          'tokens_with_displacement': final['tokens_with_displacement'],
                          'fail_reasons': final['fail_reasons'],
                          'output': str(out)}, ensure_ascii=False))
        return 0 if final['passed'] else 1

    # -- admission ---------------------------------------------------------
    pinned = layout = None
    process = None
    addresses = array_address = game = None
    admitted = None
    last_error = None
    try:
        pinned = load_pinned(role_dir)
        summary['abi']['pyd_sha256'] = pinned['pyd_sha256']
        if pinned['pyd_sha256'] == QA_INPUT_PYD_SHA:
            summary['abi']['qa_macro_proof'] = str(QA_INPUT_ABI_PATH)
            summary['abi']['qa_macro_proof_sha256'] = QA_INPUT_ABI_SHA
        layout = build_observation_layout(rooted, pinned['pyd'])
    except (ObserverError, decode.DecodeError) as error:
        summary['fail_reasons'] = [str(error)]
        return finish('refused')
    while time.monotonic() < attach_deadline:
        summary['attach']['attempts'] += 1
        try:
            process, addresses, game, admitted = attach(rooted, pinned, layout)
            array_address = addresses['array']
            break
        except Exception as error:  # bounded retry: scene may still be loading
            last_error = '%s: %s' % (type(error).__name__, error)
            summary['attach']['errors'].append(last_error)
            if len(summary['attach']['errors']) > 40:
                del summary['attach']['errors'][:-40]
            if process is not None:
                try:
                    process.close()
                except Exception:
                    pass
            process = None
            time.sleep(0.5)
    if process is None:
        summary['status'] = 'attach_timeout' if last_error else 'attach_skipped'
        summary['attach']['last_error'] = last_error
        summary['fail_reasons'] = ['no admitted guest within the bounded wait']
        return finish(summary['status'])
    summary['attach']['admitted'] = True
    summary['attach']['pid'] = pinned['pid']
    summary['attach']['guards'] = admitted
    abi = decode.load_abi()
    summary['abi']['entry_bytes'] = abi['sizeof']
    summary['abi']['array_bytes'] = abi['array_bytes']
    tokens = {}
    budget = JsonlBudget(out / 'samples.jsonl')
    jsonl_status = None
    stop_reason = 'duration_reached'
    next_scene_check = 0.0
    previous_native = {}
    samples = rows = unstable = 0
    sample_start = time.monotonic()
    sample_end = min(sample_start + args.seconds, deadline_monotonic)
    next_at = sample_start
    scene = None
    try:
        while True:
            now = time.monotonic()
            if now >= sample_end:
                stop_reason = ('deadline_reached' if now >= deadline_monotonic
                               else 'duration_reached')
                break
            if samples >= args.max_samples:
                stop_reason = 'sample_cap'
                break
            if (case / 'summary.json').exists():
                stop_reason = 'case_finished'
                break
            if (case / 'STOP').exists():
                stop_reason = 'stop_marker'
                break
            if not process.alive():
                stop_reason = 'process_exited'
                break
            same, why = recheck_identity(process, pinned['executable'],
                                         pinned['created_filetime'])
            if not same:
                stop_reason = why
                break
            if now >= next_scene_check:
                next_scene_check = now + SCENE_RECHECK_SECONDS
                if (sha256_file(pinned['pyd']) != pinned['pyd_sha256']
                        or sha256_file(pinned['executable']) != CLIENT_SHA):
                    stop_reason = 'module_source_changed'
                    break
                try:
                    scene = rooted.scene_sample_ext(process.read,
                                                    addresses['frame'], layout)
                    scene['layer_scene_mode'] = read_u32_stable(
                        process.read, LAYER_SCENE_MODE_ADDRESS)
                except Exception as error:
                    scene = {'status': 'scene_error', 'error': str(error)}
                ok, scene_why = scene_ok(scene or {})
                if not ok:
                    stop_reason = 'scene_lost:%s' % scene_why
                    break
                if not guest_flag_ok(scene):
                    stop_reason = 'role_changed'
                    break
            raw = stable_read(process.read, array_address, layout['array_bytes'])
            samples += 1
            elapsed = now - sample_start
            if raw is None:
                unstable += 1
            else:
                entries, stats = decode.decode_array(raw, abi, expected_game=game)
                for order, entry in enumerate(entries):
                    values = entry['values']
                    token = decode.token_for(values)
                    position, note = (None, 'slot_cap')
                    if entry['flags']:
                        note = 'invalid_entry'
                    elif order < NATIVE_SLOT_CAP:
                        position, note = native_position(
                            process, values['entity'], previous_native.get(token),
                            args.native_jump_px)
                        expected_entity = struct.pack(
                            '<I', values['entity'] & 0xffffffff)
                        check = stable_read(
                            process.read,
                            array_address + entry['slot'] * abi['sizeof'] + 4, 4)
                        if check != expected_entity:
                            position, note = None, 'entry_changed_during_read'
                    if position is not None:
                        previous_native[token] = (position['x'], position['y'])
                    row = decode.public_row(entry, abi, elapsed, position, note)
                    row['displayDeltaPx'] = (display_delta_px(
                        position, (values['x'], values['y']))
                        if position is not None else None)
                    row['sceneClock'] = (scene or {}).get('scene_clock_ms')
                    budget.write(row)
                    rows += 1
                    state = tokens.setdefault(token, {
                        'samples': 0, 'first_clock': None, 'last_clock': None,
                        'clock_regressions': 0, 'authority_tick_regressions': 0,
                        'native_tick_regressions': 0, 'age_min': None,
                        'age_max': None, 'reasons': set(), 'reason_transitions': 0,
                        'mode_changes_first': None, 'mode_changes_last': None,
                        'finder_calls_first': None, 'finder_calls_last': None,
                        'cursor_x_span': 0, 'cursor_y_span': 0,
                        'native_x_span': 0, 'native_y_span': 0,
                        'cursor_moves': 0, 'native_moves': 0,
                        'native_unknown': 0, 'invalid_samples': 0,
                        'display_gt30': 0, 'display_max': None,
                        'prev': None, 'prev_native': None, 'prev_reason': None})
                    state['samples'] += 1
                    clock, auth = values['clock'], values['authorityTick']
                    if state['first_clock'] is None:
                        state['first_clock'] = clock
                        state['mode_changes_first'] = values['modeChanges']
                        state['finder_calls_first'] = values['finderCalls']
                    else:
                        if clock < state['last_clock']:
                            state['clock_regressions'] += 1
                        if auth < state['prev_auth']:
                            state['authority_tick_regressions'] += 1
                        if values['nativeTick'] < state['prev_native_tick']:
                            state['native_tick_regressions'] += 1
                    state['last_clock'] = clock
                    state['prev_auth'] = auth
                    state['prev_native_tick'] = values['nativeTick']
                    state['mode_changes_last'] = values['modeChanges']
                    state['finder_calls_last'] = values['finderCalls']
                    age = row['authorityAgeMs']
                    if age is not None:
                        state['age_min'] = age if state['age_min'] is None else min(
                            state['age_min'], age)
                        state['age_max'] = age if state['age_max'] is None else max(
                            state['age_max'], age)
                    reason = row['reason']
                    state['reasons'].add(reason)
                    if state['prev_reason'] is not None and reason != state['prev_reason']:
                        state['reason_transitions'] += 1
                    state['prev_reason'] = reason
                    if entry['flags']:
                        state['invalid_samples'] += 1
                        state['prev'] = state['prev_native'] = None
                        state['native_unknown'] += 1
                        continue
                    cursor = (values['x'], values['y'])
                    if state['prev'] is not None:
                        dx = abs(cursor[0] - state['prev'][0])
                        dy = abs(cursor[1] - state['prev'][1])
                        state['cursor_x_span'] = max(state['cursor_x_span'], dx)
                        state['cursor_y_span'] = max(state['cursor_y_span'], dy)
                        if dx or dy:
                            state['cursor_moves'] += 1
                    state['prev'] = cursor
                    if position is None:
                        state['native_unknown'] += 1
                    else:
                        pose = (position['x'], position['y'])
                        if state['prev_native'] is not None:
                            ndx = abs(pose[0] - state['prev_native'][0])
                            ndy = abs(pose[1] - state['prev_native'][1])
                            state['native_x_span'] = max(state['native_x_span'], ndx)
                            state['native_y_span'] = max(state['native_y_span'], ndy)
                            if ndx or ndy:
                                state['native_moves'] += 1
                        state['prev_native'] = pose
                        delta = display_delta_px(position, cursor)
                        if delta > 30:
                            state['display_gt30'] += 1
                        state['display_max'] = (delta if state['display_max'] is None
                                                else max(state['display_max'], delta))
            next_at += args.interval_ms / 1000.0
            if next_at < time.monotonic():
                next_at = time.monotonic() + args.interval_ms / 1000.0
            time.sleep(max(0.0, min(next_at, sample_end) - time.monotonic()))
    except OutputLimit as error:
        jsonl_status = str(error)
        stop_reason = 'output_limit'
    except Exception as error:
        stop_reason = 'sampling_error'
        summary['fail_reasons'].append('%s: %s' % (type(error).__name__, error))
    finally:
        budget.close()
        try:
            process.close()
        except Exception:
            pass

    summary['_tokens'] = tokens
    summary['samples'] = samples
    summary['rows'] = rows
    summary['unstable_array_reads'] = unstable
    summary['jsonl_bytes'] = budget.written
    summary['jsonl_lines'] = budget.lines
    summary['sampling_seconds'] = round(time.monotonic() - sample_start, 3)
    summary['stop_reason'] = stop_reason
    if jsonl_status:
        summary['jsonl_error'] = jsonl_status
    return finish(stop_reason)


if __name__ == '__main__':
    try:
        code = main()
    except (ObserverError, decode.DecodeError) as error:
        print(json.dumps({'status': 'refused', 'passed': False,
                          'fail_reasons': [str(error)]}, ensure_ascii=False))
        code = 2
    raise SystemExit(code)
