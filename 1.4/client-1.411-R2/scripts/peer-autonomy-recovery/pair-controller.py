"""Pair one reviewed native module with the exact frozen 1.31 controller.

This is local integration tooling. It does not install or launch a game.
Only the qqtfeatures catalog row differs from the frozen controller inputs.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import time

FROZEN = Path(r'E:\QQ堂\工作区\版本1.31与旧版禁登-20261112\client-candidate')
CWD = Path(r'E:\QQ堂\工作区\综合返修-20261102\src')
GO = Path(r'C:\Program Files\Go\bin\go.exe')
BASE_PYD = 'd42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c'
BASE_CORE = '3d8ce8e1f4d7feea3456a28a78efd39e8fcd15e623b783cf32b5d2270558c99d'


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def write(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--features', required=True, type=Path)
    parser.add_argument('--task-root', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    features, output = args.features.resolve(), args.output.resolve()
    assert sha(FROZEN / 'qqtfeatures.pyd') == BASE_PYD
    assert sha(FROZEN / 'qqt-launcher-core.exe') == BASE_CORE
    assert not output.exists() and features.is_file()
    assert output.is_relative_to(args.task_root.resolve() / 'candidate')
    assert features.suffix.lower() == '.pyd'
    output.mkdir(parents=True)
    catalog = json.loads((FROZEN / 'catalog.json').read_text(encoding='utf-8-sig'))
    baseline = json.loads(json.dumps(catalog))
    rows = [row for row in catalog if row['path'] == 'qqtfeatures.pyd']
    assert len(rows) == 1 and rows[0]['sha256'] == BASE_PYD and not rows[0]['optional_archive']
    rows[0]['sha256'], rows[0]['size'] = sha(features), features.stat().st_size
    assert [i for i in range(len(catalog)) if catalog[i] != baseline[i]] == [catalog.index(rows[0])]
    write(output / 'catalog.json', catalog)
    overlay = json.loads((FROZEN / 'controller-overlay-1.31.json').read_text(encoding='utf-8-sig'))
    catalog_keys = [key for key, value in overlay['Replace'].items()
                    if Path(value).resolve() == (FROZEN / 'catalog.json').resolve()]
    assert len(catalog_keys) == 1
    frozen_inputs = [{'source': key, 'frozen': value, 'sha256': sha(Path(value))}
                     for key, value in overlay['Replace'].items()]
    overlay['Replace'][catalog_keys[0]] = str(output / 'catalog.json')
    write(output / 'controller-overlay.json', overlay)
    shutil.copy2(features, output / 'qqtfeatures.pyd')
    env = os.environ.copy()
    env.update(CGO_ENABLED='0', GOARCH='amd64', GOOS='windows', GOMAXPROCS='2',
               GOMEMLIMIT='1024MiB', GOFLAGS='-mod=readonly', GOTOOLCHAIN='local',
               GOPROXY='off', GOSUMDB='off')
    builds = []
    for command, filename in [('qqt-launcher-ctl', 'qqt-launcher-core.exe'),
                              ('qqt-module-check', 'qqt-module-check.exe')]:
        argv = [str(GO), 'build', '-p=1', '-trimpath', '-overlay',
                str(output / 'controller-overlay.json'), '-o', str(output / filename), './cmd/' + command]
        started = time.monotonic()
        result = subprocess.run(argv, cwd=CWD, env=env, capture_output=True, timeout=180,
                                creationflags=subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS)
        (output / (command + '.build.log')).write_bytes(result.stdout + result.stderr)
        builds.append({'command': argv, 'cwd': str(CWD), 'exit': result.returncode,
                       'seconds': round(time.monotonic() - started, 3)})
        assert result.returncode == 0, result.stderr.decode('utf-8', errors='replace')
        builds[-1]['sha256'] = sha(output / filename)
    for row in frozen_inputs:
        assert sha(Path(row['frozen'])) == row['sha256'], 'frozen input changed during build'
    report = {'scope': 'private 1.31 native/controller pairing; no install or game launch',
              'catalog_changed_rows': ['qqtfeatures.pyd'], 'frozen_inputs': frozen_inputs,
              'baseline_pyd': BASE_PYD, 'baseline_core': BASE_CORE,
              'pyd_sha256': sha(output / 'qqtfeatures.pyd'), 'builds': builds}
    write(output / 'PAIR-REVIEW.json', report)
    print(json.dumps({key: value for key, value in report.items() if key != 'frozen_inputs'}, ensure_ascii=False))


if __name__ == '__main__':
    main()
