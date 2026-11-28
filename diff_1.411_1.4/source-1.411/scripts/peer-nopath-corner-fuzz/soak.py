#!/usr/bin/env python3
"""Headless bounded-seed soak driver for peer-nopath-corner-fuzz-20261114.

The driver only executes a reviewed fuzz-v2.exe whose SHA-256 is supplied on
the command line and verified, together with the fixed test-source SHA and the
frozen V2 turn_autonomy.h SHA. It never launches Client.exe, a server, a
window, a GUI or a shell, never edits the product tree, and never deletes an
old output directory. One child process runs at a time with
CREATE_NO_WINDOW | BELOW_NORMAL_PRIORITY_CLASS.

The fuzzer remains the source of truth for geometry. This is a bounded seed
exploration, not native/network acceptance and not an infinite "passed" claim.

CLI (no arbitrary program/shell/arguments):
  --deadline             UTC ISO time, must be <= 2026-11-14T04:51:06Z
  --output               fresh directory below this task's audit/
  --exe                  reviewed fuzz-v2.exe
  --exe-sha256           exact SHA-256 of --exe
  --test-source-sha256   exact SHA-256 of the fixed fuzz test source
  --session-seed         non-negative session seed
  --batch-cases          100..5000, default 2000
  --max-batches          total batch cap, 1..100000
"""
import argparse
import datetime as dt
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
TASK = os.path.abspath(os.path.join(HERE, '..', '..', '..'))
AUDIT = os.path.join(TASK, 'audit')
TEST_SOURCE = os.path.join(HERE, 'peer_nopath_corner_fuzz_test.cpp')
FROZEN_HEADER = os.path.join(TASK, 'candidate', 'formal-source-v2',
                             'qqt-features-adapted', 'turn_autonomy.h')
HARD_DEADLINE = dt.datetime(2026, 11, 14, 4, 51, 6, tzinfo=dt.timezone.utc)
FROZEN_HEADER_SHA = '8dfa7e005925b0ab27e08b9f230cfea3186d81cf2fc07e90ed5f04a601667dc4'
GOLDEN = 0x9E3779B97F4A7C15
MASK64 = (1 << 64) - 1
CLEANUP_RESERVE_SECONDS = 120
PARENT_TIMEOUT_SECONDS = 30
INTERNAL_TIME_LIMIT_MS = 20000
COOLDOWN_SECONDS = 2.5
MAX_CAPTURE_BYTES = 5 * 1024 * 1024
BOUNDED_TEXT_BYTES = 32 * 1024
CREATE_NO_WINDOW = getattr(subprocess, 'CREATE_NO_WINDOW', 0)
BELOW_NORMAL_PRIORITY_CLASS = getattr(subprocess, 'BELOW_NORMAL_PRIORITY_CLASS', 0)
CHILD_FLAGS = CREATE_NO_WINDOW | BELOW_NORMAL_PRIORITY_CLASS


def utcnow():
    return dt.datetime.now(dt.timezone.utc).replace(microsecond=0)


def utc_text(value):
    return value.astimezone(dt.timezone.utc).replace(microsecond=0).isoformat().replace('+00:00', 'Z')


def parse_deadline(value):
    if value.endswith('Z'):
        value = value[:-1] + '+00:00'
    parsed = dt.datetime.fromisoformat(value)
    if parsed.tzinfo is None:
        raise ValueError('deadline must include a UTC offset or Z')
    return parsed.astimezone(dt.timezone.utc).replace(microsecond=0)


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, 'rb') as handle:
        for block in iter(lambda: handle.read(1 << 20), b''):
            digest.update(block)
    return digest.hexdigest()


def splitmix64(value):
    value = (value + GOLDEN) & MASK64
    value = ((value ^ (value >> 30)) * 0xBF58476D1CE4E5B9) & MASK64
    value = ((value ^ (value >> 27)) * 0x94D049BB133111EB) & MASK64
    return (value ^ (value >> 31)) & MASK64


def atomic_json(path, payload):
    temp = path + '.tmp'
    with open(temp, 'w', encoding='utf-8') as handle:
        json.dump(payload, handle, ensure_ascii=False, indent=2)
        handle.flush()
        os.fsync(handle.fileno())
    os.replace(temp, path)


def append_json_line(path, payload):
    line = json.dumps(payload, ensure_ascii=False, sort_keys=True)
    with open(path, 'a', encoding='utf-8') as handle:
        handle.write(line + '\n')
        handle.flush()


def bounded_text(path, head=BOUNDED_TEXT_BYTES, tail=BOUNDED_TEXT_BYTES):
    with open(path, 'rb') as handle:
        size = os.fstat(handle.fileno()).st_size
        if size <= head + tail:
            data = handle.read()
        else:
            data = handle.read(head)
            handle.seek(-tail, os.SEEK_END)
            data += b'\n...<bounded middle omitted>...\n' + handle.read(tail)
    return size, data.decode('utf-8', 'replace')


def parse_int(text, key):
    match = re.search(r'(?:^|\s)' + re.escape(key) + r'=([0-9]+)(?:\s|$)', text)
    if not match:
        raise ValueError('missing integer field ' + key)
    return int(match.group(1))


def parse_batch_output(text, requested_cases):
    if 'first_failure ' in text or re.search(r'(?m)^FAIL ', text):
        raise ValueError('fuzzer reported a failure')
    if 'STOP time_limit' in text:
        raise ValueError('fuzzer stopped at internal time limit before completing requested cases')
    if 'WITNESS PASS' not in text:
        raise ValueError('witness pass line missing')
    oracle_lines = [line for line in text.splitlines() if line.startswith('ORACLE self checks=')]
    if not oracle_lines or 'failures=0' not in oracle_lines[-1]:
        raise ValueError('oracle self-test pass line missing or failing')

    summaries = [line for line in text.splitlines()
                 if line.startswith('SUMMARY ') and 'generated=' in line]
    if not summaries:
        raise ValueError('generated SUMMARY line missing')
    summary = summaries[-1]
    if 'witness=PASS' not in summary or 'straight=PASS' not in summary:
        raise ValueError('witness/straight summary not PASS')
    cases = parse_int(summary, 'cases')
    generated = parse_int(summary, 'generated')
    executed = parse_int(summary, 'executed')
    checks = parse_int(summary, 'testChecks')
    failures = parse_int(summary, 'testFailures')
    elapsed_ms = parse_int(summary, 'elapsed_ms')
    if cases != requested_cases or generated != requested_cases:
        raise ValueError('summary cases/generated do not equal requested batch cases')
    if failures != 0:
        raise ValueError('testFailures is not zero')
    if checks < 1 or executed < requested_cases:
        raise ValueError('summary checks/executed is inconsistent')

    coverage_lines = [line for line in text.splitlines() if line.startswith('COVERAGE ')]
    if not coverage_lines:
        raise ValueError('COVERAGE line missing')
    coverage_line = coverage_lines[-1]
    coverage = {
        'kind1_draws': parse_int(coverage_line, 'kind1_draws'),
        'duplicate_draws': parse_int(coverage_line, 'duplicate_draws'),
        'positive_frames': parse_int(coverage_line, 'positive_frames'),
        'qualified': parse_int(coverage_line, 'qualified'),
        'dual_axis': parse_int(coverage_line, 'dual_axis'),
        'l_waypoint': parse_int(coverage_line, 'l_waypoint'),
        'local_route': parse_int(coverage_line, 'local_route'),
        'budget64_frames': parse_int(coverage_line, 'budget64_frames'),
        'max_case_pos_finder': parse_int(coverage_line, 'max_case_pos_finder'),
        'native_alone_outside30': parse_int(coverage_line, 'native_alone_outside30'),
        'moved_while_already_outside': parse_int(coverage_line, 'moved_while_already_outside'),
        'internal_moves': parse_int(coverage_line, 'internal_moves'),
        'rollbacks': parse_int(coverage_line, 'rollbacks'),
    }
    if coverage['kind1_draws'] <= 0:
        raise ValueError('kind1 draw coverage is zero')
    if coverage['qualified'] <= 0:
        raise ValueError('qualified nativeContinuation coverage is zero')
    if coverage['dual_axis'] <= 0:
        raise ValueError('dual-axis coverage is zero')
    if coverage['l_waypoint'] <= 0:
        raise ValueError('L-waypoint coverage is zero')

    finder_lines = [line for line in text.splitlines() if line.startswith('FINDER ')]
    if not finder_lines:
        raise ValueError('FINDER line missing')
    finder_line = finder_lines[-1]
    finder = {
        'calls': parse_int(finder_line, 'calls'),
        'allocations': parse_int(finder_line, 'allocations'),
        'releases': parse_int(finder_line, 'releases'),
    }
    if finder['calls'] <= 0:
        raise ValueError('finder calls are zero')
    if finder['allocations'] != finder['releases']:
        raise ValueError('finder allocations/releases mismatch')
    return {
        'summary': summary,
        'cases': cases,
        'generated': generated,
        'executed': executed,
        'test_checks': checks,
        'test_failures': failures,
        'elapsed_ms': elapsed_ms,
        'coverage': coverage,
        'finder': finder,
    }


def fail_log_path(output, batch_index):
    return os.path.join(output, 'failure-batch-%04d.txt' % (batch_index + 1))


def write_failure_log(output, batch_index, command, seed_info, exit_code, timed_out,
                      size_out, size_err, first_failure, head, tail):
    path = fail_log_path(output, batch_index)
    with open(path, 'w', encoding='utf-8') as handle:
        handle.write('batch=%d\n' % (batch_index + 1))
        handle.write('command=%s\n' % json.dumps(command, ensure_ascii=False))
        handle.write('seed_batch_base=0x%016x\n' % seed_info['batch_base_seed'])
        handle.write('seed_global_cases=%d..%d\n' % (seed_info['global_case_start'], seed_info['global_case_end']))
        handle.write('seed_first_input=0x%016x\n' % seed_info['first_case_input'])
        handle.write('seed_last_input=0x%016x\n' % seed_info['last_case_input'])
        handle.write('exit=%s\n' % exit_code)
        handle.write('timed_out=%s\n' % timed_out)
        handle.write('stdout_bytes=%d\nstderr_bytes=%d\n' % (size_out, size_err))
        handle.write('first_failure=%s\n' % first_failure)
        handle.write('--- head ---\n%s\n--- tail ---\n%s\n' % (head, tail))
    return path


def stop_child(proc):
    if proc is None:
        return True
    if proc.poll() is None:
        try:
            proc.kill()
        except Exception:
            pass
        try:
            proc.wait(timeout=10)
        except Exception:
            return False
    return proc.poll() is not None


def finalize_cleanup_status(child_ended, status, reason, exit_code):
    """Map an unconfirmed cleanup to the only safe final state."""
    if child_ended:
        return status, reason, exit_code, {
            'child_running': False,
            'child_state': 'ended',
        }
    return 'cleanup_failed', 'cleanup_failed', 1, {
        'child_running': 'unknown',
        'child_state': 'may_still_be_alive',
    }


def verify_pins(exe, exe_expected, test_expected):
    checks = {
        'exe_expected': exe_expected.lower(),
        'exe_actual': sha256_file(exe),
        'test_source_expected': test_expected.lower(),
        'test_source_actual': sha256_file(TEST_SOURCE),
        'frozen_header_expected': FROZEN_HEADER_SHA,
        'frozen_header_actual': sha256_file(FROZEN_HEADER),
    }
    for expected, actual, label in (
            (checks['exe_expected'], checks['exe_actual'], 'exe'),
            (checks['test_source_expected'], checks['test_source_actual'], 'test source'),
            (checks['frozen_header_expected'], checks['frozen_header_actual'], 'frozen V2 header')):
        if not re.fullmatch(r'[0-9a-f]{64}', expected):
            raise ValueError(label + ' expected SHA-256 is malformed')
        if expected != actual:
            raise ValueError(label + ' SHA-256 mismatch')
    return checks


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--deadline', required=True)
    parser.add_argument('--output', required=True)
    parser.add_argument('--exe', required=True)
    parser.add_argument('--exe-sha256', required=True)
    parser.add_argument('--test-source-sha256', required=True)
    parser.add_argument('--session-seed', required=True)
    parser.add_argument('--batch-cases', type=int, default=2000)
    parser.add_argument('--max-batches', type=int, required=True)
    args = parser.parse_args()

    try:
        validation_started_utc = utcnow()
        validation_started_mono = time.monotonic()
        deadline = parse_deadline(args.deadline)
        if deadline > HARD_DEADLINE:
            raise ValueError('deadline is later than 2026-11-14T04:51:06Z')
        utc_budget = (deadline - validation_started_utc).total_seconds()
        hard_budget = (HARD_DEADLINE - validation_started_utc).total_seconds()
        max_duration_seconds = min(utc_budget, hard_budget)
        reserve_seconds = CLEANUP_RESERVE_SECONDS + PARENT_TIMEOUT_SECONDS + COOLDOWN_SECONDS
        if max_duration_seconds <= reserve_seconds:
            raise ValueError('deadline is too close; need cleanup reserve + parent timeout + cooldown')
        monotonic_cap = validation_started_mono + max_duration_seconds
        start_cutoff_mono = monotonic_cap - reserve_seconds
        start_cutoff_utc = deadline - dt.timedelta(seconds=reserve_seconds)
        if time.monotonic() >= start_cutoff_mono or utcnow() >= start_cutoff_utc:
            raise ValueError('deadline is too close; need cleanup reserve + parent timeout + cooldown')
        if args.batch_cases < 100 or args.batch_cases > 5000:
            raise ValueError('batch-cases must be in 100..5000')
        if args.max_batches < 1 or args.max_batches > 100000:
            raise ValueError('max-batches must be in 1..100000')
        session_seed = int(args.session_seed, 0)
        if session_seed < 0 or session_seed > MASK64:
            raise ValueError('session-seed must be in 0..2^64-1')
        output = os.path.realpath(os.path.abspath(args.output))
        audit_real = os.path.realpath(AUDIT)
        try:
            common = os.path.commonpath([audit_real, output])
        except ValueError:
            raise ValueError('output must be a fresh directory below this task audit/')
        if output == audit_real or common != audit_real:
            raise ValueError('output must be a fresh directory below this task audit/')
        if os.path.lexists(output):
            raise ValueError('output already exists; fresh output required and old directories are never deleted')
        exe = os.path.realpath(os.path.abspath(args.exe))
        if not os.path.isfile(exe):
            raise ValueError('reviewed exe is not a file')
        if os.path.basename(exe) != 'fuzz-v2.exe':
            raise ValueError('reviewed exe basename must be exactly fuzz-v2.exe')
        try:
            exe_common = os.path.commonpath([audit_real, exe])
        except ValueError:
            raise ValueError('reviewed exe must resolve inside this task audit/')
        if exe == audit_real or exe_common != audit_real:
            raise ValueError('reviewed exe must resolve inside this task audit/')
        checks = verify_pins(exe, args.exe_sha256, args.test_source_sha256)
    except (ValueError, OSError, OverflowError) as exc:
        print('SOAK REJECTED: %s' % exc, file=sys.stderr)
        return 2

    os.makedirs(output)
    progress_path = os.path.join(output, 'progress.json')
    final_path = os.path.join(output, 'FINAL.json')
    batches_path = os.path.join(output, 'batches.jsonl')
    started = utcnow()
    progress = {
        'schema': 'peer-nopath-soak-progress-1',
        'driver_pid': os.getpid(),
        'driver_sha256': sha256_file(os.path.abspath(__file__)),
        'status': 'running',
        'started_utc': utc_text(started),
        'updated_utc': utc_text(started),
        'deadline_utc': utc_text(deadline),
        'hard_deadline_utc': utc_text(HARD_DEADLINE),
        'soak_budget_seconds': round(max_duration_seconds, 3),
        'monotonic_cap_seconds_from_start': round(max_duration_seconds, 3),
        'batch_cases': args.batch_cases,
        'max_batches': args.max_batches,
        'session_seed': str(session_seed),
        'session_seed_hex': '0x%x' % session_seed,
        'batches_completed': 0,
        'random_cases': 0,
        'kind1_draws': 0,
        'finder_calls': 0,
        'finder_allocations': 0,
        'finder_releases': 0,
        'qualified': 0,
        'dual_axis': 0,
        'l_waypoint': 0,
        'child_running': False,
        'child_state': 'not_started',
        'seed_ledger': {
            'method': 'primary case input = (sessionSeed + GOLDEN*(globalIndex+2)) mod 2^64; splitmix64 is a 64-bit bijection',
            'global_index_offset': 2,
            'primary_inputs_unique': True,
            'retry_attempt_seeds_unique': False,
            'geometry_unique': False,
            'last_batch': None,
        },
        'last_batch': None,
        'last_failure': None,
    }
    atomic_json(progress_path, progress)
    active_proc = None
    temp_paths = []
    reason = 'exception'
    status = 'failed'
    failure = None
    exit_code = 1
    try:
        for batch_index in range(args.max_batches):
            if time.monotonic() >= start_cutoff_mono or utcnow() >= start_cutoff_utc:
                reason = 'deadline_reserve'
                status = 'completed'
                exit_code = 0
                break
            try:
                checks = verify_pins(exe, args.exe_sha256, args.test_source_sha256)
            except (ValueError, OSError, OverflowError) as exc:
                failure = {
                    'stage': 'pre_batch_hash',
                    'batch_index': batch_index,
                    'message': str(exc),
                }
                progress['last_failure'] = failure
                progress['updated_utc'] = utc_text(utcnow())
                atomic_json(progress_path, progress)
                reason = 'hash_drift'
                status = 'failed'
                exit_code = 1
                break
            global_start = batch_index * args.batch_cases
            global_end = global_start + args.batch_cases
            if global_end > MASK64:
                reason = 'seed_exhausted'
                status = 'completed'
                exit_code = 0
                break
            batch_base = (session_seed + GOLDEN * global_start) & MASK64
            first_input = (batch_base + GOLDEN * 2) & MASK64
            last_input = (batch_base + GOLDEN * (args.batch_cases + 1)) & MASK64
            seed_info = {
                'batch_index': batch_index,
                'batch_base_seed': batch_base,
                'global_case_start': global_start,
                'global_case_end': global_end,
                'first_case_input': first_input,
                'last_case_input': last_input,
                'primary_input_offset': 2,
                'first_primary_seed': splitmix64(first_input),
                'last_primary_seed': splitmix64(last_input),
            }
            command = [
                exe,
                '--seed=0x%016x' % batch_base,
                '--cases=%d' % args.batch_cases,
                '--max-failures=1',
                '--time-limit-ms=%d' % INTERNAL_TIME_LIMIT_MS,
            ]
            fd_out, path_out = tempfile.mkstemp(prefix='.soak-out-', dir=output)
            os.close(fd_out)
            fd_err, path_err = tempfile.mkstemp(prefix='.soak-err-', dir=output)
            os.close(fd_err)
            temp_paths.extend([path_out, path_err])
            out_file = open(path_out, 'wb')
            err_file = open(path_err, 'wb')
            proc = None
            timed_out = False
            batch_started = utcnow()
            try:
                proc = subprocess.Popen(
                    command,
                    stdin=subprocess.DEVNULL,
                    stdout=out_file,
                    stderr=err_file,
                    cwd=output,
                    shell=False,
                    creationflags=CHILD_FLAGS,
                    close_fds=True,
                )
                active_proc = proc
                progress['child_pid'] = proc.pid
                progress['child_running'] = True
                progress['updated_utc'] = utc_text(utcnow())
                progress['last_batch'] = {k: seed_info[k] for k in ('batch_index', 'batch_base_seed',
                                                                     'global_case_start', 'global_case_end',
                                                                     'first_case_input', 'last_case_input')}
                atomic_json(progress_path, progress)
                try:
                    proc.wait(timeout=PARENT_TIMEOUT_SECONDS)
                except subprocess.TimeoutExpired:
                    timed_out = True
                    stop_child(proc)
                exit_code_batch = proc.poll()
            finally:
                if proc is not None and proc.poll() is None:
                    stop_child(proc)
                out_file.close()
                err_file.close()
                if proc is not None and proc.poll() is None:
                    # Do not lose the handle: the final cleanup must try again.
                    active_proc = proc
                    progress['child_running'] = True
                    progress['child_state'] = 'may_still_be_alive'
                else:
                    active_proc = None
                    progress['child_running'] = False
                    progress['child_state'] = 'ended'
            size_out = os.path.getsize(path_out)
            size_err = os.path.getsize(path_err)
            total_size = size_out + size_err
            first_failure = ''
            head = ''
            tail = ''
            parsed = None
            batch_error = None
            if timed_out:
                batch_error = 'timeout after %ds' % PARENT_TIMEOUT_SECONDS
            elif exit_code_batch != 0:
                batch_error = 'fuzzer exit code %s' % exit_code_batch
            elif total_size > MAX_CAPTURE_BYTES:
                batch_error = 'captured output exceeded %d bytes' % MAX_CAPTURE_BYTES
            else:
                try:
                    out_text = open(path_out, 'rb').read().decode('utf-8', 'replace')
                    err_text = open(path_err, 'rb').read().decode('utf-8', 'replace')
                    combined = out_text + err_text
                    for line in combined.splitlines():
                        if line.startswith('first_failure ') or line.startswith('FAIL '):
                            first_failure = line
                            break
                    parsed = parse_batch_output(combined, args.batch_cases)
                except Exception as exc:
                    batch_error = str(exc)
            if batch_error is not None:
                size_head, head = bounded_text(path_out)
                size_tail_err, tail = bounded_text(path_err)
                if not first_failure:
                    for line in (head + '\n' + tail).splitlines():
                        if line.startswith('first_failure ') or line.startswith('FAIL '):
                            first_failure = line
                            break
                log_path = write_failure_log(output, batch_index, command, seed_info,
                                             exit_code_batch, timed_out, size_out, size_err,
                                             first_failure, head, tail)
                failure = {
                    'batch_index': batch_index,
                    'message': batch_error,
                    'first_failure': first_failure,
                    'log': log_path,
                    'seed': seed_info,
                    'exit': exit_code_batch,
                    'timed_out': timed_out,
                    'stdout_bytes': size_out,
                    'stderr_bytes': size_err,
                }
                progress['status'] = 'failed'
                progress['last_failure'] = failure
                progress['updated_utc'] = utc_text(utcnow())
                progress['last_batch'] = {k: seed_info[k] for k in ('batch_index', 'batch_base_seed',
                                                                     'global_case_start', 'global_case_end',
                                                                     'first_case_input', 'last_case_input')}
                atomic_json(progress_path, progress)
                for temp_path in (path_out, path_err):
                    try:
                        if os.path.exists(temp_path):
                            os.unlink(temp_path)
                    except OSError:
                        pass
                reason = 'batch_failure'
                status = 'failed'
                exit_code = 1
                break

            # Success: retain only parsed counters, not the raw output.
            batch_record = dict(seed_info)
            batch_record.update({
                'requested_cases': args.batch_cases,
                'cases': parsed['cases'],
                'generated': parsed['generated'],
                'executed': parsed['executed'],
                'test_checks': parsed['test_checks'],
                'test_failures': parsed['test_failures'],
                'elapsed_ms': parsed['elapsed_ms'],
                'coverage': parsed['coverage'],
                'finder': parsed['finder'],
                'summary': parsed['summary'],
                'wall_started_utc': utc_text(batch_started),
                'wall_finished_utc': utc_text(utcnow()),
            })
            append_json_line(batches_path, batch_record)
            progress['batches_completed'] += 1
            progress['random_cases'] += parsed['cases']
            progress['kind1_draws'] += parsed['coverage']['kind1_draws']
            progress['finder_calls'] += parsed['finder']['calls']
            progress['finder_allocations'] += parsed['finder']['allocations']
            progress['finder_releases'] += parsed['finder']['releases']
            progress['qualified'] += parsed['coverage']['qualified']
            progress['dual_axis'] += parsed['coverage']['dual_axis']
            progress['l_waypoint'] += parsed['coverage']['l_waypoint']
            progress['last_batch'] = batch_record
            progress['updated_utc'] = utc_text(utcnow())
            progress['seed_ledger']['last_batch'] = {
                'global_case_start': seed_info['global_case_start'],
                'global_case_end': seed_info['global_case_end'],
                'batch_base_seed': '0x%016x' % seed_info['batch_base_seed'],
                'first_case_input': '0x%016x' % seed_info['first_case_input'],
                'last_case_input': '0x%016x' % seed_info['last_case_input'],
                'primary_input_offset': 2,
            }
            atomic_json(progress_path, progress)
            for temp_path in (path_out, path_err):
                try:
                    if os.path.exists(temp_path):
                        os.unlink(temp_path)
                except OSError:
                    pass
            if progress['batches_completed'] >= args.max_batches:
                reason = 'max_batches'
                status = 'completed'
                exit_code = 0
                break
            remaining_utc = (deadline - utcnow()).total_seconds() - CLEANUP_RESERVE_SECONDS
            remaining_mono = (monotonic_cap - time.monotonic()) - CLEANUP_RESERVE_SECONDS
            remaining = min(remaining_utc, remaining_mono)
            if remaining <= 0:
                reason = 'deadline_reserve'
                status = 'completed'
                exit_code = 0
                break
            time.sleep(min(COOLDOWN_SECONDS, remaining))
        else:
            reason = 'max_batches'
            status = 'completed'
            exit_code = 0
    except KeyboardInterrupt:
        reason = 'ctrl_c'
        status = 'interrupted'
        exit_code = 130
    except Exception as exc:
        reason = 'exception'
        status = 'failed'
        failure = {'message': '%s: %s' % (type(exc).__name__, exc)}
        exit_code = 1
    finally:
        child_ended = stop_child(active_proc)
        status, reason, exit_code, cleanup = finalize_cleanup_status(
            child_ended, status, reason, exit_code)
        for temp_path in temp_paths:
            try:
                if os.path.exists(temp_path):
                    os.unlink(temp_path)
            except OSError:
                pass
        progress.update(cleanup)
        progress['status'] = status
        progress['updated_utc'] = utc_text(utcnow())
        if failure is not None:
            progress['last_failure'] = failure
        if not child_ended:
            progress['cleanup_failed'] = True
        atomic_json(progress_path, progress)
        final = {
            'schema': 'peer-nopath-soak-final-1',
            'driver_pid': progress['driver_pid'],
            'driver_sha256': progress['driver_sha256'],
            'status': status,
            'reason': reason,
            'started_utc': utc_text(started),
            'finished_utc': utc_text(utcnow()),
            'deadline_utc': utc_text(deadline),
            'hard_deadline_utc': utc_text(HARD_DEADLINE),
            'soak_budget_seconds': round(max_duration_seconds, 3),
            'monotonic_cap_seconds_from_start': round(max_duration_seconds, 3),
            'session_seed': str(session_seed),
            'session_seed_hex': '0x%x' % session_seed,
            'batch_cases': args.batch_cases,
            'max_batches': args.max_batches,
            'batches_completed': progress['batches_completed'],
            'random_cases': progress['random_cases'],
            'kind1_draws': progress['kind1_draws'],
            'finder_calls': progress['finder_calls'],
            'finder_allocations': progress['finder_allocations'],
            'finder_releases': progress['finder_releases'],
            'qualified': progress['qualified'],
            'dual_axis': progress['dual_axis'],
            'l_waypoint': progress['l_waypoint'],
            'child_ended': child_ended,
            'child_running': progress['child_running'],
            'child_state': progress['child_state'],
            'cleanup_failed': not child_ended,
            'failure': failure,
            'last_batch': progress['last_batch'],
            'checks': checks,
            'process_flags': {
                'create_no_window': bool(CREATE_NO_WINDOW),
                'below_normal_priority_class': bool(BELOW_NORMAL_PRIORITY_CLASS),
                'shell': False,
                'one_child_at_a_time': True,
            },
        }
        atomic_json(final_path, final)
    return exit_code


if __name__ == '__main__':
    sys.exit(main())
