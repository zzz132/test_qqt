"""Offline build of a fresh QA input-harness native/core/graphics pair.

Inputs are copied, never rebuilt here:

  * the QA-only macro-on pyd built by Root from the exact frozen V2 source +
    the 7 guarded QQT_PRIVATE_INPUT_QA insertions
    (audit/root-input-adapter-build-r2/macro-on/qqtfeatures.pyd,
    e16eadd6.../3060736B), whose Root build receipt must match this pin;
  * the already audited exact-HD QA scaler 7e1fee... and Root translator
    197274... from candidate/qa-renderer-exact-pair-v2-20261114T2100Z.

The fresh candidate directory changes exactly two frozen catalog rows
(qqtfeatures.pyd, d3d8.dll) and appends one row
(qqt-private-d3d8to9.dll): 50 -> 51 rows, 45 -> 46 required.  The 511 frozen
Go controller-overlay inputs are hashed before and after the two builds and
must be unchanged; 1.31 and compatibility 10 stay untouched.

This script writes only its own fresh `candidate/` directory.  It does not
write the lab, a formal install, any ROOT-QA-ADMISSION/ROOT-PAIR-REVIEW, does
not start Client/server/helper/GUI, and grants no Root authority.  Its receipts
are DS build-only evidence for Root review; load_admission cannot accept them.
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

SOURCE_PAIR = TASK / 'candidate/qa-renderer-exact-pair-v2-20261114T2100Z'
ROOT_BUILD = TASK / 'audit/root-input-adapter-build-r2'
PYD_SRC = ROOT_BUILD / 'macro-on/qqtfeatures.pyd'
PYD_SHA = 'e16eadd64097b1ea9858f06150488b9b15233ecf683fa5447445e41da8ecadd9'
PYD_SIZE = 3060736
SCALER_SHA = '7e1fee253652511235643b85784096a28bcdf7916857581859658991764393e0'
TRANSLATOR_SHA = '197274b03e7f9a59408e88f9c4823d1000859551460468efd6be0f4b641e116b'
PYD_ROW, D3D8_ROW = 'qqtfeatures.pyd', 'd3d8.dll'
ADDED_ROW = 'qqt-private-d3d8to9.dll'
FROM_PAIR = (PYD_ROW, D3D8_ROW, ADDED_ROW)


def sha(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest()


def write(path: Path, value) -> None:
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n',
                    encoding='utf-8')


def read_json(path: Path):
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def root_build_proof() -> dict:
    """Read-only check that Root's own build receipt pins this exact pyd."""
    review = ROOT_BUILD / 'ROOT-REVIEW.json'
    assert review.is_file(), 'Root build receipt is missing: %s' % review
    value = read_json(review)
    assert value.get('passed') is True, 'Root build receipt is not passed'
    module = value.get('macro_on_module') or {}
    assert module.get('sha256') == PYD_SHA, 'Root macro-on pyd SHA differs'
    assert int(module.get('size') or 0) == PYD_SIZE, 'Root macro-on pyd size differs'
    assert module.get('machine_name') == 'i386', 'Root macro-on pyd is not i386'
    off = (value.get('macro_off_comparison') or {})
    assert off.get('identical_after_only_two_verified_stamp_fields') is True, (
        'Root did not prove the macro-off build is the frozen V2 input')
    reference = off.get('reference') or {}
    assert reference.get('sha256') == (
        '61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819'), (
        'Root macro-off comparison is not against the frozen V2 pyd')
    names = [step.get('name') for step in value.get('steps') or []]
    assert 'full-macro-on' in names and 'full-macro-off' in names, (
        'Root receipt does not contain both full builds')
    on_argv = ' '.join((value['steps'][names.index('full-macro-on')]
                        .get('argv') or []))
    assert '-DQQT_PRIVATE_INPUT_QA=1' in on_argv, (
        'Root macro-on build did not define QQT_PRIVATE_INPUT_QA=1')
    return {'root_review': str(review), 'root_review_sha256': sha(review),
            'macro_on_sha256': module['sha256'],
            'macro_on_size': int(module['size']),
            'macro_off_normalized_sha256': (off.get('module') or {})
            .get('normalized_sha256')}


def build(output: Path) -> dict:
    assert not output.exists(), 'output must be fresh: %s' % output
    assert output.parent == (TASK / 'candidate').resolve(), (
        'output must be a child of this task candidate/ tree')
    assert output.name.startswith('qa-renderer-input-pair-'), (
        'output name must start with qa-renderer-input-pair-')

    assert PYD_SRC.is_file() and sha(PYD_SRC) == PYD_SHA, 'pyd pin mismatch'
    assert PYD_SRC.stat().st_size == PYD_SIZE, 'pyd size mismatch'
    scaler = SOURCE_PAIR / D3D8_ROW
    translator = SOURCE_PAIR / ADDED_ROW
    assert scaler.is_file() and sha(scaler) == SCALER_SHA, 'QA scaler pin mismatch'
    assert translator.is_file() and sha(translator) == TRANSLATOR_SHA, (
        'Root translator pin mismatch')
    proof = root_build_proof()

    output.mkdir(parents=False)
    shutil.copy2(PYD_SRC, output / PYD_ROW)
    shutil.copy2(scaler, output / D3D8_ROW)
    shutil.copy2(translator, output / ADDED_ROW)
    for name, expected in ((PYD_ROW, PYD_SHA), (D3D8_ROW, SCALER_SHA),
                           (ADDED_ROW, TRANSLATOR_SHA)):
        assert sha(output / name) == expected, 'copied %s does not reproduce pin' % name

    catalog = read_json(FROZEN / 'catalog.json')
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
    catalog.append({'path': ADDED_ROW,
                    'size': (output / ADDED_ROW).stat().st_size,
                    'sha256': sha(output / ADDED_ROW),
                    'optional_archive': False})
    changed = [row['path'] for i, row in enumerate(catalog)
               if i < len(baseline) and row != baseline[i]]
    assert sorted(changed) == sorted([PYD_ROW, D3D8_ROW]), changed
    assert len(catalog) == len(baseline) + 1 == 51
    assert len([row for row in catalog if not row['optional_archive']]) == 46
    write(output / 'catalog.json', catalog)

    overlay = read_json(FROZEN / 'controller-overlay-1.31.json')
    assert len(overlay['Replace']) == 511, 'frozen Go overlay is not 511 inputs'
    catalog_keys = [key for key, value in overlay['Replace'].items()
                    if Path(value).resolve() == (FROZEN / 'catalog.json').resolve()]
    assert len(catalog_keys) == 1, 'frozen overlay catalog substitution is ambiguous'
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
                str(output / 'controller-overlay.json'), '-o',
                str(output / filename), './cmd/' + command]
        started = time.monotonic()
        result = subprocess.run(argv, cwd=CONTROLLER_SRC, env=env,
                                capture_output=True, timeout=300,
                                creationflags=0x08000000 | 0x00004000)
        logs = result.stdout + result.stderr
        (output / (command + '.build.log')).write_bytes(logs)
        builds.append({'command': command, 'argv': argv, 'exit': result.returncode,
                       'seconds': round(time.monotonic() - started, 3),
                       'output_tail': logs.decode('utf-8', 'replace')[-2000:],
                       'sha256': sha(output / filename),
                       'size': (output / filename).stat().st_size})
        assert result.returncode == 0, logs.decode('utf-8', 'replace')

    drift = [row for row in frozen_inputs if sha(Path(row['frozen'])) != row['sha256']]
    assert not drift, drift
    # The only permitted overlay difference is the (still frozen) catalog file.
    unchanged = {key: value for key, value in overlay['Replace'].items()
                 if key != catalog_keys[0]}
    assert all(Path(value).is_file() for value in unchanged.values())
    assert len(unchanged) == 510

    receipt = {
        'schema': 'qqt-qa-input-pair-build-v1',
        'scope': ('QA-only offline input-harness pair build; copied Root macro-on '
                  'pyd + audited scaler/translator; no install, no game, no '
                  'Root admission'),
        'authority': 'DeepSeek build-only receipt; not Root authority',
        'not_root_admission': True,
        'created_utc': time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
        'output': str(output),
        'source': {
            'pyd_source': str(PYD_SRC),
            'pyd_sha256': PYD_SHA,
            'pyd_size': PYD_SIZE,
            'pyd_flags': ['QQT_PRIVATE_INPUT_QA=1'],
            'pyd_kind': 'v2-private-input-qa-root-build',
            'scaler_source': str(scaler),
            'scaler_sha256': SCALER_SHA,
            'scaler_size': scaler.stat().st_size,
            'translator_source': str(translator),
            'translator_sha256': TRANSLATOR_SHA,
            'translator_size': translator.stat().st_size,
            'source_pair': str(SOURCE_PAIR),
            'frozen_catalog_sha256': sha(FROZEN / 'catalog.json'),
            'frozen_overlay_sha256': sha(FROZEN / 'controller-overlay-1.31.json'),
            'controller_source': str(CONTROLLER_SRC),
            'root_build_proof': proof,
        },
        'catalog': {
            'baseline_rows': len(baseline),
            'rows': len(catalog),
            'required_rows': len([row for row in catalog
                                  if not row['optional_archive']]),
            'modified_rows': sorted(changed),
            'appended_rows': [ADDED_ROW],
            'sha256': sha(output / 'catalog.json'),
        },
        'frozen_go_inputs': {
            'count': len(frozen_inputs),
            'verified_unchanged': True,
            'catalog_substitution': catalog_keys[0],
            'sha256': {row['source']: row['sha256'] for row in frozen_inputs},
        },
        'overlay_sha256': sha(output / 'controller-overlay.json'),
        'builds': builds,
        'artifacts': {'pyd_sha256': sha(output / PYD_ROW),
                      'scaler_sha256': sha(output / D3D8_ROW),
                      'translator_sha256': sha(output / ADDED_ROW),
                      'core_sha256': sha(output / 'qqt-launcher-core.exe'),
                      'checker_sha256': sha(output / 'qqt-module-check.exe'),
                      'catalog_sha256': sha(output / 'catalog.json')},
        'version_compat': ('frozen 1.31 catalog and compatibility 10 retained; '
                           'no check relaxed'),
        'root_must_provide': [
            'ROOT-PAIR-REVIEW.json with schema qqt-qa-renderer-pair-review-v1, '
            'authority Root, not_root_admission=false and the exact artifact '
            'SHA-256 values of this directory',
            'ROOT-QA-ADMISSION.json with schema '
            'qqt-root-qa-renderer-admission-v1, approval.product_install=false '
            'and native_reference of kind v2-private-input-qa-root-build',
            'a native reference manifest (schema '
            'qqt-root-qa-private-input-reference-v1) carrying the independent '
            'macro-off/macro-on build proof, the exact frozen V2 source SHA-256, '
            'pyd SHA-256/size i386 compatibility 10, the bridge/frame/draw '
            'symbols, and qa_only=true/product_install=false',
        ],
        'claims': [
            'The pyd bytes are copied from Root\'s macro-on build, not rebuilt.',
            'The scaler/translator bytes are copied from the audited exact-HD pair.',
            'Core and checker are rebuilt from all 511 frozen overlay inputs with '
            'only the exact catalog substitution.',
            'No Client/server/helper/GUI was started and no Root admission exists.',
        ],
    }
    if (output / 'ROOT-QA-ADMISSION.json').exists() or (
            output / 'ROOT-PAIR-REVIEW.json').exists():
        raise AssertionError('builder must not author Root receipts')
    write(output / 'PAIR-BUILD.json', receipt)
    write(output / 'DS-PAIR-REVIEW.json', {
        'schema': 'qqt-ds-pair-review-v1',
        'authority': 'DeepSeek',
        'not_root_admission': True,
        'output': str(output),
        'artifacts': receipt['artifacts'],
        'catalog': receipt['catalog'],
        'root_build_proof': proof,
        'note': ('DS build-only receipt. A DS pair review is not Root authority; '
                 'Root must review, re-verify and issue the admission.'),
    })
    write(output / 'catalog-baseline.json', baseline)
    return receipt


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    receipt = build(args.output.resolve())
    print(json.dumps({'output': receipt['output'],
                      'artifacts': receipt['artifacts'],
                      'catalog': receipt['catalog'],
                      'builds': [{'command': row['command'], 'exit': row['exit'],
                                  'sha256': row['sha256']}
                                 for row in receipt['builds']]},
                     ensure_ascii=False))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
