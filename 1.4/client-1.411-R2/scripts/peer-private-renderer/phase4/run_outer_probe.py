"""Phase4 bounded outer-pair probe driver.

Builds the two probe executables into a fresh audit directory, then runs
exactly one probe child on a fresh random QQT.PeerLab.20261114.* desktop with
the Root-reviewed desktop.py wrapper (kill-on-close Job, lpDesktop, absolute
deadline), plus one negative Default-desktop refusal child with no window.

No game Client, server, helper, ownlab or install is touched.
"""
from __future__ import annotations

import argparse
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import threading
import time

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[2]
TASK = REPO.parent
ROOT_SRC = Path('E:/QQ堂/工作区/辅机持续优化-20261114/src')
DESKTOP_DIR = ROOT_SRC / 'scripts' / 'peer-nopath-live'
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/i686-w64-mingw32-clang++.exe')
CREATE_NO_WINDOW = 0x08000000
CHILD_TIMEOUT = 40.0
RUN_DEADLINE_SECONDS = 60.0
WATCH_SECONDS = 2.0

user32 = ctypes.WinDLL('user32', use_last_error=True)
user32.GetForegroundWindow.restype = wintypes.HWND
user32.EnumWindows.argtypes = [ctypes.WINFUNCTYPE(
    wintypes.BOOL, wintypes.HWND, wintypes.LPARAM), wintypes.LPARAM]
user32.GetWindowThreadProcessId.argtypes = [wintypes.HWND,
                                            ctypes.POINTER(wintypes.DWORD)]

sys.path.insert(0, str(DESKTOP_DIR))
sys.path.insert(0, str(HERE))
import desktop  # noqa: E402
import outer_probe_evidence as evidence  # noqa: E402

BRIDGE = r'''import json, os, subprocess, sys
src, exe, result_path, expected, evidence_path = sys.argv[1:6]
sys.path.insert(0, src)
import desktop

payload = {'schema': 'qqt-peer-private-renderer-phase4-bridge-v1', 'pid': os.getpid(),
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
    print('EXACT_PROBE_BRIDGE ' + json.dumps(payload, sort_keys=True))
    sys.exit(3)
try:
    proc = subprocess.run([exe, result_path, expected], capture_output=True,
                          creationflags=0x08000000, timeout=40)
    payload['probe_exit_code'] = proc.returncode
    payload['probe_stdout'] = proc.stdout.decode('utf-8', 'replace').strip()[:32768]
    payload['probe_stderr'] = proc.stderr.decode('utf-8', 'replace').strip()[:8192]
except Exception as error:
    payload['probe_error'] = '%s: %s' % (type(error).__name__, error)
payload['identity_after'] = desktop.desktop_identity(expected_name=expected)
payload['result_exists'] = os.path.isfile(result_path)
with open(evidence_path, 'w', encoding='utf-8') as stream:
    json.dump(payload, stream, ensure_ascii=False, sort_keys=True)
print('EXACT_PROBE_BRIDGE ' + json.dumps(
    {'required_owned': payload['required_owned'],
     'probe_exit_code': payload['probe_exit_code'],
     'expected_name': expected,
     'current_desktop': payload['identity_before'].get('current_desktop'),
     'input_desktop': payload['identity_before'].get('input_desktop')}, sort_keys=True))
sys.exit(0 if payload['probe_exit_code'] == 0 and payload['result_exists'] else 4)
'''

CHECKS: list[dict] = []


def check(condition, name, detail=None):
    row = {'check': name, 'passed': bool(condition)}
    if detail is not None:
        row['detail'] = detail
    CHECKS.append(row)
    print(('PASS ' if condition else 'FAIL ') + name + ('' if detail is None else ' :: '
          + json.dumps(detail, ensure_ascii=False, sort_keys=True)), flush=True)
    return bool(condition)


def sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest()


def load_json(path: Path):
    """Tolerant JSON read: a malformed probe file must not abort the driver."""
    if not path.is_file():
        return None, None
    text = path.read_text(encoding='utf-8', errors='replace')
    try:
        return json.loads(text), text
    except Exception as error:
        return {'parse_error': '%s: %s' % (type(error).__name__, error)}, text


def hv(value):
    return int(getattr(value, 'value', value) or 0)


def snapshot():
    identity = desktop.desktop_identity()
    return {'foreground': hv(user32.GetForegroundWindow()),
            'current_desktop': identity.get('current_desktop'),
            'input_desktop': identity.get('input_desktop'),
            'window_station': identity.get('window_station')}


def default_pid_scan(stop, rows):
    callback_type = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)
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
    # The probe compiles against the compiler's own frozen d3d8.h; no source
    # root or prior pair path is hard-coded here.
    rows = {}
    for name, extra in (('d3d8_exact_outer_probe.exe', []),
                        ('d3d8_exact_default_refusal.exe', [])):
        source = HERE / name.replace('.exe', '.cpp')
        argv = [str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
                '-municode', '-DUNICODE', '-D_UNICODE', str(source),
                '-o', str(out_dir / name), '-luser32', '-lgdi32'] + extra
        proc = subprocess.run(argv, capture_output=True, timeout=300,
                              creationflags=CREATE_NO_WINDOW)
        rows[name] = {'argv': argv, 'exit': proc.returncode,
                      'output': (proc.stdout + proc.stderr).decode('utf-8', 'replace')[-3000:],
                      'sha256': sha256(out_dir / name) if proc.returncode == 0 else None}
        check(proc.returncode == 0, 'build: %s compiles' % name, rows[name])
    return rows


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--pair', required=True, type=Path)
    args = parser.parse_args()
    out_dir = args.output.resolve()
    pair = args.pair.resolve()
    audit_root = (TASK / 'audit').resolve()
    assert not out_dir.exists(), 'output must be fresh'
    try:
        relative = out_dir.relative_to(audit_root)
    except ValueError:
        parser.error('--output must be a new directory below this task audit')
    assert relative.parts and relative.parts[0].startswith('renderer-explore-exact-')
    out_dir.mkdir(parents=True, exist_ok=False)

    for name in ('d3d8.dll', 'qqt-private-d3d8to9.dll'):
        shutil.copy2(pair / name, out_dir / name)
    shutil.copy2(Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/include/d3d8.h'),
                 out_dir / 'd3d8-header-check.h')
    result = {'schema': 'qqt-peer-private-renderer-phase4-probe-result-v1',
              'created_utc': desktop._guard.utc_now(), 'output': str(out_dir),
              'pair': str(pair), 'python': sys.version,
              'bounds': {'child_timeout_seconds': CHILD_TIMEOUT,
                         'run_deadline_seconds': RUN_DEADLINE_SECONDS},
              'scope': 'exploration only; no game, no install, no product change',
              'pair_hashes': {'d3d8.dll': sha256(out_dir / 'd3d8.dll'),
                              'qqt-private-d3d8to9.dll': sha256(out_dir / 'qqt-private-d3d8to9.dll')}}
    result['build'] = build(out_dir)

    # Negative case: real input desktop, no window, LoadLibrary + factory only.
    refusal_path = out_dir / 'default-refusal.json'
    refusal = subprocess.run([str(out_dir / 'd3d8_exact_default_refusal.exe'),
                              str(refusal_path)], capture_output=True, timeout=60,
                             creationflags=CREATE_NO_WINDOW)
    refusal_payload, refusal_text = load_json(refusal_path)
    result['default_refusal'] = {
        'exit': refusal.returncode,
        'stdout': refusal.stdout.decode('utf-8', 'replace')[:4096],
        'stderr': refusal.stderr.decode('utf-8', 'replace')[:2048],
        'raw': (refusal_text or '')[:4096],
        'payload': refusal_payload}
    check(result['default_refusal']['payload'] is not None
          and result['default_refusal']['payload'].get('passed') is True,
          'default: factory refused and translator never loaded',
          result['default_refusal']['payload'])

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
                      str((out_dir / 'd3d8_exact_outer_probe.exe').resolve()),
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

    payload, payload_text = load_json(probe_result)
    bridge_payload, bridge_text = load_json(bridge_result)
    samples = [row for row in rows if isinstance(row, list)]
    watched = {pid for sample in samples for _, pid in sample}
    probe_pid = (payload or {}).get('pid')
    leak = [pid for pid in (probe_pid, (child or {}).get('pid'))
            if pid is not None and pid in watched]
    result.update({'desktop': session.as_dict(), 'child': child, 'bridge': bridge_payload,
                   'probe': payload, 'probe_raw_tail': (payload_text or '')[-4000:],
                   'bridge_raw_tail': (bridge_text or '')[-2000:], 'run_error': run_error,
                   'snapshot_before': before, 'snapshot_after': after,
                   'default_watch': {'samples': len(samples), 'watched_pids':
                                     sorted(watched)[:64], 'probe_pid': probe_pid,
                                     'probe_pid_seen_on_default': leak}})
    checks = {
        'child_ok': bool(child and child.get('ok')),
        'bridge_required_owned': bool(bridge_payload and bridge_payload.get('required_owned')),
        'desktop_object_closed': session.closed is True,
        'desktop_object_gone': not desktop._desktop_exists(session.name),
        'job_closed': bool(child and child.get('job', {}).get('closed')),
        'probe_own_desktop': ((payload or {}).get('desktop_before') or {}).get(
            'thread_desktop') == session.name,
        'probe_input_distinct': ((payload or {}).get('desktop_before') or {}).get(
            'input_desktop') == 'Default',
        'loaded_absolute_qa_path': ((payload or {}).get('loaded_module') or {}).get(
            'expected_qa_path') is True,
        'translator_sibling_loaded': ((payload or {}).get('translator_module') or {}).get(
            'path_matches') is True,
        'no_default_window': not leak,
        'parent_foreground_unchanged': before['foreground'] == after['foreground'],
        'parent_input_unchanged': before['input_desktop'] == after['input_desktop'],
        'window_created_hidden': ((payload or {}).get('window') or {}).get('created') is True
            and ((payload or {}).get('window') or {}).get('visible_after_create') is False,
        'cleanup_all': all(((payload or {}).get('cleanup') or {}).get(key) is True
                           for key in ('destroy_window', 'unregister_class', 'free_library')),
    }
    result['checks'] = checks
    check(all(checks.values()), 'private desktop containment and cleanup',
          {key: value for key, value in checks.items() if not value} or 'all true')

    # Pixel/device/present/job values are judged here and nowhere else; a
    # missing field is a failure, not an absent check.
    result['pixel_contract'] = evidence.summarize(payload, child)
    for row in evidence.evaluate(payload, child):
        check(row['passed'], row['check'], row.get('detail'))
    failed = [row for row in CHECKS if not row['passed']]
    result.update({'checks_list': CHECKS, 'passed': len(CHECKS) - len(failed),
                   'failed': len(failed), 'ok': not failed})
    (out_dir / 'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2) + '\n',
                                        encoding='utf-8')
    (out_dir / 'SUMMARY.json').write_text(
        json.dumps({'ok': result['ok'], 'passed': result['passed'], 'failed': result['failed'],
                    'output': str(out_dir), 'pixel_contract': result['pixel_contract'],
                    'default_refusal': (result['default_refusal']['payload'] or {}).get('passed')},
                   ensure_ascii=False, indent=2, sort_keys=True) + '\n', encoding='utf-8')
    print('EXACT_PHASE4_SUMMARY ' + json.dumps(
        {'ok': result['ok'], 'passed': result['passed'], 'failed': result['failed'],
         'output': str(out_dir),
         'pixel_contract': result['pixel_contract'],
         'failed_checks': [row['check'] for row in CHECKS if not row['passed']]},
        ensure_ascii=False, sort_keys=True), flush=True)
    return evidence.exit_code(CHECKS)


if __name__ == '__main__':
    sys.exit(main())
