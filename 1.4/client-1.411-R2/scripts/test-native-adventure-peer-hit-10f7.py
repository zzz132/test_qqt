"""0x10F7 NotifyPropTrigger coordinate-write regression; never a game.

Runs the same owned-relocated-Client fixture twice, as two independent cases:

1. product: compile + run against the current working-tree header
   (native/qqt-features/adventure_peer_hit_position.h) -> must pass;
2. baseline: compile + run the identical fixture source against the frozen
   pre-change header -> the build must succeed and the run must fail with
   exactly the own-aux coordinate assertion.

The baseline header is resolved read-only and SHA-verified, so a plain GitHub
checkout can reproduce this gate without any private audit file:

  default --baseline-ref 88dc9ee8a5c3e51dd30c5f74becec5fe0ee0422d:native/qqt-features/adventure_peer_hit_position.h
  alternative --baseline-header <path>

The fixture copies the real 0x601C7B..0x601D86 handler, the v7 blocks
0x623580/0x6235A0 and the real 0x5AD322 write prefix; trigger/actor lookups,
0x5F0559, 0x5F98C9 and the 0x622390 reporter are explicit stubs.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import time

ROOT = Path(__file__).resolve().parents[1]
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
BASELINE_HEADER_SHA = 'c724723172eb4d98ac226edc6ff23fb63497c2682a834f6983858745a1b2af71'
# Same frozen header as a LF-normalized git blob, so a Linux checkout with
# core.autocrlf=false verifies against the same content.
BASELINE_BLOB_SHA = '18624f3d739e8874b20e524c7c0259fa6dc2fd488982ee8a4a5011c4ea5ed448'
BASELINE_REF = '88dc9ee8a5c3e51dd30c5f74becec5fe0ee0422d:native/qqt-features/adventure_peer_hit_position.h'
# The baseline build must fail on this exact behavioral assertion, not on any
# build/ABI break of the fixture itself.
EXPECTED_BASELINE_FAILURE = 'FAIL own aux keeps current and previous position on the first trigger'
HEADER = ROOT / 'native/qqt-features/adventure_peer_hit_position.h'
FIXTURE = ROOT / 'native/qqt-features/adventure_peer_hit_10f7_native_test.cpp'


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def normalize_header(data):
    """Return the frozen header in the repository checkout form (CRLF)."""
    normalized = data.replace(b'\r\n', b'\n')
    return normalized, normalized.replace(b'\n', b'\r\n')


def resolve_baseline(explicit):
    if explicit:
        source = {'kind': 'file', 'path': str(explicit.resolve())}
        data = explicit.read_bytes()
    else:
        result = subprocess.run(['git', '-C', str(ROOT), 'show', BASELINE_REF],
                                capture_output=True, timeout=120)
        if result.returncode:
            raise RuntimeError('git show failed for baseline ref: ' +
                               result.stderr.decode('utf-8', 'replace'))
        source = {'kind': 'git-show', 'path': BASELINE_REF}
        data = result.stdout
    lf, checkout = normalize_header(data)
    if hashlib.sha256(lf).hexdigest() != BASELINE_BLOB_SHA:
        raise RuntimeError('frozen pre-change header content drifted')
    source.update(bytes=checkout, sha256=hashlib.sha256(checkout).hexdigest(),
                  lf_sha256=hashlib.sha256(lf).hexdigest())
    return source


def closure(source):
    found, pending = set(), [source]
    while pending:
        path = pending.pop()
        if path in found:
            continue
        found.add(path)
        for name in re.findall(r'^\s*#include\s+"([^"]+)"', path.read_text('utf-8-sig'), re.M):
            dependency = (path.parent / name).resolve()
            if dependency.is_file():
                pending.append(dependency)
    return sorted(found)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--baseline-header', type=Path,
                        help='frozen pre-change header (SHA verified)')
    parser.add_argument('--baseline-ref', default=BASELINE_REF,
                        help='read-only git ref:path for the frozen pre-change header')
    args = parser.parse_args()
    if sha(args.client) != CLIENT_SHA:
        raise RuntimeError('Unreviewed Client.exe: refuse to execute copied instructions')
    baseline = resolve_baseline(args.baseline_header)
    if baseline['sha256'] != BASELINE_HEADER_SHA:
        raise RuntimeError(f"frozen pre-change header drifted: {baseline['sha256']}")
    args.output = args.output.resolve()
    args.output.mkdir(parents=True, exist_ok=True)
    report = {'passed': False,
              'scope': '0x10F7 own-aux coordinate call only; owned native fixture, no game',
              'client_sha256': CLIENT_SHA, 'compiler_sha256': sha(args.compiler),
              'product_header': {'path': str(HEADER), 'sha256': sha(HEADER)},
              'product_source_inputs': {str(p.relative_to(ROOT)): sha(p)
                                        for p in closure(FIXTURE)},
              'baseline_header': {'source': baseline['kind'], 'path': baseline['path'],
                                  'sha256': baseline['sha256'],
                                  'lf_sha256': baseline['lf_sha256'],
                                  'expected_failure': EXPECTED_BASELINE_FAILURE},
              'tests': []}

    def run_case(name, source):
        exe = args.output / (name + '.exe')
        command = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
                   '-static', '-municode', '-Wl,--image-base,0x20000000,--disable-dynamicbase',
                   str(source), '-o', str(exe), '-luser32', '-ladvapi32', '-lbcrypt']
        row = {'case': name, 'source': str(source), 'commands': []}
        report['tests'].append(row)
        started = time.monotonic()
        build = subprocess.run(command, capture_output=True, timeout=180)
        build_log = args.output / (name + '.build.log')
        build_log.write_bytes(build.stdout + build.stderr)
        row['commands'].append({'kind': 'build', 'argv': command, 'exit_code': build.returncode,
                                'seconds': round(time.monotonic() - started, 3),
                                'log': str(build_log), 'log_sha256': sha(build_log)})
        row['build_ok'] = build.returncode == 0
        row['run_ok'] = False
        row['failure_line'] = None
        if not row['build_ok'] or not exe.is_file():
            return row
        run_command = [str(exe), str(args.client)]
        started = time.monotonic()
        run = subprocess.run(run_command, capture_output=True, timeout=180)
        run_log = args.output / (name + '.run.log')
        run_log.write_bytes(run.stdout + run.stderr)
        row['commands'].append({'kind': 'run', 'argv': run_command, 'exit_code': run.returncode,
                                'seconds': round(time.monotonic() - started, 3),
                                'log': str(run_log), 'log_sha256': sha(run_log)})
        row['exe_sha256'] = sha(exe)
        row['run_ok'] = run.returncode == 0
        text = run_log.read_text('utf-8', 'replace')
        row['failure_line'] = next((line for line in text.splitlines()
                                    if line.startswith('FAIL ')), None)
        return row

    product = run_case('product-10f7', FIXTURE)
    baseline_dir = args.output / 'baseline-source'
    for path in closure(FIXTURE):
        destination = baseline_dir / path.relative_to(ROOT)
        destination.parent.mkdir(parents=True, exist_ok=True)
        destination.write_bytes(baseline['bytes'] if path == HEADER else path.read_bytes())
    baseline_tree_header = baseline_dir / HEADER.relative_to(ROOT)
    baseline_case = run_case('baseline-10f7',
                             baseline_dir / FIXTURE.relative_to(ROOT))
    baseline_case['source_inputs'] = {str(p.relative_to(baseline_dir)): sha(p)
                                      for p in sorted(baseline_dir.rglob('*')) if p.is_file()}
    baseline_case['baseline_header_sha256'] = sha(baseline_tree_header)
    baseline_case['expected_failure'] = EXPECTED_BASELINE_FAILURE
    baseline_case['rejected_at_expected_assertion'] = (
        baseline_case['build_ok'] and baseline_case['failure_line'] == EXPECTED_BASELINE_FAILURE)
    report['passed'] = (product['build_ok'] and product['run_ok']
                        and baseline_case['build_ok']
                        and baseline_case['rejected_at_expected_assertion']
                        and baseline_case['baseline_header_sha256'] == BASELINE_HEADER_SHA)
    path = args.output / 'RESULT.json'
    path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', 'utf-8')
    print(json.dumps({'passed': report['passed'],
                      'product_build': product['build_ok'],
                      'product_run_ok': product['run_ok'],
                      'product_run_exit': product['commands'][-1]['exit_code']
                      if len(product['commands']) > 1 else None,
                      'baseline_build': baseline_case['build_ok'],
                      'baseline_run_exit': baseline_case['commands'][-1]['exit_code']
                      if len(baseline_case['commands']) > 1 else None,
                      'baseline_failure': baseline_case['failure_line'],
                      'baseline_expected': EXPECTED_BASELINE_FAILURE,
                      'report': str(path)}, ensure_ascii=True))
    return 0 if report['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
