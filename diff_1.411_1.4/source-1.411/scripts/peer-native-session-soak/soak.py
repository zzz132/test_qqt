#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Bounded loop driver for QA-only peer native passive sessions (V2 pair).

One case at a time, 120 s passive capture, frame-cap rotation 64/128/256. The
driver never starts Client.exe/server/GUI itself: it only invokes the reviewed
absolute-path wrapper ``src/scripts/peer-nopath-live/desktop.py`` with the two
exact Root-audited QA manifests of qa-renderer-exact-pair-v2-20261114T2100Z.
The wrapper and guard do the launch, Job containment and lab restore; this file
decides whether the next case may start, verifies the artifacts it left through
``evidence.py`` and stops on the first real failure. It never kills another
process, never restores lab files, never deletes an old output and never
rewrites a failed case. Plan/dry-run is the default; only --execute starts.

``--harness-sha256`` is supplied by Root from the actual harness sources and is
re-checked before and after every case; a source change stops the loop. The
composite walks every *.py under ``scripts/peer-nopath-live`` and
``scripts/peer-autonomy-live`` (including private_input_guard.py and nested
helpers) plus the three top-level scripts those harness files load, so a new
transitive import cannot be missed. A case
failure, timeout, reserve shortfall or an unknown lab state also stops the
loop; nothing is retried or converted to pass. ``summary.fps.observed`` is the
declared frame cap, not a measured FPS: this driver claims cap 64/128/256
rounds passed, never measured 256 FPS or formal D3D8 performance.

Known Root measurement, not produced by this driver: cap256 QA9Ex frameStart
host 80.58 Hz / guest 74.25 Hz. That is context only.
"""
from __future__ import annotations

import argparse
import json
import os
import re
import secrets
import subprocess
import sys
import threading
import time
import traceback
from datetime import datetime, timezone

import evidence as ev

HERE = os.path.dirname(os.path.abspath(__file__))
TASK = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
QA_NAME = 'qa-renderer-exact-pair-v2-20261114T2100Z'
QA_DIR = os.path.join(TASK, 'candidate', QA_NAME)
DESKTOP = os.path.join(TASK, 'src', 'scripts', 'peer-nopath-live', 'desktop.py')
HARD_DEADLINE = datetime(2026, 11, 14, 4, 51, 6, tzinfo=timezone.utc)
CASE_SECONDS = 120
FPS_ROTATION = (64, 128, 256)
MAX_CASES_LIMIT = 24
MIN_LAUNCH_RESERVE = 120 + 180 + 150 + 60   # case + guard + cleanup + margin
CASE_CAP_SECONDS = CASE_SECONDS + 300
CLEANUP_RESERVE_SECONDS = 150
MAX_LOG_BYTES = 256 * 1024
POLL_SECONDS = 0.5
HEARTBEAT_SECONDS = 10.0
CHILD_WAIT_SECONDS = 60.0
CREATE_NO_WINDOW = getattr(subprocess, 'CREATE_NO_WINDOW', 0)
SCENARIO = ev.SCENARIO
# Re-exported so the fixtures and Root can use one import.
sha256_file = ev.sha256_file
read_json = ev.read_json
policy_admission = ev.policy_admission
policy_candidate = ev.policy_candidate
EXPECTED = ev.EXPECTED
check_case = ev.check_case
harness_report = ev.harness_report
lab_report = ev.lab_report
scan_own_clients = ev.scan_own_clients
source_report = ev.source_report


class Refusal(RuntimeError):
    pass


def utcnow():
    return datetime.now(timezone.utc)


def utc_text(value=None):
    return (value or utcnow()).astimezone(timezone.utc).replace(
        microsecond=0).isoformat().replace('+00:00', 'Z')


def parse_deadline(value):
    text = value[:-1] + '+00:00' if value.endswith('Z') else value
    parsed = datetime.fromisoformat(text)
    if parsed.tzinfo is None:
        raise ValueError('deadline must carry a UTC offset or Z')
    return parsed.astimezone(timezone.utc).replace(microsecond=0)


def write_json(path, payload):
    temp = path + '.tmp'
    with open(temp, 'w', encoding='utf-8') as handle:
        json.dump(payload, handle, ensure_ascii=False, indent=2)
        handle.flush()
        os.fsync(handle.fileno())
    os.replace(temp, path)


def append_line(path, payload):
    with open(path, 'a', encoding='utf-8') as handle:
        handle.write(json.dumps(payload, ensure_ascii=False, sort_keys=True) + '\n')
        handle.flush()


def default_policy():
    return {'task': TASK, 'tree': os.path.join(TASK, 'src'),
            'audit': os.path.join(TASK, 'audit'),
            'lab': os.path.join(TASK, 'native-lab'), 'qa': QA_DIR,
            'desktop': DESKTOP, 'python': os.path.abspath(sys.executable),
            'expected': dict(EXPECTED)}


def _pump(pipe, path, cap, stats):
    written = total = 0
    try:
        with open(path, 'wb') as handle:
            while True:
                chunk = pipe.read(65536)
                if not chunk:
                    break
                total += len(chunk)
                if written < cap:
                    take = min(cap - written, len(chunk))
                    handle.write(chunk[:take])
                    written += take
    except Exception as error:
        stats['error'] = str(error)
    finally:
        try:
            pipe.close()
        except Exception:
            pass
        stats.update(total_bytes=total, written_bytes=written,
                     truncated=total > cap)


def launch_wrapper(argv, log_dir, tag, case_until_utc, case_until_mono,
                   hard_utc, hard_mono, heartbeat):
    """Run the reviewed wrapper and poll at <=1 s; only its own child is killed."""
    os.makedirs(log_dir, exist_ok=True)
    paths = {'stdout': os.path.join(log_dir, tag + '.stdout.log'),
             'stderr': os.path.join(log_dir, tag + '.stderr.log')}
    started = time.monotonic()
    child = subprocess.Popen(argv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                             stderr=subprocess.PIPE, shell=False,
                             creationflags=CREATE_NO_WINDOW, close_fds=True)
    stats, threads = {}, {}
    for key, pipe in (('stdout', child.stdout), ('stderr', child.stderr)):
        stats[key] = {}
        threads[key] = threading.Thread(target=_pump, daemon=True,
                                        args=(pipe, paths[key], MAX_LOG_BYTES,
                                              stats[key]))
        threads[key].start()
    terminated = None
    exit_code = None
    try:
        while True:
            if child.poll() is not None:
                break
            now, mono = utcnow(), time.monotonic()
            terminated = ('hard_deadline' if now >= hard_utc or mono >= hard_mono
                          else 'case_cap' if now >= case_until_utc
                          or mono >= case_until_mono else None)
            if terminated:
                child.kill()
                stop_at = time.monotonic() + CHILD_WAIT_SECONDS
                while child.poll() is None and time.monotonic() < stop_at:
                    heartbeat('terminating', terminated, child.pid,
                              time.monotonic() - started)
                    time.sleep(POLL_SECONDS)
                break
            heartbeat('running', None, child.pid, time.monotonic() - started)
            time.sleep(POLL_SECONDS)
        exit_code = child.poll()
    finally:
        if child.poll() is None:
            child.kill()
    for key, thread in threads.items():
        thread.join(timeout=5.0)
        stats[key].update(path=paths[key], sha256=ev.digest_or_none(paths[key]),
                          reader_alive=thread.is_alive())
    return {'exit_code': exit_code, 'terminated': terminated,
            'timed_out': terminated is not None, 'child_pid': child.pid,
            'elapsed_seconds': round(time.monotonic() - started, 3),
            'child_running': child.poll() is None,
            'child_state': 'ended' if child.poll() is not None
            else 'may_still_be_alive',
            'stdout': stats['stdout'], 'stderr': stats['stderr']}


def wrapper_argv(policy, case_dir, guard_dir, fps, deadline_utc):
    return [policy['python'], '-B', '-X', 'utf8', policy['desktop'],
            '--variant', 'candidate', '--fps', str(fps),
            '--seconds', str(CASE_SECONDS), '--scenario', 'passive',
            '--deadline-utc', deadline_utc,
            '--timeout', str(CASE_SECONDS + 180),
            '--output', case_dir, '--guard-dir', guard_dir,
            '--module-dir', policy['qa'],
            '--candidate-manifest', policy_candidate(policy),
            '--qa-renderer-manifest', policy_admission(policy)]


def validate_output(path, policy):
    resolved = os.path.realpath(os.path.abspath(path))
    audit = os.path.realpath(policy['audit'])
    try:
        common = os.path.commonpath([resolved, audit])
    except ValueError:
        common = ''
    if common != audit or resolved == audit:
        raise Refusal('--output must be a fresh directory below %s' % audit)
    if os.path.lexists(resolved):
        raise Refusal('--output already exists; a fresh directory is required')
    return resolved


def acquire_lock(path, token, output, harness_sha256):
    payload = {'schema': 'qqt-peer-native-session-soak-lock-v1',
               'pid': os.getpid(), 'token': token, 'created_utc': utc_text(),
               'driver': os.path.abspath(__file__), 'output': output,
               'harness_sha256': harness_sha256}
    try:
        handle = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY)
    except FileExistsError:
        try:
            with open(path, 'r', encoding='utf-8', errors='replace') as stream:
                existing = stream.read(4096)
        except OSError as error:
            existing = 'unreadable: %s' % error
        raise Refusal('lock exists (stale locks are never auto-cleared): %s %s'
                      % (path, existing.replace('\n', ' ')))
    with os.fdopen(handle, 'w', encoding='utf-8') as stream:
        json.dump(payload, stream, ensure_ascii=False, sort_keys=True)
        stream.flush()
        os.fsync(stream.fileno())


def release_lock(path, token):
    try:
        with open(path, 'r', encoding='utf-8') as stream:
            payload = json.load(stream)
    except (OSError, ValueError):
        return False
    if payload.get('pid') != os.getpid() or payload.get('token') != token:
        return False
    try:
        os.unlink(path)
        return True
    except OSError:
        return False


def _check_max_cases(value):
    if not (1 <= value <= MAX_CASES_LIMIT):
        raise Refusal('--max-cases must stay in 1..%d' % MAX_CASES_LIMIT)


def plan(args, policy, scan, utc_fn=utcnow):
    deadline = parse_deadline(args.deadline_utc) if args.deadline_utc else HARD_DEADLINE
    if deadline > HARD_DEADLINE:
        raise Refusal('--deadline-utc is later than the fixed hard deadline')
    _check_max_cases(args.max_cases)
    now = utc_fn()
    budget = min((deadline - now).total_seconds(),
                 (HARD_DEADLINE - now).total_seconds())
    reserve_ok = budget >= MIN_LAUNCH_RESERVE
    output = validate_output(args.output, policy) if args.output else None
    sources = source_report(policy, args.harness_sha256)
    lab = lab_report(policy, scan)
    report = {'mode': 'plan', 'created_utc': utc_text(),
              'status': ('ready' if sources['ok'] and lab['ok'] and reserve_ok
                         else 'refused'),
              'execute': False, 'desktop': policy['desktop'], 'qa_dir': policy['qa'],
              'output': output, 'deadline_utc': utc_text(deadline),
              'hard_deadline_utc': utc_text(HARD_DEADLINE),
              'remaining_seconds': round(budget, 1),
              'min_launch_reserve_seconds': MIN_LAUNCH_RESERVE,
              'reserve_ok': reserve_ok,
              'max_cases': args.max_cases,
              'rounds': [{'case': index + 1, 'fps': FPS_ROTATION[index % 3],
                          'seconds': CASE_SECONDS}
                         for index in range(args.max_cases)],
              'sources': sources, 'lab': lab,
              'harness_sha256_argument': args.harness_sha256,
              'notes': ['plan/dry-run never starts the wrapper',
                        'summary.fps.observed is a cap, not measured FPS',
                        'this driver only claims cap 64/128/256 rounds passed']}
    print(json.dumps(report, ensure_ascii=False, sort_keys=True))
    return 0 if report['status'] == 'ready' else 2


def execute(args, policy, launcher, scan, utc_fn=utcnow, mono_fn=time.monotonic):
    deadline = parse_deadline(args.deadline_utc) if args.deadline_utc else HARD_DEADLINE
    if deadline > HARD_DEADLINE:
        raise Refusal('--deadline-utc is later than the fixed hard deadline')
    started = utc_fn()
    budget = min((deadline - started).total_seconds(),
                 (HARD_DEADLINE - started).total_seconds())
    if budget < MIN_LAUNCH_RESERVE:
        raise Refusal('deadline leaves %.0f s; a case needs %d s of reserve'
                      % (budget, MIN_LAUNCH_RESERVE))
    _check_max_cases(args.max_cases)
    if not re.fullmatch(r'[0-9a-f]{64}', args.harness_sha256 or ''):
        raise Refusal('--harness-sha256 must be the Root-pinned 64-hex composite')
    if not os.path.isdir(policy['audit']):
        raise Refusal('task audit directory is missing: %s' % policy['audit'])
    output = validate_output(args.output, policy)
    mono_cap = mono_fn() + budget
    lock_path = os.path.join(policy['audit'], 'peer-native-session-soak.lock')
    token = secrets.token_hex(8)
    acquire_lock(lock_path, token, output, args.harness_sha256)
    final = {'schema': 'qqt-peer-native-session-soak-final-v1', 'status': 'running',
             'reason': None, 'started_utc': utc_text(started),
             'deadline_utc': utc_text(deadline),
             'hard_deadline_utc': utc_text(HARD_DEADLINE),
             'budget_seconds': round(budget, 3), 'output': output,
             'harness_sha256': args.harness_sha256, 'lock_removed': False,
             'scope': 'QA-only private hidden-desktop native passive capture; '
                      'not formal D3D8 performance, not measured FPS'}
    created_output = False
    progress = None
    progress_path = None
    try:
        sources = source_report(policy, args.harness_sha256)
        lab = lab_report(policy, scan)
        if not sources['ok'] or not lab['ok']:
            final.update({'status': 'refused',
                          'reason': 'preflight_pin_or_lab_state',
                          'sources': sources, 'lab': lab})
            print(json.dumps({'status': 'refused', 'reason': final['reason'],
                              'sources_ok': sources['ok'], 'lab_ok': lab['ok'],
                              'failures': sources['failures'] + lab['failures']},
                             ensure_ascii=False, sort_keys=True))
            return 2
        os.makedirs(output)
        created_output = True
        log_dir = os.path.join(output, 'driver')
        os.makedirs(log_dir)
        progress_path = os.path.join(output, 'progress.json')
        ledger_path = os.path.join(output, 'ledger.jsonl')
        stop_file = os.path.join(output, 'STOP')
        progress = {'schema': 'qqt-peer-native-session-soak-progress-v1',
                    'status': 'running', 'started_utc': utc_text(started),
                    'updated_utc': utc_text(), 'deadline_utc': utc_text(deadline),
                    'hard_deadline_utc': utc_text(HARD_DEADLINE),
                    'budget_seconds': round(budget, 3),
                    'min_launch_reserve_seconds': MIN_LAUNCH_RESERVE,
                    'harness_sha256': args.harness_sha256,
                    'harness_recipe': ev.HARNESS_RECIPE,
                    'max_cases': args.max_cases, 'cases_done': 0,
                    'cases_passed': 0, 'fps_rotation': list(FPS_ROTATION),
                    'case_seconds': CASE_SECONDS, 'output': output,
                    'stop_file': stop_file, 'lock': lock_path,
                    'current_case': None, 'last_case': None,
                    'last_failure': None, 'child_running': False,
                    'child_state': 'not_started'}
        write_json(progress_path, progress)
        last_beat = [0.0]

        def heartbeat(phase, reason, pid, elapsed):
            if time.monotonic() - last_beat[0] < HEARTBEAT_SECONDS:
                return
            last_beat[0] = time.monotonic()
            progress.update({'updated_utc': utc_text(),
                             'child_running': phase != 'ended',
                             'child_state': phase,
                             'current_case': dict(progress.get('current_case') or {},
                                                  child_pid=pid, phase=phase,
                                                  elapsed_seconds=round(elapsed, 1),
                                                  terminate_reason=reason)})
            write_json(progress_path, progress)

        status, reason, exit_code = 'completed', 'max_cases', 0
        for index in range(args.max_cases):
            if os.path.lexists(stop_file):
                status, reason = 'completed', 'stop_file'
                break
            if min((deadline - utc_fn()).total_seconds(),
                   mono_cap - mono_fn()) < MIN_LAUNCH_RESERVE:
                status, reason = 'completed', 'deadline_reserve'
                break
            pre_sources = source_report(policy, args.harness_sha256)
            pre_lab = lab_report(policy, scan)
            if not pre_sources['ok']:
                status, reason, exit_code = 'failed', 'source_drift', 1
                progress['last_failure'] = {'stage': 'pre_round_sources',
                                            'failures': pre_sources['failures']}
                break
            if not pre_lab['ok']:
                status, reason, exit_code = 'failed', 'lab_not_idle', 1
                progress['last_failure'] = {'stage': 'pre_round_lab',
                                            'failures': pre_lab['failures']}
                break
            if min((deadline - utc_fn()).total_seconds(),
                   mono_cap - mono_fn()) < MIN_LAUNCH_RESERVE:
                status, reason = 'completed', 'deadline_reserve'
                progress['last_failure'] = {'stage': 'pre_launch_reserve'}
                break
            fps = FPS_ROTATION[index % 3]
            tag = 'case-%03d-cap%d' % (index + 1, fps)
            case_dir = os.path.join(output, tag)
            guard_dir = case_dir + '-guard'
            if os.path.lexists(case_dir) or os.path.lexists(guard_dir):
                status, reason, exit_code = 'failed', 'case_output_exists', 1
                progress['last_failure'] = {'stage': 'fresh_case_output',
                                            'case': tag}
                break
            now, now_mono = utc_fn(), mono_fn()
            case_until_utc = datetime.fromtimestamp(min(
                now.timestamp() + CASE_CAP_SECONDS,
                deadline.timestamp() - CLEANUP_RESERVE_SECONDS), timezone.utc)
            case_until_mono = min(now_mono + CASE_CAP_SECONDS,
                                  mono_cap - CLEANUP_RESERVE_SECONDS)
            argv = wrapper_argv(policy, case_dir, guard_dir, fps, utc_text(deadline))
            progress['current_case'] = {
                'index': index + 1, 'fps': fps, 'case_dir': case_dir,
                'guard_dir': guard_dir, 'phase': 'starting',
                'argv': [os.path.basename(policy['python']), '<desktop.py>']
                        + argv[4:], 'started_utc': utc_text(now)}
            progress['updated_utc'] = utc_text()
            write_json(progress_path, progress)
            result = launcher(argv, log_dir, tag, case_until_utc, case_until_mono,
                              deadline, mono_cap, heartbeat)
            wrapper = ev.parse_wrapper(result['stdout']['path'], MAX_LOG_BYTES)
            failures = []
            if result['terminated']:
                failures.append('wrapper terminated by driver: %s'
                                % result['terminated'])
            if result['exit_code'] != 0:
                failures.append('wrapper exit code %r' % result['exit_code'])
            if result['stdout'].get('truncated'):
                failures.append('wrapper stdout exceeded the capture bound')
            if result['stdout'].get('reader_alive'):
                failures.append('wrapper stdout reader did not finish')
            if result['child_running']:
                failures.append('wrapper child state is may_still_be_alive')
            failures += check_case(policy, case_dir, guard_dir, wrapper, fps,
                                   CASE_SECONDS, SCENARIO)
            post_sources = source_report(policy, args.harness_sha256)
            post_lab = lab_report(policy, scan)
            failures += ['post-round ' + item for item in post_sources['failures']]
            failures += ['post-round ' + item for item in post_lab['failures']]
            if result['child_running'] or result['terminated']:
                failures.append('wrapper tree is not confirmed clean; '
                                'pending-restore is Root-reviewed, never auto-restored')
            record = {'case': index + 1, 'fps': fps, 'seconds': CASE_SECONDS,
                      'tag': tag, 'status': 'passed' if not failures else 'failed',
                      'wrapper_exit': result['exit_code'],
                      'wrapper_terminated': result['terminated'],
                      'wrapper_elapsed_seconds': result['elapsed_seconds'],
                      'wrapper_stdout_sha256': result['stdout'].get('sha256'),
                      'wrapper_logs_truncated': bool(
                          result['stdout'].get('truncated')
                          or result['stderr'].get('truncated')),
                      'case_dir': case_dir, 'guard_dir': guard_dir,
                      'summary_sha256': ev.digest_or_none(
                          os.path.join(case_dir, 'summary.json')),
                      'sources_ok': post_sources['ok'],
                      'lab_idle_ok': post_lab['ok'], 'failures': failures,
                      'pending_restore': os.path.join(
                          guard_dir, 'pending-restore.json')}
            append_line(ledger_path, record)
            progress.update({'cases_done': index + 1, 'last_case': record,
                             'current_case': None, 'child_running': False,
                             'child_state': 'ended'})
            if failures:
                final.update({'status': 'failed', 'reason': 'case_failed',
                              'case': record,
                              'pending_restore': record['pending_restore']})
                progress['last_failure'] = {'stage': 'case_verification',
                                            'case': tag, 'failures': failures}
                status, reason, exit_code = 'failed', 'case_failed', 1
                break
            progress.update({'cases_passed': index + 1, 'updated_utc': utc_text()})
            write_json(progress_path, progress)
        else:
            status, reason, exit_code = 'completed', 'max_cases', 0
        progress.update({'status': status, 'reason': reason,
                         'updated_utc': utc_text(), 'finished_utc': utc_text()})
        write_json(progress_path, progress)
        final.update({'status': status, 'reason': reason,
                      'finished_utc': utc_text(),
                      'cases_done': progress['cases_done'],
                      'cases_passed': progress['cases_passed'],
                      'last_case': progress.get('last_case')})
        print(json.dumps({'status': status, 'reason': reason,
                          'cases_done': progress['cases_done'],
                          'cases_passed': progress['cases_passed'],
                          'output': output}, ensure_ascii=False, sort_keys=True))
        return exit_code
    except Exception as error:
        final.update({'status': 'failed', 'reason': 'exception',
                      'error': '%s: %s' % (type(error).__name__, error),
                      'traceback': traceback.format_exc(),
                      'finished_utc': utc_text()})
        if progress is not None:
            progress.update({'status': 'failed', 'reason': 'exception',
                             'error': final['error'],
                             'traceback': final['traceback'],
                             'child_running': False,
                             'child_state': 'unknown_after_driver_error',
                             'updated_utc': utc_text(),
                             'finished_utc': utc_text()})
        if created_output:
            try:
                if progress_path:
                    write_json(progress_path, progress)
                write_json(os.path.join(output, 'FINAL.json'), final)
            except OSError:
                pass
        return 1
    finally:
        final['lock_removed'] = release_lock(lock_path, token)
        if final.get('status') != 'running' and created_output:
            try:
                write_json(os.path.join(output, 'FINAL.json'), final)
            except OSError:
                pass


def main(argv=None, policy=None, launcher=None, scan=None, utc_fn=utcnow,
         mono_fn=time.monotonic):
    parser = argparse.ArgumentParser(
        description='Bounded loop driver for QA-only peer native passive cases.')
    parser.add_argument('--execute', action='store_true',
                        help='actually launch cases; default is plan/dry-run')
    parser.add_argument('--deadline-utc')
    parser.add_argument('--output')
    parser.add_argument('--harness-sha256')
    parser.add_argument('--max-cases', type=int, default=6)
    args = parser.parse_args(argv)
    policy = policy or default_policy()
    launcher = launcher or launch_wrapper
    scan = scan or scan_own_clients
    try:
        if not args.execute:
            return plan(args, policy, scan, utc_fn=utc_fn)
        if not args.output:
            raise Refusal('--execute requires --output and --harness-sha256')
        return execute(args, policy, launcher, scan, utc_fn=utc_fn, mono_fn=mono_fn)
    except (Refusal, ValueError, OSError) as error:
        print(json.dumps({'mode': 'execute' if args.execute else 'plan',
                          'status': 'refused', 'error': str(error)},
                         ensure_ascii=False, sort_keys=True), file=sys.stderr)
        return 2


if __name__ == '__main__':
    sys.exit(main())
