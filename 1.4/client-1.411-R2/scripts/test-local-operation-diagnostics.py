"""Build the production diagnostics header as an owned x86 fixture.

No game, process attachment, input, deployment or installation changes.
The negative control removes long intervals only in a private header copy.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess


ROOT = Path(__file__).resolve().parents[1]
DEFAULT_CC = Path(r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe')


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-root', type=Path, default=ROOT)
    parser.add_argument('--compiler', type=Path, default=DEFAULT_CC)
    parser.add_argument('--work', type=Path, required=True)
    args = parser.parse_args()
    root = args.source_root.resolve()
    native = root/'native/qqt-features-adapted'
    work = args.work.resolve()
    if work.exists() and any(work.iterdir()):
        raise RuntimeError('work must be fresh; no cleanup is performed')
    work.mkdir(parents=True, exist_ok=True)
    source = native/'local_operation_diagnostics_test.cpp'
    header = native/'local_operation_diagnostics.h'
    shutil.copy2(source, work/source.name)
    report = dict(scope='production header x86 deterministic fixture; not game acceptance',
                  source_sha256=sha(source), header_sha256=sha(header), runs=[], passed=False)
    receipt = work/'RESULT.json'

    def save():
        receipt.write_text(json.dumps(report, indent=2, ensure_ascii=False)+'\n', encoding='utf-8')

    def run(label, command):
        result = subprocess.run([str(a) for a in command], stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, timeout=90,
                                creationflags=0x08000000 if os.name == 'nt' else 0)
        log = work/(label+'.log')
        log.write_bytes(result.stdout)
        record = dict(label=label, exit=result.returncode, command=[str(a) for a in command],
                      log=str(log), sha256=sha(log))
        match = re.search(rb'checks=(\d+) failures=(\d+) allocations=(\d+)', result.stdout)
        if match:
            record.update(checks=int(match[1]), failures=int(match[2]), allocations=int(match[3]))
        report['runs'].append(record)
        save()
        return record

    flags = ['-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static']
    try:
        binary = work/'product.exe'
        build = run('product-build', [args.compiler, *flags, '-I', native, work/source.name, '-o', binary])
        assert build['exit'] == 0, 'production fixture compile failed'
        result = run('product-run', [binary])
        assert result['exit'] == 0 and result.get('failures') == 0, 'production fixture failed'
        assert result.get('allocations') == 0, 'aggregation allocated memory'
        mutant = work/'negative-long-gap'
        mutant.mkdir()
        shutil.copy2(source, mutant/source.name)
        text = header.read_text('utf-8-sig')
        needle = 'void add(uint64_t ticks, const uint64_t* upperTicks) {'
        assert text.count(needle) == 1
        (mutant/header.name).write_text(text.replace(needle, needle+'\n        if (ticks > 1000000) return;'),
                                      encoding='utf-8', newline='\n')
        binary = mutant/'negative.exe'
        build = run('negative-build', [args.compiler, *flags, mutant/source.name, '-o', binary])
        assert build['exit'] == 0, 'negative fixture compile failed'
        result = run('negative-run', [binary])
        assert result['exit'] == 1 and result.get('failures', 0) > 0, 'negative did not reject lost stalls'
        report['passed'] = True
    finally:
        save()
    print(json.dumps(dict(passed=True, receipt=str(receipt)), ensure_ascii=False))


if __name__ == '__main__':
    main()
