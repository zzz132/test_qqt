"""Phase4: read-only copy of the exact-HD scaler module tree, per-file SHA
manifest, then an unmodified baseline rebuild proven by normalized PE hash.

No source edits, no install, no game.  Fresh output only (no rmtree).
"""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import shutil
import struct
import subprocess

TASK = Path(r'E:/QQ堂/工作区/辅机持续优化-20261114')
EXACT_NATIVE = Path(r'E:/QQ堂/工作区/人物怪物全量高清化-20261108/audit/renderer-exact-source/native')
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/i686-w64-mingw32-clang++.exe')
INSTALLED = TASK / 'native-lab/host/runtime/client-patched/d3d8.dll'
INSTALLED_SHA = '270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d89b1f3abcfa'
INSTALLED_NORMALIZED = '9bfa017e7000d3eb4f72c9d81a338dd5affe6c14b6056d615fdf15f6da853c1b'
INSTALLED_SIZE = 1739776
PINS = {
    'qqt-scale/scaler.cpp': '74dfdbcb098b82c2144b080e9355f3788cb2aad836fc68415d6e4e53fffaa5f5',
    'qqt-scale/window.cpp': '1bf2dd842613212316482e10d43d2b54ba1a1882adce8e7f60eb54960f3a7273',
    'qqt-scale/hd_image_adapter.h': '01686e933d13b57a076922e00e1d17c1fbb3a5108db997c60e240ae538100024',
}
SUBTREES = ('qqt-scale', 'common', 'qqt-features')


def sha(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest()


def pe_details(path: Path, normalize: bool = True) -> dict:
    data = bytearray(path.read_bytes())
    pe = struct.unpack_from('<I', data, 0x3c)[0]
    assert data[pe:pe + 4] == b'PE\0\0'
    machine, sections = struct.unpack_from('<HH', data, pe + 4)
    stamp = struct.unpack_from('<I', data, pe + 8)[0]
    optional = pe + 24
    optional_size = struct.unpack_from('<H', data, pe + 20)[0]
    section_table = optional + optional_size
    assert struct.unpack_from('<H', data, optional)[0] == 0x10b and machine == 0x14c
    fields = [{'name': 'PE.TimeDateStamp', 'offset': pe + 8, 'value': stamp}]
    rows = []
    for index in range(sections):
        offset = section_table + 40 * index
        name = bytes(data[offset:offset + 8]).rstrip(b'\0').decode('ascii')
        size, raw = struct.unpack_from('<II', data, offset + 16)
        rows.append({'name': name, 'size': size, 'raw': raw})
        if name == '.buildid':
            value = struct.unpack_from('<I', data, raw + 4)[0]
            assert value == stamp, (str(path), stamp, value)
            fields.append({'name': '.buildid.link_stamp', 'offset': raw + 4, 'value': value})
    detail = {'sha256': sha(path), 'size': len(data),
              'image_base': hex(struct.unpack_from('<I', data, optional + 28)[0]),
              'size_of_code': struct.unpack_from('<I', data, optional + 4)[0],
              'fields': fields, 'normalized_sha256': None}
    if normalize:
        for field in fields:
            data[field['offset']:field['offset'] + 4] = b'\0' * 4
        for row in rows:
            row['normalized_sha256'] = hashlib.sha256(
                data[row['raw']:row['raw'] + row['size']]).hexdigest()
        detail['sections'] = rows
        detail['normalized_sha256'] = hashlib.sha256(data).hexdigest()
    return detail


def manifest(root: Path) -> dict:
    rows = {}
    for path in sorted(root.rglob('*')):
        if path.is_file():
            rows[path.relative_to(root).as_posix()] = {
                'sha256': sha(path), 'size': path.stat().st_size}
    return rows


def build(source: Path, out_dll: Path) -> dict:
    argv = [str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
            '-DUNICODE', '-D_UNICODE', '-I', str(source / 'qqt-scale' / 'third_party'),
            str(source / 'qqt-scale' / 'scaler.cpp'), str(source / 'qqt-scale' / 'window.cpp'),
            '-luser32', '-lgdi32', '-lole32', '-luuid', '-lbcrypt',
            '-o', str(out_dll), '-shared', str(source / 'qqt-scale' / 'qqt-scale-mingw.def'),
            '-Wl,--kill-at']
    proc = subprocess.run(argv, capture_output=True, timeout=300,
                          creationflags=0x08000000 | 0x00004000)
    return {'argv': argv, 'exit': proc.returncode,
            'output': (proc.stdout + proc.stderr).decode('utf-8', 'replace')[-4000:]}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    output = args.output.resolve()
    assert not output.exists(), 'output must be fresh'
    assert output.parent == (TASK / 'candidate').resolve(), 'output under task candidate/'
    assert output.name.startswith('qa-renderer-exact-source-')
    source = output / 'source'
    source.mkdir(parents=True)
    copied = {}
    for name in SUBTREES:
        shutil.copytree(EXACT_NATIVE / name, source / name)
        for path in sorted((source / name).rglob('*')):
            if path.is_file():
                copied[path.relative_to(source).as_posix()] = {
                    'sha256': sha(path), 'size': path.stat().st_size}
    for relative, expected in PINS.items():
        assert copied[relative]['sha256'] == expected, relative
        assert sha(EXACT_NATIVE / relative) == expected, relative
    assert sha(INSTALLED) == INSTALLED_SHA
    reference = pe_details(INSTALLED, normalize=True)
    assert reference['size'] == INSTALLED_SIZE
    assert reference['normalized_sha256'] == INSTALLED_NORMALIZED

    baseline_dir = output / 'baseline'
    baseline_dir.mkdir()
    baseline_dll = baseline_dir / 'd3d8.dll'
    baseline_build = build(source, baseline_dll)
    (baseline_dir / 'build.log').write_text(json.dumps(baseline_build, indent=2) + '\n',
                                            encoding='utf-8')
    assert baseline_build['exit'] == 0, baseline_build['output']
    baseline = pe_details(baseline_dll)
    matches = baseline['normalized_sha256'] == INSTALLED_NORMALIZED
    report = {
        'schema': 'qqt-qa-renderer-exact-source-copy-v1',
        'scope': 'read-only source copy + unmodified baseline rebuild; no edit, no install, no game',
        'exact_source': str(EXACT_NATIVE),
        'copy': str(source),
        'pins': PINS,
        'copied_file_count': len(copied),
        'files': copied,
        'installed_reference': {
            'path': str(INSTALLED), 'sha256': reference['sha256'],
            'size': reference['size'], 'normalized_sha256': reference['normalized_sha256'],
            'fields': reference['fields'], 'size_of_code': reference['size_of_code']},
        'baseline_build': {'argv': baseline_build['argv'], 'exit': baseline_build['exit']},
        'baseline_module': baseline,
        'baseline_normalized_matches_installed': matches,
        'stamp_policy': 'only PE.TimeDateStamp and .buildid.link_stamp zeroed, each verified equal first',
    }
    (output / 'EXACT-SOURCE-COPY.json').write_text(
        json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(json.dumps({'copy': str(source), 'files': len(copied),
                      'baseline_sha256': baseline['sha256'],
                      'baseline_size': baseline['size'],
                      'baseline_normalized': baseline['normalized_sha256'],
                      'matches_installed': matches}, ensure_ascii=False))
    return 0 if matches else 1


if __name__ == '__main__':
    raise SystemExit(main())
