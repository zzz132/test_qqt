"""Static and synthetic checks for run.py's private-desktop activation probe.

This test never starts a Client, server, UI helper, window or game.  Part 1
reads the pinned dd27a8 Client.exe statically and prints the real dispatch
evidence.  Part 2 drives activate_owned_private_window with fakes only.

Usage:
  python test_hidden_activation.py [--json-out PATH]
"""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import inspect
import json
import os
from pathlib import Path
import sys
import time

HERE = Path(__file__).resolve().parent
WORKSPACE = HERE.parents[2]
CLIENT = (WORKSPACE / 'native-lab/host/runtime/client-patched/Client.exe')
AUDIT = WORKSPACE / 'audit/hidden-init-tests'
sys.path.insert(0, str(HERE))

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
    spec = importlib.util.spec_from_file_location('peer_nopath_run_under_test',
                                                  path)
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def _file_offset(pe, base, data, address):
    return run._va_to_file_offset(pe, base, data, address)


def static_evidence():
    """Decode the actual pinned Client.exe; no process is opened."""
    import pefile
    data = CLIENT.read_bytes()
    check(hashlib.sha256(data).hexdigest() == run.CLIENT_SHA,
          'static: Client.exe is the pinned dd27a8',
          hashlib.sha256(data).hexdigest()[:16])
    with pefile.PE(data=data, fast_load=True) as pe:
        base = pe.OPTIONAL_HEADER.ImageBase
        at = lambda va, n: data[_file_offset(pe, base, data, va):][:n]
        check(at(0x42B4A7, 10) == bytes.fromhex('c785b0fdffff00386200'),
              'static: WNDCLASS.lpfnWndProc registration stores 0x623800',
              '0x42B4A7: ' + at(0x42B4A7, 10).hex(' '))
        check(at(0x62388a, 5) == bytes.fromhex('3d14020000')
              and at(0x623895, 5) == bytes.fromhex('3d83000000')
              and at(0x62389c, 5) == bytes.fromhex('3d84000000'),
              'static: 0x623800 cave only compares WM_SIZING/NCCALCSIZE/'
              'NCHITTEST', {'0x62388a': at(0x62388a, 5).hex(' '),
                            '0x623895': at(0x623895, 5).hex(' '),
                            '0x62389c': at(0x62389c, 5).hex(' ')})
        check(at(0x6238a3, 5) == bytes.fromhex('e941bbdeff'),
              'static: every other message tail-jumps to 0x40F3E9',
              at(0x6238a3, 5).hex(' '))
        check(at(0x40F3E9, 5) == bytes.fromhex('e952fd0100'),
              'static: 0x40F3E9 thunk reaches real proc 0x42F140',
              at(0x40F3E9, 5).hex(' '))
        table = 0x42F7E3
        targets = [int.from_bytes(at(table + 4 * i, 4), 'little')
                   for i in range(6)]
        index = at(0x42F7FB, 0x4A)
        entries = {msg: targets[index[msg - 1]] for msg in (6, 7, 0x1C)}
        check(entries[6] == 0x42F605,
              'static: WM_ACTIVATE dispatches to handler 0x42F605', hex(entries[6]))
        check(entries[7] == 0x42F793 and entries[0x1C] == 0x42F793,
              'static: WM_SETFOCUS/WM_ACTIVATEAPP reach default 0x42F793',
              {'WM_SETFOCUS': hex(entries[7]),
               'WM_ACTIVATEAPP': hex(entries[0x1C])})
        check(at(0x42F61E, 12) == bytes.fromhex('8b4d1081e1ffff000085c90f')
              and at(0x42F629, 6) == bytes.fromhex('0f8545010000'),
              'static: WM_ACTIVATE handler checks LOWORD(wParam)==WA_INACTIVE',
              at(0x42F61E, 18).hex(' '))
        check(at(0x42F774, 8) == bytes.fromhex('68687c7900e85982')
              and b'active\x00' == at(0x797C68, 7),
              'static: WA_ACTIVE branch 0x42F774 logs "active"',
              at(0x42F774, 8).hex(' '))
        check(at(0x42F781, 6) == bytes.fromhex('6a01e8f464fd'),
              'static: WA_ACTIVE branch pushes 1 into the activation call',
              at(0x42F781, 6).hex(' '))
        check(at(0x42F793, 6) == bytes.fromhex('8b450c3b45b4')
              and at(0x42F7B8, 16) ==
              bytes.fromhex('8b4514508b4d10518b550c528b450850'),
              'static: default path is TaskbarCreated check then DefWindowProc',
              {'0x42F793': at(0x42F793, 6).hex(' '),
               '0x42F7B8': at(0x42F7B8, 16).hex(' ')})
        taskbar = at(0x797D4C, 16)
        check(taskbar.startswith(b'TaskbarCreated\x00'),
              'static: default compare is against RegisterWindowMessageA'
              '("TaskbarCreated")', taskbar.rstrip(b'\x00').decode('latin1'))
    check(run.PRIVATE_ACTIVATION_MESSAGES ==
          ({'name': 'WM_ACTIVATE', 'message': 0x0006,
            'wParam': 0x0001, 'lParam': 0x0000},),
          'static: probe posts only WM_ACTIVATE(WA_ACTIVE,0)',
          list(run.PRIVATE_ACTIVATION_MESSAGES))
    source = inspect.getsource(run.activate_owned_private_window)
    import ast
    import textwrap
    tree = ast.parse(textwrap.dedent(source))
    body_nodes = tree.body[0].body
    if (body_nodes and isinstance(body_nodes[0], ast.Expr)
            and isinstance(body_nodes[0].value, ast.Constant)):
        tree.body[0].body = body_nodes[1:]
    body = ast.unparse(tree)
    banned = ('SetForegroundWindow', 'SetActiveWindow', 'SwitchDesktop',
              'SetThreadDesktop', 'SendInput', 'keybd_event', 'mouse_event',
              'AttachThreadInput', 'BlockInput')
    check(not [name for name in banned if name in body],
          'static: probe body has no focus/desktop/global-input API',
          banned)


# --- synthetic mock path -----------------------------------------------------

OWN = 'QQT.PeerLab.20261114.testdesk0001'
INPUT = 'Default'


def identity(current=OWN, input_name=INPUT, verified=True, distinct=True):
    return {'schema': 'qqt-peer-nopath-desktop-identity-v1',
            'current_desktop': current, 'input_desktop': input_name,
            'current_desktop_owned': verified, 'input_distinct': distinct,
            'input_desktop_readable': True, 'window_station': 'WinSta0',
            'window_station_is_winsta0': True, 'verified': verified,
            'refusal_reasons': [] if verified else ['mock_unverified'],
            'errors': []}


class FakeGuard:
    def __init__(self, values):
        self.values = list(values)
        self.calls = 0

    def require_owned_desktop(self, expected_name=None):
        self.calls += 1
        value = self.values.pop(0) if len(self.values) > 1 else self.values[0]
        if isinstance(value, Exception):
            raise value
        if not value.get('verified'):
            raise RuntimeError('desktop identity is not verified: mock')
        return dict(value)


class FakeProcess:
    def __init__(self, path, created, closed):
        self.path = path
        self.created_filetime = created
        self.closed = closed
        self.close_calls = 0

    def close(self):
        self.close_calls += 1
        self.closed.append(self.close_calls)


def make_ctx(root, roles=('host', 'guest')):
    clients = {}
    for role in roles:
        out = root / role / 'out'
        out.mkdir(parents=True, exist_ok=True)
        client_root = root / role / 'runtime/client-patched'
        client_root.mkdir(parents=True, exist_ok=True)
        (out / 'launch.json').write_text(json.dumps(
            {'main_thread_id': 100 if role == 'host' else 200}),
            encoding='utf-8')
        clients[role] = {'pid': 1000 if role == 'host' else 2000,
                         'client_root': client_root, 'out': out,
                         'created_filetime': 111111 if role == 'host' else 222222}
    return {'clients': clients, 'private_activation_posted': set()}


def run_probe(root, *, guard=None, thread_names=None, processes=None,
              windows=None, post_ok=True, windows_raise=False):
    ctx = make_ctx(root)
    guard = guard or FakeGuard([identity()])
    thread_names = thread_names or {100: OWN, 200: OWN}
    processes = processes or {}
    windows = windows or {}
    posts = []
    closed = []

    def thread_desktop(thread_id):
        name = thread_names.get(thread_id)
        if name is None:
            return None, 'mock missing thread'
        return name, None

    def process_factory(pid):
        path, created = processes.get(
            pid, ((ctx['clients']['host']['client_root'] / 'Client.exe')
                  if pid == 1000 else
                  (ctx['clients']['guest']['client_root'] / 'Client.exe'),
                  111111 if pid == 1000 else 222222))
        return FakeProcess(path.resolve(), created, closed)

    def window_finder(pid):
        if windows_raise:
            raise RuntimeError('owned process has no QQTangWinClass window')
        window = windows.get(pid, {
            'hwnd': 5000 if pid == 1000 else 6000,
            'class': 'QQTangWinClass', 'area': 800 * 600,
            'procedure_validation': {'active_instance_unicode': True}})
        return window, window.get('proc', run.QQ_TANG_WINDOW_PROC), object()

    def post_message(user, hwnd, message):
        posts.append({'hwnd': hwnd, 'name': message['name'],
                      'message': message['message'],
                      'wParam': message['wParam'], 'lParam': message['lParam']})
        return post_ok

    try:
        result = run.activate_owned_private_window(
            ctx, desktop_guard=guard, thread_desktop=thread_desktop,
            process_factory=process_factory, window_finder=window_finder,
            post_message=post_message)
        return {'error': None, 'report': result, 'posts': posts,
                'closed': closed, 'ctx': ctx}
    except run.PrivateActivationRefusal as error:
        return {'error': error, 'report': error.report, 'posts': posts,
                'closed': closed, 'ctx': ctx}


def mock_evidence(root):
    ok = run_probe(root / 'legal')
    check(ok['error'] is None and ok['report']['status'] == 'posted'
          and len(ok['posts']) == 2
          and all(row['name'] == 'WM_ACTIVATE'
                  and row['wParam'] == 1 and row['lParam'] == 0
                  for row in ok['posts']),
          'mock: legal private context posts only one WM_ACTIVATE per role',
          {'messages': ok['posts']})
    check(ok['report']['message_count'] == 2
          and ok['report']['posted_roles'] == ['guest', 'host'],
          'mock: report records the two finite messages',
          ok['report'].get('posted_roles'))
    check(len(ok['closed']) == 2 and all(count == 1 for count in ok['closed']),
          'mock: each verification process handle is closed once',
          ok['closed'])

    before = len(ok['posts'])
    # Second call on the same ctx must refuse before any post.
    second_posts = []

    def second_post(user, hwnd, message):
        second_posts.append(message)
        return True
    try:
        run.activate_owned_private_window(
            ok['ctx'], desktop_guard=FakeGuard([identity()]),
            thread_desktop=lambda tid: (OWN, None),
            process_factory=lambda pid: FakeProcess(
                (ok['ctx']['clients']['host']['client_root'] / 'Client.exe')
                if pid == 1000 else
                (ok['ctx']['clients']['guest']['client_root'] / 'Client.exe'),
                111111 if pid == 1000 else 222222, []),
            window_finder=lambda pid: (
                {'hwnd': 5000 if pid == 1000 else 6000,
                 'class': 'QQTangWinClass', 'area': 800 * 600},
                run.QQ_TANG_WINDOW_PROC, object()),
            post_message=second_post)
        repeated = None
    except run.PrivateActivationRefusal as error:
        repeated = error
    check(repeated is not None and repeated.report['error'] == 'already_posted'
          and not second_posts and len(ok['posts']) == before,
          'mock: repeated call refuses and posts nothing',
          None if repeated is None else repeated.report['error'])

    default = run_probe(root / 'default', guard=FakeGuard([
        RuntimeError('desktop identity is not verified: not owned')]))
    check(default['error'] is not None
          and default['report']['error'] == 'desktop_identity_unverified'
          and not default['posts'],
          'mock: unverified/default desktop refuses with zero messages',
          default['report']['error'])

    same = run_probe(root / 'input-same', guard=FakeGuard([
        identity(current=INPUT, input_name=INPUT, distinct=False)]))
    check(same['error'] is not None
          and same['report']['error'] == 'desktop_is_input_or_unknown'
          and not same['posts'],
          'mock: current==input desktop refuses with zero messages',
          same['report']['error'])

    changed = run_probe(root / 'desktop-changed', guard=FakeGuard([
        identity(), RuntimeError('desktop changed'), identity()]))
    check(changed['error'] is not None and not changed['posts']
          and changed['report']['error'].startswith(
              'desktop_identity_unverified_at_'),
          'mock: desktop re-read failure before post refuses with zero messages',
          changed['report']['error'])

    mismatch = run_probe(root / 'thread-mismatch',
                         thread_names={100: 'Default', 200: OWN})
    check(mismatch['error'] is not None
          and mismatch['report']['error'] ==
          'client_main_thread_desktop_mismatch'
          and not mismatch['posts'],
          'mock: target main-thread desktop mismatch refuses',
          mismatch['report']['error'])

    root_a = root / 'path'
    wrong_path = run_probe(root_a, processes={
        1000: (root_a / 'elsewhere/Client.exe', 111111),
        2000: (root_a / 'guest/runtime/client-patched/Client.exe', 222222)})
    check(wrong_path['report']['error'] == 'client_path_mismatch'
          and not wrong_path['posts'],
          'mock: wrong image path refuses with zero messages',
          wrong_path['report']['error'])

    root_b = root / 'created'
    wrong_time = run_probe(root_b, processes={
        1000: (root_b / 'host/runtime/client-patched/Client.exe', 999),
        2000: (root_b / 'guest/runtime/client-patched/Client.exe', 222222)})
    check(wrong_time['report']['error'] == 'client_creation_time_mismatch'
          and not wrong_time['posts'],
          'mock: wrong creation time refuses with zero messages',
          wrong_time['report']['error'])

    root_c = root / 'proc'
    wrong_proc = run_probe(root_c, windows={
        1000: {'hwnd': 5000, 'class': 'QQTangWinClass', 'area': 800 * 600,
               'proc': 0x6237FF,
               'procedure_validation': {'active_instance_unicode': True}},
        2000: {'hwnd': 6000, 'class': 'QQTangWinClass', 'area': 800 * 600,
               'procedure_validation': {'active_instance_unicode': True}}})
    check(wrong_proc['report']['error'] == 'class_proc_mismatch'
          and not wrong_proc['posts'],
          'mock: wrong registered class proc refuses with zero messages',
          wrong_proc['report']['error'])

    missing = run_probe(root / 'missing', windows_raise=True)
    check(missing['report']['error'] == 'owned_window_not_found'
          and not missing['posts'],
          'mock: missing own window refuses with zero messages',
          missing['report']['error'])

    failed = run_probe(root / 'post-fail', post_ok=False)
    check(failed['report']['error'] == 'post_message_failed'
          and len(failed['posts']) == 1
          and [row['posted'] for row in failed['report']['messages']] == [False],
          'mock: PostMessageW false refuses and records the failed attempt',
          {'attempts': len(failed['posts']),
           'report': failed['report']['messages']})


def real_default_refusal(root):
    """Read-only real check: an unverified/default driver desktop refuses."""
    import desktop
    ident = desktop.desktop_identity(
        expected_name=os.environ.get('QQT_PEERLAB_DESKTOP_NAME'))
    if ident.get('verified'):
        check(True, 'real: driver is already on a verified own desktop; '
                    'Default refusal is not exercised in this run',
              ident.get('current_desktop'))
        return
    touched = []

    def must_not_touch(*args, **kwargs):
        touched.append(args)
        raise AssertionError('must not be reached on a default desktop')

    ctx = make_ctx(root / 'real-default')
    try:
        run.activate_owned_private_window(
            ctx, desktop_guard=desktop, thread_desktop=must_not_touch,
            process_factory=must_not_touch, window_finder=must_not_touch,
            post_message=must_not_touch)
        error = None
    except run.PrivateActivationRefusal as exc:
        error = exc
    check(error is not None and not error.report['messages'] and not touched
          and error.report['error'] in ('desktop_identity_unverified',
                                       'desktop_is_input_or_unknown'),
          'real: current Default desktop refuses before window/process access',
          None if error is None else
          (error.report['error'], ident.get('current_desktop')))


def main():
    global run
    parser = argparse.ArgumentParser()
    parser.add_argument('--json-out', type=Path)
    args = parser.parse_args()
    run = load_run()
    print('private desktop activation probe: static evidence + synthetic mocks',
          flush=True)
    print('client: %s sha256=%s' % (CLIENT, run.CLIENT_SHA), flush=True)
    static_evidence()
    root = AUDIT / ('mock-' + time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())
                    + '-%d' % os.getpid())
    root.mkdir(parents=True)
    real_default_refusal(root)
    mock_evidence(root)
    failed = [row for row in CHECKS if not row['passed']]
    summary = {'schema': 'qqt-peer-nopath-private-activation-test-v1',
               'client': str(CLIENT), 'client_sha256': run.CLIENT_SHA,
               'checks': CHECKS, 'passed': len(CHECKS) - len(failed),
               'failed': len(failed),
               'real_client_started': False, 'window_created': False,
               'scope': ('static PE dispatch evidence plus synthetic mocks; '
                         'not a real hidden-desktop activation or gameplay test')}
    if args.json_out:
        args.json_out.parent.mkdir(parents=True, exist_ok=True)
        args.json_out.write_text(json.dumps(summary, ensure_ascii=False,
                                            indent=1), encoding='utf-8')
    print(json.dumps({'passed': summary['passed'], 'failed': summary['failed'],
                      'real_client_started': False}), flush=True)
    return 0 if not failed else 1


if __name__ == '__main__':
    sys.exit(main())
