"""Bounded QA-only D3D8to9 -> D3D9Ex compatibility probe driver.

This driver never creates a window or a D3D device itself.  It builds the
QA-patched translator (isolated source copy, patch output only), builds the
separate-TU D3D8 probe, then runs exactly one bridge child on a fresh random
QQT.PeerLab.20261114.* desktop through the Root-reviewed desktop.py wrapper
(private kill-on-close Job, lpDesktop, absolute deadline).

It is exploration only: no game Client, server, helper, ownlab or formal
deployment.  Runtime evidence stays under the task audit directory; the probe
source and this driver are the only git-tracked QA artifacts.

Usage:
  python run_qa_probe.py [--out-dir PATH] [--source PATH]
"""
from __future__ import annotations

import argparse
import ctypes
from ctypes import wintypes
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import threading
import time

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
TASK_ROOT = REPO.parent
ROOT_SRC = Path('E:/QQ堂/工作区/辅机持续优化-20261114/src')
DESKTOP_DIR = ROOT_SRC / 'scripts' / 'peer-nopath-live'
UPSTREAM = TASK_ROOT / 'third-party' / 'd3d8to9'
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/'
                'i686-w64-mingw32-clang++.exe')
FROZEN_D3D8 = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/include/d3d8.h')
PATCH = HERE / 'patches' / 'd3d8to9-9ex-qa.patch'
CREATE_NO_WINDOW = 0x08000000
OWN_PREFIX = 'QQT.PeerLab.20261114.'
CHILD_TIMEOUT = 25.0
RUN_DEADLINE_SECONDS = 45.0
WATCH_SECONDS = 2.0

user32 = ctypes.WinDLL('user32', use_last_error=True)
kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
user32.GetForegroundWindow.restype = wintypes.HWND
user32.EnumWindows.argtypes = [ctypes.WINFUNCTYPE(
    wintypes.BOOL, wintypes.HWND, wintypes.LPARAM), wintypes.LPARAM]
user32.GetWindowThreadProcessId.argtypes = [wintypes.HWND,
                                            ctypes.POINTER(wintypes.DWORD)]

sys.path.insert(0, str(DESKTOP_DIR))
import desktop  # noqa: E402

BRIDGE = r'''import json, os, subprocess, sys
src, exe, result_path, expected, evidence_path = sys.argv[1:6]
sys.path.insert(0, src)
import desktop

payload = {'schema': 'qqt-peer-private-renderer-bridge-v1', 'pid': os.getpid(),
           'expected_name': expected, 'required_owned': False,
           'identity_before': None, 'identity_after': None,
           'probe_exit_code': None, 'probe_stdout': '', 'probe_stderr': '',
           'probe_error': None}
payload['identity_before'] = desktop.desktop_identity(expected_name=expected)
try:
    desktop.require_owned_desktop(expected_name=expected)
    payload['required_owned'] = True
except desktop.DesktopRefusal as error:
    payload['refusal'] = str(error)
    print('RENDERER_PROBE_BRIDGE ' + json.dumps(payload, sort_keys=True))
    sys.exit(3)

try:
    proc = subprocess.run([exe, result_path, expected], capture_output=True,
                          creationflags=0x08000000, timeout=25)
    payload['probe_exit_code'] = proc.returncode
    payload['probe_stdout'] = proc.stdout.decode('utf-8', 'replace').strip()[:32768]
    payload['probe_stderr'] = proc.stderr.decode('utf-8', 'replace').strip()[:8192]
except Exception as error:
    payload['probe_error'] = '%s: %s' % (type(error).__name__, error)
payload['identity_after'] = desktop.desktop_identity(expected_name=expected)
payload['result_exists'] = os.path.isfile(result_path)
with open(evidence_path, 'w', encoding='utf-8') as stream:
    json.dump(payload, stream, ensure_ascii=False, sort_keys=True)
print('RENDERER_PROBE_BRIDGE ' + json.dumps(
    {'required_owned': payload['required_owned'],
     'probe_exit_code': payload['probe_exit_code'],
     'expected_name': expected,
     'current_desktop': payload['identity_before'].get('current_desktop'),
     'input_desktop': payload['identity_before'].get('input_desktop'),
     'verified': payload['identity_before'].get('verified')}, sort_keys=True))
sys.exit(0 if payload['probe_exit_code'] == 0 and payload['result_exists'] else 4)
'''

CHECKS: list[dict] = []
BANNED_CALLS = (r'\bSwitchDesktop\s*\(', r'\bSetThreadDesktop\s*\(',
                r'\bSetForegroundWindow\s*\(', r'\bSetActiveWindow\s*\(',
                r'\bAttachThreadInput\s*\(', r'\bSendInput\s*\(',
                r'\bkeybd_event\s*\(', r'\bmouse_event\s*\(',
                r'\bRegisterHotKey\s*\(',
                r'\bShowWindow\s*\(\s*[^,]+,\s*SW_SHOW\s*\)',
                r'\bShowWindow\s*\(\s*[^,]+,\s*SW_SHOWNORMAL\s*\)',
                r'\bSetFocus\s*\(', r'\bBlockInput\s*\(')


def check(condition, name, detail=None):
    row = {'check': name, 'passed': bool(condition)}
    if detail is not None:
        row['detail'] = detail
    CHECKS.append(row)
    print(('PASS ' if condition else 'FAIL ') + name
          + ('' if detail is None else ' :: ' + json.dumps(detail, ensure_ascii=False,
                                                            sort_keys=True)), flush=True)
    return bool(condition)


def hv(value):
    return int(getattr(value, 'value', value) or 0)


def sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest()


def git(path: Path, *args: str) -> str:
    proc = subprocess.run(['git', '-C', str(path)] + list(args), capture_output=True,
                          text=True, timeout=60)
    return proc.stdout.strip() if proc.returncode == 0 else ''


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


def source_evidence(probe_src: Path) -> dict:
    source = probe_src.read_text(encoding='utf-8')
    code = '\n'.join(line.split('//')[0] for line in source.splitlines())
    hits = {pattern: bool(re.search(pattern, code)) for pattern in BANNED_CALLS}
    check(not any(hits.values()),
          'static: probe has no desktop/focus/input/hotkey/plain-SW_SHOW call',
          {key: value for key, value in hits.items() if value} or 'none')
    check('GetThreadDesktop' in code and 'OpenInputDesktop' in code
          and '"QQT.PeerLab.20261114."' in code,
          'static: probe gates on its own QQT.PeerLab.20261114.* desktop')
    check('WS_EX_NOACTIVATE' in code and 'WS_EX_TOOLWINDOW' in code
          and 'SW_SHOW' not in code,
          'static: window uses NOACTIVATE|TOOLWINDOW and never shows itself')
    check('#include <d3d9.h>' not in code and '#include <d3d8.h>' in code,
          'static: probe translation unit includes the frozen D3D8 header only')
    check('LoadLibraryW(dll_path.c_str())' in code and 'd3d8.dll' in code,
          'static: probe loads its QA d3d8.dll by absolute sibling path')
    check('D3DPOOL_MANAGED' in code and 'DrawPrimitiveUP' in code
          and 'CopyRects' in code and 'Present' in code and 'Reset' in code,
          'static: probe attempts MANAGED resources, fixed-function draw, '
          'CopyRects, Present and Reset')
    return {'probe_sha256': hashlib.sha256(source.encode('utf-8')).hexdigest(),
            'banned_call_hits': hits,
            'frozen_d3d8_header': {'path': str(FROZEN_D3D8),
                                   'sha256': sha256(FROZEN_D3D8) if FROZEN_D3D8.is_file() else None}}


def translator_evidence(source_dir: Path) -> dict:
    cpp = (source_dir / 'd3d8to9.cpp').read_text(encoding='utf-8')
    base = (source_dir / 'd3d8to9_base.cpp').read_text(encoding='utf-8')
    files = {}
    for path in sorted(source_dir.glob('*')):
        if path.is_file():
            files[path.name] = sha256(path)
    check('Direct3DCreate9Ex' in cpp and 'Direct3DCreate9(' not in cpp,
          'static: translator factory uses Direct3DCreate9Ex only',
          'no plain Direct3DCreate9')
    check('CreateDeviceEx' in base and 'IDirect3D9Ex' in base,
          'static: translator CreateDevice uses IDirect3D9Ex::CreateDeviceEx')
    check('LoadAbsoluteSystemDll' in cpp and 'GetSystemDirectoryW' in cpp
          and 'd3dx9_43.dll' in cpp,
          'static: translator loads absolute system d3d9.dll and d3dx9_43.dll')
    check('MessageBox' not in cpp and 'ShellExecute' not in cpp,
          'static: no MessageBox/ShellExecute GUI path remains')
    return {'patch_path': str(PATCH),
            'patch_sha256': sha256(PATCH) if PATCH.is_file() else None,
            'upstream_head': git(UPSTREAM, 'rev-parse', 'HEAD'),
            'upstream_date': git(UPSTREAM, 'log', '-1', '--format=%ad', '--date=iso'),
            'upstream_subject': git(UPSTREAM, 'log', '-1', '--format=%s'),
            'license_sha256': sha256(UPSTREAM / 'LICENSE.md'),
            'qa_source_files': files,
            'factory_uses_9ex': 'Direct3DCreate9Ex' in cpp,
            'plain_create9_absent': 'Direct3DCreate9(' not in cpp,
            'create_device_ex': 'CreateDeviceEx' in base}


def build(out_dir: Path, source_dir: Path, probe_src: Path) -> dict:
    dll = out_dir / 'd3d8.dll'
    command = [str(COMPILER), '-std=c++17', '-O2', '-DD3D8TO9NOLOG',
               '-Wall', '-Wextra', '-Wno-delete-non-virtual-dtor',
               '-Wno-unknown-pragmas', '-Wno-unused-parameter',
               '-static', '-I', str((source_dir).resolve()), '-shared']
    command += [str(path.resolve()) for path in sorted(source_dir.glob('*.cpp'))]
    command += ['-o', str(dll.resolve()), '-Wl,--enable-stdcall-fixup',
                '-Wl,--kill-at', str((source_dir.parent / 'res' / 'd3d8.def').resolve()),
                '-ld3d9', '-luser32', '-lgdi32']
    proc = subprocess.run(command, capture_output=True, text=True, timeout=300)
    version = subprocess.run([str(COMPILER), '--version'], capture_output=True,
                             text=True, timeout=60).stdout.splitlines()
    dll_row = {'command': subprocess.list2cmdline(command), 'returncode': proc.returncode,
               'stderr': proc.stderr.strip(), 'dll': str(dll),
               'dll_bytes': dll.stat().st_size if dll.is_file() else 0,
               'dll_sha256': sha256(dll) if dll.is_file() else None,
               'compiler_first_line': version[0] if version else None}
    check(proc.returncode == 0 and dll.is_file(),
          'build: QA-patched d3d8.dll compiles with the existing x86 clang++', dll_row)

    objdump = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/llvm-objdump.exe')
    imports = {}
    if objdump.is_file() and dll.is_file():
        probe = subprocess.run([str(objdump), '-p', str(dll)], capture_output=True,
                               text=True, timeout=60)
        imports['dll'] = sorted(set(re.findall(r'DLL Name: (\S+)', probe.stdout)))
    forbidden = {'libc++.dll', 'libunwind.dll', 'libstdc++-6.dll',
                 'libgcc_s_dw2-1.dll', 'libgcc_s_seh-1.dll'}
    bad = sorted({name for name in imports.get('dll', []) if name.lower() in forbidden})
    dll_row['imports'] = imports.get('dll', [])
    dll_row['forbidden_runtime_imports'] = bad
    check(not bad, 'build: QA d3d8.dll has no libc++/libunwind/MinGW runtime import',
          {'imports': imports.get('dll', []), 'forbidden': bad})

    exe = out_dir / 'd3d8_translator_probe.exe'
    command = [str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
               '-static', '-municode', str(probe_src.resolve()),
               '-o', str(exe.resolve()), '-luser32', '-lgdi32']
    proc = subprocess.run(command, capture_output=True, text=True, timeout=300)
    exe_row = {'command': subprocess.list2cmdline(command), 'returncode': proc.returncode,
               'stderr': proc.stderr.strip(), 'exe': str(exe),
               'exe_bytes': exe.stat().st_size if exe.is_file() else 0,
               'exe_sha256': sha256(exe) if exe.is_file() else None}
    check(proc.returncode == 0 and exe.is_file(),
          'build: separate-TU frozen-D3D8-header probe compiles', exe_row)
    return {'dll': dll_row, 'exe': exe_row}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--out-dir', type=Path)
    parser.add_argument('--source', type=Path,
                        help='prepared QA source root (default: copy upstream into out-dir/build-src and apply the patch)')
    args = parser.parse_args()
    stamp = time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())
    out_dir = (args.out_dir or (TASK_ROOT / 'audit'
                                / ('renderer-explore-%s-%d' % (stamp, os.getpid()))))
    out_dir = out_dir.resolve()
    audit_root = (TASK_ROOT / 'audit').resolve()
    try:
        relative = out_dir.relative_to(audit_root)
    except ValueError:
        parser.error('--out-dir must be a new directory below this task audit')
    if not relative.parts or out_dir.exists():
        parser.error('--out-dir must be new; previous evidence is retained')
    out_dir.mkdir(parents=True, exist_ok=False)
    if args.source is not None:
        source_root = args.source.resolve()
        prepared = {'mode': 'provided', 'root': str(source_root), 'applied': None}
    else:
        source_root = (out_dir / 'build-src').resolve()
        prepared = {'mode': 'copy-upstream-and-apply-patch',
                    'root': str(source_root), 'applied': False}
        source_root.mkdir(parents=True, exist_ok=False)
        for name in ('source', 'res'):
            shutil.copytree(UPSTREAM / name, source_root / name)
        shutil.copy2(UPSTREAM / 'LICENSE.md', source_root / 'LICENSE.md')
        applied = subprocess.run(['git', 'apply', '-p1', str(PATCH.resolve())],
                                 cwd=str(source_root), capture_output=True, text=True,
                                 timeout=60)
        prepared['git_apply_returncode'] = applied.returncode
        prepared['git_apply_stderr'] = applied.stderr.strip()
        prepared['applied'] = applied.returncode == 0
        check(prepared['applied'],
              'source: pristine upstream copy accepts the QA patch (git apply -p1)',
              {key: prepared[key] for key in ('root', 'git_apply_returncode',
                                               'git_apply_stderr')})
    result = {'schema': 'qqt-peer-private-renderer-result-v1',
              'created_utc': desktop._guard.utc_now(), 'output': str(out_dir),
              'python': sys.version, 'probe_source': str(HERE / 'd3d8_translator_probe.cpp'),
              'qa_source': str(source_root), 'source_prepared': prepared,
              'bounds': {'child_timeout_seconds': CHILD_TIMEOUT,
                         'run_deadline_seconds': RUN_DEADLINE_SECONDS,
                         'default_watch_seconds': WATCH_SECONDS},
              'scope': 'exploration only; no game, no product change, no deployment'}
    print('QA renderer explore: hidden owned desktop, separate D3D8 TU, no game',
          flush=True)
    result['source'] = source_evidence(HERE / 'd3d8_translator_probe.cpp')
    result['translator'] = translator_evidence(source_root / 'source')

    result['build'] = build(out_dir, source_root / 'source',
                            HERE / 'd3d8_translator_probe.cpp')
    check((out_dir / 'd3d8.dll').is_file() and
          (out_dir / 'd3d8_translator_probe.exe').is_file(),
          'build: QA d3d8.dll and probe exe are siblings in the audit output')

    bridge = out_dir / 'bridge_child.py'
    bridge.write_text(BRIDGE, encoding='utf-8')
    probe_result = out_dir / 'probe-result.json'
    bridge_result = out_dir / 'bridge-result.json'

    before = snapshot()
    stop = threading.Event()
    rows: list = []
    watcher = threading.Thread(target=default_pid_scan, args=(stop, rows), daemon=True)
    session = desktop.create_hidden_desktop()
    child = None
    run_error = None
    watcher.start()
    try:
        deadline = (desktop.datetime.now(desktop.timezone.utc)
                    + desktop.timedelta(seconds=RUN_DEADLINE_SECONDS))
        child = desktop.run_on_desktop(
            session, [str(bridge), str(DESKTOP_DIR),
                      str((out_dir / 'd3d8_translator_probe.exe').resolve()),
                      str(probe_result.resolve()), session.name,
                      str(bridge_result.resolve())],
            deadline, python=sys.executable, relay=True)
    except Exception as error:
        run_error = '%s: %s' % (type(error).__name__, error)
    finally:
        stop.set()
        watcher.join(timeout=5)
        session.close()
    after = snapshot()

    payload = None
    if probe_result.is_file():
        payload = json.loads(probe_result.read_text(encoding='utf-8'))
    bridge_payload = None
    if bridge_result.is_file():
        bridge_payload = json.loads(bridge_result.read_text(encoding='utf-8'))
    samples = [row for row in rows if isinstance(row, list)]
    watched_pids = {pid for sample in samples for _, pid in sample}
    sample_count = sum(len(sample) for sample in samples)
    probe_pid = (payload or {}).get('pid')
    child_pid = (child or {}).get('pid')
    default_leak = [pid for pid in (probe_pid, child_pid)
                    if pid is not None and pid in watched_pids]
    desktop_before = (payload or {}).get('desktop_before') or {}
    desktop_after = (payload or {}).get('desktop_after') or {}
    startup = (payload or {}).get('startup') or {}
    loaded = (payload or {}).get('loaded_module') or {}
    translator_before = (payload or {}).get('translator_before') or {}
    translator_after = (payload or {}).get('translator_after') or {}
    window = (payload or {}).get('window') or {}
    ex_style = int(str(window.get('ex_style') or '0'), 16) if window.get('ex_style') else 0

    checks = {
        'child_ok': bool(child and child.get('ok')),
        'bridge_required_owned': bool(bridge_payload and bridge_payload.get('required_owned')),
        'desktop_object_closed': session.closed is True,
        'desktop_object_gone': not desktop._desktop_exists(session.name),
        'job_closed': bool(child and child.get('job', {}).get('closed')),
        'job_zero_before_close': bool(child and child.get('job', {})
                                      .get('zero_confirmed_before_close')),
        'probe_exit_zero': (payload or {}).get('completed') is True,
        'probe_own_desktop': desktop_before.get('thread_desktop') == session.name,
        'probe_input_distinct': desktop_before.get('input_distinct') is True,
        'probe_owned_prefix': desktop_before.get('owned_prefix_ok') is True,
        'lp_desktop_set': (startup.get('lp_desktop') or '') == (
            'WinSta0\\' + session.name),
        'in_job_object': startup.get('in_job_object') is True,
        'qa_dll_loaded_absolute': loaded.get('expected_qa_path') is True,
        'window_created': window.get('created') is True,
        'window_noactivate_toolwindow':
            (ex_style & 0x08000000) != 0 and (ex_style & 0x00000080) != 0,
        'window_not_visible_at_create': window.get('visible_after_create') is False,
        'window_never_sw_show': window.get('show_window_called') is False,
        'probe_window_not_on_default': not default_leak,
        'parent_foreground_unchanged': before['foreground'] == after['foreground'],
        'parent_input_unchanged': before['input_desktop'] == after['input_desktop'],
        'parent_desktop_unchanged': before['current_desktop'] == after['current_desktop'],
        'desktop_after_unchanged': desktop_after.get('thread_desktop') == session.name,
        'cleanup_window': (payload or {}).get('cleanup', {}).get('destroy_window') is True,
        'cleanup_class': (payload or {}).get('cleanup', {}).get('unregister_class') is True,
        'cleanup_library': (payload or {}).get('cleanup', {}).get('free_library') is True,
    }
    result.update({
        'desktop': session.as_dict(), 'child': child, 'bridge': bridge_payload,
        'probe': payload, 'run_error': run_error, 'checks': checks,
        'snapshot_before': before, 'snapshot_after': after,
        'default_watch': {'samples': len(samples),
                          'enum_windows_windows': sample_count,
                          'watched_pids': sorted(watched_pids)[:64],
                          'probe_pid': probe_pid, 'child_pid': child_pid,
                          'probe_pid_seen_on_default': default_leak},
        'experiment': {
            'factory': (payload or {}).get('factory'),
            'caps': (payload or {}).get('caps'),
            'device': (payload or {}).get('device'),
            'clear': (payload or {}).get('clear'),
            'copyrects_zero': (payload or {}).get('copyrects_zero'),
            'copyrects_one': (payload or {}).get('copyrects_one'),
            'managed_texture': (payload or {}).get('managed_texture'),
            'managed_vertex_buffer': (payload or {}).get('managed_vertex_buffer'),
            'managed_index_buffer': (payload or {}).get('managed_index_buffer'),
            'fixed_function_draw': (payload or {}).get('fixed_function_draw'),
            'present': (payload or {}).get('present'),
            'reset': (payload or {}).get('reset'),
            'test_cooperative_level': (payload or {}).get('test_cooperative_level'),
            'translator_before': translator_before,
            'translator_after': translator_after,
        },
    })
    safety_ok = all(checks.values())
    check(safety_ok, 'hidden experiment: safety, containment and cleanup',
          {key: value for key, value in checks.items() if not value} or 'all true')

    factory = (payload or {}).get('factory') or {}
    factory_name = factory.get('name')
    factory_hr = factory.get('hr')
    if factory_name == 'S_OK' and translator_after.get('used_create_device_ex'):
        check(translator_after.get('d3d9_system') is True
              and translator_after.get('d3dx9_system') is True,
              'runtime: translator loaded absolute system d3d9.dll and d3dx9_43.dll',
              {'d3d9': translator_after.get('d3d9_path'),
               'd3dx9': translator_after.get('d3dx9_path')})
        check(translator_after.get('used_create_device_ex') is True
              and (payload or {}).get('device', {}).get('created') is True,
              'runtime: D3D8 CreateDevice reached CreateDeviceEx and created a device',
              {'translator_after': translator_after,
               'device': (payload or {}).get('device')})
        readback = (payload or {}).get('copyrects_one') or {}
        check(readback.get('all_match') is True,
              'runtime: Clear color survives D3D8 CopyRects and system-mem LockRect',
              {'copy': readback.get('copy_name'), 'samples': readback.get('samples')})
        draw = (payload or {}).get('fixed_function_draw') or {}
        check(draw.get('all_match') is True,
              'runtime: fixed-function DrawPrimitiveUP color is read back',
              {'draw': draw.get('draw_name'), 'copy': draw.get('copy_hr'),
               'samples': draw.get('samples')})
        for key, label in (('managed_texture', 'MANAGED texture'),
                           ('managed_vertex_buffer', 'MANAGED vertex buffer'),
                           ('managed_index_buffer', 'MANAGED index buffer')):
            row = (payload or {}).get(key) or {}
            check(row.get('create_hr') is not None,
                  'runtime: %s creation HRESULT recorded (no interface widening)' % label,
                  {'hr': row.get('create_hr'), 'name': row.get('create_name'),
                   'created': row.get('created')})
        reset = (payload or {}).get('reset') or {}
        check(reset.get('hr') is not None,
              'runtime: Reset HRESULT recorded', {'hr': reset.get('hr'),
                                                  'name': reset.get('name')})
        present = (payload or {}).get('present') or {}
        check(present.get('hr') is not None,
              'runtime: Present HRESULT recorded', {'hr': present.get('hr'),
                                                    'name': present.get('name')})
    else:
        check(False, 'runtime: patched factory did not reach the 9Ex device path',
              {'factory': factory, 'translator': translator_before})
    failed = [row for row in CHECKS if not row['passed']]
    result['checks_list'] = CHECKS
    result['passed'] = len(CHECKS) - len(failed)
    result['failed'] = len(failed)
    result['ok'] = not failed
    result['result_valid'] = safety_ok
    result['limitations'] = [
        'Exploration only: one HAL windowed device on a private desktop; not a '
        'game, not gameplay acceptance and not a visible frame on the user display.',
        'd3d8to9 changes VSync/performance semantics (upstream README); a pass '
        'here is not evidence that formal-client frame time or rendering parity '
        'is valid.',
        'MANAGED resources are not emulated: failures are recorded as-is and '
        'the D3D8 interface was not widened.',
        'No game Client, server, helper, ownlab, catalog or admission change was '
        'made; Root decides any later pairing/gameplay test.',
        'The Default EnumWindows watch stores hwnd/pid pairs only and does not '
        'read other applications window text or content.',
    ]
    (out_dir / 'result.json').write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    (out_dir / 'SUMMARY.json').write_text(
        json.dumps({'ok': result['ok'], 'passed': result['passed'],
                    'failed': result['failed'], 'output': str(out_dir),
                    'experiment': result['experiment']},
                   ensure_ascii=False, indent=2, sort_keys=True) + '\n',
        encoding='utf-8')
    print('QA_RENDERER_SUMMARY ' + json.dumps(
        {'ok': result['ok'], 'passed': result['passed'], 'failed': result['failed'],
         'output': str(out_dir),
         'factory': factory_name, 'factory_hr': factory_hr,
         'device': ((payload or {}).get('device') or {}).get('name'),
         'copyrects_one': ((payload or {}).get('copyrects_one') or {}).get('all_match'),
         'draw': ((payload or {}).get('fixed_function_draw') or {}).get('all_match'),
         'managed_texture': ((payload or {}).get('managed_texture') or {}).get('create_name'),
         'present': ((payload or {}).get('present') or {}).get('name'),
         'reset': ((payload or {}).get('reset') or {}).get('name'),
         'probe_pid_on_default': default_leak},
        ensure_ascii=False, sort_keys=True), flush=True)
    return 0 if result['ok'] else 1


if __name__ == '__main__':
    sys.exit(main())
