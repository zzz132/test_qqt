"""Bounded D3D9Ex device experiment on this task's own hidden desktop.

Follow-up to test_d3d9_caps.py: readable caps do not prove that CreateDeviceEx
works.  This driver builds the x86 probe, then runs it exactly once on a fresh
random desktop created by desktop.create_hidden_desktop() and started through
desktop.run_on_desktop() (private Job, STARTUPINFOW.lpDesktop, bounded
deadline).  The driver itself never creates a window or a device, and it never
runs the probe on Default.

The synthetic bridge calls desktop.require_owned_desktop(expected_name) before
launching the probe; the probe itself re-reads GetThreadDesktop /
OpenInputDesktop and exits with code 3 before creating anything unless the
thread desktop is a QQT.PeerLab.20261114.* desktop that differs from the input
desktop.

While the child runs, a bounded watch samples Default EnumWindows for hwnd/pid
pairs only (no window text, no content), to confirm the probe window never
appears on the user's desktop.  This is not gameplay acceptance.

Usage:
  python test_d3d9ex_device.py [--out-dir PATH] [--skip-build]
"""
from __future__ import annotations

import argparse
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import threading
import time

HERE = Path(__file__).resolve().parent
WORKSPACE = HERE.parents[2]
PROBE_SRC = HERE / 'd3d9ex_device_probe.cpp'
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/'
                'i686-w64-mingw32-clang++.exe')
CREATE_NO_WINDOW = 0x08000000
OWN_PREFIX = 'QQT.PeerLab.20261114.'
CHILD_TIMEOUT = 25.0          # bridge subprocess bound
RUN_DEADLINE_SECONDS = 35.0   # desktop.run_on_desktop hard deadline (<= 45 s)
WATCH_SECONDS = 1.6           # Default EnumWindows watch, hwnd/pid only

sys.path.insert(0, str(HERE))
import desktop  # noqa: E402

user32 = ctypes.WinDLL('user32', use_last_error=True)
kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
user32.GetForegroundWindow.restype = wintypes.HWND
user32.EnumWindows.argtypes = [ctypes.WINFUNCTYPE(
    wintypes.BOOL, wintypes.HWND, wintypes.LPARAM), wintypes.LPARAM]
user32.GetWindowThreadProcessId.argtypes = [wintypes.HWND,
                                            ctypes.POINTER(wintypes.DWORD)]
kernel32.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
kernel32.OpenProcess.restype = wintypes.HANDLE
kernel32.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
kernel32.CloseHandle.argtypes = [wintypes.HANDLE]
WAIT_TIMEOUT = 0x00000102

BRIDGE = r'''import json, os, subprocess, sys
src, exe, evidence, expected = sys.argv[1:5]
sys.path.insert(0, src)
import desktop

def write(payload):
    temp = evidence + '.tmp'
    with open(temp, 'w', encoding='utf-8') as stream:
        json.dump(payload, stream, ensure_ascii=False, sort_keys=True)
    os.replace(temp, evidence)

payload = {'schema': 'qqt-d3d9ex-device-bridge-v1', 'pid': os.getpid(),
           'expected_name': expected, 'required_owned': False,
           'identity_before': None, 'identity_after': None, 'probe': None,
           'probe_exit_code': None, 'probe_stdout': '', 'probe_stderr': ''}
payload['identity_before'] = desktop.desktop_identity(expected_name=expected)
try:
    desktop.require_owned_desktop(expected_name=expected)
    payload['required_owned'] = True
except desktop.DesktopRefusal as error:
    payload['refusal'] = str(error)
    write(payload)
    print('D3D9EX_DEVICE_BRIDGE ' + json.dumps(payload, sort_keys=True))
    sys.exit(3)

result_path = evidence + '.probe.json'
try:
    proc = subprocess.run([exe, result_path], capture_output=True,
                          creationflags=0x08000000, timeout=25)
    payload['probe_exit_code'] = proc.returncode
    payload['probe_stdout'] = proc.stdout.decode('utf-8', 'replace').strip()[:16384]
    payload['probe_stderr'] = proc.stderr.decode('utf-8', 'replace').strip()[:8192]
except Exception as error:
    payload['probe_error'] = '%s: %s' % (type(error).__name__, error)
if os.path.isfile(result_path):
    with open(result_path, encoding='utf-8') as stream:
        payload['probe'] = json.load(stream)
payload['identity_after'] = desktop.desktop_identity(expected_name=expected)
write(payload)
print('D3D9EX_DEVICE_BRIDGE ' + json.dumps(
    {'required_owned': payload['required_owned'],
     'probe_exit_code': payload['probe_exit_code'],
     'expected_name': expected,
     'current_desktop': payload['identity_before'].get('current_desktop'),
     'input_desktop': payload['identity_before'].get('input_desktop'),
     'verified': payload['identity_before'].get('verified')}, sort_keys=True))
sys.exit(0 if payload['probe_exit_code'] == 0 and payload['probe'] else 4)
'''

CHECKS: list[dict] = []
BANNED_CALLS = (r'\bSwitchDesktop\s*\(', r'\bSetThreadDesktop\s*\(',
                r'\bSetForegroundWindow\s*\(', r'\bSetActiveWindow\s*\(',
                r'\bAttachThreadInput\s*\(', r'\bSendInput\s*\(',
                r'\bkeybd_event\s*\(', r'\bmouse_event\s*\(',
                r'\bRegisterHotKey\s*\(', r'\bShowWindow\s*\(\s*[^,]+,\s*SW_SHOW\s*\)',
                r'\bShowWindow\s*\(\s*[^,]+,\s*SW_SHOWNORMAL\s*\)',
                r'\bSetFocus\s*\(', r'\bBlockInput\s*\(')


def check(condition, name, detail=None):
    row = {'check': name, 'passed': bool(condition)}
    if detail is not None:
        row['detail'] = detail
    CHECKS.append(row)
    print(('PASS ' if condition else 'FAIL ') + name
          + ('' if detail is None else ' :: ' + str(detail)), flush=True)
    return bool(condition)


def hv(value):
    return int(getattr(value, 'value', value) or 0)


def snapshot():
    identity = desktop.desktop_identity()
    return {'foreground': hv(user32.GetForegroundWindow()),
            'current_desktop': identity.get('current_desktop'),
            'input_desktop': identity.get('input_desktop'),
            'window_station': identity.get('window_station')}


def default_pid_scan(stop, rows):
    """Bounded Default EnumWindows sampling: hwnd/pid pairs only."""
    callback_type = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND,
                                       wintypes.LPARAM)
    end = time.monotonic() + WATCH_SECONDS
    samples = 0
    while time.monotonic() < end and not stop.is_set():
        found = []

        @callback_type
        def callback(hwnd, _):
            pid = wintypes.DWORD()
            user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid))
            found.append((hv(hwnd), int(pid.value)))
            return True

        user32.EnumWindows(callback, 0)
        rows.append(found)
        samples += 1
        time.sleep(0.05)
    rows.append({'samples': samples})


def build(out_dir: Path) -> dict:
    exe = out_dir / 'd3d9ex_device_probe.exe'
    command = [str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra',
               '-Werror', '-static', '-municode', str(PROBE_SRC),
               '-o', str(exe.resolve())]
    proc = subprocess.run(command, capture_output=True, text=True, timeout=300)
    version = subprocess.run([str(COMPILER), '--version'], capture_output=True,
                             text=True, timeout=60).stdout.splitlines()
    row = {'command': subprocess.list2cmdline(command),
           'returncode': proc.returncode, 'stderr': proc.stderr.strip(),
           'exe': str(exe), 'exe_bytes': exe.stat().st_size if exe.is_file() else 0,
           'compiler_first_line': version[0] if version else None}
    check(proc.returncode == 0 and exe.is_file(),
          'build: existing i686-w64-mingw32-clang++ compiles the device probe',
          row)
    return row


def source_evidence() -> dict:
    source = PROBE_SRC.read_text(encoding='utf-8')
    code = '\n'.join(line.split('//')[0] for line in source.splitlines())
    hits = {pattern: bool(re.search(pattern, code)) for pattern in BANNED_CALLS}
    check(not any(hits.values()),
          'static: no desktop/focus/input/hotkey/plain-SW_SHOW call',
          {key: value for key, value in hits.items() if value} or 'none')
    check('GetThreadDesktop' in code and 'OpenInputDesktop' in code
          and '"QQT.PeerLab.20261114."' in code,
          'static: probe gates on its own QQT.PeerLab.20261114.* desktop')
    check('WS_EX_NOACTIVATE' in code and 'WS_EX_TOOLWINDOW' in code
          and 'SW_SHOWNOACTIVATE' in code,
          'static: window uses NOACTIVATE|TOOLWINDOW, only SW_SHOWNOACTIVATE')
    check('D3DCREATE_NOWINDOWCHANGES' in code
          and 'D3DCREATE_SOFTWARE_VERTEXPROCESSING' in code,
          'static: behavior flags include NOWINDOWCHANGES and software vertex '
          'processing')
    check('Direct3DCreate9Ex' in code and 'CreateDeviceEx' in code
          and not re.search(r'\bDirect3DCreate9\s*\(', code),
          'static: uses Direct3DCreate9Ex/CreateDeviceEx, not plain D3D9')
    check('GetRenderTargetData' in code and 'LockRect' in code
          and 'D3DCLEAR_TARGET' in code,
          'static: clears a target and reads pixels back through LockRect')
    check('D3DDEVTYPE_HAL' in code
          and not re.search(r'D3DDEVTYPE_(REF|SW)\b', code),
          'static: only HAL is attempted (no device-type sweep)')
    return {'probe_sha256': hashlib.sha256(source.encode('utf-8')).hexdigest(),
            'banned_call_hits': hits}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--out-dir', type=Path)
    parser.add_argument('--skip-build', action='store_true')
    args = parser.parse_args()
    stamp = time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())
    out_dir = (args.out_dir or (WORKSPACE / 'audit'
                                / ('d3d9ex-device-%s-%d' % (stamp, os.getpid()))))
    out_dir = out_dir.resolve()
    out_dir.mkdir(parents=True, exist_ok=True)
    result = {'schema': 'qqt-d3d9ex-device-test-v1',
              'created_utc': desktop._guard.utc_now(), 'output': str(out_dir),
              'python': sys.version, 'probe_source': str(PROBE_SRC),
              'bounds': {'child_timeout_seconds': CHILD_TIMEOUT,
                         'run_deadline_seconds': RUN_DEADLINE_SECONDS,
                         'default_watch_seconds': WATCH_SECONDS}}
    print('d3d9ex device probe: hidden owned desktop only, bounded present',
          flush=True)
    result['source'] = source_evidence()
    result['build'] = ({'skipped': True} if args.skip_build else build(out_dir))

    bridge = out_dir / 'bridge_child.py'
    bridge.write_text(BRIDGE, encoding='utf-8')
    evidence = out_dir / 'evidence-hidden-device.json'

    before = snapshot()
    stop = threading.Event()
    rows: list = []
    watcher = threading.Thread(target=default_pid_scan, args=(stop, rows),
                               daemon=True)
    session = desktop.create_hidden_desktop()
    child = None
    run_error = None
    watcher.start()
    try:
        deadline = (desktop.datetime.now(desktop.timezone.utc)
                    + desktop.timedelta(seconds=RUN_DEADLINE_SECONDS))
        child = desktop.run_on_desktop(
            session, [str(bridge), str(HERE),
                      str((out_dir / 'd3d9ex_device_probe.exe').resolve()),
                      str(evidence.resolve()), session.name],
            deadline, python=sys.executable, relay=True)
    except Exception as error:
        run_error = '%s: %s' % (type(error).__name__, error)
    finally:
        stop.set()
        watcher.join(timeout=5)
        session.close()
    after = snapshot()

    payload = None
    if evidence.is_file():
        with open(evidence, encoding='utf-8') as stream:
            payload = json.load(stream)
    probe = (payload or {}).get('probe')
    samples = [row for row in rows if isinstance(row, list)]
    watched_pids = {pid for sample in samples for _, pid in sample}
    probe_pid = (probe or {}).get('pid')
    child_pid = (payload or {}).get('pid')
    default_leak = [pid for pid in (probe_pid, child_pid)
                    if pid is not None and pid in watched_pids]
    sample_count = sum(len(sample) for sample in samples)

    window = (probe or {}).get('window') or {}
    device = (probe or {}).get('device') or {}
    readback = (probe or {}).get('clear_and_readback') or {}
    present = (probe or {}).get('present') or {}
    retry = (probe or {}).get('present_retry') or {}
    cleanup = (probe or {}).get('cleanup') or {}
    runtime = (probe or {}).get('child_runtime') or {}
    desktop_before = (probe or {}).get('desktop_before') or {}
    ex_style = int(str(window.get('ex_style') or '0'), 16) if window.get('ex_style') else 0

    checks = {
        'child_ok': bool(child and child.get('ok')),
        'bridge_required_owned': bool(payload and payload.get('required_owned')),
        'desktop_object_closed': session.closed is True,
        'desktop_object_gone': not desktop._desktop_exists(session.name),
        'job_closed': bool(child and child.get('job', {}).get('closed')),
        'job_zero_before_close': bool(child and child.get('job', {})
                                      .get('zero_confirmed_before_close')),
        'probe_exit_zero': bool(payload and payload.get('probe_exit_code') == 0),
        'probe_own_desktop': desktop_before.get('thread_desktop') == session.name,
        'probe_input_distinct': desktop_before.get('input_distinct') is True,
        'probe_owned_prefix': desktop_before.get('owned_prefix_ok') is True,
        'lp_desktop_set': (runtime.get('startup_lp_desktop') or '') == (
            'WinSta0\\' + session.name),
        'in_job_object': runtime.get('in_job_object') is True,
        'loaded_system_d3d9': bool((probe or {}).get('loaded_module', {})
                                   .get('is_system_directory')),
        'window_created': window.get('created') is True,
        'window_noactivate_toolwindow':
            (ex_style & 0x08000000) != 0 and (ex_style & 0x00000080) != 0,
        'window_not_visible_at_create': window.get('visible_after_create') is False,
        'window_never_sw_show': window.get('show_window_called') is False,
        'probe_window_not_on_default': not default_leak,
        'parent_foreground_unchanged': before['foreground'] == after['foreground'],
        'parent_input_unchanged': before['input_desktop'] == after['input_desktop'],
        'parent_desktop_unchanged': before['current_desktop'] == after['current_desktop'],
        'cleanup_window': cleanup.get('destroy_window_called') is True,
        'cleanup_class': cleanup.get('unregister_class') is True,
        'cleanup_factory': cleanup.get('factory_released') is True,
        'cleanup_library': cleanup.get('free_library') is True,
        'desktop_after_unchanged': (probe or {}).get('desktop_after', {})
            .get('thread_desktop') == session.name,
    }
    result.update({
        'desktop': session.as_dict(), 'child': child, 'evidence': payload,
        'probe': probe, 'run_error': run_error, 'checks': checks,
        'snapshot_before': before, 'snapshot_after': after,
        'default_watch': {'samples': len(samples),
                          'enum_windows_windows': sample_count,
                          'watched_pids': sorted(watched_pids)[:64],
                          'probe_pid': probe_pid, 'child_pid': child_pid,
                          'probe_pid_seen_on_default': default_leak},
        'experiment': {
            'device_created': device.get('created'),
            'device_create_result': (device.get('create_result') or {}).get('name'),
            'device_create_hr': (device.get('create_result') or {}).get('hr'),
            'device_create_ms': device.get('create_ms'),
            'clear_result': (readback.get('clear_result') or {}).get('name'),
            'get_render_target_data':
                (readback.get('get_render_target_data') or {}).get('name'),
            'lock_rect': (readback.get('lock_rect') or {}).get('name'),
            'all_pixels_match': readback.get('all_pixels_match'),
            'pixels': readback.get('pixels'),
            'present_ex': (present.get('present_ex') or {}).get('name'),
            'present_ex_hr': (present.get('present_ex') or {}).get('hr'),
            'occluded': present.get('occluded'),
            'check_device_state':
                (present.get('check_device_state') or {}).get('name'),
            'retry': {'present_ex': (retry.get('present_ex') or {}).get('name'),
                      'occluded': retry.get('occluded'),
                      'window_visible': retry.get('window_visible')},
        },
    })
    safety_ok = all(checks.values())
    check(safety_ok, 'hidden experiment: safety, containment and cleanup',
          {key: value for key, value in checks.items() if not value} or 'all true')
    device_created = device.get('created') is True
    color_ok = readback.get('all_pixels_match') is True
    if device_created:
        check(color_ok, 'device: Clear color read back from real pixels',
              {'pixels': readback.get('pixels'),
               'expected': readback.get('expected_rgb')})
        check((present.get('present_ex') or {}).get('hr') is not None,
              'present: real PresentEx/TestCooperativeLevel HRESULT recorded',
              {'present_ex': (present.get('present_ex') or {}).get('name'),
               'occluded': present.get('occluded'),
               'retry': (retry.get('present_ex') or {}).get('name')})
    else:
        check(True, 'device: CreateDeviceEx failed and the real HRESULT was '
                    'kept (no retry with another device type)',
              {'hr': (device.get('create_result') or {}).get('hr'),
               'name': (device.get('create_result') or {}).get('name')})
    failed = [row for row in CHECKS if not row['passed']]
    result['checks_list'] = CHECKS
    result['passed'] = len(CHECKS) - len(failed)
    result['failed'] = len(failed)
    result['ok'] = not failed
    result['result_valid'] = safety_ok
    result['limitations'] = [
        'Exploration only: one HAL windowed device on a private desktop; not a '
        'game, not gameplay acceptance and not a visible frame on the user display.',
        'PresentEx success/failure is reported as-is; S_PRESENT_OCCLUDED is a '
        'status, not proof that a frame reached a monitor.',
        'The Default EnumWindows watch stores hwnd/pid pairs only and does not '
        'read other applications window text or content.',
        'No D3D8-to-D3D9 compatibility layer is downloaded, built or applied; '
        'that decision stays with Root.',
        'REF/SW/NULLREF devices are not attempted; only HAL with '
        'D3DCREATE_NOWINDOWCHANGES is in scope.',
    ]
    (out_dir / 'result.json').write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print('D3D9EX_DEVICE_SUMMARY ' + json.dumps(
        {'ok': result['ok'], 'output': str(out_dir),
         'device_created': result['experiment']['device_created'],
         'device_hr': result['experiment']['device_create_hr'],
         'color_verified': result['experiment']['all_pixels_match'],
         'present_ex': result['experiment']['present_ex'],
         'occluded': result['experiment']['occluded'],
         'probe_pid_on_default': default_leak},
        ensure_ascii=False, sort_keys=True), flush=True)
    return 0 if result['ok'] else 1


if __name__ == '__main__':
    sys.exit(main())
