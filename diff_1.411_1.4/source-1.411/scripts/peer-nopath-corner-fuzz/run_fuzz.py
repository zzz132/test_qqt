#!/usr/bin/env python3
"""Bounded offline runner for peer-nopath-corner-fuzz-20261114.

It compiles the real V2 product path with the owned native/finder stand-ins,
runs the deterministic oracle self-test and witness, then a bounded random
round. It also builds two audit-only temporary mutated headers (direct dual-
axis target, removed last-published chord proof) and requires the same witness
to fail through the independent closed-cell oracle.

It never launches Client.exe, a server, a window or a GUI, never installs a
pyd, never edits candidate/formal-source-v2, and never writes outside
-WorkRoot. -WorkRoot must be a fresh directory below the task audit tree.
"""
import argparse, hashlib, json, os, re, shutil, struct, subprocess, sys, time
from pathlib import Path

HERE = os.path.dirname(os.path.abspath(__file__))
TASK = os.path.abspath(os.path.join(HERE, '..', '..', '..'))
COMPILER = r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe'
TEST_FLAGS = ['-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static']
TEST_LINKS = ['-Wl,--image-base,0x1000000', '-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32',
              '-liphlpapi', '-lgdiplus', '-lole32', '-lgdi32']
V2 = os.path.join(TASK, 'candidate', 'formal-source-v2', 'qqt-features-adapted')
TEST = os.path.join(HERE, 'peer_nopath_corner_fuzz_test.cpp')
WITNESS_MARKER = 'private Q10 chord touches disallowed cell row=1 col=23'


def sha(path):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        for block in iter(lambda: f.read(1 << 20), b''):
            h.update(block)
    return h.hexdigest()


def pe_image_base(path):
    with open(path, 'rb') as f:
        data = f.read(0x200)
    if data[:2] != b'MZ':
        return None
    pe = struct.unpack_from('<I', data, 0x3c)[0]
    if data[pe:pe + 4] != b'PE\0\0':
        return None
    optional = pe + 24
    magic = struct.unpack_from('<H', data, optional)[0]
    if magic != 0x10b:
        return None
    return struct.unpack_from('<I', data, optional + 28)[0]


def run(name, command, work, timeout=300):
    started = time.monotonic()
    try:
        proc = subprocess.run(command, cwd=work, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, text=True,
                              errors='replace', timeout=timeout,
                              creationflags=0x08000000 if os.name == 'nt' else 0)
        output = proc.stdout or ''
        exit_code = proc.returncode
    except subprocess.TimeoutExpired as exc:
        output = (exc.stdout or '') if isinstance(exc.stdout, str) else ''
        output += '\nTIMEOUT\n'
        exit_code = 124
    log = os.path.join(work, name + '.log')
    with open(log, 'w', encoding='utf-8', errors='replace') as f:
        f.write(output)
    first = ''
    for line in output.splitlines():
        if line.startswith('first_failure ') or line.startswith('FAIL '):
            first = line
            break
    return {'command': command, 'exit': exit_code, 'seconds': round(time.monotonic() - started, 3),
            'log': log, 'first_failure': first, 'output': output}


def compile_exe(name, include_tree, work):
    exe = os.path.join(work, name + '.exe')
    command = [COMPILER] + TEST_FLAGS + ['-I', include_tree, TEST, '-o', exe] + TEST_LINKS
    result = run(name + '-build', command, work)
    result['exe'] = exe
    result['image_base'] = pe_image_base(exe) if result['exit'] == 0 and os.path.exists(exe) else None
    return result


def apply_mutations(work):
    direct = os.path.join(work, 'mut-direct')
    chord = os.path.join(work, 'mut-chord')
    shutil.copytree(V2, direct)
    shutil.copytree(V2, chord)
    p = os.path.join(direct, 'turn_autonomy.h')
    s = open(p, encoding='utf-8').read()
    old = '        a.nextX=nextX;a.nextY=nextY;a.edge=1;a.nativeEdge=1;a.nativeProved=1;a.failed=0;return true;'
    new = '        nextX=targetX;nextY=targetY;\n' + old
    if old not in s:
        raise SystemExit('direct-target mutation anchor missing')
    open(p, 'w', encoding='utf-8', newline='').write(s.replace(old, new, 1))
    p = os.path.join(chord, 'turn_autonomy.h')
    s = open(p, encoding='utf-8').read()
    old = '!autonomyFrameSegment(a,frameX,frameY,nx,ny,budget))'
    new = '!autonomyFrameSegment(a,a.x,a.y,nx,ny,budget))'
    if old not in s:
        raise SystemExit('chord mutation anchor missing')
    open(p, 'w', encoding='utf-8', newline='').write(s.replace(old, new, 1))
    return direct, chord


def main():
    global COMPILER
    parser = argparse.ArgumentParser()
    parser.add_argument('-WorkRoot', required=True)
    parser.add_argument('--seed', type=lambda v: int(v, 0), default=20261114)
    parser.add_argument('--cases', type=int, default=300)
    parser.add_argument('--max-failures', type=int, default=5)
    parser.add_argument('--time-limit-ms', type=int, default=120000)
    parser.add_argument('--skip-mutations', action='store_true')
    parser.add_argument('--compiler', default=COMPILER)
    args = parser.parse_args()
    COMPILER = args.compiler
    if not 1 <= args.cases <= 5000:
        parser.error('--cases must be in 1..5000')
    if not 1 <= args.max_failures <= 5:
        parser.error('--max-failures must be in 1..5')
    if not 100 <= args.time_limit_ms <= 120000:
        parser.error('--time-limit-ms must be in 100..120000')
    work = str(Path(args.WorkRoot).resolve())
    audit = str((Path(TASK) / 'audit').resolve())
    if Path(audit) not in Path(work).parents:
        raise SystemExit('WorkRoot must be below ' + audit)
    if os.path.isdir(work) and os.listdir(work):
        raise SystemExit('WorkRoot must be fresh; nothing is deleted: ' + work)
    os.makedirs(work, exist_ok=True)

    receipt = {
        'started_utc': time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
        'scope': 'offline product-path fuzz; owned native/finder stand-ins; no client/server/install',
        'seed': args.seed, 'cases': args.cases, 'max_failures': args.max_failures,
        'time_limit_ms': args.time_limit_ms, 'work_root': work,
        'compiler': COMPILER, 'test_flags': TEST_FLAGS + TEST_LINKS,
        'hashes': {
            'v2_turn_autonomy': sha(os.path.join(V2, 'turn_autonomy.h')),
            'v2_turn_predict': sha(os.path.join(V2, 'turn_predict.cpp')),
            'v2_turn_route_chase': sha(os.path.join(V2, 'turn_route_chase.h')),
            'fixture': sha(os.path.join(V2, 'turn_anchor_fixture.h')),
            'fuzz_test': sha(TEST),
        },
        'results': {},
    }

    normal = compile_exe('fuzz-v2', V2, work)
    receipt['results']['normal_build'] = {k: normal[k] for k in ('exit', 'image_base', 'log', 'seconds')}
    if normal['exit'] or normal['image_base'] != 0x1000000:
        print('VERIFY FAILED: normal build or image base')
        json.dump(receipt, open(os.path.join(work, 'receipt.json'), 'w', encoding='utf-8'), indent=2)
        return 1
    witness = run('witness-v2', [normal['exe'], '--witness-only'], work, 120)
    receipt['results']['witness_v2'] = {k: witness[k] for k in ('exit', 'first_failure', 'log', 'seconds')}
    if witness['exit'] != 0 or 'WITNESS PASS' not in witness['output']:
        print('VERIFY FAILED: V2 witness')
        json.dump(receipt, open(os.path.join(work, 'receipt.json'), 'w', encoding='utf-8'), indent=2)
        return 1

    fuzz = run('fuzz-v2-run', [normal['exe'], '--seed=' + str(args.seed),
                               '--cases=' + str(args.cases),
                               '--max-failures=' + str(args.max_failures),
                               '--time-limit-ms=' + str(args.time_limit_ms)],
               work, args.time_limit_ms / 1000.0 + 120)
    summary = [line for line in fuzz['output'].splitlines() if line.startswith('SUMMARY ')]
    coverage = [line for line in fuzz['output'].splitlines() if line.startswith('COVERAGE ')]
    finder = [line for line in fuzz['output'].splitlines() if line.startswith('FINDER ')]
    receipt['results']['fuzz_v2'] = {
        'exit': fuzz['exit'], 'seconds': fuzz['seconds'], 'log': fuzz['log'],
        'first_failure': fuzz['first_failure'], 'summary': summary,
        'coverage': coverage, 'finder': finder,
    }
    final_summary = summary[-1] if summary else ''
    counts = {key: int(value) for key, value in re.findall(r'(\w+)=(\d+)', final_summary)}
    ok = (fuzz['exit'] == 0 and not fuzz['first_failure']
          and 'witness=PASS straight=PASS' in final_summary
          and counts.get('cases') == args.cases
          and counts.get('generated') == args.cases
          and counts.get('testFailures') == 0
          and 'STOP time_limit' not in fuzz['output'])
    if not ok:
        print('VERIFY FAILED: bounded fuzz')
        json.dump(receipt, open(os.path.join(work, 'receipt.json'), 'w', encoding='utf-8'), indent=2)
        return 1

    if not args.skip_mutations:
        direct, chord = apply_mutations(work)
        receipt['hashes']['mut_direct'] = sha(os.path.join(direct, 'turn_autonomy.h'))
        receipt['hashes']['mut_chord'] = sha(os.path.join(chord, 'turn_autonomy.h'))
        for name, tree in (('mut-direct', direct), ('mut-chord', chord)):
            build = compile_exe('fuzz-' + name, tree, work)
            receipt['results'][name + '_build'] = {k: build[k] for k in ('exit', 'image_base', 'log', 'seconds')}
            if build['exit'] or build['image_base'] != 0x1000000:
                print('VERIFY FAILED: ' + name + ' build')
                json.dump(receipt, open(os.path.join(work, 'receipt.json'), 'w', encoding='utf-8'), indent=2)
                return 1
            mutant = run(name + '-witness', [build['exe'], '--witness-only'], work, 120)
            receipt['results'][name + '_witness'] = {
                'exit': mutant['exit'], 'first_failure': mutant['first_failure'],
                'log': mutant['log'], 'seconds': mutant['seconds'],
            }
            if mutant['exit'] == 0 or WITNESS_MARKER not in mutant['output']:
                print('VERIFY FAILED: ' + name + ' did not fail the independent oracle witness')
                json.dump(receipt, open(os.path.join(work, 'receipt.json'), 'w', encoding='utf-8'), indent=2)
                return 1

    receipt['finished_utc'] = time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())
    json.dump(receipt, open(os.path.join(work, 'receipt.json'), 'w', encoding='utf-8'), indent=2)
    print('VERIFY PASSED')
    print('\n'.join(summary))
    print('\n'.join(coverage))
    print('\n'.join(finder))
    return 0


if __name__ == '__main__':
    sys.exit(main())
