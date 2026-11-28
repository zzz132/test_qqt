"""Phase-2 QA runner: D3D8to9 MANAGED adaptation on a private desktop.

Fresh output only: the required --out-dir must be a new directory directly
under this task's audit/ and must match audit/renderer-explore-*.  This runner
never recursively deletes anything, never overwrites an existing source tree,
and keeps the phase-1 runner/patch untouched.

It copies the pristine upstream clone to <out>/build-src, applies only
patches/d3d8to9-9ex-qa-phase2.patch in that isolated copy, builds the x86 QA
DLL + probes, runs one hidden-desktop probe through Root's desktop.py wrapper,
then runs a no-window Default-desktop factory-refusal test.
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
import threading
import time

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
TASK_ROOT = REPO.parent
AUDIT_ROOT = TASK_ROOT / 'audit'
ROOT_SRC = TASK_ROOT / 'src'
DESKTOP_DIR = ROOT_SRC / 'scripts' / 'peer-nopath-live'
UPSTREAM = TASK_ROOT / 'third-party' / 'd3d8to9'
PATCH = HERE / 'patches' / 'd3d8to9-9ex-qa-phase2.patch'
PROBE_SRC = HERE / 'd3d8_translator_probe_phase2.cpp'
DEFAULT_SRC = HERE / 'default_factory_refusal.cpp'
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/'
                'i686-w64-mingw32-clang++.exe')
FROZEN_D3D8 = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/include/d3d8.h')
OBJDUMP = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/llvm-objdump.exe')
CREATE_NO_WINDOW = 0x08000000
WATCH_SECONDS = 2.0
CHILD_TIMEOUT = 35.0
RUN_DEADLINE_SECONDS = 55.0

sys.path.insert(0, str(DESKTOP_DIR))
import desktop  # noqa: E402

user32 = ctypes.WinDLL('user32', use_last_error=True)
user32.GetForegroundWindow.restype = wintypes.HWND
user32.EnumWindows.argtypes = [ctypes.WINFUNCTYPE(
    wintypes.BOOL, wintypes.HWND, wintypes.LPARAM), wintypes.LPARAM]
user32.GetWindowThreadProcessId.argtypes = [wintypes.HWND,
                                            ctypes.POINTER(wintypes.DWORD)]

BRIDGE = r'''import json, os, subprocess, sys
src, exe, result_path, expected, evidence_path = sys.argv[1:6]
sys.path.insert(0, src)
import desktop

payload = {'schema': 'qqt-peer-private-renderer-phase2-bridge-v1',
           'pid': os.getpid(), 'expected_name': expected,
           'required_owned': False, 'identity_before': None,
           'identity_after': None, 'probe_exit_code': None,
           'probe_stdout': '', 'probe_stderr': '', 'result_exists': False}
payload['identity_before'] = desktop.desktop_identity(expected_name=expected)
try:
    desktop.require_owned_desktop(expected_name=expected)
    payload['required_owned'] = True
except desktop.DesktopRefusal as error:
    payload['refusal'] = str(error)
    print('PHASE2_BRIDGE ' + json.dumps(payload, sort_keys=True))
    sys.exit(3)
try:
    proc = subprocess.run([exe, result_path, expected], capture_output=True,
                          creationflags=0x08000000, timeout=35)
    payload['probe_exit_code'] = proc.returncode
    payload['probe_stdout'] = proc.stdout.decode('utf-8', 'replace').strip()[:65536]
    payload['probe_stderr'] = proc.stderr.decode('utf-8', 'replace').strip()[:8192]
except Exception as error:
    payload['probe_error'] = '%s: %s' % (type(error).__name__, error)
payload['identity_after'] = desktop.desktop_identity(expected_name=expected)
payload['result_exists'] = os.path.isfile(result_path)
with open(evidence_path, 'w', encoding='utf-8') as stream:
    json.dump(payload, stream, ensure_ascii=False, sort_keys=True)
print('PHASE2_BRIDGE ' + json.dumps(
    {'required_owned': payload['required_owned'],
     'probe_exit_code': payload['probe_exit_code'],
     'expected_name': expected,
     'current_desktop': payload['identity_before'].get('current_desktop'),
     'input_desktop': payload['identity_before'].get('input_desktop'),
     'verified': payload['identity_before'].get('verified')}, sort_keys=True))
sys.exit(0 if payload['probe_exit_code'] == 0 and payload['result_exists'] else 4)
'''

CHECKS: list[dict] = []
BANNED = (r'\bSwitchDesktop\s*\(', r'\bSetThreadDesktop\s*\(',
          r'\bSetForegroundWindow\s*\(', r'\bSetActiveWindow\s*\(',
          r'\bAttachThreadInput\s*\(', r'\bSendInput\s*\(',
          r'\bkeybd_event\s*\(', r'\bmouse_event\s*\(',
          r'\bRegisterHotKey\s*\(', r'\bShowWindow\s*\(', r'\bSetFocus\s*\(',
          r'\bBlockInput\s*\(')
FORBIDDEN_IMPORTS = {'libc++.dll', 'libunwind.dll', 'libstdc++-6.dll',
                     'libgcc_s_dw2-1.dll', 'libgcc_s_seh-1.dll'}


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
    callback_type = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND,
                                       wintypes.LPARAM)
    end = time.monotonic() + WATCH_SECONDS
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
        time.sleep(0.05)


def fresh_out_dir(path: Path) -> Path:
    resolved = path.resolve()
    if resolved.parent != AUDIT_ROOT.resolve():
        raise SystemExit('refused: --out-dir must be directly under %s' % AUDIT_ROOT)
    if not resolved.name.startswith('renderer-explore-'):
        raise SystemExit('refused: --out-dir must be named renderer-explore-*')
    if resolved.exists():
        raise SystemExit('refused: --out-dir already exists; use a fresh directory')
    return resolved


def source_evidence(build_src: Path) -> dict:
    probe = PROBE_SRC.read_text(encoding='utf-8')
    code = '\n'.join(line.split('//')[0] for line in probe.splitlines())
    hits = {pattern: bool(re.search(pattern, code)) for pattern in BANNED}
    check(not any(hits.values()),
          'static: phase2 probe has no desktop/focus/input/ShowWindow call',
          {key: value for key, value in hits.items() if value} or 'none')
    cpp = (build_src / 'source' / 'd3d8to9.cpp').read_text(encoding='utf-8')
    base = (build_src / 'source' / 'd3d8to9_base.cpp').read_text(encoding='utf-8')
    device = (build_src / 'source' / 'd3d8to9_device.cpp').read_text(encoding='utf-8')
    gate_calls_factory = 'QQTIsOwnDesktop()' in cpp
    gate_calls_device = 'QQTIsOwnDesktop()' in base
    check(gate_calls_factory and gate_calls_device,
          'static: translator gates Direct3DCreate8 and CreateDevice on its own desktop')
    check('FreeLibrary(module)' in cpp and 'path[0] = L' in cpp,
          'static: system DLL path validation closes and refuses on mismatch')
    check('D3DPOOL_MANAGED' in device and 'D3DUSAGE_DYNAMIC' in device
          and 'D3DCREATE_NOWINDOWCHANGES' in base,
          'static: MANAGED mapping + QA NOWINDOWCHANGES are present')
    check('ResetEx' in device, 'static: device Reset uses IDirect3DDevice9Ex::ResetEx')
    return {'probe_sha256': sha256(PROBE_SRC),
            'default_refusal_sha256': sha256(DEFAULT_SRC),
            'frozen_d3d8_header': {'path': str(FROZEN_D3D8),
                                   'sha256': sha256(FROZEN_D3D8) if FROZEN_D3D8.is_file() else None},
            'patch_path': str(PATCH), 'patch_sha256': sha256(PATCH),
            'upstream_head': git(UPSTREAM, 'rev-parse', 'HEAD'),
            'upstream_date': git(UPSTREAM, 'log', '-1', '--format=%ad', '--date=iso'),
            'license_sha256': sha256(UPSTREAM / 'LICENSE.md'),
            'banned_call_hits': hits,
            'gate_in_factory': gate_calls_factory,
            'gate_in_create_device': gate_calls_device}


def build(out_dir: Path, build_src: Path) -> dict:
    source = build_src / 'source'
    dll = out_dir / 'd3d8.dll'
    command = [str(COMPILER), '-std=c++17', '-O2', '-DD3D8TO9NOLOG',
               '-Wall', '-Wextra', '-Wno-delete-non-virtual-dtor',
               '-Wno-unknown-pragmas', '-Wno-unused-parameter', '-static',
               '-I', str(source), '-shared']
    command += [str(path) for path in sorted(source.glob('*.cpp'))]
    command += ['-o', str(dll), '-Wl,--enable-stdcall-fixup', '-Wl,--kill-at',
                str(build_src / 'res' / 'd3d8.def'), '-ld3d9', '-luser32', '-lgdi32']
    proc = subprocess.run(command, capture_output=True, text=True, timeout=300)
    dll_row = {'command': subprocess.list2cmdline(command), 'returncode': proc.returncode,
               'stderr': proc.stderr.strip(), 'dll': str(dll),
               'dll_bytes': dll.stat().st_size if dll.is_file() else 0,
               'dll_sha256': sha256(dll) if dll.is_file() else None}
    check(proc.returncode == 0 and dll.is_file(),
          'build: phase2 QA d3d8.dll compiles with the frozen x86 clang++', dll_row)
    imports = []
    if OBJDUMP.is_file() and dll.is_file():
        obj = subprocess.run([str(OBJDUMP), '-p', str(dll)], capture_output=True,
                             text=True, timeout=60)
        imports = sorted(set(re.findall(r'DLL Name: (\S+)', obj.stdout)))
    bad = sorted({name for name in imports if name.lower() in FORBIDDEN_IMPORTS})
    dll_row['imports'] = imports
    dll_row['forbidden_runtime_imports'] = bad
    check(not bad, 'build: QA DLL has no libc++/libunwind/MinGW dynamic runtime',
          {'imports': imports, 'forbidden': bad})

    probe = out_dir / 'd3d8_translator_probe_phase2.exe'
    proc = subprocess.run([str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra',
                           '-Werror', '-static', '-municode', str(PROBE_SRC),
                           '-o', str(probe), '-luser32', '-lgdi32'],
                          capture_output=True, text=True, timeout=300)
    probe_row = {'returncode': proc.returncode, 'stderr': proc.stderr.strip(),
                 'exe': str(probe), 'sha256': sha256(probe) if probe.is_file() else None}
    check(proc.returncode == 0 and probe.is_file(),
          'build: phase2 probe compiles', probe_row)

    refusal = out_dir / 'default_factory_refusal.exe'
    proc = subprocess.run([str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra',
                           '-Werror', '-static', '-municode', str(DEFAULT_SRC),
                           '-o', str(refusal), '-luser32'],
                          capture_output=True, text=True, timeout=300)
    refusal_row = {'returncode': proc.returncode, 'stderr': proc.stderr.strip(),
                   'exe': str(refusal), 'sha256': sha256(refusal) if refusal.is_file() else None}
    check(proc.returncode == 0 and refusal.is_file(),
          'build: no-window Default factory-refusal probe compiles', refusal_row)
    return {'dll': dll_row, 'probe': probe_row, 'refusal': refusal_row}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--out-dir', type=Path, required=True)
    args = parser.parse_args()
    out_dir = fresh_out_dir(args.out_dir)
    out_dir.mkdir(parents=True, exist_ok=False)
    result = {'schema': 'qqt-peer-private-renderer-phase2-result-v1',
              'created_utc': desktop._guard.utc_now(), 'output': str(out_dir),
              'python': sys.version, 'scope': 'QA exploration only; no game/product/deployment'}
    print('phase2 QA: fresh audit output, private desktop only', flush=True)
    build_src = out_dir / 'build-src'
    build_src.mkdir(parents=False, exist_ok=False)
    for name in ('source', 'res'):
        shutil.copytree(UPSTREAM / name, build_src / name)
    shutil.copy2(UPSTREAM / 'LICENSE.md', build_src / 'LICENSE.md')
    applied = subprocess.run(['git', 'apply', '-p1', str(PATCH)], cwd=str(build_src),
                             capture_output=True, text=True, timeout=60)
    check(applied.returncode == 0, 'source: phase2 patch applies to a pristine copy',
          {'returncode': applied.returncode, 'stderr': applied.stderr.strip(),
           'root': str(build_src)})
    result['source'] = source_evidence(build_src)
    result['build'] = build(out_dir, build_src)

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
    watcher.start()
    try:
        deadline = (desktop.datetime.now(desktop.timezone.utc)
                    + desktop.timedelta(seconds=RUN_DEADLINE_SECONDS))
        child = desktop.run_on_desktop(
            session, [str(bridge), str(DESKTOP_DIR),
                      str((out_dir / 'd3d8_translator_probe_phase2.exe').resolve()),
                      str(probe_result.resolve()), session.name,
                      str(bridge_result.resolve())],
            deadline, python=sys.executable, relay=True)
    finally:
        stop.set()
        watcher.join(timeout=5)
        session.close()
    after = snapshot()
    payload = json.loads(probe_result.read_text(encoding='utf-8')) if probe_result.is_file() else None
    bridge_payload = json.loads(bridge_result.read_text(encoding='utf-8')) if bridge_result.is_file() else None
    samples = [row for row in rows if isinstance(row, list)]
    watched = {pid for sample in samples for _, pid in sample}
    probe_pid = (payload or {}).get('pid')
    child_pid = (child or {}).get('pid')
    default_leak = [pid for pid in (probe_pid, child_pid)
                    if pid is not None and pid in watched]

    checks = {
        'child_ok': bool(child and child.get('ok')),
        'bridge_required_owned': bool(bridge_payload and bridge_payload.get('required_owned')),
        'desktop_closed': session.closed is True,
        'desktop_gone': not desktop._desktop_exists(session.name),
        'job_closed': bool(child and child.get('job', {}).get('closed')),
        'job_zero_before_close': bool(child and child.get('job', {})
                                      .get('zero_confirmed_before_close')),
        'probe_completed': bool(payload and payload.get('completed')),
        'probe_own_desktop': (payload or {}).get('desktop_before', {}).get('thread_desktop') == session.name,
        'probe_input_distinct': (payload or {}).get('desktop_before', {}).get('verified') is True,
        'desktop_after_unchanged': (payload or {}).get('desktop_after', {}).get('thread_desktop') == session.name,
        'window_never_shown': (payload or {}).get('window', {}).get('visible_after_create') is False,
        'probe_window_not_on_default': not default_leak,
        'foreground_unchanged': before['foreground'] == after['foreground'],
        'input_unchanged': before['input_desktop'] == after['input_desktop'],
        'parent_desktop_unchanged': before['current_desktop'] == after['current_desktop'],
    }
    result.update({'desktop': session.as_dict(), 'child': child, 'bridge': bridge_payload,
                   'probe': payload, 'snapshot_before': before, 'snapshot_after': after,
                   'checks': checks,
                   'default_watch': {'samples': len(samples),
                                     'probe_pid': probe_pid, 'child_pid': child_pid,
                                     'probe_pid_seen_on_default': default_leak}})
    check(all(checks.values()), 'hidden: containment, gate, cleanup and no Default leak',
          {key: value for key, value in checks.items() if not value} or 'all true')

    tr = (payload or {}).get('translator_after') or {}
    dev = (payload or {}).get('device') or {}
    quad = (payload or {}).get('indexed_textured_quad') or {}
    tex = (payload or {}).get('managed_texture') or {}
    vb = (payload or {}).get('managed_vertex_buffer') or {}
    ib = (payload or {}).get('managed_index_buffer') or {}
    neg = (payload or {}).get('negative_cases') or {}
    reset = (payload or {}).get('reset') or {}
    check(tr.get('desktop_gate_verified') is True and tr.get('used_create_device_ex') is True,
          'translator: gate verified and CreateDeviceEx used', tr)
    check(dev.get('actual_behavior_flags') == '0x00000820',
          'device: actual flags include QA NOWINDOWCHANGES', dev)
    check(tr.get('d3d9_system') is True and tr.get('d3dx9_system') is True,
          'translator: absolute system d3d9/d3dx9 loaded',
          {'d3d9': tr.get('d3d9_path'), 'd3dx9': tr.get('d3dx9_path')})
    check(tex.get('create_name') == 'S_OK' and tex.get('lock_hr') == '0x00000000'
          and tex.get('wrote') is True and tex.get('reported_pool') == 1,
          'MANAGED texture: create + Lock/Unlock + D3D8-visible pool', tex)
    check(vb.get('create_name') == 'S_OK' and vb.get('lock_hr') == '0x00000000'
          and vb.get('wrote') is True and vb.get('reported_pool') == 1,
          'MANAGED vertex buffer: create + Lock/Unlock + D3D8-visible pool', vb)
    check(ib.get('create_name') == 'S_OK' and ib.get('lock_hr') == '0x00000000'
          and ib.get('wrote') is True and ib.get('reported_pool') == 1,
          'MANAGED index buffer: create + Lock/Unlock + D3D8-visible pool', ib)
    check(quad.get('all_match') is True,
          'indexed textured quad: real uploaded texture/VB/IB sampled and read back', quad)
    check(reset.get('hr') == '0x00000000' and reset.get('post_redraw_all_match') is True,
          'ResetEx: same MANAGED resources usable after Reset', reset)
    check(all(value == '0x8876086C' for value in neg.values()),
          'negative: MANAGED+DYNAMIC and invalid pool remain D3DERR_INVALIDCALL', neg)
    check((payload or {}).get('present', {}).get('name') == 'S_PRESENT_OCCLUDED',
          'present: actual occlusion HRESULT preserved', (payload or {}).get('present'))

    # Default direct LoadLibrary + factory refusal (no window, no device).
    default_before = snapshot()
    refusal_result = out_dir / 'default-refusal.json'
    refusal_proc = subprocess.run(
        [str(out_dir / 'default_factory_refusal.exe'), str(out_dir / 'd3d8.dll'),
         str(refusal_result)],
        capture_output=True, text=True, timeout=30, creationflags=CREATE_NO_WINDOW)
    default_after = snapshot()
    refusal = json.loads(refusal_result.read_text(encoding='utf-8')) if refusal_result.is_file() else None
    default_ok = bool(refusal and refusal.get('ok')
                      and refusal.get('desktop_gate_verified') is False
                      and refusal.get('factory_null') is True
                      and refusal.get('factory_hr') == '0x8876086A'
                      and refusal.get('d3d9_loaded') is False
                      and refusal.get('own_windows') == 0
                      and default_before['foreground'] == default_after['foreground']
                      and default_before['current_desktop'] == 'Default'
                      and default_before['input_desktop'] == 'Default'
                      and default_after['current_desktop'] == 'Default'
                      and default_after['input_desktop'] == 'Default')
    check(refusal_proc.returncode == 0 and default_ok,
          'Default: direct LoadLibrary + Direct3DCreate8 refused with null/NOTAVAILABLE, no window/device',
          {'returncode': refusal_proc.returncode, 'refusal': refusal,
           'before': default_before, 'after': default_after})
    result['default_refusal'] = {'returncode': refusal_proc.returncode,
                                 'stderr': refusal_proc.stderr.strip(),
                                 'json': refusal, 'before': default_before,
                                 'after': default_after}

    failed = [row for row in CHECKS if not row['passed']]
    result['checks_list'] = CHECKS
    result['passed'] = len(CHECKS) - len(failed)
    result['failed'] = len(failed)
    result['ok'] = not failed
    result['limitations'] = [
        'Exploration only; no game Client/server/helper/ownlab, catalog or admission change.',
        'MANAGED adaptation is limited to usage-free single-level 2D textures and MANAGED VB/IB; cube/volume/DXT/mipmapped MANAGED textures and render-target usage are not supported and return real failures.',
        'MANAGED resources are backed by DEFAULT+DYNAMIC; D3D8-visible GetLevelDesc/GetDesc report the requested pool/usage, while obtained surfaces remain the actual DEFAULT surface.',
        'ResetEx is used for the QA 9Ex path; this differs from plain D3D9 Reset resource-loss semantics and is not a full D3D8 Reset guarantee.',
        'd3d8to9 changes VSync/performance semantics; these results are not formal-client frame-time evidence.',
        'Present returns the real S_PRESENT_OCCLUDED; it is not mapped to S_OK.',
        'The Default watch stores hwnd/pid pairs only and does not read other application window content.',
    ]
    (out_dir / 'result.json').write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print('PHASE2_SUMMARY ' + json.dumps(
        {'ok': result['ok'], 'passed': result['passed'], 'failed': result['failed'],
         'output': str(out_dir), 'device': dev.get('name'),
         'actual_flags': dev.get('actual_behavior_flags'),
         'managed_texture': tex.get('create_name'), 'managed_vb': vb.get('create_name'),
         'managed_ib': ib.get('create_name'), 'quad': quad.get('all_match'),
         'reset_redraw': reset.get('post_redraw_all_match'),
         'negatives': neg, 'present': (payload or {}).get('present', {}).get('name'),
         'default_refused': default_ok, 'probe_pid_on_default': default_leak},
        ensure_ascii=False, sort_keys=True), flush=True)
    return 0 if result['ok'] else 1


if __name__ == '__main__':
    sys.exit(main())
