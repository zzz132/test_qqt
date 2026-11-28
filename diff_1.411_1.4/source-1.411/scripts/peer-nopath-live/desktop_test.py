"""Synthetic Windows hidden-desktop tests for peer-nopath-live desktop.py.

No QQ堂 Client, UI helper, server, lab fixture or real input is started.  The
only GUI is a probe window created by a temporary Python child on a desktop
created for this test.  The probe class is QQT.Desktop.Probe and is never
shown on, switched to, or mapped into the user's input desktop.
"""
from __future__ import annotations

import ctypes
from ctypes import wintypes
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import threading
import time
import traceback
from contextlib import redirect_stderr, redirect_stdout

HERE = Path(__file__).resolve().parent
SRC = HERE.parents[1]
WORKSPACE = HERE.parents[2]
sys.path.insert(0, str(HERE))
import desktop  # noqa: E402

user32 = ctypes.WinDLL('user32', use_last_error=True)
kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
user32.EnumWindows.argtypes = [ctypes.WINFUNCTYPE(
    wintypes.BOOL, wintypes.HWND, wintypes.LPARAM), wintypes.LPARAM]
user32.GetForegroundWindow.restype = wintypes.HWND
user32.GetWindowThreadProcessId.argtypes = [wintypes.HWND,
                                            ctypes.POINTER(wintypes.DWORD)]
kernel32.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL,
                                 wintypes.DWORD]
kernel32.OpenProcess.restype = wintypes.HANDLE
kernel32.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
kernel32.CloseHandle.argtypes = [wintypes.HANDLE]
kernel32.GetCurrentProcess.restype = wintypes.HANDLE
kernel32.GetProcessHandleCount.argtypes = [wintypes.HANDLE,
                                           ctypes.POINTER(wintypes.DWORD)]
WAIT_TIMEOUT = 0x00000102


def _handle_count() -> int:
    count = wintypes.DWORD()
    if not kernel32.GetProcessHandleCount(kernel32.GetCurrentProcess(),
                                          ctypes.byref(count)):
        raise OSError('GetProcessHandleCount failed')
    return int(count.value)


def _hv(value) -> int:
    return int(getattr(value, 'value', value) or 0)

PROBE = r'''
import ctypes, json, os, subprocess, sys, time
from ctypes import wintypes
src, evidence, expected, spawn, hold, child_hold, mode = sys.argv[1:8]
sys.path.insert(0, src)
import desktop
user32 = ctypes.WinDLL('user32', use_last_error=True)
kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
def hv(value):
    return int(getattr(value, 'value', value) or 0)
# Safety boundary: read the real thread/input desktop BEFORE any window is
# created.  If lpDesktop inheritance failed, exit without mapping a probe
# window into the user's input desktop.  No SwitchDesktop/SetThreadDesktop.
pre = desktop.desktop_identity(expected_name=expected)
try:
    desktop.require_owned_desktop(expected_name=expected)
    required_owned = True
except desktop.DesktopRefusal:
    required_owned = False
if (not required_owned or not pre.get('verified')
        or pre.get('current_desktop') != expected
        or pre.get('current_desktop') == pre.get('input_desktop')):
    payload = {'schema': 'qqt-peer-nopath-desktop-probe-v1', 'pid': os.getpid(),
               'precheck_failed': True, 'required_owned': required_owned,
               'precheck': pre,
               'current_desktop': pre.get('current_desktop'),
               'input_desktop': pre.get('input_desktop'),
               'expected_name': expected, 'window_created': False}
    with open(evidence + '.tmp', 'w', encoding='utf-8') as stream:
        json.dump(payload, stream, ensure_ascii=False)
    os.replace(evidence + '.tmp', evidence)
    sys.exit(3)
kernel32.GetModuleHandleW.argtypes = [wintypes.LPCWSTR]
kernel32.GetModuleHandleW.restype = wintypes.HMODULE
WNDPROC = ctypes.WINFUNCTYPE(ctypes.c_long, wintypes.HWND, wintypes.UINT,
                             wintypes.WPARAM, wintypes.LPARAM)
class WNDCLASSW(ctypes.Structure):
    _fields_ = [('style', wintypes.UINT), ('lpfnWndProc', WNDPROC),
                ('cbClsExtra', ctypes.c_int), ('cbWndExtra', ctypes.c_int),
                ('hInstance', wintypes.HINSTANCE), ('hIcon', wintypes.HICON),
                ('hCursor', wintypes.HANDLE), ('hbrBackground', wintypes.HBRUSH),
                ('lpszMenuName', wintypes.LPCWSTR),
                ('lpszClassName', wintypes.LPCWSTR)]
user32.DefWindowProcW.restype = ctypes.c_long
proc = WNDPROC(('DefWindowProcW', user32))
user32.RegisterClassW.argtypes = [ctypes.POINTER(WNDCLASSW)]
user32.CreateWindowExW.argtypes = [wintypes.DWORD, wintypes.LPCWSTR,
    wintypes.LPCWSTR, wintypes.DWORD, ctypes.c_int, ctypes.c_int,
    ctypes.c_int, ctypes.c_int, wintypes.HWND, wintypes.HMENU,
    wintypes.HINSTANCE, wintypes.LPVOID]
user32.CreateWindowExW.restype = wintypes.HWND
user32.IsWindowVisible.argtypes = [wintypes.HWND]
user32.GetForegroundWindow.restype = wintypes.HWND
user32.DestroyWindow.argtypes = [wintypes.HWND]
user32.UnregisterClassW.argtypes = [wintypes.LPCWSTR, wintypes.HINSTANCE]
instance = kernel32.GetModuleHandleW(None)
klass = WNDCLASSW()
klass.lpfnWndProc = proc
klass.hInstance = instance
klass.lpszClassName = 'QQT.Desktop.Probe'
if not user32.RegisterClassW(ctypes.byref(klass)):
    error = ctypes.get_last_error()
    if error != 1410:
        raise OSError('RegisterClassW failed: %d' % error)
hwnd = user32.CreateWindowExW(0, 'QQT.Desktop.Probe', 'QQT Desktop Probe',
                              0x00CF0000 | 0x10000000, 20, 20, 320, 200,
                              None, None, instance, None)
if not hwnd:
    raise OSError('CreateWindowExW failed: %d' % ctypes.get_last_error())
grandchild = None
if spawn == '1':
    grandchild = subprocess.Popen(
        [sys.executable, '-c', 'import time; time.sleep(%s)' % hold],
        creationflags=0x08000000)
    time.sleep(0.3)
identity = desktop.desktop_identity(expected_name=expected)
payload = {'schema': 'qqt-peer-nopath-desktop-probe-v1', 'pid': os.getpid(),
           'precheck_failed': False, 'required_owned': required_owned,
           'precheck': pre,
           'window_created': True,
           'grandchild_pid': grandchild.pid if grandchild else None,
           'current_desktop': identity['current_desktop'],
           'input_desktop': identity['input_desktop'],
           'verified': identity['verified'],
           'refusal_reasons': identity['refusal_reasons'],
           'expected_name': expected, 'hwnd': hv(hwnd),
           'class_name': 'QQT.Desktop.Probe',
           'window_visible': bool(user32.IsWindowVisible(hwnd)),
           'foreground_hwnd': hv(user32.GetForegroundWindow())}
with open(evidence + '.tmp', 'w', encoding='utf-8') as stream:
    json.dump(payload, stream, ensure_ascii=False)
os.replace(evidence + '.tmp', evidence)
time.sleep(float(child_hold))
if grandchild is not None and mode == 'wait':
    grandchild.wait(timeout=20)
user32.DestroyWindow(hwnd)
user32.UnregisterClassW('QQT.Desktop.Probe', instance)
'''


def _snapshot() -> dict:
    identity = desktop.desktop_identity()
    rows = []

    @ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)
    def callback(hwnd, _):
        pid = wintypes.DWORD()
        user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid))
        rows.append((_hv(hwnd), int(pid.value)))
        return True

    user32.EnumWindows(callback, 0)
    return {'foreground': _hv(user32.GetForegroundWindow()),
            'input_desktop': identity['input_desktop'],
            'windows': rows}


def _pid_alive(pid: int) -> bool:
    handle = kernel32.OpenProcess(0x00100000 | 0x1000, False, int(pid))
    if not handle:
        return False
    try:
        return kernel32.WaitForSingleObject(handle, 0) == WAIT_TIMEOUT
    finally:
        kernel32.CloseHandle(handle)


def _run_case(root: Path, name: str, grandchild_sleep: str, hold: str,
              expect_clean: bool) -> dict:
    mode = 'wait' if expect_clean else 'leave'
    probe = root / 'probe_child.py'
    probe.write_text(PROBE, encoding='utf-8')
    evidence = root / ('evidence-%s.json' % name)
    session = desktop.create_hidden_desktop()
    before = _snapshot()
    observed: dict = {}

    def watch():
        end = time.monotonic() + 20
        while time.monotonic() < end and not evidence.is_file():
            time.sleep(0.05)
        time.sleep(0.2)
        observed.update(_snapshot())

    watcher = threading.Thread(target=watch, daemon=True)
    watcher.start()
    deadline = desktop.datetime.now(desktop.timezone.utc) + desktop.timedelta(seconds=60)
    try:
        child = desktop.run_on_desktop(
            session, [str(probe), str(HERE), str(evidence), session.name,
                      '1', grandchild_sleep, hold, mode],
            deadline, python=sys.executable, relay=False)
    finally:
        watcher.join(timeout=10)
        session.close()
    after = _snapshot()
    payload = json.loads(evidence.read_text(encoding='utf-8'))
    child_pid = int(payload['pid'])
    grandchild_pid = payload.get('grandchild_pid')
    input_pids = [pid for _, pid in observed.get('windows', [])]
    checks = {
        'child_current_desktop_is_own': payload.get('current_desktop') == session.name,
        'child_precheck_before_window': payload.get('precheck_failed') is False,
        'child_require_owned_verified': payload.get('required_owned') is True,
        'child_window_created': payload.get('window_created') is True,
        'child_identity_verified': payload.get('verified') is True,
        'child_input_desktop_is_original':
            payload['input_desktop'] == before['input_desktop'],
        'child_current_differs_from_input':
            payload['current_desktop'] != payload['input_desktop'],
        'probe_window_visible_on_own_desktop': payload.get('window_visible') is True,
        'probe_class_name': payload.get('class_name') == 'QQT.Desktop.Probe',
        'foreground_unchanged_during': observed.get('foreground') == before['foreground'],
        'foreground_unchanged_after': after['foreground'] == before['foreground'],
        'input_desktop_unchanged_during':
            observed.get('input_desktop') == before['input_desktop'],
        'input_desktop_unchanged_after':
            after['input_desktop'] == before['input_desktop'],
        'child_window_not_on_input': child_pid not in input_pids,
        'grandchild_window_not_on_input':
            grandchild_pid is None or grandchild_pid not in input_pids,
        'probe_hwnd_not_on_input':
            payload.get('hwnd') not in [hwnd for hwnd, _ in observed.get('windows', [])],
        'child_exit_code_zero': child.get('exit_code') == 0,
        'job_closed': child.get('job', {}).get('closed') is True,
        'job_active_zero_before_close':
            child.get('job', {}).get('active_before_close') == 0,
        'desktop_closed': session.closed is True,
        'desktop_object_gone': not desktop._desktop_exists(session.name),
        'grandchild_gone': grandchild_pid is None or not _pid_alive(grandchild_pid),
    }
    if expect_clean:
        checks['child_reported_ok'] = child.get('ok') is True
        checks['no_forced_stop'] = child.get('forced_stop') is None
    else:
        checks['residual_was_contained'] = (
            child.get('forced_stop', {}).get('reason') == 'residual_after_child')
    return {'case': name, 'ok': all(checks.values()), 'checks': checks,
            'child': child, 'probe': payload,
            'foreground_before': before['foreground'],
            'foreground_during': observed.get('foreground'),
            'foreground_after': after['foreground']}


def _run_precheck_refusal(root: Path) -> dict:
    probe = root / 'probe_child.py'
    probe.write_text(PROBE, encoding='utf-8')
    evidence = root / 'evidence-precheck-refusal.json'
    session = desktop.create_hidden_desktop()
    before = _snapshot()
    deadline = desktop.datetime.now(desktop.timezone.utc) + desktop.timedelta(seconds=30)
    try:
        child = desktop.run_on_desktop(
            session, [str(probe), str(HERE), str(evidence), session.name + '.wrong',
                      '0', '1.0', '0', 'wait'],
            deadline, python=sys.executable, relay=False)
    finally:
        session.close()
    after = _snapshot()
    payload = json.loads(evidence.read_text(encoding='utf-8'))
    checks = {
        'precheck_failed': payload.get('precheck_failed') is True,
        'window_not_created': payload.get('window_created') is False,
        'no_hwnd': payload.get('hwnd') is None,
        'current_still_own': payload.get('current_desktop') == session.name,
        'input_still_different': payload.get('input_desktop') != payload.get('current_desktop'),
        'child_exit_3': child.get('exit_code') == 3,
        'job_closed': child.get('job', {}).get('closed') is True,
        'job_active_zero_before_close': child.get('job', {}).get('active_before_close') == 0,
        'desktop_closed': session.closed is True,
        'desktop_object_gone': not desktop._desktop_exists(session.name),
        'foreground_unchanged': after['foreground'] == before['foreground'],
        'input_desktop_unchanged': after['input_desktop'] == before['input_desktop'],
    }
    return {'case': 'precheck_refusal', 'ok': all(checks.values()),
            'checks': checks, 'child': child, 'probe': payload}


class _BrokenThread:
    ident = None

    def start(self):
        raise RuntimeError('injected reader start failure')

    def is_alive(self):
        return False

    def join(self, timeout=None):
        raise RuntimeError('join before start')


def _negative_case(root: Path, name: str, **inject) -> dict:
    script = root / 'no_gui_child.py'
    script.write_text(
        """import sys, time
open(sys.argv[1], 'w').write('resumed')
time.sleep(30)
""", encoding='utf-8')
    marker = root / ('marker-%s.txt' % name)
    session = desktop.create_hidden_desktop()
    deadline = desktop.datetime.now(desktop.timezone.utc) + desktop.timedelta(seconds=30)
    before = _handle_count()
    try:
        child = desktop.run_on_desktop(
            session, [str(script), str(marker)], deadline,
            python=sys.executable, relay=False,
            reader_factory=(lambda *args: _BrokenThread())
            if inject.get('reader') else None,
            assign_fn=inject.get('assign'))
    finally:
        session.close()
    after = _handle_count()
    pid = child.get('pid')
    checks = {
        'child_pid_known': isinstance(pid, int) and pid > 0,
        'child_not_running': pid is not None and not _pid_alive(pid),
        'child_never_resumed': not marker.exists(),
        'unassigned_child_terminated':
            child.get('job', {}).get('unassigned_child_terminated') is True,
        'unassigned_wait_zero':
            child.get('job', {}).get('unassigned_child_wait_result') == 0,
        'job_closed': child.get('job', {}).get('closed') is True,
        'handles_job_closed': child.get('handles', {}).get('job_closed') is True,
        'handles_process_closed': child.get('handles', {}).get('process_closed') is True,
        'handles_thread_closed': child.get('handles', {}).get('thread_closed') is True,
        'handles_writes_closed': all(child.get('handles', {}).get(key) is True
                                     for key in ('stdout_write_closed',
                                                 'stderr_write_closed', 'nul_closed')),
        'handles_reads_closed': all(child.get('handles', {}).get(key) is True
                                    for key in ('stdout_read_closed',
                                                'stderr_read_closed')),
        'desktop_closed': session.closed is True,
        'desktop_object_gone': not desktop._desktop_exists(session.name),
        'handle_count_delta': after - before,
        'handle_count_restored': after - before <= 2,
    }
    return {'case': name, 'ok': all(value for key, value in checks.items()
                                    if key != 'handle_count_delta'),
            'checks': checks, 'child': child}


def _run_cli(root: Path, extra: list[str]) -> subprocess.CompletedProcess:
    output = root / 'refused-output'
    command = [sys.executable, '-B', '-X', 'utf8', str(HERE / 'desktop.py'),
               '--variant', 'baseline', '--fps', '256', '--seconds', '30',
               '--scenario', 'passive',
               '--deadline-utc', (desktop.datetime.now(desktop.timezone.utc)
                                  + desktop.timedelta(seconds=10)).strftime(
                                      '%Y-%m-%dT%H:%M:%SZ'),
               '--output', str(output)] + extra
    return subprocess.run(command, cwd=str(HERE), capture_output=True,
                          text=True, timeout=30)


def main() -> int:
    stamp = time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())
    root = WORKSPACE / 'audit' / 'desktop-tests' / ('%s-%d' % (stamp, os.getpid()))
    root.mkdir(parents=True, exist_ok=False)
    cases = []

    def check(name, fn):
        try:
            detail = fn()
            cases.append({'case': name, 'ok': True, 'detail': detail})
        except Exception as error:
            cases.append({'case': name, 'ok': False, 'error': str(error),
                          'traceback': traceback.format_exc()})

    def normal():
        return _run_case(root, 'normal', '1.0', '2.0', True)

    def residual():
        return _run_case(root, 'residual', '30.0', '2.0', False)

    def default_refusal():
        try:
            desktop.require_owned_desktop()
        except desktop.DesktopRefusal as error:
            return {'refused': True, 'error': str(error)}
        raise AssertionError('default desktop was accepted')

    def reader_start_failure():
        return _negative_case(root, 'reader-start-failure', reader=True)

    def assign_raises():
        def broken_assign(job, process):
            raise RuntimeError('injected assign exception')
        return _negative_case(root, 'assign-raises', assign=broken_assign)

    def unknown_input():
        verdict = desktop._identity_verdict(
            desktop.DESKTOP_PREFIX + 'deadbeef', None)
        assert verdict['verified'] is False
        assert 'input_desktop_unknown' in verdict['refusal_reasons']
        return verdict

    def deadline_refusal():
        proc = _run_cli(root, [])
        assert proc.returncode == 2, proc
        assert 'deadline is too close' in proc.stderr, proc.stderr
        assert not (root / 'refused-output').exists()
        return {'returncode': proc.returncode, 'stderr': proc.stderr.strip()}

    def missing_child_cleanup():
        deadline = desktop.datetime.now(desktop.timezone.utc) + desktop.timedelta(seconds=60)
        result = desktop.run_guard_on_desktop(
            ['--variant', 'baseline', '--fps', '256', '--seconds', '30',
             '--scenario', 'passive', '--deadline-utc', deadline.strftime(
                 '%Y-%m-%dT%H:%M:%SZ'), '--output', str(root / 'never')],
            deadline, python=str(root / 'missing-python.exe'), relay=False)
        name = result['desktop']['name']
        assert result['child']['error'].startswith('Python executable is missing'), result
        assert result['desktop']['closed'] is True
        assert not desktop._desktop_exists(name)
        assert result['child']['job']['closed'] is False
        return {'desktop': name, 'error': result['child']['error']}

    def illegal_args():
        proc = _run_cli(root, ['--shell', 'cmd.exe'])
        assert proc.returncode == 2, proc
        assert 'unrecognized arguments' in proc.stderr, proc.stderr
        return {'returncode': proc.returncode, 'stderr': proc.stderr.strip()}

    def qa_flag_forwarded():
        """The QA flag is parsed and forwarded verbatim; nothing else changes."""
        parser = desktop._parser()
        qa_path = root / 'ROOT-QA-ADMISSION.json'
        args = parser.parse_args([
            '--variant', 'baseline', '--fps', '256', '--seconds', '30',
            '--scenario', 'passive', '--deadline-utc',
            (desktop.datetime.now(desktop.timezone.utc)
             + desktop.timedelta(seconds=600)).strftime('%Y-%m-%dT%H:%M:%SZ'),
            '--output', str(root / 'qa-output'),
            '--qa-renderer-manifest', str(qa_path)])
        assert args.qa_renderer_manifest == qa_path, args.qa_renderer_manifest
        argv = desktop._guard_argv(args)
        assert '--qa-renderer-manifest' in argv, argv
        assert argv[argv.index('--qa-renderer-manifest') + 1] == str(qa_path), argv
        # No QA flag -> unchanged argv shape.
        plain = parser.parse_args([
            '--variant', 'baseline', '--fps', '256', '--seconds', '30',
            '--scenario', 'passive', '--deadline-utc',
            (desktop.datetime.now(desktop.timezone.utc)
             + desktop.timedelta(seconds=600)).strftime('%Y-%m-%dT%H:%M:%SZ'),
            '--output', str(root / 'plain-output')])
        plain_argv = desktop._guard_argv(plain)
        assert '--qa-renderer-manifest' not in plain_argv, plain_argv
        return {'argv': argv, 'plain_argv': plain_argv}

    def probe_ms_forwarded():
        """--probe-ms is forwarded exactly once; omission keeps the old argv."""
        parser = desktop._parser()
        deadline_utc = (desktop.datetime.now(desktop.timezone.utc)
                        + desktop.timedelta(seconds=600)).strftime(
                            '%Y-%m-%dT%H:%M:%SZ')
        base = [
            '--variant', 'baseline', '--fps', '256', '--seconds', '30',
            '--scenario', 'move-loop', '--deadline-utc', deadline_utc,
            '--output', str(root / 'probe-output')]
        args = parser.parse_args(base + ['--qa-virtual-input', '--probe-ms', '900'])
        argv = desktop._guard_argv(args)
        assert argv.count('--probe-ms') == 1, argv
        assert argv[argv.index('--probe-ms') + 1] == '900', argv
        assert argv.count('--qa-virtual-input') == 1, argv
        plain = parser.parse_args(base + ['--qa-virtual-input'])
        plain_argv = desktop._guard_argv(plain)
        assert '--probe-ms' not in plain_argv, plain_argv
        return {'argv': argv, 'plain_argv': plain_argv}

    def probe_ms_refusals():
        """Bad values or a missing QA flag refuse before the launcher runs."""
        calls = []
        original = desktop.run_guard_on_desktop

        def forbidden_launcher(*args, **kwargs):
            calls.append((args, kwargs))
            raise AssertionError('launcher called for a refused probe value')

        deadline_utc = (desktop.datetime.now(desktop.timezone.utc)
                        + desktop.timedelta(seconds=600)).strftime(
                            '%Y-%m-%dT%H:%M:%SZ')
        outputs = root / 'probe-refused-output'
        results = []
        desktop.run_guard_on_desktop = forbidden_launcher
        try:
            for extra, reason in (
                    (['--qa-virtual-input', '--probe-ms', '49'],
                     '--probe-ms must stay in 50..1000'),
                    (['--qa-virtual-input', '--probe-ms', '1001'],
                     '--probe-ms must stay in 50..1000'),
                    (['--qa-virtual-input', '--probe-ms', '-5'],
                     '--probe-ms must stay in 50..1000'),
                    (['--probe-ms', '900'],
                     '--probe-ms requires explicit --qa-virtual-input')):
                stdout = io.StringIO()
                stderr = io.StringIO()
                with redirect_stdout(stdout), redirect_stderr(stderr):
                    code = desktop.main([
                        '--variant', 'baseline', '--fps', '256',
                        '--seconds', '30', '--scenario', 'move-loop',
                        '--deadline-utc', deadline_utc,
                        '--output', str(outputs)] + extra)
                assert code == 2, (extra, code, stdout.getvalue(),
                                   stderr.getvalue())
                assert reason in stderr.getvalue(), (extra, stderr.getvalue())
                results.append({'extra': extra, 'returncode': code,
                                'stderr': stderr.getvalue().strip()})
        finally:
            desktop.run_guard_on_desktop = original
        assert not calls, calls
        assert not outputs.exists(), outputs
        return {'refusals': results, 'launcher_calls': len(calls),
                'output_created': outputs.exists()}

    check('new_hidden_desktop_normal_child', normal)
    check('new_hidden_desktop_residual_job_cleanup', residual)
    check('precheck_failure_creates_no_window', lambda: _run_precheck_refusal(root))
    check('reader_start_failure_no_suspended_child', reader_start_failure)
    check('assign_raises_no_suspended_child', assign_raises)
    check('default_desktop_refused', default_refusal)
    check('unknown_input_desktop_refused', unknown_input)
    check('insufficient_deadline_refused', deadline_refusal)
    check('child_create_failure_desktop_closed', missing_child_cleanup)
    check('illegal_wrapper_arguments_refused', illegal_args)
    check('qa_renderer_flag_forwarded', qa_flag_forwarded)
    check('qa_probe_ms_forwarded', probe_ms_forwarded)
    check('qa_probe_ms_refusals_before_launch', probe_ms_refusals)
    result = {'schema': 'qqt-peer-nopath-desktop-test-v1',
              'created_utc': desktop._guard.utc_now(), 'output': str(root),
              'python': sys.version, 'ok': all(row['ok'] for row in cases),
              'cases': cases,
              'limitations': [
                  'Synthetic Python windows only; no real Client, server, helper or lab file was started or read.',
                  'This is not gameplay or native input acceptance; Root must independently rerun before wiring.',
                  'A hard-killed wrapper cannot run guard restore; desktop/job handles close by process death.' ]}
    (root / 'result.json').write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    for row in cases:
        print('%s %s' % ('PASS' if row['ok'] else 'FAIL', row['case']))
        if not row['ok']:
            print(row.get('error'))
    print('DESKTOP_TEST_JSON ' + json.dumps(
        {'ok': result['ok'], 'output': str(root),
         'cases': [{'case': row['case'], 'ok': row['ok']} for row in cases]},
        ensure_ascii=False, sort_keys=True))
    return 0 if result['ok'] else 1


if __name__ == '__main__':
    sys.exit(main())
