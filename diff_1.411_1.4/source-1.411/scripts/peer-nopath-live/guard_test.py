"""Synthetic, no-GUI tests for guard.py's Job Object containment.

These tests use local Python child/grandchild trees only.  They do not start
Client.exe, the game server, a GUI, or a real run.py case.  A passing result is
evidence for the guard plumbing, not for real game cleanup or gameplay.

The test output is written under this task's audit directory, never into Git.
"""
from __future__ import annotations

import argparse
from datetime import timedelta
import hashlib
import json
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile
import time
import traceback

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))
import guard  # noqa: E402
import qa_renderer  # noqa: E402

TREE = HERE.parents[1]
WORKSPACE = TREE.parent
AUDIT = WORKSPACE / 'audit'
MAX_TEST_SECONDS = 60


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    return sha256_bytes(Path(path).read_bytes())


def write_text(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding='utf-8')


def write_json(path: Path, value) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n',
                    encoding='utf-8')


def build_fake_lab(root: Path) -> dict:
    """Create a disposable lab, never the real native-lab."""
    files = {
        'host/runtime/client-patched/Client.exe': b'fake-client-host',
        'guest/runtime/client-patched/Client.exe': b'fake-client-host',
        'host/runtime/bin/qqt-login-immediate.exe': b'fake-login',
        'guest/runtime/bin/qqt-login-immediate.exe': b'fake-login',
        'host/runtime/client-patched/qqtfeatures.pyd': b'fake-pyd',
        'guest/runtime/client-patched/qqtfeatures.pyd': b'fake-pyd',
        'host/runtime/bin/qqt-launcher-core.exe': b'fake-core',
        'guest/runtime/bin/qqt-launcher-core.exe': b'fake-core',
        'host/runtime/client-patched/config/GameCFG.ini': b'limitfps=60\n',
        'guest/runtime/client-patched/config/GameCFG.ini': b'limitfps=60\n',
        'host/runtime/client-patched/DirCfg.ini': b'dirip=127.0.0.1\n',
        'guest/runtime/client-patched/DirCfg.ini': b'dirip=127.0.0.1\n',
        'host/runtime/client-patched/caserver.ini': b'tcpip=127.0.0.1\n',
        'guest/runtime/client-patched/caserver.ini': b'tcpip=127.0.0.1\n',
        'host/runtime/client-patched/webserver.ini': b'tcpip=127.0.0.1\n',
        'guest/runtime/client-patched/webserver.ini': b'tcpip=127.0.0.1\n',
        'host/runtime/client-patched/p2psvrInfo.ini': b'udpip=127.0.0.1\n',
        'guest/runtime/client-patched/p2psvrInfo.ini': b'udpip=127.0.0.1\n',
        'host/configs/network.json': b'{"fake":true}\n',
        'guest/configs/network.json': b'{"fake":true}\n',
        'host/configs/server-directory-local-ui.json': b'{"fake":true}\n',
        'guest/configs/server-directory-local-ui.json': b'{"fake":true}\n',
        'tools/qqt-isolated-ui-script.exe': b'fake-ui-helper',
    }
    for relative, data in files.items():
        path = root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
    client_sha = sha256_bytes(files['host/runtime/client-patched/Client.exe'])
    login_sha = sha256_bytes(files['host/runtime/bin/qqt-login-immediate.exe'])
    ui_sha = sha256_bytes(files['tools/qqt-isolated-ui-script.exe'])
    pyd_sha = sha256_bytes(files['host/runtime/client-patched/qqtfeatures.pyd'])
    core_sha = sha256_bytes(files['host/runtime/bin/qqt-launcher-core.exe'])
    for role, client_rel in (
            ('host', 'host/runtime/client-patched/Client.exe'),
            ('guest', 'guest/runtime/client-patched/Client.exe')):
        write_json(root / role / '.qqt-isolated-ui-fixture.json', {
            'pid': 0,
            'executable': str((root / client_rel).resolve()),
            'sha256': client_sha,
        })
    return {'client_sha': client_sha, 'login_sha': login_sha,
            'ui_sha': ui_sha, 'pyd_sha': pyd_sha, 'core_sha': core_sha}


def fake_policy(root: Path, info: dict, client_sha: str | None = None,
                known_pairs=None) -> guard.LabPolicy:
    return guard.LabPolicy(
        lab_root=root,
        tree=root / 'tree',
        audit_root=root / 'audit',
        client_sha=client_sha if client_sha is not None else info['client_sha'],
        login_sha=info['login_sha'],
        ui_helper_sha=info['ui_sha'],
        known_pairs=(known_pairs if known_pairs is not None else {
            (info['pyd_sha'], info['core_sha']): 'fake-pair'}),
    )


def make_fake_plan(root: Path, guard_dir: Path) -> guard.CasePlan:
    now = guard.now_utc()
    return guard.CasePlan(
        variant='baseline', fps=256, seconds=60, scenario='passive',
        deadline=now + timedelta(seconds=600),
        job_deadline=now + timedelta(seconds=480),
        cleanup_reserve_seconds=guard.CLEANUP_RESERVE_SECONDS,
        timeout=240, effective_stop=now + timedelta(seconds=240),
        output=root / 'case', guard_dir=guard_dir, module_dir=None,
        manifest=None, argv=())


def job_paths(out: Path, name: str) -> tuple[Path, Path]:
    root = out / name
    root.mkdir(parents=True, exist_ok=True)
    return root / 'stdout.log', root / 'stderr.log'


def check(condition: bool, message: str, evidence: list[str]) -> None:
    if not condition:
        raise AssertionError(message)
    evidence.append(message)


def save_job(output: Path, name: str, result: dict, evidence: list[str]) -> None:
    path = output / name / 'job.json'
    write_json(path, result)
    evidence.append(str(path))


def test_normal_clean(out: Path) -> dict:
    stdout, stderr = job_paths(out, 'normal-clean')
    result = guard.run_job(
        [sys.executable, '-B', '-c', "print('normal-clean', flush=True)"],
        timeout_seconds=20, deadline=guard.now_utc() + timedelta(seconds=60),
        stdout_path=stdout, stderr_path=stderr, residual_grace_seconds=0.5)
    evidence = [str(stdout), str(stderr)]
    save_job(out, 'normal-clean', result, evidence)
    check(result['ok'] is True, 'normal child returned ok', evidence)
    check(result['forced_stop'] is None, 'normal child had no forced stop', evidence)
    check(result['exit_code'] == 0, 'normal child exit code is 0', evidence)
    check(result['job']['active_before_close'] == 0,
          'normal child left zero active job processes', evidence)
    check(result['job']['closed'] is True, 'normal job was closed', evidence)
    return {'detail': 'normal Python child exited; job drained and closed',
            'evidence': evidence}


def test_normal_grandchild_cleanup(out: Path) -> dict:
    stdout, stderr = job_paths(out, 'normal-grandchild')
    pidfile = out / 'normal-grandchild' / 'grandchild.pid'
    code = (
        "import subprocess, sys\n"
        "p = subprocess.Popen([sys.executable, '-c', "
        "'import time; time.sleep(60)'])\n"
        "open(sys.argv[1], 'w').write(str(p.pid))\n"
        "print('parent-exit', flush=True)\n")
    result = guard.run_job(
        [sys.executable, '-B', '-c', code, str(pidfile)],
        timeout_seconds=20, deadline=guard.now_utc() + timedelta(seconds=60),
        stdout_path=stdout, stderr_path=stderr,
        residual_grace_seconds=0.8, termination_grace_seconds=8)
    evidence = [str(stdout), str(stderr), str(pidfile)]
    save_job(out, 'normal-grandchild', result, evidence)
    check(pidfile.is_file(), 'grandchild pid file exists', evidence)
    grandchild = int(pidfile.read_text(encoding='utf-8').strip())
    check(result['exit_code'] == 0, 'parent exit code is 0', evidence)
    check(result['forced_stop'] is not None
          and result['forced_stop']['reason'] == 'residual_after_exit',
          'grandchild was detected after parent exit', evidence)
    check(result['job']['active_before_close'] == 0,
          'job active count reached zero before close', evidence)
    check(guard.wait_pid_gone(grandchild, timeout=5.0) is False,
          'grandchild PID is gone after job cleanup', evidence)
    return {'detail': 'normal parent exit; sleeping grandchild was killed by the job',
            'evidence': evidence, 'grandchild_pid': grandchild}


def test_timeout_tree(out: Path) -> dict:
    stdout, stderr = job_paths(out, 'timeout-tree')
    pidfile = out / 'timeout-tree' / 'tree.pids'
    child_code = (
        "import os, subprocess, sys, time\n"
        "g = subprocess.Popen([sys.executable, '-c', "
        "'import time; time.sleep(60)'])\n"
        "open(sys.argv[1], 'w').write(str(os.getpid()) + ',' + str(g.pid))\n"
        "time.sleep(60)\n")
    parent_code = (
        "import subprocess, sys, time\n"
        "subprocess.Popen([sys.executable, '-c', sys.argv[2], sys.argv[1]])\n"
        "time.sleep(60)\n")
    result = guard.run_job(
        [sys.executable, '-B', '-c', parent_code, str(pidfile), child_code],
        timeout_seconds=3.0, deadline=guard.now_utc() + timedelta(seconds=60),
        stdout_path=stdout, stderr_path=stderr,
        residual_grace_seconds=0.5, termination_grace_seconds=8)
    evidence = [str(stdout), str(stderr), str(pidfile)]
    save_job(out, 'timeout-tree', result, evidence)
    check(result['timed_out'] is True, 'timeout was recorded', evidence)
    check(result['forced_stop'] is not None
          and result['forced_stop']['reason'] == 'timeout',
          'forced stop reason is timeout', evidence)
    check(result['job']['active_before_close'] == 0,
          'timeout job active count reached zero before close', evidence)
    check(pidfile.is_file(), 'child tree wrote its PIDs before timeout', evidence)
    pids = [int(value) for value in pidfile.read_text(encoding='utf-8').split(',')
            if value.strip()]
    for pid in pids:
        check(guard.wait_pid_gone(pid, timeout=5.0) is False,
              'child/grandchild PID %d is gone after timeout' % pid, evidence)
    return {'detail': 'sleeping parent/child/grandchild tree killed at timeout',
            'evidence': evidence, 'tree_pids': pids}


def test_assign_failure(out: Path) -> dict:
    stdout, stderr = job_paths(out, 'assign-failure')
    marker = out / 'assign-failure' / 'resumed.marker'
    code = "import sys\nopen(sys.argv[1], 'w').write('resumed')\n"
    result = guard.run_job(
        [sys.executable, '-B', '-c', code, str(marker)],
        timeout_seconds=10, deadline=guard.now_utc() + timedelta(seconds=60),
        stdout_path=stdout, stderr_path=stderr,
        assign_fn=lambda job, process: False,
        residual_grace_seconds=0.3, termination_grace_seconds=5)
    evidence = [str(stdout), str(stderr), str(marker)]
    save_job(out, 'assign-failure', result, evidence)
    check(result['assign_ok'] is False, 'assign failure was recorded', evidence)
    check(result['resumed'] is False, 'suspended child was never resumed', evidence)
    check(result['forced_stop'] is not None
          and result['forced_stop']['reason'] == 'assign_failed',
          'forced stop reason is assign_failed', evidence)
    check(not marker.exists(), 'child did not execute after assign failure', evidence)
    check(result['pid'] is not None, 'child PID was created then terminated', evidence)
    check(guard.wait_pid_gone(result['pid'], timeout=5.0) is False,
          'failed-assignment child PID is gone', evidence)
    return {'detail': 'injected AssignProcessToJobObject failure terminated the suspended child',
            'evidence': evidence, 'child_pid': result['pid']}


def test_reader_start_failure(out: Path) -> dict:
    stdout, stderr = job_paths(out, 'reader-start-failure')
    marker = out / 'reader-start-failure' / 'resumed.marker'
    code = "import sys\nopen(sys.argv[1], 'w').write('resumed')\n"

    def broken_reader(handle, path, max_bytes):
        raise RuntimeError('injected reader startup failure')

    result = guard.run_job(
        [sys.executable, '-B', '-c', code, str(marker)],
        timeout_seconds=10, deadline=guard.now_utc() + timedelta(seconds=60),
        stdout_path=stdout, stderr_path=stderr,
        start_reader_fn=broken_reader,
        residual_grace_seconds=0.3, termination_grace_seconds=5)
    evidence = [str(stdout), str(stderr), str(marker)]
    save_job(out, 'reader-start-failure', result, evidence)
    check(result['child_created'] is True, 'suspended child was created', evidence)
    check(result['assign_ok'] is False, 'assignment was never reached', evidence)
    check(result['resumed'] is False, 'child was never resumed', evidence)
    check(result['forced_stop'] is not None
          and result['forced_stop']['reason'] == 'pre_assign_exception',
          'reader failure recorded as a pre-assign exception', evidence)
    check('injected reader startup failure' in (result.get('error') or ''),
          'reader failure surfaced in the job error', evidence)
    check(not marker.exists(), 'child never executed after reader failure', evidence)
    check(result['pid'] is not None, 'child PID was created then terminated', evidence)
    check(guard.wait_pid_gone(result['pid'], timeout=5.0) is False,
          'reader-failure child PID is gone (no suspended leftover)', evidence)
    check(result['job'].get('unassigned_child_terminated') is True,
          'unassigned child termination was confirmed', evidence)
    check(result['job'].get('child_pid_gone') is True,
          'unassigned child PID gone was recorded', evidence)
    return {'detail': 'injected reader-start failure still terminated the suspended child',
            'evidence': evidence, 'child_pid': result['pid']}


def test_assign_raises(out: Path) -> dict:
    stdout, stderr = job_paths(out, 'assign-raises')
    marker = out / 'assign-raises' / 'resumed.marker'
    code = "import sys\nopen(sys.argv[1], 'w').write('resumed')\n"

    def broken_assign(job, process):
        raise RuntimeError('injected assign exception')

    result = guard.run_job(
        [sys.executable, '-B', '-c', code, str(marker)],
        timeout_seconds=10, deadline=guard.now_utc() + timedelta(seconds=60),
        stdout_path=stdout, stderr_path=stderr, assign_fn=broken_assign,
        residual_grace_seconds=0.3, termination_grace_seconds=5)
    evidence = [str(stdout), str(stderr), str(marker)]
    save_job(out, 'assign-raises', result, evidence)
    check(result['child_created'] is True, 'suspended child was created', evidence)
    check(result['assign_ok'] is False, 'assignment exception was recorded', evidence)
    check(result['resumed'] is False, 'child was never resumed', evidence)
    check(result['forced_stop'] is not None
          and result['forced_stop']['reason'] == 'pre_assign_exception',
          'assign exception recorded as a pre-assign exception', evidence)
    check('injected assign exception' in (result.get('error') or ''),
          'assign exception surfaced in the job error', evidence)
    check(not marker.exists(), 'child never executed after assign exception', evidence)
    check(result['pid'] is not None, 'child PID was created then terminated', evidence)
    check(guard.wait_pid_gone(result['pid'], timeout=5.0) is False,
          'assign-exception child PID is gone (no suspended leftover)', evidence)
    check(result['job'].get('unassigned_child_terminated') is True,
          'unassigned child termination was confirmed', evidence)
    check(result['job'].get('child_pid_gone') is True,
          'unassigned child PID gone was recorded', evidence)
    return {'detail': 'assign_fn exception still terminated the suspended child',
            'evidence': evidence, 'child_pid': result['pid']}


def test_deadline_refusal(out: Path) -> dict:
    now = guard.now_utc()
    args = argparse.Namespace(
        variant='baseline', fps=256, seconds=60, scenario='passive',
        deadline_utc=(now + timedelta(seconds=30)).strftime('%Y-%m-%dT%H:%M:%SZ'),
        timeout=None, output=out / 'deadline-never-case', guard_dir=None,
        module_dir=None, candidate_manifest=None)
    refused = False
    message = ''
    try:
        guard.build_plan(args, current=now)
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'deadline with only 30 seconds was refused', evidence)
    check(not (out / 'deadline-never-case').exists(),
          'deadline refusal created no case output', evidence)
    return {'detail': 'build_plan refused an insufficient UTC deadline',
            'evidence': evidence}


def test_fixed_argv(out: Path) -> dict:
    now = guard.now_utc().replace(microsecond=0)
    absolute_text = (now + timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ')
    absolute = guard.parse_utc(absolute_text)
    job_text = guard.iso(absolute - timedelta(seconds=guard.CLEANUP_RESERVE_SECONDS))
    output = out / 'fixed-argv-case'
    args = argparse.Namespace(
        variant='baseline', fps=256, seconds=60, scenario='passive',
        deadline_utc=absolute_text, timeout=None, output=output,
        guard_dir=None, module_dir=None, candidate_manifest=None)
    plan = guard.build_plan(args, current=now)
    expected = (
        str(Path(sys.executable).resolve()), '-B', '-X', 'utf8',
        str(HERE / 'run.py'), '--variant', 'baseline', '--fps', '256',
        '--seconds', '60', '--scenario', 'passive', '--deadline-utc',
        job_text, '--output', str(output.resolve()))
    evidence = [str(plan.argv), job_text]
    check(plan.argv == expected, 'guard argv is the exact fixed run.py argv', evidence)
    check(guard.iso(plan.job_deadline) == job_text,
          'run.py receives the cleanup-reserved job deadline', evidence)
    check(plan.cleanup_reserve_seconds == guard.CLEANUP_RESERVE_SECONDS,
          'plan records the cleanup reserve', evidence)
    forbidden = ('--server-package', '--move-role', '--python',
                 '--host-client', '--guest-client')
    check(not [token for token in forbidden if token in plan.argv],
          'fixed argv contains no path/tool overrides', evidence)
    check(not output.exists(), 'planning did not create the case directory', evidence)
    return {'detail': 'baseline plan generates the fixed sibling run.py argv only',
            'evidence': evidence}


def test_cleanup_reserve_refused(out: Path) -> dict:
    now = guard.now_utc().replace(microsecond=0)
    deadline_text = (now + timedelta(seconds=350)).strftime('%Y-%m-%dT%H:%M:%SZ')
    args = argparse.Namespace(
        variant='baseline', fps=256, seconds=60, scenario='passive',
        deadline_utc=deadline_text, timeout=None,
        output=out / 'reserve-never-case', guard_dir=None,
        module_dir=None, candidate_manifest=None)
    refused = False
    message = ''
    try:
        guard.build_plan(args, current=now)
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'a deadline without the cleanup reserve was refused', evidence)
    check('cleanup reserve' in message, 'refusal names the cleanup reserve', evidence)
    return {'detail': 'build_plan refused a deadline that cannot cover cleanup',
            'evidence': evidence}


def test_post_backup_deadline_refused(out: Path) -> dict:
    now = guard.now_utc().replace(microsecond=0)
    deadline_text = (now + timedelta(seconds=360)).strftime('%Y-%m-%dT%H:%M:%SZ')
    args = argparse.Namespace(
        variant='baseline', fps=256, seconds=60, scenario='passive',
        deadline_utc=deadline_text, timeout=None,
        output=out / 'post-backup-never-case', guard_dir=None,
        module_dir=None, candidate_manifest=None)
    plan = guard.build_plan(args, current=now)
    later = now + timedelta(seconds=100)
    refused = False
    message = ''
    try:
        guard.confirm_launch_window(plan, current=later)
    except guard.LaunchWindowRefused as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'a simulated 100 s backup delay refused launch', evidence)
    check('cleanup reserve' in message, 'refusal names the cleanup reserve', evidence)
    check(not (out / 'post-backup-never-case').exists(),
          'post-backup refusal created no case output', evidence)
    return {'detail': 'post-backup launch-window check refused before any job start',
            'evidence': evidence}


def test_candidate_manifest_required(out: Path) -> dict:
    now = guard.now_utc()
    args = argparse.Namespace(
        variant='candidate', fps=256, seconds=60, scenario='passive',
        deadline_utc=(now + timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ'),
        timeout=None, output=out / 'candidate-never-case', guard_dir=None,
        module_dir=None, candidate_manifest=None)
    refused = False
    message = ''
    try:
        guard.build_plan(args, current=now)
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'candidate without a Root manifest was refused', evidence)
    check('candidate requires' in message, 'refusal explains the missing candidate input',
          evidence)
    return {'detail': 'candidate plan refused without module dir and manifest',
            'evidence': evidence}


def test_bounded_log(out: Path) -> dict:
    stdout, stderr = job_paths(out, 'bounded-log')
    code = "import sys; sys.stdout.write('x' * 2000000); sys.stdout.flush()"
    result = guard.run_job(
        [sys.executable, '-B', '-c', code], timeout_seconds=20,
        deadline=guard.now_utc() + timedelta(seconds=60),
        stdout_path=stdout, stderr_path=stderr, max_log_bytes=64 * 1024,
        residual_grace_seconds=0.3)
    evidence = [str(stdout), str(stderr)]
    save_job(out, 'bounded-log', result, evidence)
    stats = result['logs']['stdout']
    check(result['exit_code'] == 0, 'bounded-log child exited 0', evidence)
    check(stdout.stat().st_size == 64 * 1024,
          'stdout log is capped at 64 KiB', evidence)
    check(stats['truncated'] is True, 'stdout truncation was recorded', evidence)
    check(stats['total_bytes'] >= 2000000,
          'reader drained the full child output after the cap', evidence)
    return {'detail': 'case stdout is bounded while the pipe is drained',
            'evidence': evidence, 'written_bytes': stdout.stat().st_size}


def test_cli_deadline_refusal(out: Path) -> dict:
    now = guard.now_utc()
    deadline = (now + timedelta(seconds=30)).strftime('%Y-%m-%dT%H:%M:%SZ')
    case = out / 'cli-never-case'
    guard_dir = out / 'cli-never-case-guard'
    command = [
        sys.executable, '-B', '-X', 'utf8', str(HERE / 'guard.py'),
        '--variant', 'baseline', '--fps', '256', '--seconds', '60',
        '--scenario', 'passive', '--deadline-utc', deadline,
        '--output', str(case),
    ]
    stdout = out / 'cli-deadline-stdout.log'
    stderr = out / 'cli-deadline-stderr.log'
    process = subprocess.run(command, capture_output=True, timeout=60,
                             creationflags=subprocess.CREATE_NO_WINDOW)
    stdout.write_bytes(process.stdout)
    stderr.write_bytes(process.stderr)
    evidence = [str(stdout), str(stderr)]
    check(process.returncode == 2, 'guard CLI exited 2 for a short deadline', evidence)
    check(not case.exists(), 'CLI refusal created no case output', evidence)
    check(not guard_dir.exists(), 'CLI refusal created no guard directory', evidence)
    return {'detail': 'guard CLI refused before lab access or child creation',
            'evidence': evidence, 'returncode': process.returncode}


def test_unknown_lab(out: Path) -> dict:
    temp_root = Path(tempfile.mkdtemp(prefix='qqt-guard-unknown-lab-', dir=out))
    try:
        refused = False
        message = ''
        try:
            guard.preflight_lab(policy=guard.LAB_POLICY, lab_root=temp_root,
                                scan_processes=False)
        except guard.GuardRefusal as error:
            refused = True
            message = str(error)
        evidence = [message]
        check(refused, 'a lab outside the owned root was refused', evidence)
        check('unknown lab root' in message, 'refusal names the unknown lab', evidence)
        return {'detail': 'unknown lab root refused before hashing or process scan',
                'evidence': evidence}
    finally:
        pass


def _fake_lab_case(out: Path, name: str):
    root = Path(tempfile.mkdtemp(prefix='qqt-guard-%s-' % name, dir=out))
    info = build_fake_lab(root)
    return root, info


def test_wrong_client_hash(out: Path) -> dict:
    root, info = _fake_lab_case(out, 'bad-hash')
    policy = fake_policy(root, info, client_sha='0' * 64)
    refused = False
    message = ''
    try:
        guard.preflight_lab(policy=policy, scan_processes=False)
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'a wrong Client.exe hash was refused', evidence)
    check('Client.exe SHA mismatch' in message,
          'refusal names the Client.exe hash mismatch', evidence)
    return {'detail': 'wrong Client.exe hash refused in a disposable temp lab',
            'evidence': evidence}


def test_fixture_noninteger_pid_refused(out: Path) -> dict:
    root, info = _fake_lab_case(out, 'bad-fixture-pid')
    policy = fake_policy(root, info)
    fixture_path = root / 'host/.qqt-isolated-ui-fixture.json'
    fixture = json.loads(fixture_path.read_text(encoding='utf-8'))
    fixture['pid'] = False
    write_json(fixture_path, fixture)
    refused = False
    message = ''
    try:
        guard.preflight_lab(policy=policy, scan_processes=False)
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'a non-integer fixture pid was refused', evidence)
    check('pid must be exactly 0' in message,
          'refusal names the fixture pid requirement', evidence)
    return {'detail': 'boolean fixture pid refused before any launch',
            'evidence': evidence}


def test_unknown_pair(out: Path) -> dict:
    root, info = _fake_lab_case(out, 'unknown-pair')
    policy = fake_policy(root, info, known_pairs={})
    refused = False
    message = ''
    try:
        guard.preflight_lab(policy=policy, scan_processes=False)
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'an unknown pyd/core pair was refused', evidence)
    check('unknown pair' in message, 'refusal names the unknown pair', evidence)
    return {'detail': 'unknown pyd/core pair refused in a disposable temp lab',
            'evidence': evidence}


def _blocked_restore_case(out: Path, name: str, job_result: dict, scan_fn) -> dict:
    root, info = _fake_lab_case(out, name)
    policy = fake_policy(root, info)
    preflight = guard.preflight_lab(policy=policy, scan_processes=False)
    guard_dir = out / (name + '-guard')
    guard_dir.mkdir()
    backup = guard.backup_allowed(policy, guard_dir, preflight)
    target = root / 'host/runtime/client-patched/config/GameCFG.ini'
    original = target.read_bytes()
    modified = b'modified-by-synthetic-driver\n'
    target.write_bytes(modified)
    report: dict = {}
    restore = guard._record_restore(
        report, make_fake_plan(root, guard_dir), backup, preflight, job_result,
        policy=policy, scan_fn=scan_fn)
    pending = json.loads((guard_dir / 'pending-restore.json').read_text(encoding='utf-8'))
    gate = json.loads((guard_dir / 'restore-gate.json').read_text(encoding='utf-8'))
    return {'root': root, 'policy': policy, 'guard_dir': guard_dir,
            'target': target, 'original': original, 'modified': modified,
            'report': report, 'restore': restore, 'pending': pending,
            'gate': gate}


def test_restore_blocks_active_job(out: Path) -> dict:
    job_result = {
        'child_created': True, 'pid': 4242, 'exit_code': 1,
        'job': {'created': True, 'assigned': True, 'closed': True,
                'active_before_close': 1,
                'zero_confirmed_before_close': False,
                'close_with_active_processes': False,
                'active_after_terminate': 1},
    }
    case = _blocked_restore_case(
        out, 'restore-active-job', job_result,
        scan_fn=lambda policy: {'matches': [], 'unreadable': []})
    evidence = [str(case['guard_dir'] / 'restore-gate.json'),
                str(case['guard_dir'] / 'pending-restore.json')]
    check(case['restore'] is None, 'active job blocked restore', evidence)
    check(case['target'].read_bytes() == case['modified'],
          'blocked restore did not write the modified lab file', evidence)
    check(case['pending']['status'] == 'blocked',
          'pending restore remained blocked', evidence)
    check(any('active_before_close' in reason
              for reason in case['pending']['block_reasons']),
          'block reason includes active job accounting', evidence)
    check(case['report'].get('restore_blocked') is True,
          'report records the blocked restore', evidence)
    return {'detail': 'active job accounting blocked restore without lab writes',
            'evidence': evidence}


def test_restore_blocks_unknown_own_image(out: Path) -> dict:
    job_result = {
        'child_created': True, 'pid': 4243, 'exit_code': 0,
        'job': {'created': True, 'assigned': True, 'closed': True,
                'active_before_close': 0,
                'zero_confirmed_before_close': True,
                'close_with_active_processes': False,
                'active_after_terminate': 0},
    }

    def unknown_scan(policy):
        raise RuntimeError('injected unknown own-image scan')

    case = _blocked_restore_case(out, 'restore-unknown-image', job_result,
                                 scan_fn=unknown_scan)
    evidence = [str(case['guard_dir'] / 'restore-gate.json'),
                str(case['guard_dir'] / 'pending-restore.json')]
    check(case['restore'] is None, 'unknown own-image state blocked restore', evidence)
    check(case['target'].read_bytes() == case['modified'],
          'unknown-state restore did not write the modified lab file', evidence)
    check(case['pending']['status'] == 'blocked',
          'pending restore remained blocked for unknown state', evidence)
    check(any('own_image_scan_error' in reason
              for reason in case['pending']['block_reasons']),
          'block reason includes the unknown own-image scan', evidence)
    check(case['report'].get('restore_blocked') is True,
          'report records the unknown-state block', evidence)
    return {'detail': 'unknown own-image state blocked restore without lab writes',
            'evidence': evidence}


def test_restore_gate_clean_passes(out: Path) -> dict:
    job_result = {
        'child_created': True, 'pid': 4244, 'exit_code': 0,
        'job': {'created': True, 'assigned': True, 'closed': True,
                'active_before_close': 0,
                'zero_confirmed_before_close': True,
                'close_with_active_processes': False,
                'active_after_terminate': 0},
    }
    case = _blocked_restore_case(
        out, 'restore-clean-job', job_result,
        scan_fn=lambda policy: {'matches': [], 'unreadable': []})
    evidence = [str(case['guard_dir'] / 'restore-gate.json'),
                str(case['guard_dir'] / 'restore.json')]
    check(case['restore'] is not None and case['restore'].get('ok') is True,
          'confirmed-zero clean job allowed restore', evidence)
    check(case['target'].read_bytes() == case['original'],
          'clean-gate restore put the modified file back', evidence)
    check(case['pending']['status'] == 'completed',
          'pending restore was marked completed after a clean gate', evidence)
    return {'detail': 'confirmed-zero job plus clean own-image scan allowed restore',
            'evidence': evidence}


def test_static_safety(out: Path) -> dict:
    source = (HERE / 'guard.py').read_text(encoding='utf-8')
    forbidden = ('taskkill', 'SetForegroundWindow', 'SendInput', 'keybd_event',
                 'shell=True', 'CREATE_BREAKAWAY_FROM_JOB', 'BREAKAWAY')
    hits = [token for token in forbidden if token in source]
    required = ('CREATE_SUSPENDED', 'CREATE_NO_WINDOW',
                'BELOW_NORMAL_PRIORITY_CLASS',
                'JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE',
                'AssignProcessToJobObject', 'ResumeThread',
                'TerminateJobObject', 'QueryInformationJobObject')
    missing = [token for token in required if token not in source]
    evidence = []
    check(not hits, 'guard.py has no forbidden termination/input tokens: %s' % hits,
          evidence)
    check(not missing, 'guard.py contains the required Job Object primitives', evidence)
    assign_at = source.index('_assign_process_to_job(job, process_handle)')
    resume_at = source.index('resume_result = kernel32.ResumeThread')
    check(assign_at < resume_at, 'assignment code precedes resume code', evidence)
    parser_start = source.index('def _parser()')
    parser_source = source[parser_start:]
    disallowed = ('--server-package', '--python', '--host-client',
                  '--guest-client', '--move-role')
    check(not [token for token in disallowed if token in parser_source],
          'guard CLI exposes no path/tool override arguments', evidence)
    check('subprocess.run' not in source,
          'guard.py does not use subprocess.run for the driver', evidence)
    report = out / 'static-safety.txt'
    write_text(report, '\n'.join([
        'forbidden_hits=' + repr(hits),
        'missing_required=' + repr(missing),
        'assign_before_resume=' + str(assign_at < resume_at),
    ]) + '\n')
    evidence.append(str(report))
    return {'detail': 'static safety tokens and fixed-argv boundaries checked',
            'evidence': evidence}


def _qa_lab_case(out: Path, name: str, *, translator: bool = False):
    """Temp lab at <root>/native-lab + a sibling <root>/candidate pair tree.

    The layout mirrors production (lab and candidate are siblings), so the QA
    admission's candidate-tree rule is exercised as it really is.
    """
    root = Path(tempfile.mkdtemp(prefix='qqt-guard-qa-%s-' % name, dir=out))
    lab = root / 'native-lab'
    lab.mkdir()
    info = build_fake_lab(lab)
    for role in ('host', 'guest'):
        client_root = lab / role / 'runtime/client-patched'
        (client_root / 'd3d8.dll').write_bytes(b'fake-original-scaler!!')
        if translator:
            (client_root / 'qqt-private-d3d8to9.dll').write_bytes(
                b'fake-existing-translator')
    scaler_sha = sha256_bytes((lab / 'host/runtime/client-patched/d3d8.dll')
                              .read_bytes())
    info['scaler_sha'] = scaler_sha
    pair = root / 'candidate' / 'qa-pair-synthetic'
    pair.mkdir(parents=True)
    blobs = {'qqtfeatures.pyd': b'qa-pyd' * 32,
             'qqt-launcher-core.exe': b'qa-core' * 32,
             'd3d8.dll': b'qa-scaler' * 32,
             'qqt-private-d3d8to9.dll': b'qa-translator' * 32}
    for blob_name, blob in blobs.items():
        (pair / blob_name).write_bytes(blob)
    write_json(pair / 'catalog.json', [
        {'path': 'qqtfeatures.pyd',
         'sha256': sha256_bytes(blobs['qqtfeatures.pyd'])},
        {'path': 'd3d8.dll', 'sha256': sha256_bytes(blobs['d3d8.dll'])},
        {'path': 'qqt-private-d3d8to9.dll',
         'sha256': sha256_bytes(blobs['qqt-private-d3d8to9.dll'])},
    ])
    policy = guard.LabPolicy(
        lab_root=lab, tree=root / 'tree', audit_root=root / 'audit',
        client_sha=info['client_sha'], login_sha=info['login_sha'],
        ui_helper_sha=info['ui_sha'],
        known_pairs={(info['pyd_sha'], info['core_sha']): 'fake-pair'},
        lab_original_scaler_sha=scaler_sha,
        qa_known_pyds={sha256_bytes(blobs['qqtfeatures.pyd']):
                       'af-formal-baseline'})
    admission = {
        'schema': 'qqt-root-qa-renderer-admission-v1',
        'purpose': 'private-renderer-exploration',
        'formal_version': '1.31',
        'client_compatibility': 10,
        'client_sha256': info['client_sha'],
        'login_helper_sha256': info['login_sha'],
        'ui_helper_sha256': info['ui_sha'],
        'source_dir': str(pair),
        'source_scope': 'task-candidate-qa-pair-only',
        'graphics_scope': 'qa-only',
        'pyd': {'file': 'qqtfeatures.pyd',
                'sha256': sha256_bytes(blobs['qqtfeatures.pyd']),
                'size': len(blobs['qqtfeatures.pyd'])},
        'core': {'file': 'qqt-launcher-core.exe',
                 'sha256': sha256_bytes(blobs['qqt-launcher-core.exe']),
                 'size': len(blobs['qqt-launcher-core.exe'])},
        'scaler': {'file': 'd3d8.dll',
                   'sha256': sha256_bytes(blobs['d3d8.dll']),
                   'size': len(blobs['d3d8.dll'])},
        'translator': {'file': 'qqt-private-d3d8to9.dll',
                       'sha256': sha256_bytes(blobs['qqt-private-d3d8to9.dll']),
                       'size': len(blobs['qqt-private-d3d8to9.dll'])},
    }
    return {'root': root, 'lab': lab, 'info': info, 'policy': policy,
            'pair': pair, 'admission': admission}


def test_qa_preflight_requires_admission(out: Path) -> dict:
    case = _qa_lab_case(out, 'no-admission')
    policy = case['policy']
    evidence = []
    preflight = guard.preflight_lab(policy=policy, scan_processes=False)
    files = [row['label'] for row in preflight['files']]
    check('qa-scaler' not in files and 'qa-translator' not in files,
          'normal preflight does not add the QA graphics rows', evidence)
    check(len(files) == 20,
          'normal preflight keeps the ten rows per role', evidence)
    return {'detail': 'QA graphics rows appear only with a parsed admission',
            'evidence': evidence}


def test_qa_preflight_graphics_ready(out: Path) -> dict:
    case = _qa_lab_case(out, 'ready')
    policy = case['policy']
    admission = dict(case['admission'])
    evidence = []
    preflight = guard.preflight_lab(policy=policy, scan_processes=False,
                                    qa_admission=admission)
    files = [row['label'] for row in preflight['files']]
    check('qa-scaler' in files and 'qa-translator' in files,
          'QA preflight adds exactly the two graphics rows', evidence)
    check(preflight['qa_renderer']['purpose'] == 'private-renderer-exploration',
          'preflight records the QA purpose', evidence)
    scaler = [row for row in preflight['files']
              if row['label'] == 'qa-scaler' and row['role'] == 'host'][0]
    translator = [row for row in preflight['files']
                  if row['label'] == 'qa-translator' and row['role'] == 'host'][0]
    check(scaler['exists'] is True, 'host scaler row is backed up', evidence)
    check(translator['exists'] is False,
          'absent translator row is recorded as not existing', evidence)
    (case['lab'] / 'host/runtime/client-patched/d3d8.dll').write_bytes(
        b'unknown-scaler-bytes')
    refused = False
    try:
        guard.preflight_lab(policy=policy, scan_processes=False,
                            qa_admission=admission)
    except guard.GuardRefusal:
        refused = True
    check(refused, 'a non-original lab scaler refused a QA case', evidence)
    return {'detail': 'QA preflight allowlist/readiness checks behave as designed',
            'evidence': evidence}


def test_qa_preflight_refuses_existing_translator(out: Path) -> dict:
    case = _qa_lab_case(out, 'translator', translator=True)
    refused = False
    message = ''
    try:
        guard.preflight_lab(policy=case['policy'], scan_processes=False,
                            qa_admission=dict(case['admission']))
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    evidence = [message]
    check(refused, 'a lab that already has a translator refused a QA case',
          evidence)
    check('translator already exists' in message,
          'refusal names the existing translator', evidence)
    return {'detail': 'QA preflight refused a pre-existing translator',
            'evidence': evidence}


def test_qa_restore_roundtrip(out: Path) -> dict:
    case = _qa_lab_case(out, 'roundtrip')
    policy = case['policy']
    root = case['lab']
    admission = dict(case['admission'])
    preflight = guard.preflight_lab(policy=policy, scan_processes=False,
                                    qa_admission=admission)
    guard_dir = out / 'qa-roundtrip-guard'
    guard_dir.mkdir()
    backup = guard.backup_allowed(policy, guard_dir, preflight)
    scaler = root / 'host/runtime/client-patched/d3d8.dll'
    translator = root / 'host/runtime/client-patched/qqt-private-d3d8to9.dll'
    original = scaler.read_bytes()
    scaler.write_bytes(b'qa-installed-scaler')
    translator.write_bytes(b'qa-installed-translator')
    restore = guard.restore_allowed(
        policy, guard_dir, backup, preflight,
        scan_fn=lambda policy: {'matches': [], 'unreadable': []})
    evidence = [str(guard_dir / 'restore.json')]
    check(restore['ok'] is True, 'QA four-module restore verified', evidence)
    check(scaler.read_bytes() == original,
          'original scaler restored byte for byte', evidence)
    check(not os.path.lexists(translator),
          'absent translator was removed by exact file unlink', evidence)
    labels = [row['label'] for row in restore['files']]
    check('qa-scaler' in labels and 'qa-translator' in labels,
          'restore covered both QA graphics rows', evidence)
    return {'detail': 'QA backup/install/restore four-module roundtrip passed',
            'evidence': evidence}


def test_qa_flag_refusals(out: Path) -> dict:
    now = guard.now_utc().replace(microsecond=0)
    absolute = (now + timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ')
    evidence = []
    args = argparse.Namespace(
        variant='baseline', fps=256, seconds=60, scenario='passive',
        deadline_utc=absolute, timeout=None, output=out / 'qa-never-1',
        guard_dir=None, module_dir=out / 'candidate',
        candidate_manifest=None,
        qa_renderer_manifest=out / 'MISSING-ROOT-QA-ADMISSION.json')
    refused = False
    try:
        guard.build_plan(args, current=now)
    except guard.GuardRefusal:
        refused = True
    check(refused, 'a missing QA manifest was refused', evidence)
    check(not (out / 'qa-never-1').exists(),
          'QA manifest refusal created no case output', evidence)
    case = _qa_lab_case(out, 'ds')
    ds = case['pair'] / 'DS-PAIR-REVIEW.json'
    write_json(ds, {'schema': 'qqt-ds-pair-review-v1',
                    'not_root_admission': True})
    refused = False
    try:
        guard.build_plan(argparse.Namespace(
            variant='baseline', fps=256, seconds=60, scenario='passive',
            deadline_utc=absolute, timeout=None, output=out / 'qa-never-2',
            guard_dir=None, module_dir=case['pair'], candidate_manifest=None,
            qa_renderer_manifest=ds), current=now)
    except guard.GuardRefusal:
        refused = True
    check(refused, 'a DS pair review alone was refused as QA authority',
          evidence)
    check(not (out / 'qa-never-2').exists(),
          'DS refusal created no case output', evidence)
    return {'detail': 'QA flag refuses a missing admission and a DS-only review',
            'evidence': evidence}


def test_qa_desktop_gate(out: Path) -> dict:
    """QA mode must refuse unless the actual thread desktop is owned.

    This is a read-only identity check.  A synthetic impossible expected name
    proves the gate fails closed without creating a desktop or launching
    anything; on a normal input desktop the plain call must also refuse.
    """
    evidence = []
    refused = False
    message = ''
    try:
        guard.require_qa_desktop  # must exist and be importable
        import os as _os
        previous = _os.environ.get('QQT_PEERLAB_DESKTOP_NAME')
        _os.environ['QQT_PEERLAB_DESKTOP_NAME'] = (
            'QQT.PeerLab.20261114.SYNTHETIC-NEVER-CREATED')
        try:
            guard.require_qa_desktop()
        finally:
            if previous is None:
                _os.environ.pop('QQT_PEERLAB_DESKTOP_NAME', None)
            else:
                _os.environ['QQT_PEERLAB_DESKTOP_NAME'] = previous
    except guard.GuardRefusal as error:
        refused = True
        message = str(error)
    check(refused, 'QA desktop gate refused a non-owned desktop', evidence)
    check('owned hidden desktop' in message or 'desktop' in message,
          'refusal names the desktop requirement', evidence)
    source = (HERE / 'guard.py').read_text(encoding='utf-8')
    check('SwitchDesktop' not in source and 'SetThreadDesktop' not in source,
          'guard QA gate never switches or reassigns a desktop', evidence)
    check('require_owned_desktop' in source,
          'guard QA gate reuses the reviewed owned-desktop check', evidence)
    return {'detail': 'QA desktop gate failed closed without any desktop change',
            'evidence': evidence}


def test_qa_baseline_argv_forwards_module_dir(out: Path) -> dict:
    """A QA baseline plan must forward --module-dir to the child.

    Real build_plan call (no process is started): the QA baseline case needs
    its admitted source directory in the child argv, otherwise run.py would
    fall back to the default AF directory and the QA core would never install.
    """
    case = _qa_lab_case(out, 'argv')
    policy = case['policy']
    pair = case['pair']
    admission = _write_qa_admission(case)
    now = guard.now_utc().replace(microsecond=0)
    absolute = (now + timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ')
    plan = guard.build_plan(
        argparse.Namespace(
            variant='baseline', fps=256, seconds=60, scenario='passive',
            deadline_utc=absolute, timeout=None,
            output=case['root'] / 'audit' / 'qa-argv-case',
            guard_dir=None, module_dir=pair, candidate_manifest=None,
            qa_renderer_manifest=admission),
        policy=policy, current=now)
    evidence = [str(plan.argv)]
    argv = list(plan.argv)
    check('--module-dir' in argv,
          'QA baseline child argv contains --module-dir', evidence)
    check(argv[argv.index('--module-dir') + 1] == str(pair.resolve()),
          'QA baseline child argv names the admitted QA source directory',
          evidence)
    check('--candidate-manifest' not in argv,
          'QA baseline child argv has no candidate manifest', evidence)
    check(argv[-2:] == ['--qa-renderer-manifest', str(admission.resolve())]
          or '--qa-renderer-manifest' in argv,
          'QA baseline child argv forwards the QA admission', evidence)
    check(plan.qa_admission is not None
          and plan.qa_admission['purpose'] == 'private-renderer-exploration',
          'plan carries the parsed QA admission', evidence)
    check(plan.module_dir == pair.resolve(),
          'plan records the QA module directory', evidence)
    # The non-QA baseline argv must stay byte-identical to the old shape.
    plain = guard.build_plan(
        argparse.Namespace(
            variant='baseline', fps=256, seconds=60, scenario='passive',
            deadline_utc=absolute, timeout=None,
            output=case['root'] / 'audit' / 'plain-argv-case',
            guard_dir=None, module_dir=None, candidate_manifest=None,
            qa_renderer_manifest=None),
        policy=policy, current=now)
    check('--module-dir' not in plain.argv
          and '--qa-renderer-manifest' not in plain.argv,
          'normal baseline argv still has no module/QA arguments', evidence)
    return {'detail': 'QA baseline argv forwards --module-dir and the '
                      'admission; normal argv unchanged',
            'evidence': evidence}


def test_qa_virtual_input_flag_forwarded(out: Path) -> dict:
    """desktop->guard->run.py must forward the explicit QA virtual input flag.

    Real build_plan call (no process/desktop is started).  The child run.py
    still re-checks admission kind, desktop, scenario and actor before any arm.
    """
    case = _qa_lab_case(out, 'virtual')
    policy = case['policy']
    pair = case['pair']
    admission = _write_qa_admission(case)
    now = guard.now_utc().replace(microsecond=0)
    absolute = (now + timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ')
    plan = guard.build_plan(
        argparse.Namespace(
            variant='baseline', fps=256, seconds=60, scenario='move-probe',
            deadline_utc=absolute, timeout=None,
            output=case['root'] / 'audit' / 'qa-virtual-case',
            guard_dir=None, module_dir=pair, candidate_manifest=None,
            qa_renderer_manifest=admission, qa_virtual_input=True),
        policy=policy, current=now)
    evidence = [str(plan.argv)]
    check('--qa-virtual-input' in plan.argv,
          'explicit QA virtual input flag is forwarded to run.py', evidence)
    check(plan.argv.count('--qa-virtual-input') == 1,
          'the flag appears exactly once', evidence)
    plain = guard.build_plan(
        argparse.Namespace(
            variant='baseline', fps=256, seconds=60, scenario='move-probe',
            deadline_utc=absolute, timeout=None,
            output=case['root'] / 'audit' / 'qa-virtual-off-case',
            guard_dir=None, module_dir=pair, candidate_manifest=None,
            qa_renderer_manifest=admission),
        policy=policy, current=now)
    check('--qa-virtual-input' not in plain.argv,
          'without the flag no virtual input token reaches run.py', evidence)
    return {'detail': 'guard forwards --qa-virtual-input only when requested',
            'evidence': evidence}


def test_qa_probe_ms_forwarding(out: Path) -> dict:
    """The optional QA probe TTL is forwarded once and never without the flag.

    Real build_plan calls only (no process/desktop is started).  An explicit
    900 ms value means one 900 ms virtual-input chunk per move-loop leg
    instead of three 300 ms chunks; omitting it keeps the old child argv.
    """
    case = _qa_lab_case(out, 'probe-ms')
    policy = case['policy']
    pair = case['pair']
    admission = _write_qa_admission(case)
    now = guard.now_utc().replace(microsecond=0)
    absolute = (now + timedelta(hours=1)).strftime('%Y-%m-%dT%H:%M:%SZ')
    evidence = []

    def plan(name: str, **overrides) -> guard.CasePlan:
        values = dict(
            variant='baseline', fps=256, seconds=60, scenario='move-loop',
            deadline_utc=absolute, timeout=None,
            output=case['root'] / 'audit' / name, guard_dir=None,
            module_dir=pair, candidate_manifest=None,
            qa_renderer_manifest=admission, qa_virtual_input=True,
            probe_ms=900)
        values.update(overrides)
        return guard.build_plan(argparse.Namespace(**values), policy=policy,
                                current=now)

    explicit = plan('qa-probe-900')
    evidence.append(str(explicit.argv))
    check(explicit.argv.count('--probe-ms') == 1,
          'explicit --probe-ms appears exactly once in the child argv',
          evidence)
    check(explicit.argv[explicit.argv.index('--probe-ms') + 1] == '900',
          'explicit probe TTL 900 is forwarded verbatim', evidence)
    check(explicit.probe_ms == 900, 'plan records the explicit probe TTL',
          evidence)
    omitted = plan('qa-probe-omitted', probe_ms=None)
    check('--probe-ms' not in omitted.argv,
          'omitting --probe-ms keeps the old child argv unchanged', evidence)
    check(omitted.probe_ms is None, 'plan records no probe override', evidence)
    check(omitted.argv.count('--qa-virtual-input') == 1,
          'the omitted case still forwards the QA virtual input flag once',
          evidence)
    for value in (49, 1001, -5):
        name = 'qa-probe-refused-%d' % value
        refused = False
        try:
            plan(name, probe_ms=value)
        except guard.GuardRefusal as error:
            refused = True
            check('--probe-ms must stay in 50..1000' in str(error),
                  'out-of-range probe %d names the 50..1000 range' % value,
                  evidence)
        check(refused, 'out-of-range probe %d was refused' % value, evidence)
        check(not (case['root'] / 'audit' / name).exists(),
              'probe refusal %d created no case output' % value, evidence)
    refused = False
    try:
        plan('qa-probe-no-flag', qa_virtual_input=False)
    except guard.GuardRefusal as error:
        refused = True
        check('--probe-ms requires explicit --qa-virtual-input' in str(error),
              'a probe value without the QA flag names the missing flag', evidence)
    check(refused, 'an explicit probe without --qa-virtual-input was refused',
          evidence)
    check(not (case['root'] / 'audit' / 'qa-probe-no-flag').exists(),
          'missing-flag refusal created no case output', evidence)
    return {'detail': 'probe TTL forwarded once; omission and refusals checked '
                      'before any process launch',
            'evidence': evidence}


def _write_qa_admission(case: dict) -> Path:
    """Write a schema-valid synthetic admission file for the temp lab.

    No real Root admission is produced: the digests are synthetic stand-ins
    under the temp candidate tree, and the file exists only under audit tests.
    """
    pair = case['pair']
    info = case['info']
    scaler_sha = sha256_bytes((case['lab'] / 'host/runtime/client-patched/d3d8.dll')
                              .read_bytes())
    pyd = pair / 'qqtfeatures.pyd'
    core = pair / 'qqt-launcher-core.exe'
    scaler = pair / 'd3d8.dll'
    translator = pair / 'qqt-private-d3d8to9.dll'
    native = pair / 'NATIVE-REFERENCE.json'
    write_json(native, {
        'schema': 'qqt-qa-renderer-pair-review-v1',
        'qa_purpose': 'private-renderer-exploration',
        'not_root_admission': False,
        'catalog_changed_rows': ['qqtfeatures.pyd', 'd3d8.dll'],
        'catalog_added_rows': ['qqt-private-d3d8to9.dll'],
        'frozen_inputs_count': 511,
        'frozen_inputs_verified': True,
        'artifacts': {
            'pyd_sha256': sha256_file(pyd),
            'core_sha256': 'c' * 64,
            'scaler_sha256': sha256_file(scaler),
            'translator_sha256': sha256_file(translator),
            'catalog_sha256': sha256_file(pair / 'catalog.json'),
        },
    })
    review = pair / 'PAIR-REVIEW.json'
    write_json(review, {
        'schema': 'qqt-qa-renderer-pair-review-v1',
        'qa_purpose': 'private-renderer-exploration',
        'catalog_changed_rows': ['qqtfeatures.pyd', 'd3d8.dll'],
        'catalog_added_rows': ['qqt-private-d3d8to9.dll'],
        'frozen_inputs_count': 511,
        'frozen_inputs_verified': True,
        'artifacts': {
            'pyd_sha256': sha256_file(pyd),
            'core_sha256': sha256_file(core),
            'scaler_sha256': sha256_file(scaler),
            'translator_sha256': sha256_file(translator),
            'catalog_sha256': sha256_file(pair / 'catalog.json'),
        },
    })
    value = {
        'schema': 'qqt-root-qa-renderer-admission-v1',
        'created_utc': guard.utc_now(),
        'purpose': 'private-renderer-exploration',
        'formal_version': '1.31',
        'client_compatibility': 10,
        'client_sha256': info['client_sha'],
        'login_helper_sha256': info['login_sha'],
        'ui_helper_sha256': info['ui_sha'],
        'source_dir': str(pair),
        'source_scope': 'task-candidate-qa-pair-only',
        'graphics_scope': 'qa-only',
        'approval': {
            'authority': 'Root',
            'scope': 'private-desktop-qa-only',
            'product_install': False,
            'ds_pair_review_is_not_authority': True,
        },
        'pyd': {'file': 'qqtfeatures.pyd', 'sha256': sha256_file(pyd),
                'size': pyd.stat().st_size},
        'core': {'file': 'qqt-launcher-core.exe', 'sha256': sha256_file(core),
                 'size': core.stat().st_size},
        'scaler': {'file': 'd3d8.dll', 'sha256': sha256_file(scaler),
                   'size': scaler.stat().st_size},
        'translator': {'file': 'qqt-private-d3d8to9.dll',
                       'sha256': sha256_file(translator),
                       'size': translator.stat().st_size},
        'pair_review': {'path': str(review),
                        'sha256': sha256_file(review)},
        'native_reference': {
            'kind': 'af-formal-baseline',
            'manifest_path': str(native),
            'manifest_sha256': sha256_file(native),
            'pyd_sha256': sha256_file(pyd),
            'core_sha256': 'c' * 64,
        },
        'diagnostics_layout': 'autonomy-v1',
        'build_sources': {
            'group': qa_renderer.EXACT_HDSTAGED_GROUP,
            'scaler_cpp_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS['scaler_cpp_sha256'],
            'window_cpp_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS['window_cpp_sha256'],
            'hd_image_adapter_h_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS['hd_image_adapter_h_sha256'],
            'installed_scaler_normalized_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS[
                    'installed_scaler_normalized_sha256'],
            'normalization': qa_renderer.NORMALIZATION_NOTE,
        },
        'superseded_components': sorted(qa_renderer.DEPRECATED_QA_COMPONENTS),
        'limitations': list(qa_renderer.REQUIRED_LIMITATIONS),
    }
    # The known-pyd policy in this synthetic lab maps the synthetic pyd.
    policy = info.get('qa_policy')
    if policy is not None:
        value['client_sha256'] = policy.client_sha
    path = pair / 'ROOT-QA-ADMISSION.json'
    write_json(path, value)
    return path


def qa_renderer_admission_for_test(case: dict) -> Path:
    return _write_qa_admission(case)


TESTS = (
    ('normal_clean_exit', test_normal_clean),
    ('normal_exit_grandchild_cleanup', test_normal_grandchild_cleanup),
    ('timeout_tree_killed', test_timeout_tree),
    ('assign_failure_not_released', test_assign_failure),
    ('reader_start_failure_no_suspended_leftover', test_reader_start_failure),
    ('assign_exception_no_suspended_leftover', test_assign_raises),
    ('bounded_case_stdout', test_bounded_log),
    ('deadline_insufficient_refused', test_deadline_refusal),
    ('cleanup_reserve_refused', test_cleanup_reserve_refused),
    ('post_backup_deadline_refused', test_post_backup_deadline_refused),
    ('fixed_run_py_argv', test_fixed_argv),
    ('candidate_manifest_required', test_candidate_manifest_required),
    ('cli_deadline_refusal', test_cli_deadline_refusal),
    ('unknown_lab_refused', test_unknown_lab),
    ('wrong_client_hash_refused', test_wrong_client_hash),
    ('unknown_pair_refused', test_unknown_pair),
    ('fixture_noninteger_pid_refused', test_fixture_noninteger_pid_refused),
    ('restore_blocks_active_job', test_restore_blocks_active_job),
    ('restore_blocks_unknown_own_image', test_restore_blocks_unknown_own_image),
    ('restore_gate_clean_passes', test_restore_gate_clean_passes),
    ('static_safety_boundaries', test_static_safety),
    ('qa_preflight_requires_admission', test_qa_preflight_requires_admission),
    ('qa_preflight_graphics_ready', test_qa_preflight_graphics_ready),
    ('qa_preflight_refuses_existing_translator',
     test_qa_preflight_refuses_existing_translator),
    ('qa_restore_roundtrip', test_qa_restore_roundtrip),
    ('qa_flag_refusals', test_qa_flag_refusals),
    ('qa_desktop_gate_refuses_non_owned', test_qa_desktop_gate),
    ('qa_baseline_argv_forwards_module_dir',
     test_qa_baseline_argv_forwards_module_dir),
    ('qa_virtual_input_flag_forwarded',
     test_qa_virtual_input_flag_forwarded),
    ('qa_probe_ms_forwarded_once', test_qa_probe_ms_forwarding),
)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output-root', type=Path)
    args = parser.parse_args(argv)
    default = AUDIT / 'nopath-guard-tests' / guard.utc_stamp()
    output = (args.output_root or default).resolve()
    if not output.is_relative_to(AUDIT.resolve()) or output.is_relative_to(TREE.resolve()):
        print('guard_test: output must be under %s and outside the Git tree'
              % AUDIT, file=sys.stderr)
        return 2
    if output.exists():
        print('guard_test: use a fresh output root: %s' % output, file=sys.stderr)
        return 2
    output.mkdir(parents=True)
    started = guard.utc_now()
    report = {
        'schema': 'qqt-peer-nopath-guard-test-v1',
        'status': 'failed', 'started_utc': started, 'finished_utc': None,
        'output_root': str(output),
        'python': sys.executable, 'platform': platform.platform(),
        'guard_sha256': guard.sha256_file(HERE / 'guard.py'),
        'guard_test_sha256': guard.sha256_file(HERE / 'guard_test.py'),
        'run_py_sha256': guard.sha256_file(HERE / 'run.py')
        if (HERE / 'run.py').is_file() else None,
        'scope': ('synthetic no-GUI Python process trees; NOT real Client/server '
                  'cleanup and NOT gameplay acceptance'),
        'real_lab_used': False,
        'run_py_cases_started': False,
        'tests': [],
        'limitations': [
            'The Job Object tests use Python child trees, not Client.exe or the game server.',
            'The preflight refusal tests use disposable temp labs, not native-lab.',
            'No actual run.py case, GUI, server, deployment or gameplay was executed.',
            'Passing guard tests cannot substitute for Root-supervised real single-case cleanup.',
        ],
    }
    failed = 0
    for name, function in TESTS:
        started_mono = time.monotonic()
        entry = {'name': name, 'status': 'failed', 'detail': '', 'evidence': []}
        try:
            result = function(output)
            entry.update(result)
            entry['status'] = 'passed'
        except Exception as error:
            entry['detail'] = str(error)
            entry['traceback'] = traceback.format_exc()
            failed += 1
        entry['duration_ms'] = int((time.monotonic() - started_mono) * 1000)
        report['tests'].append(entry)
        print('%s %s (%d ms)' % (entry['status'].upper(), name,
                                 entry['duration_ms']))
    report['finished_utc'] = guard.utc_now()
    report['status'] = 'passed' if failed == 0 else 'failed'
    report['failed'] = failed
    write_json(output / 'test-report.json', report)
    lines = [
        'guard synthetic tests: %s' % report['status'],
        'scope: %s' % report['scope'],
        'output: %s' % output,
    ]
    for entry in report['tests']:
        lines.append('%s %s: %s' % (entry['status'].upper(), entry['name'],
                                    entry['detail']))
    write_text(output / 'test-report.txt', '\n'.join(lines) + '\n')
    print(json.dumps({'status': report['status'], 'report': str(output / 'test-report.json'),
                      'failed': failed}, ensure_ascii=False))
    return 0 if failed == 0 else 1


if __name__ == '__main__':
    sys.exit(main())
