"""Bounded matrix runner for peer-nopath-live.

The matrix is explicit and finite:
  core:      baseline and/or candidate x {64,128,256} x passive
  movement:  baseline and/or candidate x 256 x {move-probe,stop-turn}
  both:      core + movement

It refuses a case unless the estimated setup+capture+cleanup fits before the
absolute UTC deadline, and it stops after the total output budget.  It never
starts a background task, never sends global input and never deletes prior
evidence.  A failed case stops the matrix by default so a repair can be made
before spending more time on repeated raw logs.

Usage:
  python suite.py --output-root <fresh audit dir> \
      --deadline-utc 2026-11-14T04:51:06Z --case-seconds 60 --matrix core \
      --candidate-module-dir <dir> --candidate-manifest <manifest.json>
  python suite.py --dry-run ...
"""
import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import subprocess
import sys
import time

TREE = Path(__file__).resolve().parents[2]
WORKSPACE = TREE.parent
RUN = Path(__file__).with_name('run.py')
DEFAULT_SERVER_PACKAGE = Path(
    r'E:\QQ堂\工作区\版本1.31与旧版禁登-20261112\server-release\打包批次'
    r'\QQTang-Server-1.31-20261112-Formal-PetMood\stage-server'
    r'\QQTang-Server-1.31-20261112-Formal-PetMood')


def require(value, message):
    if not value:
        raise RuntimeError(message)


def utc_now():
    return time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())


def utc_stamp():
    return time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())


def write_json(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temp = path.with_suffix(path.suffix + '.tmp')
    temp.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n',
                    encoding='utf-8')
    os.replace(temp, path)


def read_json(path):
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def tree_bytes(root):
    total = 0
    for path in Path(root).rglob('*'):
        if path.is_file():
            total += path.stat().st_size
    return total


def parse_deadline(value):
    text = str(value).strip()
    if text.endswith('Z'):
        text = text[:-1] + '+00:00'
    deadline = datetime.fromisoformat(text)
    if deadline.tzinfo is None:
        deadline = deadline.replace(tzinfo=timezone.utc)
    return deadline.astimezone(timezone.utc)


def build_matrix(args):
    variants = [value.strip() for value in args.variants.split(',') if value.strip()]
    require(variants and all(value in ('baseline', 'candidate') for value in variants),
            '--variants must contain baseline and/or candidate')
    require(len(set(variants)) == len(variants), 'duplicate --variants entry')
    require('candidate' not in variants or args.candidate_manifest is not None,
            'candidate matrix requires --candidate-manifest')
    require('candidate' not in variants or args.candidate_module_dir is not None,
            'candidate matrix requires --candidate-module-dir')
    cases = []
    if args.matrix in ('core', 'both'):
        for variant in variants:
            for fps in (64, 128, 256):
                cases.append({'variant': variant, 'fps': fps,
                              'scenario': 'passive'})
    if args.matrix in ('movement', 'both'):
        for variant in variants:
            for scenario in ('move-probe', 'stop-turn'):
                cases.append({'variant': variant, 'fps': 256,
                              'scenario': scenario})
    return cases


def case_command(args, case, output):
    command = [args.python, '-B', '-X', 'utf8', str(RUN),
               '--variant', case['variant'], '--fps', str(case['fps']),
               '--seconds', str(args.case_seconds),
               '--scenario', case['scenario'], '--output', str(output),
               '--deadline-utc', args.deadline_utc,
               '--server-package', str(args.server_package),
               '--max-role-bytes', str(args.max_role_bytes),
               '--move-role', args.move_role]
    if case['variant'] == 'candidate':
        command += ['--module-dir', str(args.candidate_module_dir),
                    '--candidate-manifest', str(args.candidate_manifest)]
    elif args.baseline_module_dir is not None:
        command += ['--module-dir', str(args.baseline_module_dir)]
    return command


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output-root', type=Path)
    parser.add_argument('--deadline-utc', required=True)
    parser.add_argument('--case-seconds', type=int, default=60,
                        help='per-case capture window (30..120)')
    parser.add_argument('--matrix', choices=('core', 'movement', 'both'),
                        default='core')
    parser.add_argument('--variants', default='baseline,candidate')
    parser.add_argument('--candidate-module-dir', type=Path)
    parser.add_argument('--candidate-manifest', type=Path)
    parser.add_argument('--baseline-module-dir', type=Path)
    parser.add_argument('--server-package', type=Path, default=DEFAULT_SERVER_PACKAGE)
    parser.add_argument('--python', default=sys.executable)
    parser.add_argument('--max-cases', type=int, default=12)
    parser.add_argument('--max-total-bytes', type=int, default=512 * 1024 * 1024)
    parser.add_argument('--max-role-bytes', type=int, default=32 * 1024 * 1024)
    parser.add_argument('--case-timeout', type=int, default=900)
    parser.add_argument('--move-role', choices=('guest', 'host'), default='guest')
    parser.add_argument('--continue-on-failure', action='store_true',
                        help='continue the matrix after a failed case (default stops)')
    parser.add_argument('--dry-run', action='store_true')
    args = parser.parse_args()
    require(os.name == 'nt' or args.dry_run, 'native matrix requires Windows')
    require(30 <= args.case_seconds <= 120,
            '--case-seconds must stay in 30..120')
    require(1 <= args.max_cases <= 64, '--max-cases must stay in 1..64')
    require(64 * 1024 * 1024 <= args.max_total_bytes <= 8 * 1024 * 1024 * 1024,
            '--max-total-bytes must stay in 64 MiB..8 GiB')
    require(1024 * 1024 <= args.max_role_bytes <= 256 * 1024 * 1024,
            '--max-role-bytes must stay in 1..256 MiB')
    require(180 <= args.case_timeout <= 1800,
            '--case-timeout must stay in 180..1800 seconds')
    require(Path(args.python).is_file(), '--python is missing')
    require(Path(RUN).is_file(), 'run.py is missing')
    require(Path(args.server_package).is_dir(),
            'server package is missing: %s' % args.server_package)
    if args.candidate_manifest is not None:
        require(Path(args.candidate_manifest).is_file(),
                'candidate manifest is missing')
    if args.candidate_module_dir is not None:
        require(Path(args.candidate_module_dir).is_dir(),
                'candidate module directory is missing')
    if args.baseline_module_dir is not None:
        require(Path(args.baseline_module_dir).is_dir(),
                'baseline module directory is missing')
    deadline = parse_deadline(args.deadline_utc)
    now = datetime.now(timezone.utc)
    cases = build_matrix(args)
    require(cases, 'matrix built no cases')
    require(len(cases) <= args.max_cases,
            'matrix has %d cases but --max-cases is %d'
            % (len(cases), args.max_cases))
    if not args.dry_run:
        print('peer-nopath-live suite.py: execution is DISABLED. '
              'subprocess.run(timeout) can kill only the driver and leave the '
              'two owned clients/login/server alive without restoring the lab '
              'pair. Use one supervised run.py case instead; the suite remains '
              'a matrix planner/dry-run until a Windows Job Object plus '
              'independent guarded cleanup is reviewed.', file=sys.stderr)
        return 2
    output_root = (args.output_root or (
        WORKSPACE / 'audit' / 'nopath-live-suite' / utc_stamp())).resolve()
    require(not output_root.exists(), 'use a fresh --output-root')
    require(output_root.is_relative_to((WORKSPACE / 'audit').resolve()),
            '--output-root must be a fresh child of this task audit directory')
    require(not output_root.is_relative_to(TREE),
            '--output-root must stay outside the Git tree')
    require(not output_root.is_relative_to(Path(args.server_package).resolve()),
            '--output-root must stay outside the released server package')
    estimate = 150 + args.case_seconds + 30
    report = {'status': 'planned', 'started_utc': utc_now(),
              'deadline_utc': deadline.isoformat(),
              'estimate_seconds_per_case': estimate,
              'case_seconds': args.case_seconds, 'matrix': args.matrix,
              'variants': args.variants, 'rows': [], 'skipped': [],
              'total_bytes': 0, 'max_total_bytes': args.max_total_bytes,
              'limitations': [
                  'A matrix pass is not user gameplay or visual acceptance.',
                  'The passive core cases do not manufacture wall/corner movement.',
                  'Movement cases fail closed if the own-window key/position probe fails.',
                  'Candidate admission requires the explicit Root manifest.',
              ]}
    if args.dry_run:
        for case in cases:
            print(json.dumps(case, ensure_ascii=False))
        print(json.dumps({'status': 'dry-run', 'cases': len(cases),
                          'deadline_utc': deadline.isoformat(),
                          'estimate_seconds_per_case': estimate,
                          'output_root': str(output_root)},
                         ensure_ascii=False))
        return 0
    output_root.mkdir(parents=True)
    write_json(output_root / 'suite.json', report)

    self_test = subprocess.run(
        [args.python, '-B', '-X', 'utf8', str(RUN), '--self-test'],
        capture_output=True, timeout=120,
        creationflags=subprocess.CREATE_NO_WINDOW)
    (output_root / 'run-self-test.txt').write_bytes(self_test.stdout + self_test.stderr)
    require(self_test.returncode == 0,
            'run.py --self-test failed before the matrix')
    report['self_test'] = 'passed'
    write_json(output_root / 'suite.json', report)

    stopped_reason = None
    for index, case in enumerate(cases):
        now = datetime.now(timezone.utc)
        remaining = (deadline - now).total_seconds()
        if remaining <= 0:
            stopped_reason = 'deadline_reached'
            report['skipped'].append(dict(index=index, case=case,
                                          reason='deadline_reached'))
            break
        if remaining < estimate:
            stopped_reason = 'deadline_estimate'
            report['skipped'].append(dict(index=index, case=case,
                                          reason='insufficient_time_remaining',
                                          remaining_seconds=round(remaining, 1)))
            break
        if len(report['rows']) >= args.max_cases:
            stopped_reason = 'max_cases'
            report['skipped'].append(dict(index=index, case=case,
                                          reason='max_cases'))
            break
        if report['total_bytes'] >= args.max_total_bytes:
            stopped_reason = 'output_budget'
            report['skipped'].append(dict(index=index, case=case,
                                          reason='output_budget'))
            break
        name = '%s-%d-%s-r%d' % (case['variant'], case['fps'],
                                 case['scenario'], index + 1)
        case_dir = output_root / name
        require(not case_dir.exists(), 'case output exists: %s' % case_dir)
        command = case_command(args, case, case_dir)
        row = {'index': index, 'case': case, 'directory': str(case_dir),
               'started_utc': utc_now(), 'command': command,
               'status': 'running'}
        report['rows'].append(row)
        write_json(output_root / 'suite.json', report)
        print('START %s' % name, flush=True)
        started = time.monotonic()
        try:
            result = subprocess.run(
                command, capture_output=True, timeout=args.case_timeout,
                creationflags=subprocess.CREATE_NO_WINDOW
                | subprocess.BELOW_NORMAL_PRIORITY_CLASS)
        except subprocess.TimeoutExpired:
            row['status'] = 'timeout'
            row['error'] = 'case exceeded --case-timeout'
            report['status'] = 'failed'
            stopped_reason = 'case_timeout'
            write_json(output_root / 'suite.json', report)
            break
        (case_dir / 'driver.log').write_bytes(result.stdout + result.stderr)
        row['exit'] = result.returncode
        row['elapsed_seconds'] = round(time.monotonic() - started, 2)
        row['finished_utc'] = utc_now()
        summary_path = case_dir / 'summary.json'
        if summary_path.is_file():
            summary = read_json(summary_path)
            row['case_status'] = summary.get('status')
            row['case_error'] = summary.get('error')
            row['case_summary'] = str(summary_path)
        else:
            row['case_status'] = 'missing_summary'
            row['case_error'] = 'summary.json was not written'
        row['status'] = 'passed' if (result.returncode == 0
                                     and row['case_status'] == 'passed') else 'failed'
        row['output_bytes'] = tree_bytes(case_dir)
        report['total_bytes'] += row['output_bytes']
        report['last_error'] = row.get('case_error') if row['status'] != 'passed' else None
        write_json(output_root / 'suite.json', report)
        print(json.dumps(row, ensure_ascii=False), flush=True)
        if row['status'] != 'passed':
            report['status'] = 'failed'
            if not args.continue_on_failure:
                stopped_reason = 'case_failed'
                break
        if report['total_bytes'] >= args.max_total_bytes:
            stopped_reason = 'output_budget'
            break
    if any(row['status'] == 'failed' for row in report['rows']):
        report['status'] = 'failed'
    elif stopped_reason in ('deadline_reached', 'deadline_estimate'):
        report['status'] = 'deadline'
    elif stopped_reason in ('output_budget', 'max_cases'):
        report['status'] = 'bounded_stop'
    elif stopped_reason is None and all(row['status'] == 'passed'
                                        for row in report['rows']):
        report['status'] = 'passed'
    else:
        report['status'] = 'partial'
    report['stopped_reason'] = stopped_reason
    report['finished_utc'] = utc_now()
    write_json(output_root / 'suite.json', report)
    print(json.dumps({'status': report['status'],
                      'suite': str(output_root / 'suite.json'),
                      'cases': len(report['rows']),
                      'total_bytes': report['total_bytes'],
                      'stopped_reason': stopped_reason},
                     ensure_ascii=False))
    if report['status'] == 'passed':
        return 0
    if report['status'] == 'failed':
        return 1
    return 2


if __name__ == '__main__':
    try:
        sys.exit(main())
    except RuntimeError as error:
        print('peer-nopath-live %s: %s' % (Path(__file__).name, error),
              file=sys.stderr)
        sys.exit(2)
