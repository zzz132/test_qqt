"""Run owned x86 practice/retail-instruction fixtures, without starting a game.

Relive's transition and graphics boundaries are stubs. The late-flame test
executes the copied retail summation loop and production hook. These checks
prove their stated boundaries, not live gameplay or client installation.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import time

ROOT = Path(__file__).resolve().parents[1]
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def inputs(source):
    found, pending = set(), [source]
    while pending:
        path = pending.pop()
        if path in found:
            continue
        found.add(path)
        for name in re.findall(r'^\s*#include\s+"([^"]+)"', path.read_text('utf-8-sig'), re.M):
            dep = (path.parent / name).resolve()
            if dep.is_file():
                pending.append(dep)
    return {str(p.relative_to(ROOT)): sha(p) for p in sorted(found)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--zlib-dll', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if sha(args.client) != CLIENT_SHA:
        raise RuntimeError('Unreviewed retail image; refuse to execute copied instructions')
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    shutil.copy2(args.zlib_dll, output / 'zlib1.dll')
    env = dict(os.environ)
    env['QQT_FIXTURE_SAVE_ROOT'] = str(output / 'owned-slot-files')
    Path(env['QQT_FIXTURE_SAVE_ROOT']).mkdir(exist_ok=True)
    tests = (
        ('region-bounds', 'qqt-features-adapted/practice_region_bounds_test.cpp', False, False),
        ('checkpoint-slot', 'qqt-features-adapted/practice_checkpoint_slot_test.cpp', False, False),
        ('revive', 'qqt-features/adventure_revive_protection_test.cpp', False, True),
        ('late-flame', 'qqt-features/adventure_flame_late_damage_test.cpp', True, True),
    )
    receipt = {'passed': False, 'client_sha256': CLIENT_SHA,
               'compiler_sha256': sha(args.compiler), 'zlib_sha256': sha(args.zlib_dll),
               'scope': 'owned fixtures; no game, server, desktop control or installation',
               'tests': []}
    for name, relative, unicode_entry, retail_argument in tests:
        source = ROOT / 'native' / relative
        before = inputs(source)
        exe = output / (name + '.exe')
        command = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
                   '-Wl,--image-base,0x20000000,--disable-dynamicbase']
        if unicode_entry:
            command.append('-municode')
        command += [str(source), '-o', str(exe), '-luser32', '-ladvapi32', '-lbcrypt']
        commands = [command, [str(exe)] + ([str(args.client)] if retail_argument else [])]
        row = {'name': name, 'inputs': before, 'commands': []}
        receipt['tests'].append(row)
        for index, cmd in enumerate(commands):
            started = time.monotonic()
            run = subprocess.run(cmd, cwd=output, env=env, capture_output=True, timeout=120)
            log = output / (name + ('.build.log' if index == 0 else '.run.log'))
            log.write_bytes(run.stdout + run.stderr)
            row['commands'].append({'argv': cmd, 'exit_code': run.returncode,
                                    'seconds': round(time.monotonic() - started, 3),
                                    'log': str(log), 'log_sha256': sha(log)})
            if run.returncode:
                break
        row['source_drift'] = before != inputs(source)
        row['passed'] = len(row['commands']) == 2 and not row['source_drift'] and all(
            step['exit_code'] == 0 for step in row['commands'])
        if exe.exists():
            row['exe_sha256'] = sha(exe)
        if not row['passed']:
            break
    receipt['passed'] = len(receipt['tests']) == len(tests) and all(t['passed'] for t in receipt['tests'])
    report = output / 'RESULT.json'
    report.write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + '\n', 'utf-8')
    print(json.dumps({'passed': receipt['passed'], 'report': str(report),
                      'tests': [{'name': t['name'], 'passed': t['passed']} for t in receipt['tests']]},
                     ensure_ascii=True))
    return 0 if receipt['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
