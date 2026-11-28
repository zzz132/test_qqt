"""Phase4: strict AF/V2 renderer pairs on the exact-HD private scaler.

AF pyd af403... and V2 pyd 61da... stay byte-exact (not rebuilt).  The scaler
is the private-entry build of the exact-HD source; the translator is a fixed
copy of the Root-built phase2 d3d8.dll.  Catalog changes exactly three rows:
qqtfeatures.pyd, d3d8.dll modified in place, qqt-private-d3d8to9.dll appended
(50 -> 51).  The 511 frozen Go controller inputs are hashed before and after
the two Go builds and must be unchanged (1.31 / compat 10).

No install, no game, no ROOT-ADMISSION.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import time

TASK = Path(r'E:/QQ堂/工作区/辅机持续优化-20261114')
FROZEN = Path(r'E:/QQ堂/工作区/版本1.31与旧版禁登-20261112/client-candidate')
CONTROLLER_SRC = Path(r'E:/QQ堂/工作区/综合返修-20261102/src')
GO = Path('C:/Program Files/Go/bin/go.exe')
AF_PYD = Path(r'E:/QQ堂/工作区/辅机显示冻结修复-20261113/candidate/paired-final/qqtfeatures.pyd')
V2_PYD = TASK / 'candidate/nopath-pair-v2/qqtfeatures.pyd'
TRANSLATOR = TASK / 'audit/renderer-explore-root-phase2-r1/d3d8.dll'
AF_SHA = 'af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75'
V2_SHA = '61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819'
TRANSLATOR_SHA = '197274b03e7f9a59408e88f9c4823d1000859551460468efd6be0f4b641e116b'
PYD_ROW, D3D8_ROW = 'qqtfeatures.pyd', 'd3d8.dll'
ADDED_ROW = 'qqt-private-d3d8to9.dll'


def sha(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest()


def write(path: Path, value) -> None:
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--label', choices=('af', 'v2'), required=True)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--source-root', required=True, type=Path)
    parser.add_argument('--scaler-build', default='build-private')
    args = parser.parse_args()
    output = args.output.resolve()
    root = args.source_root.resolve()
    assert not output.exists(), 'output must be fresh'
    assert output.parent == (TASK / 'candidate').resolve()
    assert output.name.startswith('qa-renderer-exact-pair-' + args.label + '-')
    assert root.name.startswith('qa-renderer-exact-source-')
    scaler = root / args.scaler_build / 'd3d8.dll'
    private_report = json.loads((root / args.scaler_build / 'PRIVATE-ENTRY.json')
                                .read_text(encoding='utf-8'))
    assert sha(scaler) == private_report['module']['sha256']
    assert private_report['unmodified_files_changed'] == []

    pyd = AF_PYD if args.label == 'af' else V2_PYD
    expected_pyd = AF_SHA if args.label == 'af' else V2_SHA
    assert pyd.is_file() and sha(pyd) == expected_pyd, 'pyd hash mismatch'
    assert sha(TRANSLATOR) == TRANSLATOR_SHA

    output.mkdir(parents=False)
    shutil.copy2(pyd, output / PYD_ROW)
    shutil.copy2(scaler, output / D3D8_ROW)
    shutil.copy2(TRANSLATOR, output / ADDED_ROW)
    for name in (PYD_ROW, D3D8_ROW, ADDED_ROW):
        assert (output / name).is_file()

    catalog = json.loads((FROZEN / 'catalog.json').read_text(encoding='utf-8-sig'))
    baseline = json.loads(json.dumps(catalog))
    pyd_rows = [i for i, row in enumerate(catalog) if row['path'] == PYD_ROW]
    d3d_rows = [i for i, row in enumerate(catalog) if row['path'] == D3D8_ROW]
    assert len(pyd_rows) == 1 and len(d3d_rows) == 1
    assert not catalog[pyd_rows[0]]['optional_archive']
    assert not catalog[d3d_rows[0]]['optional_archive']
    for row in (pyd_rows[0], d3d_rows[0]):
        target = output / catalog[row]['path']
        catalog[row].update(sha256=sha(target), size=target.stat().st_size)
    assert not any(row['path'] == ADDED_ROW for row in catalog)
    catalog.append({'path': ADDED_ROW, 'size': (output / ADDED_ROW).stat().st_size,
                    'sha256': sha(output / ADDED_ROW), 'optional_archive': False})
    changed = [i for i, row in enumerate(catalog)
               if i < len(baseline) and row != baseline[i]]
    assert sorted(changed) == sorted(pyd_rows + d3d_rows), changed
    assert len(catalog) == len(baseline) + 1 == 51
    assert len([row for row in catalog if not row['optional_archive']]) == 46
    write(output / 'catalog.json', catalog)

    overlay = json.loads((FROZEN / 'controller-overlay-1.31.json').read_text(encoding='utf-8-sig'))
    assert len(overlay['Replace']) == 511
    catalog_keys = [key for key, value in overlay['Replace'].items()
                    if Path(value).resolve() == (FROZEN / 'catalog.json').resolve()]
    assert len(catalog_keys) == 1
    frozen_inputs = [{'source': key, 'frozen': value, 'sha256': sha(Path(value))}
                     for key, value in overlay['Replace'].items()]
    overlay['Replace'][catalog_keys[0]] = str(output / 'catalog.json')
    write(output / 'controller-overlay.json', overlay)

    env = os.environ.copy()
    env.update(CGO_ENABLED='0', GOARCH='amd64', GOOS='windows', GOMAXPROCS='2',
               GOMEMLIMIT='1024MiB', GOFLAGS='-mod=readonly', GOTOOLCHAIN='local',
               GOPROXY='off', GOSUMDB='off')
    builds = []
    for command, filename in (('qqt-launcher-ctl', 'qqt-launcher-core.exe'),
                              ('qqt-module-check', 'qqt-module-check.exe')):
        argv = [str(GO), 'build', '-p=1', '-trimpath', '-overlay',
                str(output / 'controller-overlay.json'), '-o', str(output / filename),
                './cmd/' + command]
        started = time.monotonic()
        result = subprocess.run(argv, cwd=CONTROLLER_SRC, env=env, capture_output=True,
                                timeout=300, creationflags=0x08000000 | 0x00004000)
        logs = result.stdout + result.stderr
        (output / (command + '.build.log')).write_bytes(logs)
        builds.append({'argv': argv, 'cwd': str(CONTROLLER_SRC), 'exit': result.returncode,
                       'seconds': round(time.monotonic() - started, 3),
                       'output_tail': logs.decode('utf-8', 'replace')[-2000:],
                       'sha256': sha(output / filename),
                       'size': (output / filename).stat().st_size})
        assert result.returncode == 0, logs.decode('utf-8', 'replace')

    drift = [row for row in frozen_inputs if sha(Path(row['frozen'])) != row['sha256']]
    assert not drift, drift

    report = {
        'schema': 'qqt-qa-renderer-exact-pair-review-v1',
        'scope': 'QA-only exact-HD renderer pair; no install, no game, no ROOT-ADMISSION',
        'label': args.label,
        'qa_purpose': 'private-desktop exact-HD scaler -> Root translator -> 9Ex pairing',
        'not_root_admission': True,
        'source': {
            'exact_source_root': str(root),
            'scaler_module': str(scaler),
            'scaler_sha256': sha(scaler),
            'scaler_size': (output / D3D8_ROW).stat().st_size,
            'scaler_private_scaler_sha256': private_report['private_scaler_sha256'],
            'scaler_original_scaler_sha256': private_report['original_scaler_sha256'],
            'scaler_patch_sha256': private_report['patch_sha256'],
            'edited_function': private_report['edited_function'],
            'unmodified_files_reverified': private_report['unmodified_files_reverified'],
            'unmodified_files_changed': private_report['unmodified_files_changed'],
            'translator_source': str(TRANSLATOR),
            'translator_sha256': sha(output / ADDED_ROW),
            'pyd_source': str(pyd),
            'pyd_sha256': sha(output / PYD_ROW),
            'pyd_size': (output / PYD_ROW).stat().st_size,
            'frozen_catalog_sha256': sha(FROZEN / 'catalog.json'),
            'frozen_overlay_sha256': sha(FROZEN / 'controller-overlay-1.31.json'),
            'controller_source': str(CONTROLLER_SRC),
        },
        'catalog': {
            'baseline_rows': len(baseline),
            'rows': len(catalog),
            'required_rows': len([row for row in catalog if not row['optional_archive']]),
            'modified_rows': [baseline[pyd_rows[0]]['path'], baseline[d3d_rows[0]]['path']],
            'appended_rows': [ADDED_ROW],
            'sha256': sha(output / 'catalog.json'),
        },
        'frozen_go_inputs': {'count': len(frozen_inputs), 'verified_unchanged': True,
                             'sha256': {row['source']: row['sha256'] for row in frozen_inputs}},
        'overlay_sha256': sha(output / 'controller-overlay.json'),
        'builds': builds,
        'artifacts': {'core_sha256': sha(output / 'qqt-launcher-core.exe'),
                      'checker_sha256': sha(output / 'qqt-module-check.exe'),
                      'catalog_sha256': sha(output / 'catalog.json')},
        'version_compat': 'frozen 1.31 catalog and compat level 10 retained; no check relaxed',
    }
    (output / 'catalog-baseline.json').write_text(
        json.dumps(baseline, ensure_ascii=True, indent=2) + '\n', encoding='utf-8')
    write(output / 'PAIR-REVIEW.json', report)
    write(output / 'DS-PAIR-REVIEW.json', {
        'schema': 'qqt-ds-exact-pair-review-v1', 'label': args.label,
        'output': str(output), 'artifacts': report['artifacts'],
        'catalog': report['catalog'], 'source': report['source'],
        'qa_purpose': report['qa_purpose'], 'not_root_admission': True,
    })
    print(json.dumps({'output': str(output), 'artifacts': report['artifacts'],
                      'catalog': {key: report['catalog'][key] for key in
                                  ('baseline_rows', 'rows', 'required_rows', 'sha256')},
                      'builds': [{'exit': b['exit'], 'sha256': b['sha256']} for b in builds]},
                     ensure_ascii=False))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
