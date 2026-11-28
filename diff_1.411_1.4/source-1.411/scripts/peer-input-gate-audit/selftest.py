"""Offline fixture for the read-only input-gate observer.

No process, no Win32 handle, no Client/server, no file write: every check
injects a fake read/clock/handle/budget.  It covers the refusals (wrong pyd,
path, epoch, scene), unknown reads, raw gate bytes, illegal code bounds, float
pixels, the current field rectangle snapshot, STOP/deadline close and the
3000-sample / 8 MiB limits.
"""
from __future__ import annotations

import contextlib
import importlib.util
import io
import json
import types
from datetime import timedelta
from pathlib import Path

HERE = Path(__file__).resolve().parent
T = HERE.parents[2]
_spec = importlib.util.spec_from_file_location(
    'peer_input_gate_audit_observe', HERE / 'observe.py')
observe = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(observe)
ROOT = observe.ROOT
INPUT_MANAGER = observe.manager_address(0x400000, observe.EXPECTED_FROZEN)
FIELD_MANAGER = 0x230000
GAME = 0x00100000
WORLD = GAME + observe.WORLD_FROM_GAME
REGION_RECT = (4, 2, 5, 5)
REGION_COLUMNS = 21
REGION_ROWS = 18
GAME_SLOT = 0x80724c  # Client.exe game pointer slot (Root peer-nopath-live)

FAILED = []
COUNT = 0


def check(name, ok, detail=''):
    global COUNT
    COUNT += 1
    if not ok:
        FAILED.append(name)
    print('%s %s%s' % ('PASS' if ok else 'FAIL', name,
                       ('  [%s]' % detail) if detail and not ok else ''))


def rejects(action):
    try:
        action()
    except ROOT.ObserverError:
        return True
    except Exception:
        return False
    return False


class Memory:
    """Fake read(): exact ranges only, every access recorded."""

    def __init__(self, values=None):
        self.values = dict(values or {})
        self.reads = []

    def __call__(self, address, size):
        self.reads.append((address, size))
        data = self.values.get(address)
        if data is None or len(data) < size:
            return None
        return data[:size]

    def allowed(self, codes):
        allowed = {(INPUT_MANAGER + 0x1fc, 2), (INPUT_MANAGER + 0x4f, 4),
                   (INPUT_MANAGER + 0x54, 4)}
        for code in codes:
            allowed.add((INPUT_MANAGER + 0x7c + code, 1))
        return allowed


DIRECTION_CODES = bytes([0xcb, 0xcd, 0xc8, 0xd0])
ACTION_CODES = bytes([0x1d, 0x00, 0x02, 0x03])
KEYS = {0xcb: 0x80, 0xcd: 0x00, 0xc8: 0xff, 0xd0: 0x7f,
        0x1d: 0x00, 0x02: 0x80, 0x03: 0x00}


def memory(gates=(0, 1), direction_codes=DIRECTION_CODES,
           action_codes=ACTION_CODES, keys=None):
    keys = KEYS if keys is None else keys
    values = {
        INPUT_MANAGER + 0x1fc: bytes(gates),
        INPUT_MANAGER + 0x4f: direction_codes,
        INPUT_MANAGER + 0x54: action_codes,
    }
    for code, value in keys.items():
        values[INPUT_MANAGER + 0x7c + code] = bytes([value])
    return Memory(values)


def scene(x=123.456, y=78.5, actor=7, clock=4242):
    return lambda: {'status': 'sampled_async', 'map_id': 1800,
                    'scene_state': 1, 'practice': 0, 'hostflag': 0,
                    'scene_clock_ms': clock,
                    'local_player': {'actor_id': actor, 'x': x, 'y': y}}


def region_values(rect=REGION_RECT, columns=REGION_COLUMNS, rows=REGION_ROWS,
                  world=WORLD, game=GAME, field_manager=FIELD_MANAGER,
                  world_game=None, field_manager_world=None):
    return {
        world + observe.WORLD_GAME_OFFSET: (
            game if world_game is None else world_game).to_bytes(4, 'little'),
        world + observe.WORLD_FIELD_MANAGER_OFFSET: field_manager.to_bytes(
            4, 'little'),
        field_manager + observe.FIELD_MANAGER_WORLD_OFFSET: (
            world if field_manager_world is None
            else field_manager_world).to_bytes(4, 'little'),
        field_manager + observe.FIELD_MANAGER_RECT_OFFSET: b''.join(
            int(value & 0xffffffff).to_bytes(4, 'little') for value in rect),
        world + observe.WORLD_COLUMNS_OFFSET: (
            columns.to_bytes(4, 'little') + rows.to_bytes(4, 'little')),
    }


class Clock:
    def __init__(self, now=1000.0, step=0.02):
        self.now = now
        self.step = step

    def __call__(self):
        return self.now

    def sleep(self, seconds):
        self.now += max(seconds, self.step)


class Budget:
    def __init__(self, limit=None):
        self.rows = []
        self.limit = limit
        self.closed = 0

    def write(self, row):
        if self.limit is not None and len(self.rows) >= self.limit:
            raise ROOT.OutputLimit('bounded fixture budget')
        self.rows.append(row)

    def close(self):
        self.closed += 1


class Process:
    def __init__(self, running=True, close_error=False):
        self.running = running
        self.close_error = close_error
        self.closed = 0
        self.handle = 1

    def alive(self):
        return self.running

    def close(self):
        self.closed += 1
        if self.close_error:
            raise OSError('fixture close failure')


def sampler(mem, clock, budget, *, scene_fn=None, case='open', running=True,
            identity=(True, None), environment=(True, None),
            environment_fn=None, seconds=20, max_samples=observe.MAX_SAMPLES,
            deadline=None, start=1000.0, region_fn=None):
    probe = environment_fn or (lambda: environment)
    return observe.Sampler(
        read=mem, clock=clock, sleep=clock.sleep, alive=lambda: running,
        identity=lambda: identity, environment=probe,
        case_state=lambda: case, scene=scene_fn or scene(), budget=budget,
        manager=INPUT_MANAGER, frozen=observe.EXPECTED_FROZEN, start=start,
        deadline=start + 1000 if deadline is None else deadline,
        seconds=seconds, max_samples=max_samples, region_snapshot=region_fn)


class FakeTime:
    def __init__(self, now=1000.0):
        self.now = float(now)

    def monotonic(self):
        return self.now

    def sleep(self, seconds):
        self.now += max(0.0, seconds)


class MemoryBudget:
    def __init__(self):
        self.rows = []
        self.closed = 0
        self.written = 0
        self.lines = 0

    def write(self, row):
        self.rows.append(row)
        self.lines += 1
        self.written += len(json.dumps(row, ensure_ascii=False)) + 1

    def close(self):
        self.closed += 1


def run_main_pipeline(attach_seconds, remaining_seconds):
    """Drive the real observe.main() with a fake ROOT/clock/handle/budget."""
    hard = ROOT.parse_utc(observe.HARD_DEADLINE_UTC)
    fake_time = FakeTime(1000.0)
    budget = MemoryBudget()
    process = Process()
    case = T / 'audit' / '__gate_fixture_case__'
    out = T / 'audit' / '__gate_fixture_out__'
    game = 0x00100000
    manager = observe.manager_address(0x400000, observe.EXPECTED_FROZEN)
    field_manager = FIELD_MANAGER
    world = game + observe.WORLD_FROM_GAME
    values = {
        GAME_SLOT: game.to_bytes(4, 'little'),
        ROOT.LAYER_SCENE_MODE_ADDRESS: (1).to_bytes(4, 'little'),
        manager + 0x1fc: bytes([0, 1]),
        manager + 0x4f: DIRECTION_CODES,
        manager + 0x54: ACTION_CODES,
    }
    values.update(region_values(game=game, world=world,
                                field_manager=field_manager))
    # Rejection decoys: if the region chain wrongly starts at the
    # InputManager, it sees a valid-looking world and a different rect.
    values[manager + observe.FIELD_MANAGER_WORLD_OFFSET] = world.to_bytes(
        4, 'little')
    values[manager + observe.FIELD_MANAGER_RECT_OFFSET] = b''.join(
        int(value & 0xffffffff).to_bytes(4, 'little')
        for value in (1, 1, 2, 2))
    for code, value in KEYS.items():
        values[manager + 0x7c + code] = bytes([value])
    process.read = Memory(values)
    admitted = {'hooks': [], 'scene': {'map_id': 1800},
                'pyd_symbol_rva': 0x1000, 'pyd_image_size': 0x100000,
                'header_probe_sha256': 'e' * 64, 'runtime_code': []}
    pinned = {'pid': 4242, 'created_filetime': 1,
              'executable': str((ROOT.GUEST_CLIENT_ROOT
                                 / 'Client.exe').resolve()),
              'client_sha256': 'c' * 64, 'pyd_sha256': 'a' * 64,
              'pyd': str(observe.FROZEN_HEADER)}
    layout = {'sha256': 'a' * 64, 'symbol': 'fixture::autonomyEntries',
              'symbol_rva': 0x1000, 'image_size': 0x100000}
    scene_calls = {'n': 0}

    class Harness:
        CLIENT_BASE = 0x400000
        GAME_SLOT = GAME_SLOT

        def scene_sample_ext(self, read, frame, layout_):
            scene_calls['n'] += 1
            return {'status': 'sampled_async', 'map_id': 1800,
                    'scene_state': 1, 'practice': 0, 'hostflag': 0,
                    'scene_clock_ms': 9000 + scene_calls['n'],
                    'local_player': {'actor_id': 7,
                                     'x': 100.0 + 0.01 * scene_calls['n'],
                                     'y': 50.0}}

    def attach(root, pin, lay):
        fake_time.sleep(attach_seconds)
        return process, {'frame': 0x500000}, game, admitted

    fake_root = types.SimpleNamespace(
        resolve_case=lambda path: case,
        prepare_output=lambda path, observed: out,
        check_role=lambda observed: 'fixture-role',
        load_pinned=lambda role: pinned,
        build_observation_layout=lambda root, pyd: layout,
        load_root_module=lambda: Harness(), attach=attach,
        JsonlBudget=lambda path, limit: budget,
        read_u32_stable=ROOT.read_u32_stable, stable_read=ROOT.stable_read,
        scene_ok=ROOT.scene_ok, guest_flag_ok=ROOT.guest_flag_ok,
        parse_utc=ROOT.parse_utc, sha256_file=ROOT.sha256_file,
        utc_now=lambda: hard - timedelta(seconds=remaining_seconds),
        CLIENT_BASE=0x400000, GAME_SLOT=GAME_SLOT,
        SUPPORTED_PYDS=('a' * 64,), CLIENT_SHA='c' * 64,
        GUEST_CLIENT_ROOT=ROOT.GUEST_CLIENT_ROOT,
        QA_INPUT_PYD_SHA='d' * 64,
        LAYER_SCENE_MODE_ADDRESS=ROOT.LAYER_SCENE_MODE_ADDRESS,
        OutputLimit=ROOT.OutputLimit, decode=ROOT.decode)
    captured, summaries = [], []
    real_capture = observe.capture

    def spy_capture(proc, budget_arg, sampler_arg):
        captured.append({'start': sampler_arg.start,
                         'seconds': sampler_arg.seconds,
                         'deadline': sampler_arg.deadline,
                         'clock': sampler_arg.clock(),
                         'has_region': callable(
                             getattr(sampler_arg, 'region_snapshot', None))})
        return real_capture(proc, budget_arg, sampler_arg)

    saved = (observe.ROOT, observe.time, observe.write_summary,
             observe.source_state, observe.recheck_process, observe.capture)
    observe.ROOT = fake_root
    observe.time = fake_time
    observe.write_summary = lambda path, summary: summaries.append(
        json.loads(json.dumps(summary, ensure_ascii=False)))
    observe.source_state = lambda pin: (True, None)
    observe.recheck_process = lambda proc, pin: (True, None)
    observe.capture = spy_capture
    try:
        with contextlib.redirect_stdout(io.StringIO()):
            code = observe.main(['--case', str(case), '--output', str(out),
                                 '--seconds', '20'])
    finally:
        (observe.ROOT, observe.time, observe.write_summary,
         observe.source_state, observe.recheck_process,
         observe.capture) = saved
    return {'code': code, 'summary': summaries[-1], 'budget': budget,
            'process': process, 'captured': captured, 'case': case,
            'out': out}


def main():
    # -- fixed limits and labels -------------------------------------------
    check('seconds window is 20..30',
          (observe.MIN_SECONDS, observe.MAX_SECONDS) == (20, 30))
    check('sample cap is 3000', observe.MAX_SAMPLES == 3000)
    check('jsonl limit is 8 MiB',
          observe.JSONL_LIMIT_BYTES == 8 * 1024 * 1024)
    check('interval is 20 ms', observe.INTERVAL_MS == 20)
    check('attach wait is 90 s', observe.ATTACH_WAIT_SECONDS == 90)
    check('hard deadline 04:51:06Z',
          observe.HARD_DEADLINE_UTC == '2026-11-14T04:51:06Z')
    check('relation label',
          observe.RELATION == 'asynchronous_readonly_input_scalars')
    check('decode refusal type is available',
          issubclass(ROOT.decode.DecodeError, ValueError))
    check('gate semantics stay raw',
          'raw bytes only' in observe.GATE_SEMANTICS
          and 'permission' in observe.GATE_SEMANTICS)
    check('direction semantics not native consumption',
          'not equal to native consumption' in observe.DIRECTION_SEMANTICS)
    check('e16 QA module is admitted by the reuse',
          ROOT.QA_INPUT_PYD_SHA in ROOT.SUPPORTED_PYDS)

    # -- frozen practice_checkpoint layout --------------------------------
    check('frozen header is the candidate pyd source',
          'candidate/formal-source-v2' in observe.FROZEN_HEADER.as_posix())
    text = observe.FROZEN_HEADER.read_text(encoding='utf-8')
    check('frozen layout parses to the proved offsets',
          observe.parse_frozen_layout(text) == observe.EXPECTED_FROZEN)
    broken = text.replace('kOffInputManager = 0x5c8',
                          'kOffInputManager = 0x5c')
    check('frozen InputManager offset drift rejected',
          broken != text and rejects(
              lambda: observe.parse_frozen_layout(broken)))
    check('InputManager is layer+0x5c8 (0x807040)',
          INPUT_MANAGER == 0x807040)
    check('InputManager relocates with the client base',
          observe.manager_address(0x500000, observe.EXPECTED_FROZEN)
          - INPUT_MANAGER == 0x100000)

    # -- current field rectangle snapshot ---------------------------------
    mem = Memory(region_values())
    snap = observe.world_region_snapshot(mem, GAME)
    check('world region legal rect sampled',
          snap == {'relation': 'asynchronous_readonly_world_region',
                   'status': 'sampled', 'reason': None,
                   'rect': [4, 2, 5, 5], 'columns': 21, 'rows': 18},
          str(snap))
    expected = sorted([
        (WORLD + observe.WORLD_GAME_OFFSET, 4),
        (WORLD + observe.WORLD_FIELD_MANAGER_OFFSET, 4),
        (FIELD_MANAGER + observe.FIELD_MANAGER_WORLD_OFFSET, 4),
        (FIELD_MANAGER + observe.FIELD_MANAGER_RECT_OFFSET, 16),
        (WORLD + observe.WORLD_COLUMNS_OFFSET, 8)] * 2)
    check('world region fields are double-read exactly',
          sorted(mem.reads) == expected, str(mem.reads))
    check('world region reads avoid the InputManager object',
          all(not (INPUT_MANAGER <= address < INPUT_MANAGER + 0x400)
              for address, _size in mem.reads), str(mem.reads))

    snap = observe.world_region_snapshot(Memory(region_values()), 0)
    check('invalid game address is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'game_invalid', str(snap))
    snap = observe.world_region_snapshot(
        Memory(region_values()), 0xffffffff)
    check('upper-bound game address is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'game_invalid', str(snap))
    values = region_values()
    del values[WORLD + observe.WORLD_GAME_OFFSET]
    snap = observe.world_region_snapshot(Memory(values), GAME)
    check('world game backref read failure is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'world_game_read_failed', str(snap))
    snap = observe.world_region_snapshot(
        Memory(region_values(world_game=GAME + 0x1000)), GAME)
    check('world game backref mismatch is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'world_game_mismatch', str(snap))
    values = region_values()
    del values[WORLD + observe.WORLD_FIELD_MANAGER_OFFSET]
    snap = observe.world_region_snapshot(Memory(values), GAME)
    check('field manager read failure is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'field_manager_read_failed', str(snap))
    values = region_values()
    values[WORLD + observe.WORLD_FIELD_MANAGER_OFFSET] = (
        0).to_bytes(4, 'little')
    snap = observe.world_region_snapshot(Memory(values), GAME)
    check('invalid field manager pointer is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'field_manager_pointer_invalid', str(snap))
    values = region_values()
    values[WORLD + observe.WORLD_FIELD_MANAGER_OFFSET] = (
        0xffffffff).to_bytes(4, 'little')
    snap = observe.world_region_snapshot(Memory(values), GAME)
    check('upper-bound field manager pointer is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'field_manager_pointer_invalid', str(snap))
    values = region_values()
    del values[FIELD_MANAGER + observe.FIELD_MANAGER_WORLD_OFFSET]
    snap = observe.world_region_snapshot(Memory(values), GAME)
    check('field manager world backref read failure is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'field_manager_world_read_failed', str(snap))
    snap = observe.world_region_snapshot(
        Memory(region_values(field_manager_world=WORLD + 0x100)), GAME)
    check('field manager world backref mismatch is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'field_manager_world_mismatch', str(snap))
    values = region_values()
    del values[FIELD_MANAGER + observe.FIELD_MANAGER_RECT_OFFSET]
    snap = observe.world_region_snapshot(Memory(values), GAME)
    check('field manager rect read failure is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'rect_read_failed', str(snap))

    for rect, reason in (
            ((-1, 2, 5, 5), 'rect_invalid'),
            ((4, 2, 0, 5), 'rect_invalid'),
            ((18, 2, 5, 5), 'rect_outside_world'),
            ((4, 15, 5, 5), 'rect_outside_world'),
            ((21, 2, 1, 1), 'rect_outside_world')):
        snap = observe.world_region_snapshot(
            Memory(region_values(rect=rect)), GAME)
        check('world region rect %s -> %s' % (rect, reason),
              snap['status'] == 'unknown' and snap['reason'] == reason,
              str(snap))
    for columns, rows in ((0, 18), (21, 0), (21, 257), (257, 18)):
        snap = observe.world_region_snapshot(
            Memory(region_values(columns=columns, rows=rows)), GAME)
        check('world region size %dx%d -> world_size_invalid'
              % (columns, rows),
              snap['status'] == 'unknown'
              and snap['reason'] == 'world_size_invalid', str(snap))
    snap = observe.world_region_snapshot(
        Memory(region_values(rect=(255, 255, 1, 1), columns=256,
                             rows=256)), GAME)
    check('world region accepts 256x256 edge cell',
          snap['status'] == 'sampled' and snap['rect'] == [255, 255, 1, 1],
          str(snap))

    values = region_values()
    del values[WORLD + observe.WORLD_COLUMNS_OFFSET]
    snap = observe.world_region_snapshot(Memory(values), GAME)
    check('world size read failure is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'world_size_read_failed', str(snap))

    class RaisingRead:
        def __call__(self, address, size):
            raise OSError('fixture read failure')

    snap = observe.world_region_snapshot(RaisingRead(), GAME)
    check('world region read exception is unknown',
          snap['status'] == 'unknown'
          and snap['reason'] == 'world_game_read_failed', str(snap))

    mem = memory()
    mem.values.update(region_values())
    budget = Budget()
    run = sampler(mem, Clock(), budget, max_samples=1,
                  region_fn=lambda: observe.world_region_snapshot(mem, GAME))
    check('sampler samples the world region', run.run() == 'sample_cap'
          and len(budget.rows) == 1)
    region_row = budget.rows[0]['world_region']
    check('world region row keeps its own relation label',
          region_row['relation'] == 'asynchronous_readonly_world_region'
          and region_row['status'] == 'sampled'
          and region_row['rect'] == [4, 2, 5, 5], str(region_row))
    check('world region snapshot exports no pointer keys',
          set(region_row) == {'relation', 'status', 'reason', 'rect',
                              'columns', 'rows'}
          and not any(key in region_row for key in
                      ('manager', 'world', 'game', 'address', 'pointer')))

    for region_fn, reason in (
            (lambda: (_ for _ in ()).throw(RuntimeError('boom')),
             'region_error:RuntimeError'),
            (lambda: 'not-a-dict', 'region_snapshot_invalid')):
        budget = Budget()
        run = sampler(memory(), Clock(), budget, max_samples=1,
                      region_fn=region_fn)
        run.run()
        check('world region sampler failure %s -> unknown' % reason,
              budget.rows[0]['world_region']['status'] == 'unknown'
              and budget.rows[0]['world_region']['reason'] == reason,
              str(budget.rows[0]['world_region']))

    budget = Budget()
    run = sampler(memory(), Clock(), budget, max_samples=1,
                  region_fn=lambda: 'not-a-dict')
    run.run()
    stats = observe.new_stats()
    observe.update_stats(stats, budget.rows[0])
    check('world region stats count unknown reason',
          stats['world_region']['reasons']
          == {'region_snapshot_invalid': 1}
          and stats['rows_with_unknown'] == 1,
          str(stats['world_region']))

    mem = memory()
    mem.values.update(region_values())
    budget = Budget()
    run = sampler(mem, Clock(), budget, max_samples=1,
                  region_fn=lambda: observe.world_region_snapshot(mem, GAME))
    run.run()
    stats = run.stats['world_region']
    check('world region stats retain rect and dimensions',
          stats['status'] == {'sampled': 1}
          and stats['rects'] == {'[4, 2, 5, 5]': 1}
          and stats['dimensions'] == {'21x18': 1}
          and stats['last'] == {'status': 'sampled',
                                'rect': [4, 2, 5, 5],
                                'columns': 21, 'rows': 18},
          str(stats))

    # -- pins / pyd / path -------------------------------------------------
    pinned = {'pyd_sha256': ROOT.SUPPORTED_PYDS[0],
              'client_sha256': ROOT.CLIENT_SHA,
              'executable': str((ROOT.GUEST_CLIENT_ROOT / 'Client.exe').resolve())}
    layout = {'sha256': ROOT.SUPPORTED_PYDS[0]}
    check('consistent pins accepted',
          observe.check_pins(pinned, layout)['pyd_sha256']
          == ROOT.SUPPORTED_PYDS[0])
    check('wrong pyd rejected', rejects(lambda: observe.check_pins(
        dict(pinned, pyd_sha256='00' * 32), layout)))
    check('layout/pyd mismatch rejected', rejects(
        lambda: observe.check_pins(pinned, {'sha256': '11' * 32})))
    check('wrong client sha rejected', rejects(lambda: observe.check_pins(
        dict(pinned, client_sha256='22' * 32), layout)))
    check('wrong executable path rejected', rejects(
        lambda: observe.check_pins(
            dict(pinned, executable='C:/QQ/Client.exe'), layout)))

    # -- one row: gate bytes, direction high bit, float pixels -------------
    mem = memory()
    budget = Budget()
    run = sampler(mem, Clock(), budget, max_samples=1)
    check('sample cap stops at one', run.run() == 'sample_cap'
          and len(budget.rows) == 1)
    row = budget.rows[0]
    check('gate 1fc/0x1fd reported raw', row['gate_raw'] == {'1fc': 0, '1fd': 1})
    check('row has no enabled/permission field',
          not any(key in row for key in ('enabled', 'permission',
                                         'gate_enabled')))
    check('left direction code+highbit',
          row['directions']['left'] == {'code': 0xcb, 'highbit': 1,
                                        'reason': None})
    check('right direction highbit 0',
          row['directions']['right']['highbit'] == 0)
    check('action slot 0x54 is the ctrl code',
          row['action_slots']['54']['code'] == 0x1d)
    check('local XY are float pixels, not Q10',
          (row['local']['x'], row['local']['y']) == (123.456, 78.5)
          and row['local']['units'] == 'float_pixels')
    check('scene clock present', row['scene_clock_ms'] == 4242)
    check('absent region injection is explicit',
          row['world_region'] == {
              'relation': observe.WORLD_REGION_RELATION,
              'status': 'not_configured',
              'reason': 'region_snapshot_not_configured',
              'rect': None, 'columns': None, 'rows': None})
    allowed = mem.allowed({0xcb, 0xcd, 0xc8, 0xd0, 0x1d, 0x02, 0x03})
    check('all reads stay inside the fixed fields',
          all(item in allowed for item in mem.reads),
          str(sorted(set(mem.reads) - allowed)))

    # -- illegal codes are unknown and never indexed -----------------------
    mem = memory(direction_codes=bytes([0x00, 0xcb, 0xee, 0xd0]))
    budget = Budget()
    sampler(mem, Clock(), budget, max_samples=1).run()
    row = budget.rows[0]
    check('code 0 is illegal/unknown',
          row['directions']['left'] == {'code': 0, 'highbit': None,
                                        'reason': 'illegal_code'})
    check('code 0xEE is illegal/unknown',
          row['directions']['up'] == {'code': 0xee, 'highbit': None,
                                      'reason': 'illegal_code'})
    addresses = {address for address, _size in mem.reads}
    check('illegal codes are not used as an index',
          INPUT_MANAGER + 0x7c not in addresses
          and INPUT_MANAGER + 0x7c + 0xee not in addresses)
    check('valid codes are indexed',
          INPUT_MANAGER + 0x7c + 0xcb in addresses
          and INPUT_MANAGER + 0x7c + 0xd0 in addresses)

    # -- read failure becomes unknown, not an exception -------------------
    budget = Budget()
    run = sampler(Memory(), Clock(), budget, max_samples=1,
                  scene_fn=lambda: {'status': 'no_scene'})
    check('failed reads still stop cleanly', run.run() == 'sample_cap'
          and len(budget.rows) == 1)
    row = budget.rows[0]
    check('gate read failure is unknown',
          row['gate_raw'] == {'1fc': None, '1fd': None})
    check('code read failure is unknown',
          row['directions']['left']['reason'] == 'code_read_failed')
    check('local unknown carries the scene reason',
          row['local']['status'] == 'unknown'
          and row['local']['reason'] == 'no_scene')
    check('unknown row counted', run.stats['rows_with_unknown'] == 1)

    # -- raw gate values are not interpreted ------------------------------
    for value in (2, 255):
        budget = Budget()
        sampler(memory(gates=(value, 0)), Clock(), budget,
                max_samples=1).run()
        check('raw gate 0x1fc=%d kept as %d' % (value, value),
              budget.rows[0]['gate_raw']['1fc'] == value)

    # -- first environment probe: fresh, non-empty scene -------------------
    mem = memory()
    mem.values[ROOT.LAYER_SCENE_MODE_ADDRESS] = b'\x01\x00\x00\x00'
    probe_pinned = {'pyd': 'unused', 'pyd_sha256': 'unused',
                    'executable': 'unused'}
    ok_sources = lambda: (True, None)
    probes = []

    def fresh_scene():
        probes.append(True)
        return scene()()

    def first_environment():
        return observe.sample_environment(mem, fresh_scene, probe_pinned,
                                          ok_sources)

    check('first environment probe reads a fresh scene',
          first_environment() == (True, None))
    check('empty scene is rejected by the real gate',
          observe.sample_environment(mem, lambda: {}, probe_pinned,
                                     ok_sources)
          == (False, 'scene_unavailable'))

    def broken_scene():
        raise RuntimeError('scene read failed')

    check('scene read failure is explicit',
          observe.sample_environment(mem, broken_scene, probe_pinned,
                                     ok_sources)
          == (False, 'scene_read_failed:RuntimeError'))
    non_live = scene()()
    non_live['scene_state'] = 0
    check('non-live scene is rejected',
          observe.check_environment(mem, probe_pinned, non_live, ok_sources)[0]
          is False)
    probes.clear()
    run = sampler(mem, Clock(), Budget(), max_samples=2,
                  environment_fn=first_environment)
    stop = run.run()
    check('sampler samples after the first environment probe',
          stop == 'sample_cap' and run.samples == 2 and len(probes) == 1)

    # -- attach wait stops on case end / STOP / deadline -------------------
    check('attach stops when the case finished',
          observe.attach_wait_state(lambda: True, lambda: False,
                                    lambda: 0.0, 100.0) == 'case_finished')
    check('attach stops on STOP',
          observe.attach_wait_state(lambda: False, lambda: True,
                                    lambda: 0.0, 100.0) == 'stop_marker')
    check('attach stops at its deadline',
          observe.attach_wait_state(lambda: False, lambda: False,
                                    lambda: 100.0, 100.0)
          == 'deadline_reached')
    check('attach keeps waiting while open',
          observe.attach_wait_state(lambda: False, lambda: False,
                                    lambda: 1.0, 100.0) is None)
    check('finished case wins over STOP',
          observe.attach_wait_state(lambda: True, lambda: True,
                                    lambda: 0.0, 100.0) == 'case_finished')

    # -- real main pipeline: startup must not eat the sampling window ------
    normal = run_main_pipeline(25.0, 600.0)
    summary = normal['summary']
    check('main samples 20 s after a 25 s attach',
          summary['status'] == 'duration_reached'
          and summary['samples'] > 900, str(summary['samples']))
    check('main passes a region snapshot closure into Sampler',
          normal['captured'][0]['has_region'] is True)
    region_stats = summary['stats']['world_region']
    check('main samples the field-manager rect for every row',
          region_stats['status'] == {'sampled': summary['samples']}
          and region_stats['last'] == {'status': 'sampled',
                                       'rect': [4, 2, 5, 5],
                                       'columns': 21, 'rows': 18},
          str(region_stats))
    addresses = {address for address, _size
                 in normal['process'].read.reads}
    check('main uses world/field-manager chain, not InputManager',
          WORLD + observe.WORLD_GAME_OFFSET in addresses
          and WORLD + observe.WORLD_FIELD_MANAGER_OFFSET in addresses
          and FIELD_MANAGER + observe.FIELD_MANAGER_WORLD_OFFSET
          in addresses
          and FIELD_MANAGER + observe.FIELD_MANAGER_RECT_OFFSET
          in addresses
          and INPUT_MANAGER + observe.FIELD_MANAGER_WORLD_OFFSET
          not in addresses
          and INPUT_MANAGER + observe.FIELD_MANAGER_RECT_OFFSET
          not in addresses,
          str(sorted(addresses)))
    check('main rows carry the correct region snapshot',
          normal['budget'].rows[0]['world_region']['relation']
          == observe.WORLD_REGION_RELATION
          and normal['budget'].rows[0]['world_region']['status']
          == 'sampled'
          and normal['budget'].rows[0]['world_region']['rect']
          == [4, 2, 5, 5])
    check('main summary carries region semantics and offsets',
          'asynchronous read-only' in summary['world_region_semantics']
          and summary['offsets']['world_region']['rect']
          == 'field_manager+0x20 (left,top,width,height int32)'
          and summary['offsets']['world_region']['field_manager']
          == 'world+0x3b80'
          and summary['coordinate_units']['world_region']
          .startswith('raw int32'))
    check('main passes the post-attach start into Sampler',
          normal['captured'][0]['start'] == 1025.0
          and normal['captured'][0]['seconds'] == 20
          and normal['captured'][0]['clock'] == 1025.0
          and normal['captured'][0]['deadline'] == 1600.0,
          str(normal['captured']))
    check('sampling_seconds excludes the 25 s attach',
          abs(summary['sampling_seconds'] - 20.0) < 0.1,
          str(summary['sampling_seconds']))
    check('elapsed_s includes the 25 s attach',
          abs(summary['elapsed_s'] - 45.0) < 0.1,
          str(summary['elapsed_s']))
    check('positive samples are written after attach',
          len(normal['budget'].rows) == summary['samples']
          and summary['samples'] > 900)
    check('first row time starts at zero',
          normal['budget'].rows[0]['t'] == 0.0)
    check('main closes process and budget',
          normal['process'].closed == 1 and normal['budget'].closed == 1)
    check('main fixture writes no case/output directory',
          not normal['case'].exists() and not normal['out'].exists())

    cut = run_main_pipeline(25.0, 30.0)
    cut_summary = cut['summary']
    check('hard deadline truncates after attach',
          cut_summary['status'] == 'deadline_reached'
          and cut['captured'][0]['start'] == 1025.0
          and cut['captured'][0]['deadline'] == 1030.0,
          str(cut['captured']))
    cut_addresses = {address for address, _size
                     in cut['process'].read.reads}
    check('truncated run still samples the field-manager rect',
          cut_summary['stats']['world_region']['status']
          == {'sampled': cut_summary['samples']}
          and INPUT_MANAGER + observe.FIELD_MANAGER_WORLD_OFFSET
          not in cut_addresses
          and INPUT_MANAGER + observe.FIELD_MANAGER_RECT_OFFSET
          not in cut_addresses)
    check('no sample past the hard deadline',
          max(row['t'] for row in cut['budget'].rows) <= 5.0)
    check('truncated sampling_seconds stays <= 5 s',
          abs(cut_summary['sampling_seconds'] - 5.0) < 0.1,
          str(cut_summary['sampling_seconds']))
    check('truncated elapsed_s includes attach',
          abs(cut_summary['elapsed_s'] - 30.0) < 0.1,
          str(cut_summary['elapsed_s']))
    check('hard deadline is not reset',
          cut_summary['deadline_utc'] == observe.HARD_DEADLINE_UTC
          and cut_summary['hard_deadline_utc'] == observe.HARD_DEADLINE_UTC)

    # -- STOP / case end / process exit / identity / scene ----------------
    for case, expected in (('stop', 'stop_marker'),
                           ('finished', 'case_finished')):
        run = sampler(memory(), Clock(), Budget(), case=case)
        check('%s stops before a sample' % case,
              run.run() == expected and run.samples == 0)
    run = sampler(memory(), Clock(), Budget(), running=False)
    check('process exit stops', run.run() == 'process_exited')
    run = sampler(memory(), Clock(), Budget(),
                  identity=(False, 'creationtime_changed'))
    check('epoch/identity change stops',
          run.run() == 'identity_lost:creationtime_changed')
    run = sampler(memory(), Clock(), Budget(),
                  environment=(False, 'scene_map_1'))
    check('scene loss stops',
          run.run() == 'environment_lost:scene_map_1')

    # -- deadline and duration use monotonic time -------------------------
    run = sampler(memory(), Clock(), Budget(), deadline=1000.05)
    stop = run.run()
    check('deadline stops early', stop == 'deadline_reached'
          and 0 < run.samples < 10, stop)
    run = sampler(memory(), Clock(), Budget(), seconds=0.05)
    stop = run.run()
    check('duration stops at the requested window',
          stop == 'duration_reached' and run.samples == 3, stop)

    # -- budget limit propagates and both handles close --------------------
    budget = Budget(limit=2)
    run = sampler(memory(), Clock(), budget)
    process = Process()
    stop, error = observe.capture(process, budget, run)
    check('8 MiB budget overflow stops as output_limit',
          stop == 'output_limit' and 'bounded fixture budget' in error)
    check('rows written before the limit', len(budget.rows) == 2)
    check('budget closed on stop', budget.closed == 1)
    check('process closed on stop', process.closed == 1)
    for case, expected in (('stop', 'stop_marker'),
                           ('open', 'duration_reached')):
        budget = Budget()
        run = sampler(memory(), Clock(), budget, case=case, seconds=0.04)
        process = Process()
        stop, _error = observe.capture(process, budget, run)
        check('capture closes handles (%s)' % case,
              stop == expected and process.closed == 1
              and budget.closed == 1)
    check('close errors are swallowed',
          observe.close_quietly(Process(close_error=True)) is False)
    check('missing close is safe', observe.close_quietly(object()) is False)

    # -- stats: raw gate transitions, high bits, pixel displacement --------
    stats = observe.new_stats()
    first = sampler(memory(gates=(0, 0)), Clock(), Budget(),
                    max_samples=1).sample_once(0, 0.0)
    second = sampler(memory(gates=(1, 1)), Clock(), Budget(), scene_fn=scene(
        x=130.456, y=78.5), max_samples=1).sample_once(1, 0.02)
    for item in (first, second, second):
        observe.update_stats(stats, item)
    check('gate values counted', stats['gate']['1fc']['values']
          == {'0': 1, '1': 2})
    check('gate transitions counted', stats['gate']['1fc']['transitions'] == 1)
    check('gate last value is raw', stats['gate']['1fc']['last'] == 1)
    check('direction high bit counted',
          stats['directions']['left']['highbit'] == {'0': 0, '1': 3})
    check('local displacement in pixels',
          observe.finish_stats(stats)['local']['max_sample_step_x_px'] == 7.0
          and stats['local']['moves'] == 1)
    check('local ids counted', stats['local']['ids'] == {'7': 3})

    # -- case/output path refusals (no directory is created) --------------
    check('existing output refused', rejects(
        lambda: ROOT.prepare_output(T / 'audit' / 'nopath-live')))
    check('output traversal refused', rejects(
        lambda: ROOT.prepare_output(
            T / 'audit' / '..' / 'input-qa-src' / 'gate-audit-out')))
    check('case outside nopath-live refused', rejects(
        lambda: ROOT.resolve_case(T / 'audit')))
    check('missing case refused', rejects(
        lambda: ROOT.resolve_case(T / 'audit' / 'nopath-live' / '__missing__')))
    check('live case root accepted', ROOT.resolve_case(
        T / 'audit' / 'nopath-live')
        == (T / 'audit' / 'nopath-live').resolve())

    # -- CLI bounds and refusal before any output directory ----------------
    for seconds in (19, 31):
        try:
            observe.main(['--case', str(T / 'audit' / 'nopath-live'),
                          '--output', str(T / 'audit' / 'unused'),
                          '--seconds', str(seconds)])
            exited = False
        except SystemExit as error:
            exited = error.code == 2
        check('--seconds %d refused' % seconds, exited)
    missing = T / 'audit' / 'peer-input-gate-audit-must-not-exist'
    check('bad case refuses before creating output', rejects(
        lambda: observe.main(['--case', str(T / 'audit'),
                              '--output', str(missing)]))
        and not missing.exists())

    print('\n%s %d checks, %d failed'
          % ('FAIL' if FAILED else 'PASS', COUNT, len(FAILED)))
    if FAILED:
        print(json.dumps({'failed': FAILED}, ensure_ascii=False))
        return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
