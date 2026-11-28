"""Real Direct3D 8 capability probe driver (no window, no device, no Client).

Question: can a synthetic child that never touches the user's input desktop
obtain real Direct3D 8 adapter/device caps from the system runtime, and does
this machine have a usable REF/SW (software) device type?

The probe (d3d8_caps_probe.cpp) only loads the absolute SystemDirectoryW
d3d8.dll, calls Direct3DCreate8(D3D_SDK_VERSION), then GetAdapterCount /
GetAdapterDisplayMode / GetAdapterIdentifier / GetDeviceCaps(HAL,REF,SW) /
CheckDeviceType(windowed).  It never creates an IDirect3DDevice8, a window, a
swapchain or a draw call, and it prints the HRESULTs actually returned.

Three contexts are measured with the same executable:
  default        - this driver's own Default desktop, CREATE_NO_WINDOW child
  hidden-safe    - desktop.create_hidden_desktop() (DESKTOP_SAFE_ACCESS),
                   child started by desktop.run_on_desktop()
  hidden-all     - a fresh desktop created with DESKTOP_ALL_ACCESS
                   (only if hidden-safe cannot query HAL/REF)

The synthetic bridge script calls desktop.require_owned_desktop(expected_name)
before launching the probe, so a wrong desktop exits without a query.  No
SwitchDesktop, SetThreadDesktop, SetForegroundWindow, SetActiveWindow,
AttachThreadInput, SendInput or global keyboard/mouse call is made, and no
window is created or shown.  No Client, server, UI helper or lab file is used.

Usage:
  python test_d3d8_caps.py [--out-dir PATH] [--skip-build] [--json-out PATH]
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
import shutil
import subprocess
import sys
import time

HERE = Path(__file__).resolve().parent
WORKSPACE = HERE.parents[2]
THIRD_PARTY = HERE.parents[1] / 'native/qqt-scale/third_party'
PROBE_SRC = HERE / 'd3d8_caps_probe.cpp'
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/'
                'i686-w64-mingw32-clang++.exe')
CREATE_NO_WINDOW = 0x08000000
DESKTOP_ALL_ACCESS = 0x000F01FF
DESKTOP_READOBJECTS = 0x0001
WAIT_TIMEOUT = 0x00000102

sys.path.insert(0, str(HERE))
import desktop  # noqa: E402

user32 = ctypes.WinDLL('user32', use_last_error=True)
kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
user32.GetForegroundWindow.restype = wintypes.HWND
user32.CreateDesktopW.argtypes = [wintypes.LPCWSTR, wintypes.LPCWSTR,
                                  wintypes.LPVOID, wintypes.DWORD,
                                  wintypes.DWORD, wintypes.LPVOID]
user32.CreateDesktopW.restype = wintypes.HANDLE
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

payload = {'schema': 'qqt-d3d8-caps-bridge-v1', 'pid': os.getpid(),
           'expected_name': expected, 'required_owned': False,
           'identity_before': None, 'identity_after': None, 'probe': None,
           'probe_exit_code': None, 'probe_stdout': '', 'probe_stderr': ''}
payload['identity_before'] = desktop.desktop_identity(expected_name=expected)
try:
    # Mandatory: the desktop must be this task's own random desktop and must
    # not be the input desktop before any Direct3D call or child launch.
    desktop.require_owned_desktop(expected_name=expected)
    payload['required_owned'] = True
except desktop.DesktopRefusal as error:
    payload['refusal'] = str(error)
    write(payload)
    print('D3D8_CAPS_BRIDGE ' + json.dumps(payload, sort_keys=True))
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
print('D3D8_CAPS_BRIDGE ' + json.dumps(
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


def pid_alive(pid):
    handle = kernel32.OpenProcess(0x00100000 | 0x1000, False, int(pid))
    if not handle:
        return False
    try:
        return kernel32.WaitForSingleObject(handle, 0) == WAIT_TIMEOUT
    finally:
        kernel32.CloseHandle(handle)


def build(out_dir: Path) -> dict:
    exe = out_dir / 'd3d8_caps_probe.exe'
    command = [str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra',
               '-Werror', '-static', '-municode',
               '-I', str(THIRD_PARTY), str(PROBE_SRC), '-o', str(exe.resolve()),
               '-lole32', '-luuid']
    proc = subprocess.run(command, capture_output=True, text=True, timeout=300)
    version = subprocess.run([str(COMPILER), '--version'], capture_output=True,
                             text=True, timeout=60).stdout.splitlines()
    row = {'command': subprocess.list2cmdline(command), 'returncode': proc.returncode,
           'stderr': proc.stderr.strip(), 'exe': str(exe),
           'exe_bytes': exe.stat().st_size if exe.is_file() else 0,
           'compiler_first_line': version[0] if version else None}
    check(proc.returncode == 0 and exe.is_file(),
          'build: existing i686-w64-mingw32-clang++ compiles the probe', row)
    return row


def source_evidence() -> dict:
    source = PROBE_SRC.read_text(encoding='utf-8')
    code = '\n'.join(line.split('//')[0] for line in source.splitlines())
    hits = {pattern: bool(re.search(pattern, code)) for pattern in BANNED_CALLS}
    check(not any(hits.values()),
          'static: probe code has no device/window/swapchain/focus/input call',
          {key: value for key, value in hits.items() if value} or 'none')
    header = (THIRD_PARTY / 'd3d8.h').read_text(encoding='utf-8')
    sdk = int(re.search(r'#define\s+D3D_SDK_VERSION\s+(\d+)', header).group(1))
    check('D3D_SDK_VERSION' in code and sdk == 220,
          'static: probe uses the reviewed d3d8.h D3D_SDK_VERSION', sdk)
    check('GetSystemDirectoryW' in code and 'LoadLibraryW' in code
          and 'L"\\\\d3d8.dll"' in source,
          'static: only the absolute SystemDirectoryW d3d8.dll is loaded')
    return {'probe_sha256': hashlib.sha256(source.encode('utf-8')).hexdigest(),
            'd3d8_h_sha256': hashlib.sha256(
                (THIRD_PARTY / 'd3d8.h').read_bytes()).hexdigest(),
            'd3d8_sdk_version': sdk, 'banned_call_hits': hits}


def run_probe(exe: Path, result_path: Path, label: str) -> dict:
    """Run the probe with CREATE_NO_WINDOW and parse its real JSON."""
    proc = subprocess.run([str(exe), str(result_path)], capture_output=True,
                          creationflags=CREATE_NO_WINDOW, timeout=120)
    payload = None
    if result_path.is_file():
        with open(result_path, encoding='utf-8') as stream:
            payload = json.load(stream)
    stdout = proc.stdout.decode('utf-8', 'replace').strip()
    return {'label': label, 'returncode': proc.returncode,
            'stdout': stdout[:8192],
            'stderr': proc.stderr.decode('utf-8', 'replace').strip()[:8192],
            'result_path': str(result_path), 'probe': payload}


def caps_summary(probe: dict) -> list[dict]:
    rows = []
    if not probe:
        return rows
    for row in probe.get('caps') or []:
        caps = row.get('result') or {}
        check = (row.get('check_device_type_windowed') or {})
        rows.append({
            'device_type': row.get('device_type'),
            'get_device_caps': caps.get('hr'),
            'get_device_caps_name': caps.get('name'),
            'check_device_type': check.get('hr'),
            'usable': bool(caps.get('succeeded') and check.get('succeeded')),
        })
    return rows


def create_all_access_session() -> 'desktop.DesktopSession':
    """One fresh desktop with DESKTOP_ALL_ACCESS; no SwitchDesktop is called.

    This differs from desktop.create_hidden_desktop() only in the access mask
    passed to CreateDesktopW, to isolate a possible missing-rights cause.
    """
    import secrets
    token = secrets.token_hex(8)
    name = desktop.DESKTOP_PREFIX + token
    handle = user32.CreateDesktopW(name, None, None, 0, DESKTOP_ALL_ACCESS, None)
    if not handle:
        raise RuntimeError('CreateDesktopW(ALL_ACCESS) failed: %d'
                           % ctypes.get_last_error())
    session = desktop.DesktopSession(
        name=name, prefix=desktop.DESKTOP_PREFIX, token=token,
        window_station=desktop.WINDOW_STATION,
        handle=hv(handle), created_utc=desktop._guard.utc_now())
    actual, error = desktop._query_name(handle)
    if error or not actual or actual.casefold() != name.casefold():
        session.close()
        raise RuntimeError('ALL_ACCESS desktop name mismatch: %s'
                           % (error or actual))
    return session


def run_hidden(out_dir: Path, label: str, session_factory) -> dict:
    bridge = out_dir / 'bridge_child.py'
    bridge.write_text(BRIDGE, encoding='utf-8')
    evidence = out_dir / ('evidence-%s.json' % label)
    before = snapshot()
    session = None
    child = None
    error = None
    try:
        session = session_factory()
        deadline = (desktop.datetime.now(desktop.timezone.utc)
                    + desktop.timedelta(seconds=120))
        child = desktop.run_on_desktop(
            session, [str(bridge), str(HERE),
                      str(out_dir / 'd3d8_caps_probe.exe'), str(evidence),
                      session.name],
            deadline, python=sys.executable, relay=True)
    except Exception as failure:
        error = '%s: %s' % (type(failure).__name__, failure)
    finally:
        if session is not None:
            try:
                session.close()
            except Exception as close_error:
                error = (error or '') + ' close: %s' % close_error
    after = snapshot()
    payload = None
    if evidence.is_file():
        with open(evidence, encoding='utf-8') as stream:
            payload = json.load(stream)
    checks = {
        'child_started': bool(child and child.get('pid')),
        'child_ok': bool(child and child.get('ok')),
        'child_exit_code_zero': bool(child and child.get('exit_code') == 0),
        'desktop_object_closed': bool(session and session.closed),
        'desktop_object_gone': bool(session
                                    and not desktop._desktop_exists(session.name)),
        'job_closed': bool(child and child.get('job', {}).get('closed')),
        'job_zero_before_close': bool(child and child.get('job', {})
                                      .get('zero_confirmed_before_close')),
        'evidence_written': payload is not None,
        'required_owned_desktop': bool(payload and payload.get('required_owned')),
        'bridge_precheck_verified': bool(
            payload and (payload.get('identity_before') or {}).get('verified')),
        'bridge_current_is_own': bool(
            payload and (payload.get('identity_before') or {})
            .get('current_desktop') == (session.name if session else None)),
        'bridge_input_distinct': bool(
            payload and (payload.get('identity_before') or {})
            .get('input_distinct')),
        'probe_ran': bool(payload and payload.get('probe')),
        'probe_exit_code_zero': bool(payload and payload.get('probe_exit_code') == 0),
        'grandchild_on_own_desktop': bool(
            payload and ((payload.get('probe') or {}).get('desktop') or {})
            .get('thread_desktop') == (session.name if session else None)),
        'grandchild_input_distinct': bool(
            payload and ((payload.get('probe') or {}).get('desktop') or {})
            .get('input_distinct')),
        'grandchild_no_device': bool(
            payload and (payload.get('probe') or {}).get('safety', {})
            .get('created_device') is False),
        'loaded_system_d3d8': bool(
            payload and ((payload.get('probe') or {}).get('loaded_module') or {})
            .get('is_system_directory')),
        'parent_foreground_unchanged': before['foreground'] == after['foreground'],
        'parent_input_unchanged': before['input_desktop'] == after['input_desktop'],
        'parent_desktop_unchanged': (before['current_desktop']
                                     == after['current_desktop']),
        'parent_not_on_own_desktop': bool(
            before['current_desktop'] != (session.name if session else None)),
    }
    return {
        'label': label,
        'session': session.as_dict() if session else None,
        'access_mask': (None if session is None else
                        ('0x%08X' % (DESKTOP_ALL_ACCESS if label == 'hidden-all'
                                     else desktop.DESKTOP_SAFE_ACCESS))),
        'child': child, 'evidence': payload, 'error': error,
        'snapshot_before': before, 'snapshot_after': after,
        'checks': checks, 'ok': bool(all(checks.values()) and error is None),
    }


def run_default(out_dir: Path) -> dict:
    before = snapshot()
    run = run_probe(out_dir / 'd3d8_caps_probe.exe',
                    out_dir / 'default-caps.json', 'default')
    after = snapshot()
    checks = {
        'probe_ran': run['probe'] is not None,
        'probe_exit_code_zero': run['returncode'] == 0,
        'loaded_system_d3d8': bool((run['probe'] or {}).get('loaded_module', {})
                                   .get('is_system_directory')),
        'no_device_created': bool((run['probe'] or {}).get('safety', {})
                                  .get('created_device') is False),
        'parent_foreground_unchanged': before['foreground'] == after['foreground'],
        'parent_input_unchanged': before['input_desktop'] == after['input_desktop'],
        'ran_on_default_desktop': bool(
            ((run['probe'] or {}).get('desktop') or {}).get('thread_desktop')
            == 'Default'),
    }
    return {'label': 'default', 'run': run, 'checks': checks,
            'snapshot_before': before, 'snapshot_after': after,
            'ok': all(checks.values())}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--out-dir', type=Path)
    parser.add_argument('--skip-build', action='store_true')
    parser.add_argument('--json-out', type=Path)
    args = parser.parse_args()

    stamp = time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())
    out_dir = (args.out_dir or (WORKSPACE / 'audit'
                                / ('d3d8-caps-%s-%d' % (stamp, os.getpid()))))
    # The synthetic child runs with the repository root as cwd, so every path
    # handed to it must be absolute.
    out_dir = out_dir.resolve()
    out_dir.mkdir(parents=True, exist_ok=True)
    result = {'schema': 'qqt-d3d8-caps-test-v1',
              'created_utc': desktop._guard.utc_now(), 'output': str(out_dir),
              'python': sys.version, 'probe_source': str(PROBE_SRC)}

    print('d3d8 caps probe: system runtime, no window, no device, no Client',
          flush=True)
    result['source'] = source_evidence()
    result['build'] = ({'skipped': True} if args.skip_build else build(out_dir))

    excluded = WORKSPACE / 'native-lab' / 'host' / 'runtime'
    result['wrapper_search'] = {
        'excluded_dir': str(excluded),
        'note': 'LoadLibraryW uses the absolute SystemDirectoryW path only; '
                'the ownlab d3d8 wrapper is never on the search path',
    }

    default = run_default(out_dir)
    result['default'] = default
    check(default['ok'], 'default: real caps query completed without a window',
          caps_summary(default['run']['probe']))

    hidden_safe = run_hidden(out_dir, 'hidden-safe',
                             desktop.create_hidden_desktop)
    result['hidden_safe'] = hidden_safe
    check(hidden_safe['ok'],
          'hidden-safe: owned desktop verified before the real caps query',
          {'desktop': (hidden_safe['session'] or {}).get('name'),
           'caps': caps_summary((hidden_safe['evidence'] or {}).get('probe'))})

    hal_failed = any(row['get_device_caps'] != '0x00000000'
                     for row in caps_summary(
                         (hidden_safe['evidence'] or {}).get('probe'))
                     if row['device_type'] == 'HAL')
    hidden_all = None
    if hal_failed:
        hidden_all = run_hidden(out_dir, 'hidden-all', create_all_access_session)
        result['hidden_all'] = hidden_all
        check(hidden_all['ok'],
              'hidden-all: ALL_ACCESS desktop still queried without switching',
              {'desktop': (hidden_all['session'] or {}).get('name'),
               'caps': caps_summary((hidden_all['evidence'] or {}).get('probe'))})
        check(((hidden_all['snapshot_before'] or {}).get('current_desktop')
               == (hidden_all['snapshot_before'] or {}).get('input_desktop')),
              'hidden-all: parent stayed on its input desktop (never switched)',
              (hidden_all['snapshot_before'] or {}).get('current_desktop'))
    else:
        result['hidden_all'] = {'skipped': 'hidden-safe HAL already succeeded'}

    contexts = {'default': default['run']['probe']}
    for label, row in (('hidden-safe', hidden_safe),
                       ('hidden-all', hidden_all)):
        if row and not row.get('skipped'):
            contexts[label] = (row.get('evidence') or {}).get('probe')
    comparison = {label: caps_summary(probe)
                  for label, probe in contexts.items()}
    result['comparison'] = comparison
    usable = {label: [row['device_type'] for row in rows if row['usable']]
              for label, rows in comparison.items()}
    result['usable_device_types'] = usable
    check(bool(comparison['default'])
          and any(row['usable'] for row in comparison['default']),
          'comparison: the same probe reports a usable HAL on the Default '
          'desktop', comparison['default'])

    result['conclusion'] = {
        'default_usable': usable.get('default', []),
        'hidden_safe_usable': usable.get('hidden-safe', []),
        'hidden_all_usable': (usable.get('hidden-all', [])
                              if 'hidden-all' in usable else None),
        'ref_or_sw_anywhere': sorted({
            row['device_type'] for rows in comparison.values() for row in rows
            if row['device_type'] in ('REF', 'SW') and row['usable']}),
    }
    failed = [row for row in CHECKS if not row['passed']]
    result['checks'] = CHECKS
    result['passed'] = len(CHECKS) - len(failed)
    result['failed'] = len(failed)
    result['ok'] = not failed
    result['limitations'] = [
        'The probe never creates a device, window, swapchain or draw call; a '
        'usable caps row is a capability answer, not a rendered frame.',
        'Direct3DCreate8 and the caps queries run inside the system d3d8.dll; '
        'any internal helper window it may create is outside this probe.',
        'SW caps are queried without RegisterSoftwareDevice, so SW can only '
        'report the unregistered state; no third-party rasterizer is used.',
        'hidden-all only adds DESKTOP_ALL_ACCESS (including the switch right) '
        'to one new desktop; SwitchDesktop is never called and desktop.py is '
        'unchanged.',
        'No Client, server, UI helper, lab fixture or gameplay input was used.',
    ]
    (out_dir / 'result.json').write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    if args.json_out:
        args.json_out.parent.mkdir(parents=True, exist_ok=True)
        args.json_out.write_text(json.dumps(result, ensure_ascii=False, indent=2)
                                 + '\n', encoding='utf-8')
    print('D3D8_CAPS_SUMMARY ' + json.dumps(
        {'ok': result['ok'], 'output': str(out_dir),
         'usable': usable,
         'ref_or_sw_anywhere': result['conclusion']['ref_or_sw_anywhere']},
        ensure_ascii=False, sort_keys=True), flush=True)
    return 0 if result['ok'] else 1


if __name__ == '__main__':
    sys.exit(main())
