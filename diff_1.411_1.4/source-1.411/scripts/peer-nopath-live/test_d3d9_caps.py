"""Real Direct3D 9 / 9Ex capability probe driver (no window, no device).

Companion of test_d3d8_caps.py.  Same method, newer runtime: the probe loads
the absolute SystemDirectoryW\\d3d9.dll, resolves Direct3DCreate9 and
Direct3DCreate9Ex dynamically, and reads adapter/display/GetDeviceCaps for
HAL, REF, SW and (9Ex only) NULLREF.  It never creates an IDirect3DDevice9,
a window, a swapchain or a draw call, and every HRESULT is the value the
system runtime returned.

A successful GetDeviceCaps only proves the caps are readable; CreateDevice,
Present and rendering remain unverified by design.

Two contexts use the same executable:
  default     - this driver's Default desktop, CREATE_NO_WINDOW child
  hidden-safe - desktop.create_hidden_desktop() + desktop.run_on_desktop();

The synthetic bridge calls desktop.require_owned_desktop(expected_name)
before launching the probe.  No SwitchDesktop, SetThreadDesktop,
SetForegroundWindow, SetActiveWindow, AttachThreadInput, SendInput or global
keyboard/mouse call is made, and no window is created or shown.  No Client,
server, UI helper or lab file is started.  ALL_ACCESS is not retested here;
the D3D8 experiment already excluded a missing-rights cause.

Usage:
  python test_d3d9_caps.py [--out-dir PATH] [--skip-build]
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
import time

HERE = Path(__file__).resolve().parent
WORKSPACE = HERE.parents[2]
PROBE_SRC = HERE / 'd3d9_caps_probe.cpp'
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/'
                'i686-w64-mingw32-clang++.exe')
CREATE_NO_WINDOW = 0x08000000
WAIT_TIMEOUT = 0x00000102

sys.path.insert(0, str(HERE))
import desktop  # noqa: E402

user32 = ctypes.WinDLL('user32', use_last_error=True)
kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
user32.GetForegroundWindow.restype = wintypes.HWND
kernel32.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
kernel32.OpenProcess.restype = wintypes.HANDLE
kernel32.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
kernel32.CloseHandle.argtypes = [wintypes.HANDLE]

BRIDGE = r'''import json, os, subprocess, sys
src, exe, evidence, expected = sys.argv[1:5]
sys.path.insert(0, src)
import desktop

def write(payload):
    temp = evidence + '.tmp'
    with open(temp, 'w', encoding='utf-8') as stream:
        json.dump(payload, stream, ensure_ascii=False, sort_keys=True)
    os.replace(temp, evidence)

payload = {'schema': 'qqt-d3d9-caps-bridge-v1', 'pid': os.getpid(),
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
    print('D3D9_CAPS_BRIDGE ' + json.dumps(payload, sort_keys=True))
    sys.exit(3)

result_path = evidence + '.probe.json'
try:
    proc = subprocess.run([exe, result_path], capture_output=True,
                          creationflags=0x08000000, timeout=60)
    payload['probe_exit_code'] = proc.returncode
    payload['probe_stdout'] = proc.stdout.decode('utf-8', 'replace').strip()[:8192]
    payload['probe_stderr'] = proc.stderr.decode('utf-8', 'replace').strip()[:8192]
except Exception as error:
    payload['probe_error'] = '%s: %s' % (type(error).__name__, error)
if os.path.isfile(result_path):
    with open(result_path, encoding='utf-8') as stream:
        payload['probe'] = json.load(stream)
payload['identity_after'] = desktop.desktop_identity(expected_name=expected)
write(payload)
print('D3D9_CAPS_BRIDGE ' + json.dumps(
    {'required_owned': payload['required_owned'],
     'probe_exit_code': payload['probe_exit_code'],
     'expected_name': expected,
     'current_desktop': payload['identity_before'].get('current_desktop'),
     'input_desktop': payload['identity_before'].get('input_desktop'),
     'verified': payload['identity_before'].get('verified')}, sort_keys=True))
sys.exit(0 if payload['probe_exit_code'] == 0 and payload['probe'] else 4)
'''

CHECKS: list[dict] = []
BANNED_CALLS = (r'\bCreateDevice\s*\(', r'\bCreateWindow(?:Ex)?[AW]?\s*\(',
                r'\bSwitchDesktop\s*\(', r'\bSetThreadDesktop\s*\(',
                r'\bSetForegroundWindow\s*\(', r'\bSetActiveWindow\s*\(',
                r'\bAttachThreadInput\s*\(', r'\bSendInput\s*\(',
                r'\bkeybd_event\s*\(', r'\bmouse_event\s*\(',
                r'\bPresent\s*\(', r'\bCreateSwapChain\s*\(')
DEVICE_TYPES = ('HAL', 'REF', 'SW', 'NULLREF')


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


def build(out_dir: Path) -> dict:
    exe = out_dir / 'd3d9_caps_probe.exe'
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
          'build: existing i686-w64-mingw32-clang++ compiles the D3D9 probe', row)
    return row


def source_evidence() -> dict:
    source = PROBE_SRC.read_text(encoding='utf-8')
    code = '\n'.join(line.split('//')[0] for line in source.splitlines())
    hits = {pattern: bool(re.search(pattern, code)) for pattern in BANNED_CALLS}
    check(not any(hits.values()),
          'static: D3D9 probe has no device/window/swapchain/focus/input call',
          {key: value for key, value in hits.items() if value} or 'none')
    check('<d3d9.h>' in source and 'd3d8.h' not in source,
          'static: this translation unit includes d3d9.h only (no d3d8.h)')
    check('GetSystemDirectoryW' in source and 'L"\\\\d3d9.dll"' in source,
          'static: only the absolute SystemDirectoryW d3d9.dll is loaded')
    check('GetProcAddress(module, "Direct3DCreate9")' in source
          and 'GetProcAddress(module, "Direct3DCreate9Ex")' in source,
          'static: Direct3DCreate9 and Direct3DCreate9Ex are resolved dynamically')
    return {'probe_sha256': hashlib.sha256(source.encode('utf-8')).hexdigest(),
            'banned_call_hits': hits}


def caps_rows(probe, key):
    if not probe:
        return []
    rows = []
    for row in (probe.get(key) or {}).get('caps') or []:
        caps = row.get('result') or {}
        check = row.get('check_device_type_windowed') or {}
        rows.append({'device_type': row.get('device_type'),
                     'get_device_caps': caps.get('hr'),
                     'get_device_caps_name': caps.get('name'),
                     'check_device_type': check.get('hr'),
                     'check_device_type_name': check.get('name'),
                     'caps_readable': bool(caps.get('succeeded'))})
    return rows


def summary(probe):
    return {'idirect3d9': caps_rows(probe, 'idirect3d9'),
            'idirect3d9ex': caps_rows(probe, 'idirect3d9ex')}


def run_default(out_dir: Path) -> dict:
    before = snapshot()
    result_path = out_dir / 'default-caps.json'
    proc = subprocess.run([str(out_dir / 'd3d9_caps_probe.exe'), str(result_path)],
                          capture_output=True, creationflags=CREATE_NO_WINDOW,
                          timeout=120)
    probe = None
    if result_path.is_file():
        with open(result_path, encoding='utf-8') as stream:
            probe = json.load(stream)
    after = snapshot()
    checks = {
        'probe_ran': probe is not None,
        'probe_exit_code_zero': proc.returncode == 0,
        'loaded_system_d3d9': bool((probe or {}).get('loaded_module', {})
                                   .get('is_system_directory')),
        'no_device_created': bool((probe or {}).get('safety', {})
                                  .get('created_device') is False),
        'ran_on_default_desktop': bool(
            ((probe or {}).get('desktop') or {}).get('thread_desktop') == 'Default'),
        'parent_foreground_unchanged': before['foreground'] == after['foreground'],
        'parent_input_unchanged': before['input_desktop'] == after['input_desktop'],
    }
    return {'label': 'default', 'probe': probe,
            'stdout': proc.stdout.decode('utf-8', 'replace').strip()[:8192],
            'stderr': proc.stderr.decode('utf-8', 'replace').strip()[:8192],
            'returncode': proc.returncode, 'checks': checks,
            'snapshot_before': before, 'snapshot_after': after,
            'ok': all(checks.values())}


def run_hidden(out_dir: Path) -> dict:
    bridge = out_dir / 'bridge_child.py'
    bridge.write_text(BRIDGE, encoding='utf-8')
    evidence = out_dir / 'evidence-hidden-safe.json'
    before = snapshot()
    session = desktop.create_hidden_desktop()
    child = None
    try:
        deadline = (desktop.datetime.now(desktop.timezone.utc)
                    + desktop.timedelta(seconds=120))
        child = desktop.run_on_desktop(
            session, [str(bridge), str(HERE),
                      str((out_dir / 'd3d9_caps_probe.exe').resolve()),
                      str(evidence.resolve()), session.name],
            deadline, python=sys.executable, relay=True)
    finally:
        session.close()
    after = snapshot()
    payload = None
    if evidence.is_file():
        with open(evidence, encoding='utf-8') as stream:
            payload = json.load(stream)
    probe = (payload or {}).get('probe')
    checks = {
        'child_ok': bool(child and child.get('ok')),
        'desktop_object_closed': session.closed is True,
        'desktop_object_gone': not desktop._desktop_exists(session.name),
        'job_closed': bool(child and child.get('job', {}).get('closed')),
        'job_zero_before_close': bool(child and child.get('job', {})
                                      .get('zero_confirmed_before_close')),
        'required_owned_desktop': bool(payload and payload.get('required_owned')),
        'bridge_precheck_verified': bool(
            payload and (payload.get('identity_before') or {}).get('verified')),
        'bridge_current_is_own': bool(
            payload and (payload.get('identity_before') or {})
            .get('current_desktop') == session.name),
        'probe_ran': probe is not None,
        'grandchild_on_own_desktop': bool(
            probe and (probe.get('desktop') or {}).get('thread_desktop')
            == session.name),
        'grandchild_input_distinct': bool(
            probe and (probe.get('desktop') or {}).get('input_distinct')),
        'grandchild_no_device': bool(
            probe and probe.get('safety', {}).get('created_device') is False),
        'loaded_system_d3d9': bool(probe and (probe.get('loaded_module') or {})
                                   .get('is_system_directory')),
        'parent_foreground_unchanged': before['foreground'] == after['foreground'],
        'parent_input_unchanged': before['input_desktop'] == after['input_desktop'],
        'parent_desktop_unchanged': (before['current_desktop']
                                     == after['current_desktop']),
    }
    return {'label': 'hidden-safe', 'desktop': session.as_dict(),
            'child': child, 'evidence': payload, 'probe': probe,
            'checks': checks, 'snapshot_before': before,
            'snapshot_after': after, 'ok': all(checks.values())}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--out-dir', type=Path)
    parser.add_argument('--skip-build', action='store_true')
    args = parser.parse_args()
    stamp = time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())
    out_dir = (args.out_dir or (WORKSPACE / 'audit'
                                / ('d3d9-caps-%s-%d' % (stamp, os.getpid()))))
    out_dir = out_dir.resolve()
    out_dir.mkdir(parents=True, exist_ok=True)

    result = {'schema': 'qqt-d3d9-caps-test-v1',
              'created_utc': desktop._guard.utc_now(), 'output': str(out_dir),
              'python': sys.version, 'probe_source': str(PROBE_SRC)}
    print('d3d9/9ex caps probe: system runtime, no window, no device, no Client',
          flush=True)
    result['source'] = source_evidence()
    result['build'] = ({'skipped': True} if args.skip_build else build(out_dir))

    default = run_default(out_dir)
    result['default'] = default
    check(default['ok'], 'default: real D3D9/9Ex caps query without a window',
          summary(default['probe']))

    hidden = run_hidden(out_dir)
    result['hidden_safe'] = hidden
    check(hidden['ok'],
          'hidden-safe: owned desktop verified before the real D3D9 query',
          {'desktop': (hidden['desktop'] or {}).get('name'),
           'caps': summary(hidden['probe'])})

    result['comparison'] = {'default': summary(default['probe']),
                            'hidden-safe': summary(hidden['probe'])}
    result['caps_readable'] = {
        label: {factory: [row['device_type'] for row in rows
                          if row['caps_readable']]
                for factory, rows in groups.items()}
        for label, groups in result['comparison'].items()}
    failed = [row for row in CHECKS if not row['passed']]
    result['checks'] = CHECKS
    result['passed'] = len(CHECKS) - len(failed)
    result['failed'] = len(failed)
    result['ok'] = not failed
    result['limitations'] = [
        'GetDeviceCaps success means the caps are readable only; CreateDevice, '
        'Present and rendering are not tested by this probe.',
        'NULLREF is an IDirect3D9Ex-only device type; its windowed '
        'CheckDeviceType result is reported as-is and is not a device verdict.',
        'No Client, server, UI helper, lab fixture or gameplay input was used.',
        'ALL_ACCESS desktops are not retested; the D3D8 experiment already '
        'excluded a missing-rights cause.',
        'Direct3DCreate9Ex internals (threads, helper objects) are outside this '
        'probe; only the exported API results are reported.',
    ]
    (out_dir / 'result.json').write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print('D3D9_CAPS_SUMMARY ' + json.dumps(
        {'ok': result['ok'], 'output': str(out_dir),
         'caps_readable': result['caps_readable']},
        ensure_ascii=False, sort_keys=True), flush=True)
    return 0 if result['ok'] else 1


if __name__ == '__main__':
    sys.exit(main())
