"""Pure fixtures for private_input_guard.py and run.py's movement wiring.

No Client, server, helper, window, desktop, lab file or native process is
started or opened.  Every probe/posting callable below is a local fake, so a
passing run is synthetic evidence for the guard decision layer only.  It is
not a real game, movement or gameplay acceptance result.

Usage:
  python -B -X utf8 private_input_guard_test.py [--json-out PATH]
"""
from __future__ import annotations

import argparse
import ast
import importlib.util
import inspect
import json
from pathlib import Path
import struct
import sys
import tempfile
import textwrap

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import private_input_guard as guard  # noqa: E402

OWN = 'QQT.PeerLab.20261114.fixturedesk'
INPUT = 'Default'
BANNED = ('SetForegroundWindow', 'SetActiveWindow', 'AttachThreadInput',
          'SwitchDesktop', 'SetThreadDesktop', 'SendInput', 'keybd_event',
          'mouse_event', 'BlockInput')
CHECKS = []


def check(condition, name, detail=None):
    row = {'check': name, 'passed': bool(condition)}
    if detail is not None:
        row['detail'] = detail
    CHECKS.append(row)
    print(('PASS ' if condition else 'FAIL ') + name
          + ('' if detail is None else ' :: ' + str(detail)), flush=True)
    return bool(condition)


def load_run():
    path = HERE / 'run.py'
    spec = importlib.util.spec_from_file_location('peer_nopath_run_fixture', path)
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def identity(current=OWN, input_name=INPUT, verified=True, distinct=True,
             station=True):
    return {'schema': 'qqt-peer-nopath-desktop-identity-v1',
            'current_desktop': current, 'input_desktop': input_name,
            'current_desktop_owned': (verified and current != input_name),
            'input_distinct': distinct, 'input_desktop_readable': True,
            'window_station': 'WinSta0' if station else 'OtherSta0',
            'window_station_is_winsta0': station,
            'expected_name': None, 'expected_name_matches': None,
            'verified': verified, 'refusal_reasons': [] if verified else ['fake'],
            'errors': []}


def qa_admission():
    return {'schema': guard.QA_ADMISSION_SCHEMA,
            'purpose': guard.QA_PURPOSE,
            'admission_path': r'X:\candidate\pair\ROOT-QA-ADMISSION.json',
            'admission_sha256': 'a' * 64,
            'pyd_kind': 'af-formal-baseline',
            'pyd_sha256': 'b' * 64, 'core_sha256': 'c' * 64,
            'approval': {'authority': 'Root',
                         'scope': 'private-desktop-qa-only',
                         'product_install': False,
                         'ds_pair_review_is_not_authority': True}}


class FakeClock:
    """Virtual monotonic clock: sleeps advance time without waiting."""

    def __init__(self):
        self.now = 0.0
        self.slept = []

    def __call__(self):
        return self.now

    def sleep(self, seconds):
        self.slept.append(seconds)
        self.now += seconds


class FakeGame:
    """Minimal fake process memory for run.local_player_position."""

    def __init__(self, x=10.0, y=20.0):
        self.x, self.y = x, y
        self.game, self.local = 0x10000, 0x20000

    def read(self, address, size):
        if address == 0x80724c:
            return struct.pack('<I', self.game)
        if address == self.game + 0x4b34:
            return struct.pack('<I', self.local)
        if address == self.local + 0x328:
            return struct.pack('<H', 30300)
        if address == self.local + 0x338:
            return struct.pack('<ff', self.x, self.y)
        return None


PIN = guard.TargetPin(
    role='guest', pid=2000, created_filetime=222222,
    client_path=r'X:\native-lab\guest\runtime\client-patched\Client.exe',
    hwnd=6000, window_thread_id=201, main_thread_id=200,
    desktop_name=OWN)
WINDOW = {'class': 'QQTangWinClass', 'procedure_validation': {},
          'rectangle': [0, 0, 800, 600]}


def observation(desktop=None, process=None, window=None):
    return {'desktop': desktop if desktop is not None else identity(),
            'process': process if process is not None else {
                'alive': True, 'path': PIN.client_path,
                'created_filetime': PIN.created_filetime},
            'window': window if window is not None else {
                'exists': True, 'hwnd': PIN.hwnd, 'pid': PIN.pid,
                'thread_id': PIN.window_thread_id,
                'class': 'QQTangWinClass',
                'registered_class_proc': 0x623800,
                'thread_desktop': OWN}}


class Harness:
    """GuardedTarget with fake identity probes, post log and virtual clock."""

    def __init__(self, *, deadline=None, stop=None,
                 max_events=guard.DEFAULT_MAX_EVENTS, patches=None):
        self.clock = FakeClock()
        self.posts = []
        self.patches = dict(patches or {})
        self.guard = guard.GuardedTarget(
            PIN, verify=self.verify, post=self.post,
            clock=self.clock, sleep=self.clock.sleep,
            deadline=deadline, stop=stop, max_events=max_events)

    def verify(self):
        patch = self.patches
        if isinstance(patch.get('window'), Exception):
            raise patch['window']
        window = None
        if isinstance(patch.get('window'), dict):
            window = dict(observation()['window'])
            window.update(patch['window'])
        desktop = patch.get('desktop')
        process = patch.get('process')
        return observation(desktop=desktop if isinstance(desktop, dict) else None,
                           process=process if isinstance(process, dict) else None,
                           window=window)

    def post(self, vk, down):
        self.posts.append((vk, bool(down)))
        return True, {'vk': vk, 'down': bool(down)}


def move_on_down(harness, game, dx=1.0, dy=0.0):
    """Bind a physical-position change to the fake keydown post."""
    base = harness.post

    def post(vk, down):
        ok = base(vk, down)
        if down:
            game.x += dx
            game.y += dy
        return ok
    harness.guard._post = post


def admission_fixtures():
    passive = guard.movement_admission(
        'passive', qa_admission=None,
        desktop=identity(INPUT, INPUT, verified=False, distinct=False))
    check(passive['allowed'] is True and passive['mode'] == 'passive'
          and not passive['reasons'],
          'admission: passive needs no QA admission and posts no keys',
          passive.get('mode'))
    for scenario in guard.MOVEMENT_SCENARIOS:
        result = guard.movement_admission(
            scenario, qa_admission=None, desktop=identity(),
            deadline_text='2026-11-14T06:00:00Z')
        check(result['allowed'] is False
              and 'movement_requires_issued_root_qa_admission'
              in result['reasons'],
              'admission: %s without a Root QA admission is refused'
              % scenario, result['reasons'])
    result = guard.movement_admission(
        'stop-turn', qa_admission=qa_admission(),
        desktop=identity(INPUT, INPUT, verified=False, distinct=False),
        deadline_text='2026-11-14T06:00:00Z')
    check(result['allowed'] is False
          and any(reason.startswith('desktop_') for reason in result['reasons']),
          'admission: Default/input desktop is refused even with QA',
          result['reasons'])
    result = guard.movement_admission(
        'stop-turn', qa_admission=qa_admission(),
        desktop=identity(None, None, verified=False, distinct=False),
        deadline_text='2026-11-14T06:00:00Z')
    check(result['allowed'] is False,
          'admission: unknown desktop/input is refused', result['reasons'])
    result = guard.movement_admission(
        'stop-turn', qa_admission=qa_admission(), desktop=identity(),
        deadline_text=None)
    check(result['allowed'] is False
          and 'movement_requires_explicit_deadline' in result['reasons'],
          'admission: movement without an explicit deadline is refused',
          result['reasons'])
    result = guard.movement_admission(
        'stop-turn', qa_admission=qa_admission(), desktop=identity(),
        deadline_text='2026-11-14T06:00:00Z')
    check(result['allowed'] is True and result['mode'] == 'movement',
          'admission: issued Root QA admission on verified owned desktop is '
          'allowed', result['reasons'])


def target_verdict_fixtures():
    ok = guard.target_verdict(PIN, observation())
    check(ok['ok'] is True and not ok['reasons'],
          'verdict: matching pinned target verifies', ok['reasons'])
    cases = [
        ('Default desktop', {'desktop': identity(INPUT, INPUT, False, False)},
         'desktop_identity_unverified'),
        ('unknown desktop', {'desktop': identity(None, None, False, False)},
         'current_desktop_unknown'),
        ('dead pid', {'process': {'alive': False, 'path': PIN.client_path,
                                  'created_filetime': PIN.created_filetime}},
         'process_not_alive'),
        ('wrong path', {'process': {'alive': True,
                                    'path': r'X:\elsewhere\Client.exe',
                                    'created_filetime': PIN.created_filetime}},
         'process_path_mismatch'),
        ('wrong creation time', {'process': {'alive': True,
                                             'path': PIN.client_path,
                                             'created_filetime': 999}},
         'process_creation_time_mismatch'),
        ('missing hwnd', {'window': {'exists': False}}, 'window_missing'),
        ('changed hwnd', {'window': {'hwnd': 6001}}, 'window_hwnd_changed'),
        ('wrong owner pid', {'window': {'pid': 9999}},
         'window_owner_pid_mismatch'),
        ('changed class proc', {'window': {'registered_class_proc': 0x6237ff}},
         'window_registered_class_proc_mismatch'),
        ('changed thread desktop', {'window': {'thread_desktop': INPUT}},
         'window_thread_desktop_mismatch'),
        ('changed window thread', {'window': {'thread_id': 999}},
         'window_thread_changed'),
    ]
    for label, patch, expected in cases:
        observed = observation()
        if isinstance(patch.get('window'), dict):
            observed['window'].update(patch['window'])
        if isinstance(patch.get('process'), dict):
            observed['process'].update(patch['process'])
        if isinstance(patch.get('desktop'), dict):
            observed['desktop'] = patch['desktop']
        verdict = guard.target_verdict(PIN, observed)
        check(verdict['ok'] is False and expected in verdict['reasons'],
              'verdict: %s is refused' % label, verdict['reasons'])


def guard_negative_fixtures():
    ok = Harness()
    ok.guard.press(0x25)
    ok.guard.release(0x25)
    check(ok.posts == [(0x25, True), (0x25, False)]
          and ok.guard.pressed == [] and ok.guard.unreleased == [],
          'guard: verified keydown+keyup posts to the pinned window only',
          ok.posts)
    for label, patch in (
            ('Default desktop',
             {'desktop': identity(INPUT, INPUT, False, False)}),
            ('dead process',
             {'process': {'alive': False, 'path': PIN.client_path,
                          'created_filetime': PIN.created_filetime}}),
            ('wrong creation time',
             {'process': {'alive': True, 'path': PIN.client_path,
                          'created_filetime': 1}}),
            ('vanished window', {'window': {'exists': False}}),
            ('changed class proc', {'window': {'registered_class_proc': 1}}),
            ('changed window desktop', {'window': {'thread_desktop': INPUT}}),
            ('probe raises', {'window': RuntimeError('probe failed')})):
        harness = Harness(patches=patch)
        try:
            harness.guard.press(0x25)
            refused = None
        except guard.InputGuardRefusal as error:
            refused = error
        check(refused is not None and not harness.posts,
              'guard: %s refuses before any post' % label,
              None if refused is None else refused.reason)

    vanished = Harness()
    vanished.guard.press(0x25)
    vanished.patches['window'] = {'exists': False}
    results = vanished.guard.release_all('fixture_finally')
    check(vanished.posts == [(0x25, True)]
          and vanished.guard.unreleased == [0x25]
          and results[0]['released'] is False,
          'guard: a keyup refused after keydown is recorded as unreleased and '
          'is not posted to a new window',
          {'posts': vanished.posts, 'results': results})

    crashed = Harness()
    crashed.guard.press(0x26)
    caught = None
    try:
        raise RuntimeError('fixture body failure')
    except RuntimeError as error:
        caught = error
    finally:
        results = crashed.guard.release_all('fixture_exception_finally')
    check(caught is not None
          and crashed.posts == [(0x26, True), (0x26, False)]
          and results[0]['released'] is True and crashed.guard.pressed == [],
          'guard: exception after keydown releases the key on the same target',
          crashed.posts)

    over = Harness()
    try:
        over.guard.hold(guard.DEFAULT_MAX_HOLD_MS + 1, step='too_long')
        refused = None
    except guard.InputGuardRefusal as error:
        refused = error
    check(refused is not None and refused.reason.startswith('hold_exceeds_budget'),
          'guard: sleeps beyond the hold budget are refused',
          None if refused is None else refused.reason)

    stopped = Harness(stop=lambda: True)
    try:
        stopped.guard.press(0x27)
        refused = None
    except guard.InputGuardRefusal as error:
        refused = error
    check(refused is not None and 'stop_requested' in refused.reason
          and not stopped.posts,
          'guard: stop-aware press refuses before posting',
          None if refused is None else refused.reason)


def deadline_fixtures(run, root):
    # Virtual clock, no real wait: 200 ms requested, 120 ms of deadline left.
    harness = Harness(deadline=0.120)
    harness.guard.press(0x28)
    try:
        harness.guard.hold(200, step='truncated')
        refused = None
    except guard.InputGuardRefusal as error:
        refused = error
    released = harness.guard.release_all('deadline_finally')
    check(refused is not None
          and refused.reason.startswith('hold_truncated_by_deadline')
          and abs(sum(harness.clock.slept) - 0.120) < 1e-6
          and harness.guard.pressed == []
          and released[0]['released'] is True
          and harness.posts == [(0x28, True), (0x28, False)],
          'deadline: a deadline-truncated hold is refused, not a complete '
          'pass, and the key is released on the same target',
          {'reason': None if refused is None else refused.reason,
           'slept': sum(harness.clock.slept), 'posts': harness.posts})

    # A scenario cannot report executed when its final hold is truncated.
    game = FakeGame()
    ctx = ctx_for(run, root, 'stop-turn', move_vks=(0x25, 0x26))
    harness = Harness(deadline=0.120)
    move_on_down(harness, game, dy=1.0)
    probe = {'status': 'passed', 'chosen_vk': 0x25, 'attempts': []}
    try:
        result = run.run_scenario(ctx, 'guest', game, {}, FakeUser(), probe,
                                  harness.guard)
        refused = None
    except guard.InputGuardRefusal as error:
        result, refused = None, error
    even = harness.posts == [(vk, down) for vk, down in harness.posts]
    released = all(harness.posts[i][1] != harness.posts[i + 1][1]
                   for i in range(0, len(harness.posts) - 1, 2))
    check(refused is not None
          and refused.reason.startswith('hold_truncated_by_deadline')
          and result is None and even and released
          and harness.guard.pressed == [],
          'deadline: truncated last scenario hold cannot become an executed '
          'pass and the key is released',
          {'posts': harness.posts,
           'reason': None if refused is None else refused.reason})


class FakeUser:
    def __init__(self):
        self.GetForegroundWindow = lambda: 0
        self.GetWindowThreadProcessId = lambda hwnd, out: 0


def ctx_for(run, root, scenario, move_vks=(0x25,)):
    clients = {'host': {'pid': 1000}, 'guest': {'pid': 2000,
                                                'out': root / 'guest'}}
    (root / 'guest').mkdir(parents=True, exist_ok=True)
    return {'args': argparse.Namespace(scenario=scenario,
                                       move_vks=tuple(move_vks),
                                       probe_ms=100),
            'clients': clients}


def run_probe_fixtures(run, root):
    game = FakeGame()
    ctx = ctx_for(run, root, 'move-probe')
    harness = Harness()
    move_on_down(harness, game, dx=0.9)
    result = run.input_probe(ctx, 'guest', game, WINDOW, FakeUser(),
                             harness.guard)
    check(result['status'] == 'passed' and result['chosen_vk'] == 0x25
          and result['attempts'][0]['delta_px'] >= 0.5
          and result['attempts'][0]['up_posted'] is True
          and harness.posts == [(0x25, True), (0x25, False)],
          'run.input_probe: real readback >= 0.5 px passes with a released key',
          result['attempts'])

    ctx = ctx_for(run, root / 'no-move', 'move-probe')
    harness = Harness()
    result = run.input_probe(ctx, 'guest', FakeGame(), WINDOW, FakeUser(),
                             harness.guard)
    check(result['status'] != 'passed'
          and result['attempts'][0]['moved'] is False
          and result['attempts'][0]['up_posted'] is True,
          'run.input_probe: PostMessage success with zero displacement is not '
          'a pass', result['attempts'])

    # A refused first keyup must fail the case even though the key moved.
    game = FakeGame()
    ctx = ctx_for(run, root / 'keyup-refused', 'move-probe')
    harness = Harness()
    move_on_down(harness, game, dx=1.2)
    original_verify = harness.guard.verify

    def verify(step, *, enforce_stop=True):
        if str(step).startswith('keyup'):
            verdict = guard.target_verdict(PIN, observation(
                window={'exists': False}))
            harness.guard.verifications.append({'step': step,
                                                'verdict': verdict})
            raise guard.InputGuardRefusal(
                'target_unverified_at_%s: window_missing' % step,
                harness.guard.summary())
        return original_verify(step, enforce_stop=enforce_stop)

    harness.guard.verify = verify
    try:
        result = run.input_probe(ctx, 'guest', game, WINDOW, FakeUser(),
                                 harness.guard)
        error = None
    except Exception as exc:  # require() raises plain RuntimeError
        result, error = None, exc
    check(error is not None and result is None
          and 'keyup was refused' in str(error)
          and harness.posts == [(0x25, True)]
          and harness.guard.unreleased == [0x25],
          'run.input_probe: refused keyup fails the case even after movement, '
          'and up_posted is not overstated',
          None if error is None else str(error))


def run_scenario_fixtures(run, root):
    game = FakeGame()
    ctx = ctx_for(run, root, 'move-probe')
    harness = Harness()
    probe = {'status': 'passed', 'chosen_vk': 0x25,
             'attempts': [{'vk': 0x25, 'moved': True, 'up_posted': True,
                           'delta_px': 0.9}]}
    result = run.run_scenario(ctx, 'guest', game, {}, FakeUser(), probe,
                              harness.guard)
    check(result['status'] == 'executed'
          and result['movement_evidence']['source'] == 'input_probe'
          and result['movement_evidence']['chosen_vk'] == 0x25
          and result['movement_evidence']['probe_moved_attempts'] == 1
          and harness.posts == [],
          'run.run_scenario: move-probe passes from verified probe evidence '
          'and posts no extra keys', result['movement_evidence'])

    ctx = ctx_for(run, root / 'probe-negative', 'move-probe')
    harness = Harness()
    probe = {'status': 'passed', 'chosen_vk': 0x25,
             'attempts': [{'vk': 0x25, 'moved': False, 'up_posted': True,
                           'delta_px': 0.0}]}
    result = run.run_scenario(ctx, 'guest', FakeGame(), {}, FakeUser(), probe,
                              harness.guard)
    check(result['status'] == 'input_unavailable',
          'run.run_scenario: move-probe without measured probe movement is '
          'input_unavailable', result['movement_evidence'])

    game = FakeGame()
    ctx = ctx_for(run, root / 'stop-turn', 'stop-turn', move_vks=(0x25, 0x26))
    harness = Harness()
    move_on_down(harness, game, dy=1.0)
    probe = {'status': 'passed', 'chosen_vk': 0x25, 'attempts': []}
    result = run.run_scenario(ctx, 'guest', game, {}, FakeUser(), probe,
                              harness.guard)
    moved = [row for row in result['segment_verdicts'] if row['moved']]
    check(result['status'] == 'executed'
          and result['movement_evidence']['source'] == 'scenario_segments'
          and moved and len(harness.posts) % 2 == 0
          and harness.posts[0][1] is True and harness.posts[-1][1] is False,
          'run.run_scenario: stop-turn executes only through the guarded '
          'channel and passes on measured segments',
          {'events': len(result['events']), 'posts': len(harness.posts)})

    ctx = ctx_for(run, root / 'stop-turn-null', 'stop-turn',
                  move_vks=(0x25, 0x26))
    harness = Harness()
    probe = {'status': 'passed', 'chosen_vk': 0x25, 'attempts': []}
    result = run.run_scenario(ctx, 'guest', FakeGame(), {}, FakeUser(), probe,
                              harness.guard)
    check(result['status'] == 'input_unavailable'
          and bool(harness.posts)
          and all(harness.posts[i][1] is not harness.posts[i + 1][1]
                  for i in range(0, len(harness.posts) - 1, 2)),
          'run.run_scenario: zero-displacement stop-turn is input_unavailable '
          'with every key still released', result['movement_evidence'])


def call_names(source):
    """Function/attribute names called in one source snippet (docstrings ignored)."""
    names = set()
    for node in ast.walk(ast.parse(textwrap.dedent(source))):
        if not isinstance(node, ast.Call):
            continue
        func = node.func
        if isinstance(func, ast.Name):
            names.add(func.id)
        elif isinstance(func, ast.Attribute):
            names.add(func.attr)
    return names


def static_fixtures(run):
    source = (HERE / 'private_input_guard.py').read_text(encoding='utf-8')
    guard_calls = call_names(source)
    check(not [name for name in BANNED if name in guard_calls],
          'static: private_input_guard.py calls no focus/global-input API',
          sorted(guard_calls & set(BANNED)))
    for name in ('input_probe', 'run_scenario'):
        func = getattr(run, name)
        calls = call_names(inspect.getsource(func))
        check(not [item for item in BANNED if item in calls]
              and 'press' in calls
              and ('release' in calls or 'release_all' in calls),
              'static: run.%s posts/releases only through the guard' % name,
              sorted(calls))
    live_calls = call_names(inspect.getsource(run.live_window_identity))
    check('GetClassLongPtrA' in live_calls
          and 'GetClassLongPtrW' not in live_calls
          and 'IsWindowUnicode' not in live_calls,
          'static: registered class proc uses ANSI GCLP_WNDPROC; the Unicode '
          'getter is not compared', sorted(live_calls))
    check('pin.hwnd' in inspect.getsource(run.scenario_worker),
          'static: scenario posting is bound to the pinned HWND')
    main_source = inspect.getsource(run.main)
    check('movement_admission(' in main_source
          and "scenario_admission['allowed']" in main_source
          and 'movement scenarios are disabled' not in main_source,
          'static: main admits movement only through movement_admission')
    worker_source = inspect.getsource(run.scenario_worker)
    check("admission.get('allowed') is True" in worker_source,
          'static: scenario worker refuses without an admitted movement case')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--json-out', type=Path)
    args = parser.parse_args()
    run = load_run()
    admission_fixtures()
    target_verdict_fixtures()
    guard_negative_fixtures()
    root = Path(tempfile.mkdtemp(prefix='qqt-private-input-fixture-'))
    deadline_fixtures(run, root)
    run_probe_fixtures(run, root)
    run_scenario_fixtures(run, root)
    static_fixtures(run)
    failed = [row for row in CHECKS if not row['passed']]
    summary = {
        'schema': 'qqt-peer-private-input-guard-test-v1',
        'scope': ('pure fixtures only; no Client/server/helper/window/desktop '
                  'was started, opened or posted to'),
        'checks': CHECKS, 'passed': len(CHECKS) - len(failed),
        'failed': len(failed),
        'synthetic': True, 'real_client_started': False,
        'limitations': [
            'Synthetic fixtures cannot substitute for a Root-supervised native case.',
            'A passing fixture is not gameplay, movement or focus acceptance.',
        ],
    }
    if args.json_out:
        args.json_out.parent.mkdir(parents=True, exist_ok=True)
        args.json_out.write_text(json.dumps(summary, ensure_ascii=False,
                                            indent=1), encoding='utf-8')
    print(json.dumps({'passed': summary['passed'], 'failed': summary['failed'],
                      'synthetic': True, 'real_client_started': False}))
    return 0 if not failed else 1


if __name__ == '__main__':
    sys.exit(main())
