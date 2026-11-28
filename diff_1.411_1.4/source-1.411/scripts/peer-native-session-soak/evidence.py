#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Read-only pins, lab-idle state and per-case evidence checks for soak.py.

Every function here only reads files or the process list. Nothing launches,
restores, moves or terminates anything. The expected pins are the exact
Root-audited QA pair qa-renderer-exact-pair-v2-20261114T2100Z and the D42 lab
idle state; a mismatch is reported, never repaired.
"""
from __future__ import annotations

import ctypes
from ctypes import wintypes
import hashlib
import json
import os

SCENARIO = 'lost-forest-first-1800'
EXPECTED = {
    'admission_sha256': '75c817e20c086b6679f87beddd686a6cde4aa35f85a712597d712d566aa98191',
    'candidate_sha256': '8097a469faa62e0a9d3b78cf7b6f0bd42c675be22805ac8860e889432705abb5',
    'pyd': ('61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819', 3051008),
    'core': ('54757b786e5030f66643234c1456c26d19ae8ea163e7c9f5823670f53424e002', 18302464),
    'scaler': ('7e1fee253652511235643b85784096a28bcdf7916857581859658991764393e0', 1740800),
    'translator': ('197274b03e7f9a59408e88f9c4823d1000859551460468efd6be0f4b641e116b', 1567232),
    'lab_pyd': 'd42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c',
    'lab_core': '3d8ce8e1f4d7feea3456a28a78efd39e8fcd15e623b783cf32b5d2270558c99d',
    'lab_scaler': '270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d89b1f3abcfa',
    'client_sha256': 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68',
}
MODULE_FILES = (('pyd', 'qqtfeatures.pyd'), ('core', 'qqt-launcher-core.exe'),
                ('scaler', 'd3d8.dll'), ('translator', 'qqt-private-d3d8to9.dll'))
HARNESS_DIRS = ('scripts/peer-nopath-live', 'scripts/peer-autonomy-live')
HARNESS_EXTRA_FILES = (
    'scripts/smoke-server-package.py', 'scripts/capture-secondary-autonomy.py',
    'scripts/diagnose-client-sync.py',
)
HARNESS_RECIPE = ('sha256 over sorted "<relative path> <file sha256>\\n" lines for '
                  'every *.py under scripts/peer-nopath-live and '
                  'scripts/peer-autonomy-live (recursive, __pycache__ excluded) '
                  'plus the three loaded top-level scripts')


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, 'rb') as handle:
        for block in iter(lambda: handle.read(1 << 20), b''):
            digest.update(block)
    return digest.hexdigest()


def digest_or_none(path):
    try:
        return sha256_file(path)
    except OSError:
        return None


def read_json(path):
    with open(path, 'r', encoding='utf-8-sig') as handle:
        return json.load(handle)


def policy_admission(policy):
    return os.path.join(policy['qa'], 'ROOT-QA-ADMISSION.json')


def policy_candidate(policy):
    return os.path.join(policy['qa'], 'ROOT-QA-CANDIDATE.json')


def norm(path):
    return os.path.normcase(os.path.abspath(str(path)))


def harness_files(root):
    """Every local *.py the native harness can load, by stable relative path."""
    found = set()
    for relative in HARNESS_DIRS:
        base = os.path.join(root, *relative.split('/'))
        for directory, subdirs, names in os.walk(base):
            subdirs[:] = sorted(name for name in subdirs if name != '__pycache__')
            for name in names:
                if name.endswith('.py'):
                    path = os.path.join(directory, name)
                    found.add(os.path.relpath(path, root).replace(os.sep, '/'))
    found.update(HARNESS_EXTRA_FILES)
    return tuple(sorted(found))


def harness_report(policy):
    rows, lines = [], []
    for relative in harness_files(policy['tree']):
        path = os.path.join(policy['tree'], *relative.split('/'))
        if not os.path.isfile(path):
            rows.append({'path': relative, 'missing': True})
            continue
        sha = sha256_file(path)
        rows.append({'path': relative, 'sha256': sha, 'size': os.path.getsize(path)})
        lines.append('%s %s' % (relative, sha))
    composite = hashlib.sha256(('\n'.join(sorted(lines)) + '\n').encode()).hexdigest()
    return {'sha256': composite, 'files': rows, 'recipe': HARNESS_RECIPE}


def source_report(policy, harness_sha256=None):
    bad, modules, expected = [], [], policy['expected']
    for label, name in MODULE_FILES:
        path = os.path.join(policy['qa'], name)
        sha, size = expected[label]
        row = {'label': label, 'path': path, 'exists': os.path.isfile(path)}
        if row['exists']:
            row['sha256'], row['size'] = sha256_file(path), os.path.getsize(path)
            if row['sha256'] != sha:
                bad.append('%s source sha256 drift' % label)
            if row['size'] != size:
                bad.append('%s source size drift' % label)
        else:
            bad.append('%s source missing' % label)
        modules.append(row)
    for label, path, key in (('admission', policy_admission(policy), 'admission_sha256'),
                             ('candidate', policy_candidate(policy), 'candidate_sha256')):
        row = {'label': label, 'path': path, 'exists': os.path.isfile(path)}
        if row['exists']:
            row['sha256'] = sha256_file(path)
            if row['sha256'] != expected[key]:
                bad.append('%s sha256 drift' % label)
        else:
            bad.append('%s missing' % label)
        modules.append(row)
    harness = harness_report(policy)
    if harness_sha256 is not None and harness['sha256'] != harness_sha256:
        bad.append('harness composite sha256 drift')
    return {'ok': not bad, 'failures': bad, 'modules': modules, 'harness': harness}


class _PROCESSENTRY32W(ctypes.Structure):
    _fields_ = [('dwSize', wintypes.DWORD), ('cntUsage', wintypes.DWORD),
                ('th32ProcessID', wintypes.DWORD),
                ('th32DefaultHeapID', ctypes.c_void_p),
                ('th32ModuleID', wintypes.DWORD), ('cntThreads', wintypes.DWORD),
                ('th32ParentProcessID', wintypes.DWORD),
                ('pcPriClassBase', ctypes.c_long), ('dwFlags', wintypes.DWORD),
                ('szExeFile', wintypes.WCHAR * 260)]


def scan_own_clients(lab):
    """Read-only enumeration of Client.exe image paths under the owned lab."""
    kernel = ctypes.WinDLL('kernel32', use_last_error=True)
    kernel.CreateToolhelp32Snapshot.argtypes = [wintypes.DWORD, wintypes.DWORD]
    kernel.CreateToolhelp32Snapshot.restype = wintypes.HANDLE
    for name in ('Process32FirstW', 'Process32NextW'):
        getattr(kernel, name).argtypes = [wintypes.HANDLE,
                                          ctypes.POINTER(_PROCESSENTRY32W)]
    kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.QueryFullProcessImageNameW.argtypes = [
        wintypes.HANDLE, wintypes.DWORD, wintypes.LPWSTR,
        ctypes.POINTER(wintypes.DWORD)]
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    snapshot = kernel.CreateToolhelp32Snapshot(0x2, 0)
    value = getattr(snapshot, 'value', snapshot)
    if not value or value == ctypes.c_void_p(-1).value:
        raise OSError('CreateToolhelp32Snapshot failed')
    own = {norm(os.path.join(lab, role, 'runtime', 'client-patched', 'Client.exe'))
           for role in ('host', 'guest')}
    rows = []
    try:
        entry, handle = _PROCESSENTRY32W(), wintypes.HANDLE(value)
        entry.dwSize = ctypes.sizeof(entry)
        ok = kernel.Process32FirstW(handle, ctypes.byref(entry))
        while ok:
            if str(entry.szExeFile).lower() == 'client.exe':
                path = None
                opened = kernel.OpenProcess(0x1000, False, int(entry.th32ProcessID))
                if opened:
                    try:
                        size, buffer = wintypes.DWORD(1024), ctypes.create_unicode_buffer(1024)
                        if kernel.QueryFullProcessImageNameW(opened, 0, buffer,
                                                             ctypes.byref(size)):
                            path = buffer.value
                    finally:
                        kernel.CloseHandle(opened)
                rows.append({'pid': int(entry.th32ProcessID),
                             'name': str(entry.szExeFile), 'path': path})
            ok = kernel.Process32NextW(handle, ctypes.byref(entry))
    finally:
        kernel.CloseHandle(wintypes.HANDLE(value))
    return {'rows': rows,
            'matches': [row for row in rows if row['path'] and norm(row['path']) in own],
            'unreadable': [row for row in rows if not row['path']]}


def lab_report(policy, scan=None):
    bad, rows, expected = [], [], policy['expected']
    for role in ('host', 'guest'):
        for label, parts, want in (
                ('pyd', ('runtime', 'client-patched', 'qqtfeatures.pyd'),
                 expected['lab_pyd']),
                ('core', ('runtime', 'bin', 'qqt-launcher-core.exe'),
                 expected['lab_core']),
                ('scaler', ('runtime', 'client-patched', 'd3d8.dll'),
                 expected['lab_scaler'])):
            path = os.path.join(policy['lab'], role, *parts)
            row = {'role': role, 'label': label, 'path': path,
                   'exists': os.path.isfile(path)}
            if row['exists']:
                row['sha256'] = sha256_file(path)
                if row['sha256'] != want:
                    bad.append('%s %s lab sha256 is not the idle pin' % (role, label))
            else:
                bad.append('%s %s lab file is missing' % (role, label))
            rows.append(row)
        translator = os.path.join(policy['lab'], role, 'runtime',
                                  'client-patched', 'qqt-private-d3d8to9.dll')
        rows.append({'role': role, 'label': 'translator', 'path': translator,
                     'exists': os.path.lexists(translator)})
        if rows[-1]['exists']:
            bad.append('%s translator is present in the idle lab' % role)
    try:
        processes = (scan or scan_own_clients)(policy['lab'])
    except Exception as error:  # unknown liveness is a refusal, never a guess
        processes = {'matches': [], 'unreadable': [{'error': str(error)}]}
        bad.append('owned Client liveness is unknown: %s' % error)
    if processes.get('matches'):
        bad.append('an owned Client process is still running')
    if processes.get('unreadable'):
        bad.append('an owned Client image path is unreadable')
    return {'ok': not bad, 'failures': bad, 'files': rows,
            'process_scan': {'matches': processes.get('matches'),
                             'unreadable': processes.get('unreadable')}}


def parse_wrapper(path, cap):
    try:
        with open(path, 'rb') as handle:
            data = handle.read(cap + 1)
    except OSError:
        return None
    lines = [line for line in data.decode('utf-8', 'replace').splitlines()
             if line.startswith('DESKTOP_WRAPPER_JSON ')]
    try:
        return json.loads(lines[-1].split(' ', 1)[1]) if lines else None
    except ValueError:
        return None


def check_case(policy, case_dir, guard_dir, wrapper, fps, seconds, scenario):
    bad = []

    def need(condition, message):
        if not condition:
            bad.append(message)

    need(wrapper is not None and wrapper.get('status') == 'passed',
         'desktop wrapper did not report passed')
    try:
        s = read_json(os.path.join(case_dir, 'summary.json'))
        g = read_json(os.path.join(guard_dir, 'guard-report.json'))
        j = read_json(os.path.join(guard_dir, 'job.json'))
        r = read_json(os.path.join(guard_dir, 'restore.json'))
        gate = read_json(os.path.join(guard_dir, 'restore-gate.json'))
    except Exception as error:
        return bad + ['case evidence unreadable: %s' % error]
    exp = policy['expected']
    job, plan, driver = j.get('job') or {}, g.get('plan') or {}, g.get('driver') or {}
    need(g.get('status') == 'passed', 'guard report is not passed')
    need(j.get('ok') is True and not j.get('timed_out')
         and j.get('forced_stop') in (None, {}) and j.get('exit_code') == 0,
         'job is not clean (ok/timeout/forced/exit)')
    need(job.get('closed') is True and job.get('active_before_close') == 0
         and job.get('zero_confirmed_before_close') is True
         and not job.get('close_with_active_processes'),
         'job zero accounting is not confirmed')
    need((g.get('restore_gate') or {}).get('ok') is True and gate.get('ok') is True,
         'restore gate is not ok')
    need(r.get('ok') is True, 'guard restore is not ok')
    files = r.get('files') or []
    need(len(files) == 24 and all(row.get('verified') is True for row in files),
         'guard restore rows are not 24 verified')
    need(driver.get('status') == 'passed'
         and driver.get('packages_unchanged') is True,
         'guard driver summary is not passed/unchanged')
    need(plan.get('variant') == 'candidate' and plan.get('fps') == fps
         and abs(float(plan.get('seconds') or 0) - seconds) < 1e-6
         and plan.get('scenario') == 'passive', 'guard plan args changed')
    need(norm(plan.get('module_dir')) == norm(policy['qa'])
         and norm(plan.get('candidate_manifest')) == norm(policy_candidate(policy))
         and norm(plan.get('qa_renderer_manifest')) == norm(policy_admission(policy)),
         'guard plan paths changed')
    need(s.get('status') == 'passed' and s.get('packages_unchanged') is True,
         'summary is not passed/packages_unchanged')
    need(s.get('variant') == 'candidate' and s.get('fps') == fps
         and abs(float(s.get('seconds') or 0) - seconds) < 1e-6
         and s.get('scenario') == scenario, 'summary args changed')
    iso = s.get('desktop_isolation') or {}
    need(iso.get('verified') is True and iso.get('input_distinct') is True,
         'hidden desktop is not verified/input-distinct')
    pins = s.get('pins') or {}
    need(pins.get('pyd_sha256') == exp['pyd'][0]
         and pins.get('core_sha256') == exp['core'][0]
         and pins.get('client_sha256') == exp['client_sha256'],
         'summary pyd/core/client pins changed')
    need((s.get('manifest') or {}).get('manifest_sha256') == exp['candidate_sha256'],
         'summary candidate manifest pin changed')
    qa = s.get('qa_renderer') or {}
    need(qa.get('status') == 'admitted' and qa.get('never_formal') is True
         and qa.get('admission_sha256') == exp['admission_sha256'],
         'QA renderer admission changed')
    admission = s.get('runtime_module_admission') or {}
    for role in ('host', 'guest'):
        sample = (s.get('samples') or {}).get(role) or {}
        scene, cap = sample.get('scene') or {}, sample.get('fps') or {}
        autonomy = sample.get('autonomy') or {}
        end = autonomy.get('end') or {}
        reader = end.get('reader') or {}
        hooks = autonomy.get('installed_hooks') or []
        sequence = admission.get(role)
        squashed = None
        if isinstance(sequence, list) and all(type(value) is int
                                              for value in sequence):
            squashed = [value for index, value in enumerate(sequence)
                        if index == 0 or value != sequence[index - 1]]
        need(squashed == [1, 2],
             '%s admission is not 1->2 after collapsing only consecutive '
             'repeats' % role)
        need(sample.get('status') == 'sampled'
             and sample.get('hostflag') == (1 if role == 'host' else 0),
             '%s sample/hostflag is wrong' % role)
        need(bool(sample.get('practice_status'))
             and sample['practice_status'][0] == 0, '%s is in practice mode' % role)
        need(scene.get('map_id') == 1800
             and int(scene.get('scene_clock_advanced_ms') or 0)
             >= 0.8 * seconds * 1000, '%s scene/clock check failed' % role)
        need(cap.get('configured') == fps and cap.get('observed') == [fps],
             '%s frame cap mismatch' % role)
        need(len(hooks) == 5 and {hook.get('bridge') for hook in hooks}
             == {'receive', 'tick', 'advance', 'align', 'draw'},
             '%s hooks are not the five expected bridges' % role)
        need(((s.get('client_desktops') or {}).get(role) or {})
             .get('matches_driver') is True, '%s client desktop mismatch' % role)
        need(end.get('reason') == 'duration_reached',
             '%s capture did not reach the requested duration' % role)
        need(all(reader.get(key) == 0 for key in (
            'overwritten', 'invalid_records', 'incomplete_records',
            'uncollected_at_end', 'unresolved_incomplete')),
             '%s reader loss is not zero' % role)
        qr = (s.get('qa_renderer_restore') or {}).get(role) or {}
        rows = qr.get('files') or []
        need(qr.get('ok') is True and len(rows) == 2
             and all(row.get('verified') is True for row in rows),
             '%s QA graphics restore is not verified' % role)
        scaler = [row for row in rows if row.get('name') == 'd3d8.dll']
        need(bool(scaler) and scaler[0].get('restored_sha256') == exp['lab_scaler'],
             '%s lab scaler was not restored' % role)
        translator = [row for row in rows
                      if row.get('name') == 'qqt-private-d3d8to9.dll']
        need(bool(translator) and translator[0].get('original_exists') is False,
             '%s translator was not removed/verified' % role)
        if role == 'guest':
            analysis = sample.get('analysis') or {}
            need(int(analysis.get('kind0_records') or 0) > 0
                 and int(analysis.get('kind1_records') or 0) > 0,
                 'guest native tick/draw records are empty')
    return bad
