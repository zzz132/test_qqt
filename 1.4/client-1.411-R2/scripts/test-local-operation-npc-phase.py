"""Compile production NPC/world cadence composition as an owned x86 fixture.

This never starts a game, writes another process, or updates an installation.
An independent legacy-selection mutant must reproduce the0/2 dispatch fault.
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
DEFAULT_CC = Path(r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe')


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--native-root', type=Path, default=ROOT/'native/qqt-features-adapted')
    parser.add_argument('--compiler', type=Path, default=DEFAULT_CC)
    parser.add_argument('--work', type=Path, required=True)
    args = parser.parse_args()
    work = args.work.resolve()
    if work.exists() and any(work.iterdir()):
        raise RuntimeError('work must be fresh; no cleanup is performed')
    work.mkdir(parents=True, exist_ok=True)
    native = args.native_root.resolve()
    source = ROOT/'native/qqt-features-adapted/local_operation_npc_phase_test.cpp'
    own_source = work/source.name
    shutil.copy2(source, own_source)
    report = dict(scope='production WorldClock/NPC plan owned-x86 fixture; no game acceptance',
                  native_root=str(native), source_sha256=sha(source),
                  npc_header_sha256=sha(native/'npc_tick_rate.h'),
                  world_header_sha256=sha(native/'local_operation_rate.h'), runs=[], passed=False)
    report_path = work/'RESULT.json'

    def save():
        report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')

    def run(label, command):
        start = time.monotonic()
        result = subprocess.run([str(a) for a in command], stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, timeout=90,
                                creationflags=0x08000000 if os.name == 'nt' else 0)
        log = work/(label+'.log')
        log.write_bytes(result.stdout)
        record = dict(label=label, exit=result.returncode, command=[str(a) for a in command],
                      seconds=round(time.monotonic()-start, 3), log=str(log), sha256=sha(log))
        match = re.search(rb'checks=(\d+) failures=(\d+)', result.stdout)
        if match:
            record.update(checks=int(match[1]), failures=int(match[2]))
        report['runs'].append(record)
        save()
        return record

    flags = ['-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static']
    links = ['-luser32']
    try:
        product = work/'product.exe'
        build = run('product-build', [args.compiler, *flags, '-I', native, own_source, '-o', product, *links])
        assert build['exit'] == 0, 'product fixture did not compile'
        result = run('product-run', [product])
        assert result['exit'] == 0 and result.get('failures') == 0, 'product cadence composition failed'
        # Keep sibling shared-header relationships intact. Only this private
        # copy is changed, and only active1024 plan selection is reverted.
        mutant_native = work/'legacy-selection'/native.parent.name
        shutil.copytree(native.parent, mutant_native)
        header = mutant_native/native.name/'npc_tick_rate.h'
        text = header.read_text('utf-8-sig')
        needle = '? operationPlan(beforeClock,elapsed) : plan(beforeClock,elapsed);'
        assert text.count(needle) == 1
        header.write_text(text.replace(needle, '? plan(beforeClock,elapsed) : plan(beforeClock,elapsed);'),
                          encoding='utf-8', newline='\n')
        mutant = work/'legacy-selection.exe'
        build = run('legacy-selection-build', [args.compiler, *flags, '-I', header.parent,
                                                own_source, '-o', mutant, *links])
        assert build['exit'] == 0, 'negative fixture did not compile'
        result = run('legacy-selection-run', [mutant])
        assert result['exit'] == 1 and result.get('failures', 0) > 0, 'negative must detect old0/2 defect'
        report['passed'] = True
    finally:
        save()
    print(json.dumps(dict(passed=True, receipt=str(report_path)), ensure_ascii=False))


if __name__ == '__main__':
    main()
