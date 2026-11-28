#!/usr/bin/env python3
"""Compile/run the owned x86 checkpoint adapter fixture, never a game process."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import time


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-root', type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument('--output-dir', type=Path, required=True)
    parser.add_argument('--compiler', type=Path, default=Path(
        r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe'))
    parser.add_argument('--zlib-dll', type=Path, required=True,
                        help='Existing x86 zlib1.dll; copied only into the owned fixture directory')
    args = parser.parse_args()
    source = args.source_root.resolve()
    output = args.output_dir.resolve()
    output.mkdir(parents=True, exist_ok=True)
    native = source / 'native/qqt-features-adapted'
    names = ['practice_checkpoint_blocks_test.cpp', 'practice_checkpoint_journal_test.cpp',
             'practice_checkpoint_native.h', 'practice_checkpoint_package.h',
             'practice_frame_timing.h', 'practice_data_replay.h', 'practice_record_qbv_file.cpp']
    receipt = {'scope': 'owned x86 adapter fixture; not live game acceptance',
               'passed': False, 'source': {n: sha(native / n) for n in names},
               'compiler': str(args.compiler), 'compiler_sha256': sha(args.compiler),
               'zlib_sha256': sha(args.zlib_dll), 'commands': []}
    shutil.copy2(args.zlib_dll, output / 'zlib1.dll')
    exe = output / 'checkpoint-blocks-test.exe'
    commands = [[str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
                 '-static', '-Wl,--image-base,0x20000000,--disable-dynamicbase',
                 str(native / names[0]), '-o', str(exe)], [str(exe)]]
    for index, cmd in enumerate(commands):
        before = time.monotonic()
        result = subprocess.run(cmd, cwd=output, capture_output=True, text=True,
                                encoding='utf-8', errors='replace', timeout=120)
        log = output / ('compile.txt' if index == 0 else 'run.txt')
        log.write_text(result.stdout + result.stderr, encoding='utf-8')
        receipt['commands'].append({'argv': cmd, 'returncode': result.returncode,
                                    'wall_seconds': time.monotonic() - before,
                                    'log': str(log), 'log_sha256': sha(log)})
        if result.returncode:
            break
    receipt['passed'] = len(receipt['commands']) == 2 and all(
        row['returncode'] == 0 for row in receipt['commands'])
    if receipt['passed']:
        output_text = (output / 'run.txt').read_text(encoding='utf-8')
        match = re.search(r'MINUTE_DECODE (.*)', output_text)
        receipt['minute_decode_fixture'] = dict(token.split('=', 1) for token in match[1].split())
        receipt['executable_sha256'] = sha(exe)
    (output / 'RESULT.json').write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + '\n',
                                      encoding='utf-8')
    print(json.dumps({'passed': receipt['passed'], 'result': str(output / 'RESULT.json')},
                     ensure_ascii=False))
    return 0 if receipt['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
