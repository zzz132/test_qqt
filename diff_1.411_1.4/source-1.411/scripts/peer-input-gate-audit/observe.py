"""Read-only observer of the native input gate around a QA direction hold.

What it reads (fixed offsets and owner links, no scanning)
--------------------------------------------------------
* ``manager + 0x1FC`` / ``+ 0x1FD``: two raw gate bytes.  The client sets both
  to 1 at 0x5A4A24/0x5A4A2B, tests 0x1FD while dispatching the Poll key slots
  (0x5A4CF6 .. 0x5A4F47) and clears 0x1FC with ``and byte ptr [esi+0x1fc],0``
  at 0x5A5477.  They are reported **raw only**; neither byte certifies
  "permission enabled" and no such field is emitted.
* ``manager + 0x4F .. 0x52``: the four DIK direction codes read by the frozen
  ``practiceInputCodes`` of the actual pyd source (defaults 0xCB/0xCD/0xC8/
  0xD0 = L/R/U/D).
* ``manager + 0x54 .. 0x57``: the Poll action-code slots 6..9 (init defaults
  0x1D/0x00/0x02/0x03), reported raw as a separate group; they are not the
  direction code slots.
* ``manager + 0x7C + code``: the one byte of the 256-byte keyboard snapshot for
  a validated code (1..0xDD); the reported value is only ``byte >> 7``.
* ``game + 0x4B34 -> +0x328`` and ``+0x338/+0x33C``: the local actor id and
  float-pixel XY delivered by the existing ``scene_sample_ext`` allowlist.
  XY is **pixels**, not Q10; no scaling is applied.
* ``game + 0x1310 -> world``, ``world + 0x37F8 -> game``, ``world + 0x3B80 ->
  field_manager``, ``field_manager + 0x1C -> world``, ``field_manager + 0x20``
  (rectangle) and ``world + 0x3B78/+0x3B7C`` (columns/rows): the current field
  rectangle plus world size, reported as raw ints under ``world_region``
  (relation ``asynchronous_readonly_world_region``).  The InputManager is not
  used for this chain.  No pointer is exported, ``world + 0x3828`` is not read,
  and local XY is not converted to a grid cell or asserted inside.

The whole admission gate (pinned guest path/creation/SHA, real image header and
code section, five native hooks, live non-practice 1800 scene, guest authority,
game pointer) is the Root ``peer-autonomy-state-audit/observe.py`` code.  This
file only calls it; it never re-implements or relaxes it.

Boundaries: ``ReadProcessMemory`` and process identity queries on the pinned
guest handle only.  No write, no input, no ``GetAsyncKeyState``, no foreground or
desktop switch, no native call, no Client/server start.  Every sample is an
asynchronous read-only snapshot; a successful capture is not evidence that QA
walked, that native consumed the rectangle, or that a movement callback applied
this frame.
"""
from __future__ import annotations

import argparse
import ctypes
import importlib.util
import json
import re
import struct
import time
from pathlib import Path
T = Path(__file__).resolve().parents[3]
ROOT_OBSERVER = T / 'src' / 'scripts' / 'peer-autonomy-state-audit' / 'observe.py'
FROZEN_HEADER = (T / 'candidate' / 'formal-source-v2'
                 / 'qqt-features-adapted' / 'practice_checkpoint_native.h')
IMAGE_BASE = 0x400000
GATE_OFFSETS = (0x1fc, 0x1fd)
DIRECTION_OFFSETS = (0x4f, 0x50, 0x51, 0x52)
DIRECTION_NAMES = ('left', 'right', 'up', 'down')
ACTION_OFFSETS = (0x54, 0x55, 0x56, 0x57)
KEYBOARD_OFFSET = 0x7c
MAX_DIK_CODE = 0xdd
MIN_SECONDS, MAX_SECONDS, DEFAULT_SECONDS = 20, 30, 20
MAX_SAMPLES = 3000
INTERVAL_MS = 20
JSONL_LIMIT_BYTES = 8 * 1024 * 1024
ATTACH_WAIT_SECONDS = 90
ENV_RECHECK_SECONDS = 1.0
HARD_DEADLINE_UTC = '2026-11-14T04:51:06Z'
RELATION = 'asynchronous_readonly_input_scalars'
WORLD_REGION_RELATION = 'asynchronous_readonly_world_region'
WORLD_FROM_GAME = 0x1310
FIELD_MANAGER_WORLD_OFFSET = 0x1c
FIELD_MANAGER_RECT_OFFSET = 0x20
WORLD_GAME_OFFSET = 0x37f8
WORLD_FIELD_MANAGER_OFFSET = 0x3b80
WORLD_COLUMNS_OFFSET = 0x3b78
MAX_WORLD_SIZE = 256
WORLD_REGION_SEMANTICS = (
    'asynchronous read-only snapshot rooted at the admitted game: '
    'world=game+0x1310, world+0x37F8 must point back to game, '
    'field_manager=world+0x3B80, field_manager+0x1C must point back to world, '
    'the rectangle is read at field_manager+0x20 and columns/rows at '
    'world+0x3B78/+0x3B7C; no pointer is exported, local XY is not converted '
    'or asserted inside, and a sampled rectangle does not prove native '
    'consumption or that a movement callback applied this frame')
GATE_SEMANTICS = ('raw bytes only; 0x1FC/0x1FD are not a permission, enabled '
                  'or ownership boolean and are not decoded further')
DIRECTION_SEMANTICS = ('asynchronous read-only high bit of the keyboard '
                       'snapshot byte for the configured code; it is not equal '
                       'to native consumption, movement or input success')
EXPECTED_FROZEN = {
    'kLayer': 0x806a78,
    'kOffInputManager': 0x5c8,
    'kOffInputKeyboard': 0x7c,
    'kOffInputCodeLeft': 0x4f,
    'kOffInputCodeRight': 0x50,
    'kOffInputCodeUp': 0x51,
    'kOffInputCodeDown': 0x52,
}


def load_root_observer(path=ROOT_OBSERVER):
    path = Path(path)
    if not path.is_file():
        raise RuntimeError('root observer is missing: %s' % path)
    spec = importlib.util.spec_from_file_location(
        'root_peer_autonomy_observe', path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


ROOT = load_root_observer()
ObserverError = ROOT.ObserverError


def parse_frozen_layout(text):
    """Parse the frozen input offsets and refuse any drift from the proof."""
    values = {}
    for name in EXPECTED_FROZEN:
        match = re.search(r'\b%s\s*=\s*(0x[0-9a-fA-F]+|\d+)' % name, text)
        if not match:
            raise ObserverError('frozen practice_checkpoint misses %s' % name)
        values[name] = int(match.group(1), 0)
    if values != EXPECTED_FROZEN:
        raise ObserverError('frozen input layout changed: %s' % json.dumps(
            {key: hex(value) for key, value in values.items()}, sort_keys=True))
    return values


def load_frozen_layout(path=FROZEN_HEADER):
    path = Path(path)
    if not path.is_file():
        raise ObserverError('frozen practice_checkpoint is missing: %s' % path)
    text = path.read_text(encoding='utf-8', errors='replace')
    return parse_frozen_layout(text), ROOT.sha256_file(path)


def check_pins(pinned, layout):
    """Cross-check the reused admission results; fail closed on any drift."""
    if pinned.get('pyd_sha256') not in ROOT.SUPPORTED_PYDS:
        raise ObserverError('pyd is not a reviewed V2 module')
    if layout.get('sha256') != pinned.get('pyd_sha256'):
        raise ObserverError('layout image hash differs from the pinned pyd')
    if pinned.get('client_sha256') != ROOT.CLIENT_SHA:
        raise ObserverError('Client SHA is not the pinned dd27a8')
    expected = (ROOT.GUEST_CLIENT_ROOT / 'Client.exe').resolve()
    if Path(str(pinned.get('executable', ''))).resolve() != expected:
        raise ObserverError('executable is not the pinned guest Client.exe')
    return {'client_sha256': pinned['client_sha256'],
            'pyd_sha256': pinned['pyd_sha256']}


def manager_address(client_base, frozen):
    """Layer field offset -> InputManager address; no pointer is dereferenced."""
    layer = client_base + (frozen['kLayer'] - IMAGE_BASE)
    manager = layer + frozen['kOffInputManager']
    if not 0x10000 <= manager <= 0xffffffff - 0x400:
        raise ObserverError('input manager address is outside the x86 space')
    return manager


def read_codes(read, base, offsets):
    first = min(offsets)
    if max(offsets) - first + 1 != len(offsets):
        raise ObserverError('code slots are not contiguous')
    raw = ROOT.stable_read(read, base + first, len(offsets))
    if raw is None or len(raw) != len(offsets):
        return None
    return raw


def observe_codes(read, manager, offsets, names, keys_offset):
    """Code bytes plus the high bit of only the keys[code] byte they name."""
    raw = read_codes(read, manager, offsets)
    first = min(offsets)
    result = {}
    for name, offset in zip(names, offsets):
        if raw is None:
            result[name] = {'code': None, 'highbit': None,
                            'reason': 'code_read_failed'}
            continue
        code = raw[offset - first]
        if not 1 <= code <= MAX_DIK_CODE:
            result[name] = {'code': code, 'highbit': None,
                            'reason': 'illegal_code'}
            continue
        state = ROOT.stable_read(read, manager + keys_offset + code, 1)
        if state is None or len(state) != 1:
            result[name] = {'code': code, 'highbit': None,
                            'reason': 'key_read_failed'}
        else:
            result[name] = {'code': code, 'highbit': (state[0] >> 7) & 1,
                            'reason': None}
    return result


def _region_range_ok(address, size):
    return 0x10000 <= address <= 0xffffffff - size + 1


def _region_read(read, address, size):
    if not _region_range_ok(address, size):
        return None
    try:
        return ROOT.stable_read(read, address, size)
    except Exception:
        return None


def _region_u32(read, address):
    raw = _region_read(read, address, 4)
    return None if raw is None else int.from_bytes(raw, 'little')


def region_unknown(reason):
    return {'relation': WORLD_REGION_RELATION, 'status': 'unknown',
            'reason': reason, 'rect': None, 'columns': None, 'rows': None}


def world_region_snapshot(read, game):
    """Read the current field rectangle from the admitted game; no pointers."""
    if not _region_range_ok(
            game, WORLD_FROM_GAME + WORLD_FIELD_MANAGER_OFFSET + 4):
        return region_unknown('game_invalid')
    world = game + WORLD_FROM_GAME
    world_game = _region_u32(read, world + WORLD_GAME_OFFSET)
    if world_game is None:
        return region_unknown('world_game_read_failed')
    if world_game != game:
        return region_unknown('world_game_mismatch')
    field_manager = _region_u32(read, world + WORLD_FIELD_MANAGER_OFFSET)
    if field_manager is None:
        return region_unknown('field_manager_read_failed')
    if not _region_range_ok(field_manager, FIELD_MANAGER_RECT_OFFSET + 16):
        return region_unknown('field_manager_pointer_invalid')
    manager_world = _region_u32(
        read, field_manager + FIELD_MANAGER_WORLD_OFFSET)
    if manager_world is None:
        return region_unknown('field_manager_world_read_failed')
    if manager_world != world:
        return region_unknown('field_manager_world_mismatch')
    raw = _region_read(read, field_manager + FIELD_MANAGER_RECT_OFFSET, 16)
    if raw is None:
        return region_unknown('rect_read_failed')
    dims = _region_read(read, world + WORLD_COLUMNS_OFFSET, 8)
    if dims is None:
        return region_unknown('world_size_read_failed')
    columns = int.from_bytes(dims[0:4], 'little')
    rows = int.from_bytes(dims[4:8], 'little')
    if not (1 <= columns <= MAX_WORLD_SIZE and
            1 <= rows <= MAX_WORLD_SIZE):
        return region_unknown('world_size_invalid')
    left, top, width, height = struct.unpack('<4i', raw)
    if left < 0 or top < 0 or width < 1 or height < 1:
        return region_unknown('rect_invalid')
    if (left >= columns or top >= rows or width > columns - left or
            height > rows - top):
        return region_unknown('rect_outside_world')
    return {'relation': WORLD_REGION_RELATION, 'status': 'sampled',
            'reason': None, 'rect': [left, top, width, height],
            'columns': columns, 'rows': rows}


def new_stats():
    return {
        'rows': 0, 'rows_with_unknown': 0,
        'gate': {('%x' % offset): {'values': {}, 'transitions': 0,
                                   'first': None, 'last': None, 'unknown': 0}
                 for offset in GATE_OFFSETS},
        'directions': {name: {'codes': {}, 'highbit': {'0': 0, '1': 0},
                              'changes': 0, 'last': None, 'unknown': 0}
                       for name in DIRECTION_NAMES},
        'action_slots': {('%x' % offset): {
            'codes': {}, 'highbit': {'0': 0, '1': 0}, 'changes': 0,
            'last': None, 'unknown': 0} for offset in ACTION_OFFSETS},
        'local': {'ids': {}, 'first': None, 'last': None, 'moves': 0,
                  'max_sample_step_x_px': 0.0, 'max_sample_step_y_px': 0.0,
                  'unknown': 0},
        'world_region': {'status': {}, 'reasons': {}, 'rects': {},
                         'dimensions': {}, 'last': None},
    }


def _bump(table, key):
    table[key] = table.get(key, 0) + 1


def _update_code_stats(item, entry):
    _bump(item['codes'], str(entry['code']))
    current = (entry['code'], entry['highbit'])
    if item['last'] is not None and current != item['last']:
        item['changes'] += 1
    item['last'] = current
    if entry['highbit'] is None:
        item['unknown'] += 1
    else:
        _bump(item['highbit'], str(entry['highbit']))


def update_stats(stats, row):
    stats['rows'] += 1
    unknown = False
    for offset in GATE_OFFSETS:
        key = '%x' % offset
        value = row['gate_raw'][key]
        item = stats['gate'][key]
        if value is None:
            item['unknown'] += 1
            unknown = True
            continue
        _bump(item['values'], str(value))
        if item['first'] is None:
            item['first'] = value
        if item['last'] is not None and item['last'] != value:
            item['transitions'] += 1
        item['last'] = value
    for group, table in (('directions', stats['directions']),
                         ('action_slots', stats['action_slots'])):
        for name, entry in row[group].items():
            _update_code_stats(table[name], entry)
            unknown = unknown or entry['highbit'] is None
    local = row['local']
    if local['status'] != 'sampled':
        stats['local']['unknown'] += 1
        unknown = True
    else:
        point = (local['x'], local['y'])
        _bump(stats['local']['ids'], str(local['id']))
        if stats['local']['first'] is None:
            stats['local']['first'] = [local['id'], local['x'], local['y']]
        if stats['local']['last'] is not None:
            dx = abs(point[0] - stats['local']['last'][1])
            dy = abs(point[1] - stats['local']['last'][2])
            stats['local']['max_sample_step_x_px'] = max(
                stats['local']['max_sample_step_x_px'], dx)
            stats['local']['max_sample_step_y_px'] = max(
                stats['local']['max_sample_step_y_px'], dy)
            if dx or dy:
                stats['local']['moves'] += 1
        stats['local']['last'] = [local['id'], local['x'], local['y']]
    region = row.get('world_region')
    if not isinstance(region, dict):
        _bump(stats['world_region']['status'], 'missing')
        stats['world_region']['last'] = {'status': 'missing'}
        unknown = True
    else:
        status = str(region.get('status'))
        _bump(stats['world_region']['status'], status)
        if status == 'sampled':
            rect = region.get('rect')
            columns = region.get('columns')
            rows = region.get('rows')
            _bump(stats['world_region']['rects'], json.dumps(rect))
            _bump(stats['world_region']['dimensions'],
                  '%sx%s' % (columns, rows))
            stats['world_region']['last'] = {
                'status': 'sampled', 'rect': rect,
                'columns': columns, 'rows': rows}
        elif status == 'not_configured':
            stats['world_region']['last'] = {
                'status': 'not_configured', 'reason': region.get('reason')}
        else:
            reason = str(region.get('reason') or 'unknown')
            _bump(stats['world_region']['reasons'], reason)
            stats['world_region']['last'] = {
                'status': 'unknown', 'reason': reason}
            unknown = True
    if unknown:
        stats['rows_with_unknown'] += 1
    return stats


def finish_stats(stats):
    stats['local']['max_sample_step_x_px'] = round(
        stats['local']['max_sample_step_x_px'], 3)
    stats['local']['max_sample_step_y_px'] = round(
        stats['local']['max_sample_step_y_px'], 3)
    return stats


class Sampler:
    """Bounded sampling loop with injected read/clock/scene dependencies."""

    def __init__(self, *, read, clock, sleep, alive, identity, environment,
                 case_state, scene, budget, manager, frozen, start, deadline,
                 seconds, max_samples=MAX_SAMPLES, interval_ms=INTERVAL_MS,
                 region_snapshot=None):
        self.read = read
        self.clock = clock
        self.sleep = sleep
        self.alive = alive
        self.identity = identity
        self.environment = environment
        self.case_state = case_state
        self.scene = scene
        self.budget = budget
        self.manager = manager  # InputManager; gate/direction reads only
        self.region_snapshot = region_snapshot
        self.frozen = frozen
        self.start = start
        self.deadline = deadline
        self.seconds = seconds
        self.max_samples = max_samples
        self.interval_ms = interval_ms
        self.stats = new_stats()
        self.last_scene = {}
        self.samples = 0
        self.stop_reason = None

    def sample_once(self, index, elapsed):
        row = {'relation': RELATION, 'i': index, 't': round(elapsed, 4)}
        gates = ROOT.stable_read(self.read, self.manager + GATE_OFFSETS[0],
                                 len(GATE_OFFSETS))
        if gates is None or len(gates) != len(GATE_OFFSETS):
            row['gate_raw'] = {'1fc': None, '1fd': None}
        else:
            row['gate_raw'] = {'1fc': gates[0], '1fd': gates[1]}
        keys = self.frozen['kOffInputKeyboard']
        row['directions'] = observe_codes(
            self.read, self.manager, DIRECTION_OFFSETS, DIRECTION_NAMES, keys)
        row['action_slots'] = observe_codes(
            self.read, self.manager, ACTION_OFFSETS,
            tuple('%x' % offset for offset in ACTION_OFFSETS), keys)
        try:
            scene = self.scene()
        except Exception as error:
            scene = {'status': 'scene_error',
                     'error': '%s: %s' % (type(error).__name__, error)}
        if not isinstance(scene, dict):
            scene = {'status': 'scene_unavailable'}
        self.last_scene = scene
        row['scene_clock_ms'] = scene.get('scene_clock_ms')
        local = scene.get('local_player')
        if isinstance(local, dict):
            row['local'] = {'status': 'sampled', 'id': local.get('actor_id'),
                            'x': local.get('x'), 'y': local.get('y'),
                            'units': 'float_pixels'}
        else:
            row['local'] = {'status': 'unknown', 'units': 'float_pixels',
                            'reason': scene.get('local_player_error')
                            or scene.get('status') or 'scene_unavailable'}
        if self.region_snapshot is None:
            row['world_region'] = {
                'relation': WORLD_REGION_RELATION,
                'status': 'not_configured',
                'reason': 'region_snapshot_not_configured',
                'rect': None, 'columns': None, 'rows': None}
        else:
            try:
                region = self.region_snapshot()
            except Exception as error:
                region = region_unknown(
                    'region_error:%s' % type(error).__name__)
            if not isinstance(region, dict):
                region = region_unknown('region_snapshot_invalid')
            row['world_region'] = region
        return row

    def run(self):
        end = min(self.start + self.seconds, self.deadline)
        next_at = self.start
        next_env = self.start
        index = 0
        stop = 'duration_reached'
        while True:
            now = self.clock()
            if now >= self.deadline:
                stop = 'deadline_reached'
                break
            if now >= end:
                stop = 'duration_reached'
                break
            if index >= self.max_samples:
                stop = 'sample_cap'
                break
            case = self.case_state()
            if case == 'finished':
                stop = 'case_finished'
                break
            if case == 'stop':
                stop = 'stop_marker'
                break
            if not self.alive():
                stop = 'process_exited'
                break
            ok, why = self.identity()
            if not ok:
                stop = 'identity_lost:%s' % (why or 'unknown')
                break
            if now >= next_env:
                next_env = now + ENV_RECHECK_SECONDS
                ok, why = self.environment()
                if not ok:
                    stop = 'environment_lost:%s' % (why or 'unknown')
                    break
            row = self.sample_once(index, now - self.start)
            self.budget.write(row)
            update_stats(self.stats, row)
            index += 1
            self.samples = index
            next_at += self.interval_ms / 1000.0
            if next_at < self.clock():
                next_at = self.clock() + self.interval_ms / 1000.0
            self.sleep(max(0.0, min(next_at, end) - self.clock()))
        self.stop_reason = stop
        return stop


def close_quietly(target):
    close = getattr(target, 'close', None)
    if close is None:
        return False
    try:
        close()
        return True
    except Exception:
        return False


def capture(process, budget, sampler):
    """Run the bounded sampler and always close both injected handles."""
    error = None
    try:
        stop = sampler.run()
    except ROOT.OutputLimit as failure:
        stop, error = 'output_limit', str(failure)
    except Exception as failure:
        stop, error = 'sampling_error', '%s: %s' % (type(failure).__name__,
                                                    failure)
    finally:
        close_quietly(budget)
        close_quietly(process)
    return stop, error


_KERNEL32 = None


def _kernel32():
    global _KERNEL32
    if _KERNEL32 is None:
        kernel = ctypes.WinDLL('kernel32', use_last_error=True)
        kernel.GetProcessId.argtypes = [ctypes.c_void_p]
        kernel.GetProcessId.restype = ctypes.c_uint32
        _KERNEL32 = kernel
    return _KERNEL32


def recheck_process(process, pinned):
    """Per-sample PID + image path + creation time, on the existing handle."""
    try:
        if process.handle is None:
            return False, 'handle_closed'
        if _kernel32().GetProcessId(process.handle) != pinned['pid']:
            return False, 'pid_changed'
    except Exception:
        return False, 'pid_query_failed'
    return ROOT.recheck_identity(process, pinned['executable'],
                                 pinned['created_filetime'])


def source_state(pinned):
    """Module/source hashes, re-read at least once per second."""
    try:
        if ROOT.sha256_file(pinned['pyd']) != pinned['pyd_sha256']:
            return False, 'module_source_changed'
        if ROOT.sha256_file(pinned['executable']) != ROOT.CLIENT_SHA:
            return False, 'client_source_changed'
    except OSError as error:
        return False, 'source_unreadable:%s' % error
    return True, None


def check_environment(read, pinned, scene, source_check=None):
    """Live guest scene plus hashes; an empty scene is never accepted."""
    ok, why = (source_check or (lambda: source_state(pinned)))()
    if not ok:
        return ok, why
    probe = dict(scene or {})
    probe['layer_scene_mode'] = ROOT.read_u32_stable(
        read, ROOT.LAYER_SCENE_MODE_ADDRESS)
    ok, why = ROOT.scene_ok(probe)
    if not ok:
        return False, 'scene_%s' % why
    if not ROOT.guest_flag_ok(probe):
        return False, 'role_changed'
    return True, None


def sample_environment(read, scene_sample, pinned, source_check=None):
    """Take a fresh scene for every probe; the first probe is not stale."""
    try:
        scene = scene_sample()
    except Exception as error:
        return False, 'scene_read_failed:%s' % type(error).__name__
    if not isinstance(scene, dict) or not scene:
        return False, 'scene_unavailable'
    return check_environment(read, pinned, scene, source_check)


def attach_wait_state(has_summary, has_stop, clock, attach_deadline):
    """Stop the bounded attach wait instead of retrying past a finished case."""
    if has_summary():
        return 'case_finished'
    if has_stop():
        return 'stop_marker'
    if clock() >= attach_deadline:
        return 'deadline_reached'
    return None


def write_summary(out, summary):
    (out / 'SUMMARY.json').write_text(
        json.dumps(summary, ensure_ascii=False, indent=2) + '\n',
        encoding='utf-8')


def main(argv=None):
    parser = argparse.ArgumentParser(
        description='Read-only native input-gate observer (no input, no '
                    'writes, pinned guest only).')
    parser.add_argument('--case', required=True,
                        help='case directory under T/audit/nopath-live')
    parser.add_argument('--output', required=True,
                        help='fresh output directory directly under T/audit')
    parser.add_argument('--seconds', type=float, default=DEFAULT_SECONDS,
                        help='sampling seconds, %d..%d'
                             % (MIN_SECONDS, MAX_SECONDS))
    args = parser.parse_args(argv)
    if not MIN_SECONDS <= args.seconds <= MAX_SECONDS:
        parser.error('--seconds must stay in %d..%d'
                     % (MIN_SECONDS, MAX_SECONDS))

    now = ROOT.utc_now()
    hard = ROOT.parse_utc(HARD_DEADLINE_UTC)
    if now >= hard:
        print(json.dumps({'status': 'refused', 'verdict': 'observation_only',
                          'fail_reasons': ['hard deadline %s already passed'
                                           % HARD_DEADLINE_UTC]},
                         ensure_ascii=False))
        return 2

    case = ROOT.resolve_case(args.case)
    out = ROOT.prepare_output(args.output, case)
    started = time.monotonic()
    remaining = (hard - now).total_seconds()
    deadline = started + remaining
    summary = {
        'schema': 'qqt-peer-input-gate-audit-v1', 'relation': RELATION,
        'verdict': 'observation_only',
        'scope': ('InputManager gate bytes 0x1FC/0x1FD, direction code slots, '
                  'keyboard high bit, local actor id/float-pixel XY, and the '
                  'field-manager current rectangle/world columns/rows'),
        'case': str(case), 'output': str(out), 'role': 'guest',
        'started_utc': now.strftime('%Y-%m-%dT%H:%M:%SZ'),
        'deadline_utc': hard.strftime('%Y-%m-%dT%H:%M:%SZ'),
        'hard_deadline_utc': HARD_DEADLINE_UTC,
        'requested_seconds': args.seconds, 'sampling_seconds': None,
        'interval_ms': INTERVAL_MS, 'max_samples': MAX_SAMPLES,
        'jsonl_limit_bytes': JSONL_LIMIT_BYTES,
        'attach_wait_seconds': ATTACH_WAIT_SECONDS,
        'gate_semantics': GATE_SEMANTICS,
        'direction_semantics': DIRECTION_SEMANTICS,
        'world_region_semantics': WORLD_REGION_SEMANTICS,
        'coordinate_units': {
            'local_xy': 'float pixels; no Q10 conversion',
            'gate': 'raw byte',
            'highbit': 'byte >> 7 of keyboard snapshot',
            'world_region': ('raw int32 rectangle plus columns/rows; no '
                             'local-XY inside/outside derivation')},
        'offsets': {
            'manager_from_layer': hex(EXPECTED_FROZEN['kOffInputManager']),
            'gate': [hex(offset) for offset in GATE_OFFSETS],
            'direction_codes': [hex(offset) for offset in DIRECTION_OFFSETS],
            'action_slots': [hex(offset) for offset in ACTION_OFFSETS],
            'keyboard': hex(EXPECTED_FROZEN['kOffInputKeyboard']),
            'world_region': {
                'world': 'game+0x1310',
                'game_backref': 'world+0x37f8',
                'field_manager': 'world+0x3b80',
                'field_manager_world_backref': 'field_manager+0x1c',
                'rect': 'field_manager+0x20 (left,top,width,height int32)',
                'columns': 'world+0x3b78',
                'rows': 'world+0x3b7c',
                'world_size_range': '1..256',
            },
        },
        'attach': {'admitted': False, 'attempts': 0, 'errors': []},
        'status': 'refused', 'stop_reason': None, 'fail_reasons': [],
        'samples': 0, 'jsonl_bytes': 0, 'jsonl_lines': 0, 'elapsed_s': None,
        'claims': ('asynchronous read-only scalar observation of fixed fields; '
                   'gate bytes are raw; the field rectangle is a game-rooted '
                   'snapshot; a completed capture does not prove QA walking, '
                   'native consumption, that a movement callback applied this '
                   'frame or fixed movement feel'),
    }
    frozen = layout = pinned = None
    process = None
    sampler = None
    budget = None
    sampling_started = None
    try:
        frozen, frozen_sha = load_frozen_layout()
        summary['frozen_layout'] = {
            'source': FROZEN_HEADER.relative_to(T).as_posix(),
            'sha256': frozen_sha,
            'values': {key: hex(value) for key, value in frozen.items()},
        }
        role_dir = ROOT.check_role(case)
        rooted = ROOT.load_root_module()
        pinned = ROOT.load_pinned(role_dir)
        layout = ROOT.build_observation_layout(rooted, pinned['pyd'])
        summary['pins'] = check_pins(pinned, layout)
        summary['pins']['executable'] = Path(
            pinned['executable']).resolve().relative_to(T).as_posix()
        summary['pins']['symbol'] = layout['symbol']
        if pinned['pyd_sha256'] == ROOT.QA_INPUT_PYD_SHA:
            summary['pins']['qa_macro_proof'] = 'Root QA-input ABI proof accepted'
        attach_deadline = min(started + ATTACH_WAIT_SECONDS, deadline - 1.0)
        if (case / 'summary.json').exists():
            summary['status'] = 'refused_case_finished'
            summary['fail_reasons'] = ['case already has summary.json']
            write_summary(out, summary)
            return 1
        attach_stop = None
        while True:
            attach_stop = attach_wait_state(
                lambda: (case / 'summary.json').exists(),
                lambda: (case / 'STOP').exists(), time.monotonic,
                attach_deadline)
            if attach_stop:
                break
            summary['attach']['attempts'] += 1
            try:
                process, addresses, game, admitted = ROOT.attach(
                    rooted, pinned, layout)
                break
            except Exception as error:
                summary['attach']['errors'].append(
                    '%s: %s' % (type(error).__name__, error))
                summary['attach']['errors'] = summary['attach']['errors'][-20:]
                process = None
                time.sleep(0.5)
        if process is None:
            summary['status'] = attach_stop or 'attach_timeout'
            summary['fail_reasons'] = [
                'attach stopped before admission: %s' % summary['status']]
            summary['elapsed_s'] = round(time.monotonic() - started, 3)
            write_summary(out, summary)
            return 1
        summary['attach'].update({
            'admitted': True, 'pid': pinned['pid'],
            'hooks': admitted['hooks'], 'scene': admitted['scene'],
            'pyd_symbol_rva': admitted['pyd_symbol_rva'],
            'pyd_image_size': admitted['pyd_image_size'],
            'header_probe_sha256': admitted['header_probe_sha256'],
            'runtime_code': admitted.get('runtime_code'),
        })
        manager = manager_address(rooted.CLIENT_BASE, frozen)
        # InputManager only: used by the existing gate/direction reads.  The
        # field-region snapshot is rooted at `game` and never uses this object.
        summary['manager'] = {
            'offset_from_layer': hex(frozen['kOffInputManager']),
            'derived': 'layer field, no deref',
            'role': 'InputManager (gate/direction only; not field_manager)'}
        budget = ROOT.JsonlBudget(out / 'samples.jsonl', JSONL_LIMIT_BYTES)
        # Sampling starts only after admission, attach and the JSONL budget;
        # the 20 s window must not be eaten by the 20-40 s attach wait.
        sampling_started = time.monotonic()

        def identity():
            return recheck_process(process, pinned)

        def scene_now():
            return rooted.scene_sample_ext(process.read, addresses['frame'],
                                           layout)

        def region_now():
            return world_region_snapshot(process.read, game)

        def environment():
            # Fresh scene on every probe, including the first one: never hand
            # an empty or stale dict to scene_ok.
            if ROOT.read_u32_stable(process.read, rooted.GAME_SLOT) != game:
                return False, 'game_changed'
            return sample_environment(process.read, scene_now, pinned)

        def case_state():
            if (case / 'summary.json').exists():
                return 'finished'
            return 'stop' if (case / 'STOP').exists() else 'open'

        sampler = Sampler(
            read=process.read, clock=time.monotonic, sleep=time.sleep,
            alive=process.alive, identity=identity, environment=environment,
            case_state=case_state, scene=scene_now, budget=budget,
            manager=manager, frozen=frozen, start=sampling_started,
            deadline=deadline, seconds=args.seconds,
            region_snapshot=region_now)
        stop, error = capture(process, budget, sampler)
        process = None
        if error:
            summary['fail_reasons'].append(error)
    except Exception as error:
        refused = isinstance(error, (ObserverError, ROOT.decode.DecodeError))
        summary['status'] = 'refused' if refused else 'error'
        summary['fail_reasons'].append(
            str(error) if refused else '%s: %s' % (type(error).__name__, error))
        summary['elapsed_s'] = round(time.monotonic() - started, 3)
        if budget is not None:
            close_quietly(budget)
        if process is not None:
            close_quietly(process)
        write_summary(out, summary)
        return 1

    summary['status'] = stop
    summary['stop_reason'] = stop
    summary['samples'] = sampler.samples
    summary['sampling_seconds'] = round(time.monotonic() - sampling_started, 3)
    summary['jsonl_bytes'] = budget.written
    summary['jsonl_lines'] = budget.lines
    summary['stats'] = finish_stats(sampler.stats)
    summary['last_scene'] = {key: sampler.last_scene.get(key) for key in
                             ('status', 'map_id', 'scene_state', 'practice',
                              'hostflag', 'scene_clock_ms')}
    summary['elapsed_s'] = round(time.monotonic() - started, 3)
    write_summary(out, summary)
    observed = stop in ('duration_reached', 'sample_cap', 'deadline_reached')
    print(json.dumps({'status': stop, 'verdict': 'observation_only',
                      'observed': observed, 'samples': sampler.samples,
                      'gate_last': {key: item['last'] for key, item in
                                    summary['stats']['gate'].items()},
                      'local_last': summary['stats']['local']['last'],
                      'world_region_last': summary['stats']['world_region']['last'],
                      'fail_reasons': summary['fail_reasons'],
                      'output': str(out)}, ensure_ascii=False))
    return 0 if observed and sampler.samples else 1


if __name__ == '__main__':
    try:
        code = main()
    except (ObserverError, ROOT.decode.DecodeError) as error:
        print(json.dumps({'status': 'refused', 'verdict': 'observation_only',
                          'fail_reasons': [str(error)]}, ensure_ascii=False))
        code = 2
    raise SystemExit(code)
