"""Phase4: offline checker proof on an isolated 46-required-module layout.

Copies the frozen client-candidate required modules from the read-only native
lab runtime into a fresh audit layout, then overwrites the three QA rows from
the pair directory, runs the pair's qqt-module-check.exe and keeps stdout,
stderr and the exit code.  Extra-module recovery mode is never used.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess

TASK = Path(r'E:/QQ堂/工作区/辅机持续优化-20261114')
FROZEN = Path(r'E:/QQ堂/工作区/版本1.31与旧版禁登-20261112/client-candidate')
RUNTIME = TASK / 'native-lab/host/runtime/client-patched'


def sha(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--pair', required=True, type=Path)
    parser.add_argument('--label', required=True)
    parser.add_argument('--layout', required=True, type=Path)
    args = parser.parse_args()
    pair = args.pair.resolve()
    layout = args.layout.resolve()
    assert not layout.exists(), 'layout must be fresh'
    assert layout.parent == (TASK / 'audit').resolve()
    assert layout.name.startswith('renderer-explore-exact-' + args.label + '-')
    assert pair.parent == (TASK / 'candidate').resolve()

    catalog = json.loads((pair / 'catalog.json').read_text(encoding='utf-8-sig'))
    required = [row for row in catalog if not row['optional_archive']]
    assert len(required) == 46, len(required)
    fresh = {'qqtfeatures.pyd', 'd3d8.dll', 'qqt-private-d3d8to9.dll'}
    layout.mkdir(parents=True)
    copied = {}
    for row in required:
        target = layout / row['path']
        target.parent.mkdir(parents=True, exist_ok=True)
        source = pair / row['path'] if row['path'] in fresh else RUNTIME / row['path']
        assert source.is_file(), source
        shutil.copy2(source, target)
        copied[row['path']] = sha(target)
        assert copied[row['path']] == row['sha256'], row['path']

    extra = []
    for path in sorted(layout.rglob('*')):
        if path.is_file():
            relative = path.relative_to(layout).as_posix()
            if relative not in copied:
                extra.append(relative)
    stray = sorted(set(os.listdir(layout)) - {row['path'] for row in required
                                              if '/' not in row['path']})
    checker = pair / 'qqt-module-check.exe'
    argv = [str(checker), '-client-root', str(layout)]
    proc = subprocess.run(argv, capture_output=True, timeout=180,
                          creationflags=0x08000000 | 0x00004000)
    stdout = proc.stdout.decode('utf-8', 'replace')
    stderr = proc.stderr.decode('utf-8', 'replace')
    payload = None
    try:
        payload = json.loads(stdout.strip().splitlines()[-1])
    except Exception:
        payload = None
    report = {
        'schema': 'qqt-qa-renderer-exact-offline-checker-v1',
        'label': args.label,
        'pair': str(pair),
        'layout': str(layout),
        'checker': str(checker),
        'checker_sha256': sha(checker),
        'argv': argv,
        'exit': proc.returncode,
        'stdout': stdout,
        'stderr': stderr,
        'payload': payload,
        'files_materialized': len(copied),
        'extra_files_in_layout': extra,
        'top_level_extra': stray,
        'recover_extra_modules_used': False,
        'hashes_match_pair_catalog': True,
        'qa_scope': 'isolated local layout only; no game directory, no execution of inspected modules',
    }
    report['passed'] = bool(proc.returncode == 0 and payload and payload.get('allowed') is True
                            and payload.get('files') == 46 and payload.get('modules') == 46
                            and payload.get('sample_execution') is False
                            and payload.get('scope') == 'local_game_directory_only')
    (layout.parent / ('renderer-explore-exact-%s-checker.json' % args.label)).write_text(
        json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    (layout.parent / ('renderer-explore-exact-%s-layout-path.txt' % args.label)).write_text(
        str(layout) + '\n', encoding='utf-8')
    print(json.dumps({'label': args.label, 'exit': proc.returncode,
                      'stdout': stdout.strip(), 'passed': report['passed'],
                      'layout': str(layout)}, ensure_ascii=False))
    return 0 if report['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
