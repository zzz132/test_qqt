"""Run aux-only FA5 native-instruction/transaction fixtures; never a game.

The full copied FA5 handler uses explicit lookup/visibility/sender/state stubs.
Its real setter prefix performs coordinate writes. This is not game acceptance.

The default build must not bind the optional position observer or emit its
ring. Diagnostic builds define QQT_POSITION_WRITER_WITNESS=1 explicitly.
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
CASES = (
    # source, witness macro, output tag suffix, what the symbol table must show
    ('adventure_peer_hit_position_test.cpp', 0, None),
    ('adventure_peer_hit_native_test.cpp', 0, None),
    ('adventure_peer_hit_native_test.cpp', 1, 'witness'),
    ('adventure_peer_hit_10f7_native_test.cpp', 0, None),
    ('position_writer_observer_test.cpp', 1, None),
    ('position_writer_default_off_test.cpp', 0, None),
)


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if sha(args.client) != CLIENT_SHA:
        raise RuntimeError('Unreviewed Client.exe: refuse to execute copied instructions')
    nm = args.compiler.parent / 'llvm-nm.exe'
    if not nm.is_file():
        raise RuntimeError(f'required symbol reader missing: {nm}')
    args.output = args.output.resolve()
    args.output.mkdir(parents=True, exist_ok=True)
    sources = sorted({ROOT / 'native/qqt-features' / name for name, _, _ in CASES})
    found, pending = set(), list(sources)
    while pending:
        path = pending.pop()
        if path in found:
            continue
        found.add(path)
        for name in re.findall(r'^\s*#include\s+"([^"]+)"', path.read_text('utf-8-sig'), re.M):
            dep = (path.parent / name).resolve()
            if dep.is_file():
                pending.append(dep)
    before = {str(p.relative_to(ROOT)): sha(p) for p in sorted(found)}
    report = {'passed': False,
              'scope': 'aux-only; host unchanged; default-off and witness builds; owned native fixtures, no game',
              'client_sha256': CLIENT_SHA, 'compiler_sha256': sha(args.compiler),
              'source_inputs': before, 'tests': []}
    for source_name, witness, suffix in CASES:
        source = ROOT / 'native/qqt-features' / source_name
        tag = source.stem + (f'-{suffix}' if suffix else '')
        exe = args.output / (tag + '.exe')
        compile_cmd = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror']
        if witness:
            compile_cmd.append('-DQQT_POSITION_WRITER_WITNESS=1')
        compile_cmd += ['-static', '-municode',
                        '-Wl,--image-base,0x20000000,--disable-dynamicbase',
                        str(source), '-o', str(exe), '-luser32', '-ladvapi32', '-lbcrypt']
        row = {'source': str(source.relative_to(ROOT)), 'witness': witness, 'commands': []}
        report['tests'].append(row)
        for index, cmd in enumerate((compile_cmd, [str(exe), str(args.client)])):
            started = time.monotonic()
            result = subprocess.run(cmd, capture_output=True, timeout=120)
            log = args.output / (tag + ('.build.log' if index == 0 else '.run.log'))
            log.write_bytes(result.stdout + result.stderr)
            row['commands'].append({'argv': cmd, 'exit_code': result.returncode,
                                    'seconds': round(time.monotonic() - started, 3),
                                    'log': str(log), 'log_sha256': sha(log)})
            if result.returncode:
                break
        if len(row['commands']) == 2 and all(c['exit_code'] == 0 for c in row['commands']):
            nm_result = subprocess.run([str(nm), '--defined-only', '--demangle', str(exe)],
                                       capture_output=True, text=True, encoding='utf-8',
                                       errors='replace', timeout=120)
            nm_log = args.output / (tag + '.nm.log')
            nm_log.write_text(nm_result.stdout + nm_result.stderr, encoding='utf-8')
            symbols = nm_result.stdout + nm_result.stderr
            present = ['qqt_aphp_keep_calls', 'qqt_aphp_keep_hit',
                       'qqt_aphp_10f7_calls', 'qqt_aphp_10f7_accepted',
                       'qqt_aphp_10f7_hit']
            if witness:
                present += ['QQT_PositionWitnessV1', 'qqt_aphp_position_calls',
                            'qqt_aphp_position_records', 'qqt_aphp_position_lost',
                            'QqtAdventurePeerHitPosition::Observe',
                            'QqtNativePositionObserver::positionObserver']
            absent = [] if witness else ['QQT_PositionWitnessV1', 'qqt_aphp_position_',
                                         'QqtAdventurePeerHitPosition::Observe',
                                         'QqtNativePositionObserver']
            symbol_ok = nm_result.returncode == 0 and all(s in symbols for s in present) and \
                all(s not in symbols for s in absent)
            row['symbols'] = {'ok': symbol_ok, 'present': present, 'absent': absent,
                              'exit_code': nm_result.returncode, 'log': str(nm_log),
                              'log_sha256': sha(nm_log)}
        else:
            row['symbols'] = {'ok': False, 'reason': 'compile or run failed'}
        row['passed'] = (len(row['commands']) == 2 and all(c['exit_code'] == 0 for c in row['commands'])
                         and row['symbols']['ok'])
        if exe.exists():
            row['exe_sha256'] = sha(exe)
        if not row['passed']:
            break
    report['source_drift'] = before != {str(p.relative_to(ROOT)): sha(p) for p in sorted(found)}
    report['passed'] = (len(report['tests']) == len(CASES) and not report['source_drift']
                        and all(t['passed'] for t in report['tests']))
    path = args.output / 'RESULT.json'
    path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', 'utf-8')
    print(json.dumps({'passed': report['passed'], 'report': str(path)}, ensure_ascii=True))
    return 0 if report['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
