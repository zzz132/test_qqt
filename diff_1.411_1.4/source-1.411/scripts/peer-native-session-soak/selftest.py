#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Pure-fixture self-test for the peer-native-session-soak driver.

No real native-lab path is read or written, no Client/server/GUI/helper is
started.  A temporary task tree supplies fake lab/module/harness files and a
fake launcher writes synthetic wrapper/guard/summary evidence.  It covers the
driver's refusal paths, first-error stop, timeout, reserve check, source
drift, lock and stop file, plus the per-case verification negatives.
"""
from __future__ import annotations

import copy
import json
import os
import shutil
import sys
import tempfile
import time
from datetime import datetime, timedelta, timezone

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import soak  # noqa: E402

CREATED = []


def path(*parts):
    return os.path.join(*parts)


def write_bytes(target, data):
    os.makedirs(os.path.dirname(target), exist_ok=True)
    with open(target, 'wb') as handle:
        handle.write(data)


def build_task(root):
    lab = path(root, 'native-lab')
    for role in ('host', 'guest'):
        write_bytes(path(lab, role, 'runtime', 'client-patched',
                          'qqtfeatures.pyd'), b'lab-pyd')
        write_bytes(path(lab, role, 'runtime', 'bin',
                          'qqt-launcher-core.exe'), b'lab-core')
        write_bytes(path(lab, role, 'runtime', 'client-patched',
                          'd3d8.dll'), b'lab-scaler')
    qa = path(root, 'candidate', soak.QA_NAME)
    modules = {'qqtfeatures.pyd': b'qa-pyd', 'qqt-launcher-core.exe': b'qa-core',
               'd3d8.dll': b'qa-scaler',
               'qqt-private-d3d8to9.dll': b'qa-translator'}
    for name, data in modules.items():
        write_bytes(path(qa, name), data)
    write_bytes(path(qa, 'ROOT-QA-ADMISSION.json'),
                b'{"schema":"fixture-admission"}')
    write_bytes(path(qa, 'ROOT-QA-CANDIDATE.json'),
                b'{"schema":"fixture-candidate"}')
    harness = ['desktop.py', 'guard.py', 'run.py', 'qa_renderer.py',
               'analyze.py', 'private_input_guard.py', 'suite.py']
    for name in harness:
        write_bytes(path(root, 'src', 'scripts', 'peer-nopath-live', name),
                    ('harness-' + name).encode())
    write_bytes(path(root, 'src', 'scripts', 'peer-autonomy-live', 'run.py'),
                b'harness-legacy-run')
    write_bytes(path(root, 'src', 'scripts', 'peer-nopath-live', 'lib',
                     'nested_helper.py'), b'harness-nested-helper')
    for relative in soak.ev.HARNESS_EXTRA_FILES:
        write_bytes(path(root, 'src', *relative.split('/')),
                    ('harness-' + relative).encode())
    write_bytes(path(root, 'src', 'scripts', 'peer-nopath-live', 'desktop.py'),
                b'# fixture desktop wrapper\n')
    os.makedirs(path(root, 'audit'), exist_ok=True)
    expected = {
        'admission_sha256': soak.sha256_file(path(qa, 'ROOT-QA-ADMISSION.json')),
        'candidate_sha256': soak.sha256_file(path(qa, 'ROOT-QA-CANDIDATE.json')),
        'pyd': (soak.sha256_file(path(qa, 'qqtfeatures.pyd')),
                os.path.getsize(path(qa, 'qqtfeatures.pyd'))),
        'core': (soak.sha256_file(path(qa, 'qqt-launcher-core.exe')),
                 os.path.getsize(path(qa, 'qqt-launcher-core.exe'))),
        'scaler': (soak.sha256_file(path(qa, 'd3d8.dll')),
                   os.path.getsize(path(qa, 'd3d8.dll'))),
        'translator': (soak.sha256_file(path(qa, 'qqt-private-d3d8to9.dll')),
                       os.path.getsize(path(qa, 'qqt-private-d3d8to9.dll'))),
        'lab_pyd': soak.sha256_file(path(lab, 'host', 'runtime', 'client-patched',
                                         'qqtfeatures.pyd')),
        'lab_core': soak.sha256_file(path(lab, 'host', 'runtime', 'bin',
                                          'qqt-launcher-core.exe')),
        'lab_scaler': soak.sha256_file(path(lab, 'host', 'runtime', 'client-patched',
                                            'd3d8.dll')),
        'client_sha256': 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68',
    }
    policy = {
        'task': root, 'tree': path(root, 'src'),
        'audit': path(root, 'audit'), 'lab': lab, 'qa': qa,
        'desktop': path(root, 'src', 'scripts', 'peer-nopath-live', 'desktop.py'),
        'python': sys.executable, 'expected': expected,
    }
    return policy


def clean_scan(_lab):
    return {'matches': [], 'unreadable': []}


def dirty_scan(_lab):
    return {'matches': [{'pid': 4242, 'path': 'owned-client'}], 'unreadable': []}


def evidence(policy, fps, seconds=soak.CASE_SECONDS):
    expected = policy['expected']
    hooks = [{'bridge': name} for name in
             ('receive', 'tick', 'advance', 'align', 'draw')]
    reader = {'overwritten': 0, 'invalid_records': 0, 'incomplete_records': 0,
              'uncollected_at_end': 0, 'unresolved_incomplete': 0}
    restore_rows = [{'name': 'd3d8.dll', 'verified': True,
                     'restored_sha256': expected['lab_scaler']},
                    {'name': 'qqt-private-d3d8to9.dll',
                     'original_exists': False, 'verified': True}]
    samples = {}
    for role in ('host', 'guest'):
        samples[role] = {
            'status': 'sampled', 'hostflag': 1 if role == 'host' else 0,
            'practice_status': [0, 0, 0, 0, 0, 1],
            'scene': {'map_id': 1800, 'scene_clock_advanced_ms': 119000},
            'fps': {'configured': fps, 'observed': [fps]},
            'autonomy': {'installed_hooks': copy.deepcopy(hooks),
                         'end': {'reason': 'duration_reached',
                                 'reader': dict(reader)}},
            'analysis': {'kind0_records': 0 if role == 'host' else 10,
                         'kind1_records': 0 if role == 'host' else 12},
        }
    summary = {
        'status': 'passed', 'scenario': soak.SCENARIO, 'variant': 'candidate',
        'fps': fps, 'seconds': float(seconds), 'packages_unchanged': True,
        'desktop_isolation': {'verified': True, 'input_distinct': True,
                              'current_desktop': 'QQT.PeerLab.fixture'},
        'pins': {'pyd_sha256': expected['pyd'][0],
                 'core_sha256': expected['core'][0],
                 'client_sha256': expected['client_sha256']},
        'manifest': {'manifest_sha256': expected['candidate_sha256']},
        'qa_renderer': {'status': 'admitted', 'never_formal': True,
                        'admission_sha256': expected['admission_sha256']},
        'runtime_module_admission': {'host': [1, 2], 'guest': [1, 2]},
        'client_desktops': {'host': {'matches_driver': True},
                            'guest': {'matches_driver': True}},
        'qa_renderer_restore': {
            role: {'ok': True, 'files': copy.deepcopy(restore_rows)}
            for role in ('host', 'guest')},
        'samples': samples,
    }
    guard = {
        'status': 'passed',
        'plan': {'variant': 'candidate', 'fps': fps, 'seconds': float(seconds),
                 'scenario': 'passive', 'module_dir': policy['qa'],
                 'candidate_manifest': soak.policy_candidate(policy),
                 'qa_renderer_manifest': soak.policy_admission(policy)},
        'driver': {'status': 'passed', 'packages_unchanged': True},
        'restore_gate': {'ok': True},
    }
    job = {'ok': True, 'timed_out': False, 'forced_stop': None,
           'exit_code': 0,
           'job': {'closed': True, 'active_before_close': 0,
                   'zero_confirmed_before_close': True}}
    restore = {'ok': True, 'files': [{'verified': True} for _ in range(24)]}
    gate = {'ok': True}
    wrapper = {'status': 'passed'}
    return {'summary': summary, 'guard': guard, 'job': job,
            'restore': restore, 'gate': gate, 'wrapper': wrapper}


def write_evidence(case_dir, guard_dir, log_dir, tag, items):
    os.makedirs(case_dir, exist_ok=True)
    os.makedirs(guard_dir, exist_ok=True)
    os.makedirs(log_dir, exist_ok=True)
    for name, payload in (('summary.json', items['summary']),
                          ('guard-report.json', items['guard']),
                          ('job.json', items['job']),
                          ('restore.json', items['restore']),
                          ('restore-gate.json', items['gate'])):
        target = path(guard_dir if name != 'summary.json' else case_dir, name)
        with open(target, 'w', encoding='utf-8') as handle:
            json.dump(payload, handle)
    stdout_path = path(log_dir, tag + '.stdout.log')
    with open(stdout_path, 'w', encoding='utf-8') as handle:
        handle.write('DESKTOP_WRAPPER_JSON '
                     + json.dumps(items['wrapper']) + '\n')
    return stdout_path


def fake_launcher(mode):
    calls = {'count': 0}

    def launcher(argv, log_dir, tag, case_until_utc, case_until_mono,
                 hard_utc, hard_mono, heartbeat):
        calls['count'] += 1
        if mode == 'raise':
            raise RuntimeError('fixture launcher failure')
        output = argv[argv.index('--output') + 1]
        guard_dir = argv[argv.index('--guard-dir') + 1]
        fps = int(argv[argv.index('--fps') + 1])
        stdout_path = None
        if mode != 'timeout':
            items = evidence(POLICY_REF[0], fps)
            if mode == 'fail_summary':
                items['summary']['status'] = 'failed'
            stdout_path = write_evidence(output, guard_dir, log_dir, tag, items)
        if mode == 'drift':
            drift_target = path(POLICY_REF[0]['tree'], 'scripts',
                                'smoke-server-package.py')
            write_bytes(drift_target, b'changed-after-case')
        if mode == 'stop':
            write_bytes(path(os.path.dirname(output), 'STOP'), b'stop')
        if mode == 'precreate_next':
            os.makedirs(path(os.path.dirname(output), 'case-002-cap128'),
                        exist_ok=True)
        truncated = mode == 'truncated'
        result = {'exit_code': 0 if mode != 'timeout' else 1,
                  'terminated': 'case_cap' if mode == 'timeout' else None,
                  'timed_out': mode == 'timeout',
                  'elapsed_seconds': 1.0, 'child_pid': 999,
                  'child_running': False, 'child_state': 'ended',
                  'stdout': {'path': stdout_path or path(log_dir, 'missing.log'),
                             'sha256': None, 'truncated': truncated,
                             'reader_alive': False},
                  'stderr': {'path': path(log_dir, 'missing.err'),
                             'sha256': None, 'truncated': False,
                             'reader_alive': False}}
        return result

    return launcher, calls


POLICY_REF = [None]


def fresh_task():
    root = tempfile.mkdtemp(prefix='peer-native-session-soak-')
    CREATED.append(root)
    return build_task(root)


def set_path(obj, dotted, value):
    parts = dotted.split('.')
    for part in parts[:-1]:
        obj = obj[int(part)] if part.isdigit() else obj[part]
    obj[parts[-1]] = value


def test_plan_never_launches():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    out = path(policy['audit'], 'plan-out')
    rc = soak.main(['--output', out, '--max-cases', '2'],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 0, rc
    assert calls['count'] == 0
    assert not os.path.lexists(out)
    assert not os.path.lexists(path(policy['audit'],
                                    'peer-native-session-soak.lock'))


def test_plan_wrong_harness_refused():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    rc = soak.main(['--harness-sha256', '0' * 64],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 2
    assert calls['count'] == 0


def test_insufficient_reserve_refused():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    out = path(policy['audit'], 'reserve-out')
    deadline = datetime.now(timezone.utc) + timedelta(seconds=200)
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--deadline-utc', soak.utc_text(deadline)],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 2
    assert calls['count'] == 0
    assert not os.path.lexists(out)


def test_happy_two_cases_and_lock_removed():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    out = path(policy['audit'], 'happy-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '2'],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 0, rc
    assert calls['count'] == 2
    final = soak.read_json(path(out, 'FINAL.json'))
    assert final['status'] == 'completed' and final['cases_passed'] == 2
    assert final['lock_removed'] is True
    assert not os.path.lexists(path(policy['audit'],
                                    'peer-native-session-soak.lock'))
    with open(path(out, 'ledger.jsonl'), encoding='utf-8') as handle:
        rows = [json.loads(line) for line in handle]
    assert [row['fps'] for row in rows] == [64, 128]


def test_first_failure_stops():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('fail_summary')
    out = path(policy['audit'], 'fail-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '3'],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 1
    assert calls['count'] == 1
    final = soak.read_json(path(out, 'FINAL.json'))
    assert final['status'] == 'failed' and final['reason'] == 'case_failed'
    assert final['cases_passed'] == 0


def test_timeout_stops():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('timeout')
    out = path(policy['audit'], 'timeout-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '2'],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 1
    assert calls['count'] == 1
    row = soak.read_json(path(out, 'FINAL.json'))
    assert row['status'] == 'failed'


def test_source_drift_stops():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('drift')
    out = path(policy['audit'], 'drift-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '3'],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 1
    assert calls['count'] == 1
    with open(path(out, 'ledger.jsonl'), encoding='utf-8') as handle:
        row = json.loads(handle.readline())
    assert row['status'] == 'failed'
    assert any('harness composite' in item for item in row['failures'])


def test_stop_file_blocks_next_round():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('stop')
    out = path(policy['audit'], 'stop-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '3'],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 0, rc
    assert calls['count'] == 1
    final = soak.read_json(path(out, 'FINAL.json'))
    assert final['status'] == 'completed' and final['reason'] == 'stop_file'
    assert final['cases_passed'] == 1


def test_existing_lock_refused_and_kept():
    policy = fresh_task()
    POLICY_REF[0] = policy
    lock = path(policy['audit'], 'peer-native-session-soak.lock')
    write_bytes(lock, b'{"pid": 1, "token": "stale"}')
    launcher, calls = fake_launcher('ok')
    out = path(policy['audit'], 'lock-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256']],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 2
    assert calls['count'] == 0
    with open(lock, 'rb') as handle:
        assert handle.read() == b'{"pid": 1, "token": "stale"}'


def test_output_exists_or_outside_refused():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    harness = soak.harness_report(policy)['sha256']
    existing = path(policy['audit'], 'existing-out')
    os.makedirs(existing)
    rc = soak.main(['--execute', '--output', existing,
                    '--harness-sha256', harness],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 2
    outside = path(policy['task'], 'not-audit')
    rc = soak.main(['--execute', '--output', outside,
                    '--harness-sha256', harness],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 2
    assert calls['count'] == 0


def test_dirty_lab_and_wrong_pin_refused():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    harness = soak.harness_report(policy)['sha256']
    write_bytes(path(policy['lab'], 'host', 'runtime', 'client-patched',
                     'qqt-private-d3d8to9.dll'), b'present')
    rc = soak.main(['--execute', '--output', path(policy['audit'], 'dirty-out'),
                    '--harness-sha256', harness],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 2
    os.unlink(path(policy['lab'], 'host', 'runtime', 'client-patched',
                   'qqt-private-d3d8to9.dll'))
    launcher2, calls2 = fake_launcher('ok')
    write_bytes(path(policy['qa'], 'qqtfeatures.pyd'), b'wrong-pyd')
    rc = soak.main(['--execute', '--output', path(policy['audit'], 'pin-out'),
                    '--harness-sha256', harness],
                   policy=policy, launcher=launcher2, scan=clean_scan)
    assert rc == 2
    assert calls['count'] == 0 and calls2['count'] == 0


def test_harness_includes_transitive_deps():
    policy = fresh_task()
    POLICY_REF[0] = policy
    report = soak.harness_report(policy)
    paths = [row['path'] for row in report['files']]
    for wanted in ('scripts/peer-nopath-live/private_input_guard.py',
                   'scripts/peer-nopath-live/lib/nested_helper.py',
                   'scripts/peer-nopath-live/run.py',
                   'scripts/peer-autonomy-live/run.py',
                   'scripts/smoke-server-package.py',
                   'scripts/capture-secondary-autonomy.py',
                   'scripts/diagnose-client-sync.py'):
        assert wanted in paths, wanted
    before = report['sha256']
    write_bytes(path(policy['tree'], 'scripts', 'peer-nopath-live',
                     'private_input_guard.py'), b'changed-dependency')
    assert before != soak.harness_report(policy)['sha256']
    launcher, calls = fake_launcher('ok')
    rc = soak.main(['--harness-sha256', before], policy=policy,
                   launcher=launcher, scan=clean_scan)
    assert rc == 2
    assert calls['count'] == 0


def test_capture_overflow_stops():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('truncated')
    out = path(policy['audit'], 'overflow-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '3'],
                   policy=policy, launcher=launcher, scan=clean_scan)
    assert rc == 1
    assert calls['count'] == 1
    with open(path(out, 'ledger.jsonl'), encoding='utf-8') as handle:
        row = json.loads(handle.readline())
    assert any('capture bound' in item for item in row['failures'])


def test_plan_reserve_refused():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    out = path(policy['audit'], 'plan-reserve-out')
    rc = soak.main(['--output', out, '--max-cases', '2'], policy=policy,
                   launcher=launcher, scan=clean_scan,
                   utc_fn=lambda: soak.HARD_DEADLINE - timedelta(seconds=200))
    assert rc == 2
    assert calls['count'] == 0
    assert not os.path.lexists(out)


def _run_second_round_injection(policy, kind):
    """First round passes; the round-2 pre-check sees an injected state."""
    launcher, calls = fake_launcher('ok')
    real_sources, real_lab = soak.source_report, soak.lab_report
    state = {'sources': 0, 'lab': 0}

    def sources(p, harness=None):
        state['sources'] += 1
        if kind == 'source' and state['sources'] == 4:
            write_bytes(path(p['tree'], 'scripts', 'peer-nopath-live',
                             'private_input_guard.py'), b'changed-pre-round')
        return real_sources(p, harness)

    def lab(p, scan=None):
        state['lab'] += 1
        if kind == 'lab' and state['lab'] == 4:
            write_bytes(path(p['lab'], 'guest', 'runtime', 'client-patched',
                             'qqt-private-d3d8to9.dll'), b'present')
        return real_lab(p, scan)

    soak.source_report, soak.lab_report = sources, lab
    try:
        out = path(policy['audit'], 'pre-round-' + kind)
        rc = soak.main(['--execute', '--output', out,
                        '--harness-sha256',
                        soak.harness_report(policy)['sha256'],
                        '--max-cases', '3'], policy=policy,
                       launcher=launcher, scan=clean_scan)
    finally:
        soak.source_report, soak.lab_report = real_sources, real_lab
    return rc, calls, out


def test_pre_round_source_drift_fails_nonzero():
    policy = fresh_task()
    POLICY_REF[0] = policy
    rc, calls, out = _run_second_round_injection(policy, 'source')
    assert rc == 1, rc
    assert calls['count'] == 1
    progress = soak.read_json(path(out, 'progress.json'))
    assert progress['status'] == 'failed'
    assert progress['cases_passed'] == 1
    assert progress['last_failure']['stage'] == 'pre_round_sources'
    final = soak.read_json(path(out, 'FINAL.json'))
    assert final['status'] == 'failed' and final['reason'] == 'source_drift'


def test_pre_round_lab_not_idle_fails_nonzero():
    policy = fresh_task()
    POLICY_REF[0] = policy
    rc, calls, out = _run_second_round_injection(policy, 'lab')
    assert rc == 1, rc
    assert calls['count'] == 1
    progress = soak.read_json(path(out, 'progress.json'))
    assert progress['status'] == 'failed'
    assert progress['last_failure']['stage'] == 'pre_round_lab'
    final = soak.read_json(path(out, 'FINAL.json'))
    assert final['status'] == 'failed' and final['reason'] == 'lab_not_idle'


def test_pre_round_case_output_exists_fails_nonzero():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('precreate_next')
    out = path(policy['audit'], 'pre-round-output')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '3'], policy=policy,
                   launcher=launcher, scan=clean_scan)
    assert rc == 1, rc
    assert calls['count'] == 1
    final = soak.read_json(path(out, 'FINAL.json'))
    assert final['status'] == 'failed'
    assert final['reason'] == 'case_output_exists'


def test_pre_launch_reserve_recheck():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('ok')
    clock = {'mono': 0.0}
    real_lab = soak.lab_report
    state = {'lab': 0}

    def lab(p, scan=None):
        state['lab'] += 1
        result = real_lab(p, scan)
        if state['lab'] == 4:          # round-2 preflight eats the window
            clock['mono'] += 1600.0
        return result

    fixed = soak.HARD_DEADLINE - timedelta(seconds=2000)
    soak.lab_report = lab
    try:
        out = path(policy['audit'], 'reserve-recheck-out')
        rc = soak.main(['--execute', '--output', out,
                        '--harness-sha256',
                        soak.harness_report(policy)['sha256'],
                        '--max-cases', '3'], policy=policy,
                       launcher=launcher, scan=clean_scan,
                       utc_fn=lambda: fixed, mono_fn=lambda: clock['mono'])
    finally:
        soak.lab_report = real_lab
    assert rc == 0, rc
    assert calls['count'] == 1
    final = soak.read_json(path(out, 'FINAL.json'))
    progress = soak.read_json(path(out, 'progress.json'))
    assert final['status'] == 'completed'
    assert final['reason'] == 'deadline_reserve'
    assert final['cases_passed'] == 1
    assert progress['last_failure']['stage'] == 'pre_launch_reserve'


def test_launcher_exception_marks_progress_failed():
    policy = fresh_task()
    POLICY_REF[0] = policy
    launcher, calls = fake_launcher('raise')
    out = path(policy['audit'], 'launcher-exception-out')
    rc = soak.main(['--execute', '--output', out,
                    '--harness-sha256', soak.harness_report(policy)['sha256'],
                    '--max-cases', '2'], policy=policy,
                   launcher=launcher, scan=clean_scan)
    assert rc == 1
    assert calls['count'] == 1
    progress = soak.read_json(path(out, 'progress.json'))
    final = soak.read_json(path(out, 'FINAL.json'))
    assert progress['status'] == 'failed'
    assert progress['reason'] == 'exception'
    assert 'fixture launcher failure' in progress['error']
    assert final['status'] == 'failed'
    assert final['reason'] == 'exception'


def test_admission_sequence_collapse():
    policy = fresh_task()
    POLICY_REF[0] = policy
    base = evidence(policy, 64)
    case_dir = path(policy['audit'], 'admission-case')
    guard_dir = case_dir + '-guard'
    log_dir = path(policy['audit'], 'admission-log')

    def run(sequence):
        items = copy.deepcopy(base)
        for role in ('host', 'guest'):
            items['summary']['runtime_module_admission'][role] = sequence
        write_evidence(case_dir, guard_dir, log_dir, 'case', items)
        return soak.check_case(policy, case_dir, guard_dir, items['wrapper'],
                               64, soak.CASE_SECONDS, soak.SCENARIO)

    for sequence in ([1, 2], [1, 1, 2], [1, 2, 2], [1, 1, 2, 2], [1, 1, 1, 2]):
        failures = run(sequence)
        assert not [item for item in failures if 'admission' in item], sequence
    for sequence in ([], [2], [1], [1, 2, 1], [2, 1], [0], [3], [1, 3],
                     [1, 2, 0], [1, 2, 3], ['1', 2], [True, 2]):
        failures = run(sequence)
        assert any('admission' in item for item in failures), sequence


def test_verification_negatives():
    policy = fresh_task()
    POLICY_REF[0] = policy
    cases = [
        ('summary.status', 'failed', 'summary is not passed'),
        ('summary.samples.guest.fps.observed', [128], 'frame cap mismatch'),
        ('summary.samples.guest.scene.scene_clock_advanced_ms', 1000,
         'scene/clock'),
        ('summary.runtime_module_admission.host', [1], 'admission is not 1->2'),
        ('summary.samples.host.autonomy.installed_hooks',
         [{'bridge': 'receive'}], 'hooks are not the five'),
        ('summary.samples.guest.analysis.kind1_records', 0, 'tick/draw records are empty'),
        ('restore.files', [{'verified': True}] * 23, '24 verified'),
        ('summary.packages_unchanged', False, 'packages_unchanged'),
        ('summary.samples.host.practice_status', [1, 0, 0, 0, 0, 1],
         'practice'),
        ('job.job.active_before_close', 1, 'zero accounting'),
        ('summary.qa_renderer_restore.host.files.1.original_exists', True,
         'translator'),
        ('summary.samples.guest.autonomy.end.reader.overwritten', 1,
         'reader loss'),
    ]
    for index, (dotted, value, expected) in enumerate(cases):
        case_dir = path(policy['audit'], 'negative-%02d' % index)
        guard_dir = case_dir + '-guard'
        log_dir = path(policy['audit'], 'negative-log-%02d' % index)
        items = evidence(policy, 64)
        set_path(items, dotted, copy.deepcopy(value))
        write_evidence(case_dir, guard_dir, log_dir, 'case', items)
        failures = soak.check_case(policy, case_dir, guard_dir,
                                   items['wrapper'], 64,
                                   soak.CASE_SECONDS, soak.SCENARIO)
        assert failures, dotted
        assert any(expected in item for item in failures), (dotted, failures)


def main():
    tests = [value for name, value in sorted(globals().items())
             if name.startswith('test_') and callable(value)]
    failed = 0
    for test in tests:
        started = time.monotonic()
        try:
            test()
            print('PASS %-46s %.3fs' % (test.__name__, time.monotonic() - started))
        except Exception as error:
            failed += 1
            print('FAIL %-46s %s: %s' % (test.__name__,
                                        type(error).__name__, error))
    print('SELFTEST %d passed, %d failed, %d total'
          % (len(tests) - failed, failed, len(tests)))
    return 0 if failed == 0 else 1


if __name__ == '__main__':
    try:
        sys.exit(main())
    finally:
        for root in CREATED:
            shutil.rmtree(root, ignore_errors=True)
