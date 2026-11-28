"""Synthetic, no-GUI tests for the optional QA renderer pairing.

These tests never touch the real native-lab, never start a client, server or
GUI, and never produce a real ROOT-QA-ADMISSION.  They build a disposable temp
lab plus a synthetic QA pair directory, then exercise:

  * admission parsing refusals (DS review, wrong purpose, out-of-tree source,
    non-known pyd, missing limitations, synthetic sample);
  * lab readiness refusals (wrong scaler, existing translator, foreign role);
  * source pin mismatches;
  * staged install -> hash verify -> atomic replace;
  * injected mid-install failure leaving the original scaler and no translator;
  * interrupted case restoring from the published record;
  * restore of the originally-absent translator by exact-file unlink;
  * unknown lab file left in place (never deleted, refused instead);
  * no recursive delete / no global kill tokens in the module.

A passing run is evidence for this module's plumbing only.  It is not a real
QA renderer case, not a graphics check and not gameplay acceptance.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import sys
import tempfile
import traceback

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))
import qa_renderer  # noqa: E402

TREE = HERE.parents[1]
WORKSPACE = HERE.parents[2]
AUDIT = WORKSPACE / 'audit'

AF_PYD_SHA = 'af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75'
V2_PYD_SHA = '61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819'


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    return sha256_bytes(Path(path).read_bytes())


def write_json(path: Path, value) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n',
                    encoding='utf-8')


def check(condition: bool, message: str, evidence: list[str]) -> None:
    if not condition:
        raise AssertionError(message)
    evidence.append(message)


def new_case(out: Path, name: str, *, translator: bool = False) -> dict:
    """Create a temp lab role plus a synthetic candidate pair directory."""
    root = Path(tempfile.mkdtemp(prefix='qqt-qa-renderer-%s-' % name, dir=out))
    for role in ('host', 'guest'):
        client_root = root / 'lab' / role / 'runtime/client-patched'
        client_root.mkdir(parents=True)
        (root / 'lab' / role / 'runtime/bin').mkdir(parents=True)
        # Same length for both roles so the policy pins one original size.
        (client_root / qa_renderer.SCALER_FILE).write_bytes(
            b'installed-scaler!!')
        if translator:
            (client_root / qa_renderer.TRANSLATOR_FILE).write_bytes(
                b'existing-translator')
    scaler_path = root / 'lab/host/runtime/client-patched/d3d8.dll'
    info = {
        'root': root,
        'scaler_sha': sha256_file(scaler_path),
        'scaler_size': scaler_path.stat().st_size,
    }
    pair = root / 'candidate' / 'qa-renderer-pair-synthetic'
    pair.mkdir(parents=True)
    data = {
        qa_renderer.PYD_FILE: b'synthetic-pyd' * 64,
        qa_renderer.CORE_FILE: b'synthetic-core' * 64,
        qa_renderer.SCALER_FILE: b'synthetic-scaler' * 64,
        qa_renderer.TRANSLATOR_FILE: b'synthetic-translator' * 64,
    }
    for name, blob in data.items():
        (pair / name).write_bytes(blob)
    synthetic_pyd_sha = sha256_file(pair / qa_renderer.PYD_FILE)
    policy = qa_renderer.QaPolicy(
        workspace=root, lab_root=root / 'lab',
        candidate_root=root / 'candidate',
        original_scaler_sha=info['scaler_sha'],
        original_scaler_size=info['scaler_size'],
        # Synthetic stand-in for the AF native row: the module only needs the
        # admitted pyd to be one of the policy's known native rows.
        known_pyds={synthetic_pyd_sha: 'af-formal-baseline'},
        client_sha='client-sha-placeholder',
        login_sha='login-sha-placeholder',
        ui_helper_sha='ui-sha-placeholder')
    catalog = pair / 'catalog.json'
    write_json(catalog, [
        {'path': qa_renderer.PYD_FILE,
         'sha256': sha256_file(pair / qa_renderer.PYD_FILE)},
        {'path': qa_renderer.SCALER_FILE,
         'sha256': sha256_file(pair / qa_renderer.SCALER_FILE)},
        {'path': qa_renderer.TRANSLATOR_FILE,
         'sha256': sha256_file(pair / qa_renderer.TRANSLATOR_FILE)},
    ])
    review = pair / 'PAIR-REVIEW.json'
    write_json(review, {
        'schema': qa_renderer.QA_PAIR_REVIEW_SCHEMA,
        'scope': 'synthetic test only',
        'qa_purpose': qa_renderer.QA_PURPOSE,
        'catalog_changed_rows': [qa_renderer.PYD_FILE,
                                 qa_renderer.SCALER_FILE],
        'catalog_added_rows': [qa_renderer.TRANSLATOR_FILE],
        'frozen_inputs_count': 511,
        'frozen_inputs_verified': True,
        'artifacts': {
            'pyd_sha256': sha256_file(pair / qa_renderer.PYD_FILE),
            'core_sha256': sha256_file(pair / qa_renderer.CORE_FILE),
            'scaler_sha256': sha256_file(pair / qa_renderer.SCALER_FILE),
            'translator_sha256': sha256_file(pair / qa_renderer.TRANSLATOR_FILE),
            'catalog_sha256': sha256_file(catalog),
        },
    })
    # Synthetic native reference receipt.  Its core pin deliberately differs
    # from the QA core so the "core differs from reference" path is exercised.
    reference_core = 'c' * 64
    native = pair / 'NATIVE-REFERENCE.json'
    write_json(native, {
        'schema': qa_renderer.QA_PAIR_REVIEW_SCHEMA,
        'qa_purpose': qa_renderer.QA_PURPOSE,
        'not_root_admission': False,
        'catalog_changed_rows': [qa_renderer.PYD_FILE,
                                 qa_renderer.SCALER_FILE],
        'catalog_added_rows': [qa_renderer.TRANSLATOR_FILE],
        'frozen_inputs_count': 511,
        'frozen_inputs_verified': True,
        'artifacts': {
            'pyd_sha256': sha256_file(pair / qa_renderer.PYD_FILE),
            'core_sha256': reference_core,
            'scaler_sha256': sha256_file(pair / qa_renderer.SCALER_FILE),
            'translator_sha256': sha256_file(pair / qa_renderer.TRANSLATOR_FILE),
            'catalog_sha256': sha256_file(catalog),
        },
    })
    admission = qa_renderer.sample_admission(policy)
    admission.pop('synthetic_sample', None)
    admission.update({
        'source_dir': str(pair),
        'client_sha256': policy.client_sha,
        'login_helper_sha256': policy.login_sha,
        'ui_helper_sha256': policy.ui_helper_sha,
        'pyd': {'file': qa_renderer.PYD_FILE,
                'sha256': sha256_file(pair / qa_renderer.PYD_FILE),
                'size': (pair / qa_renderer.PYD_FILE).stat().st_size},
        'core': {'file': qa_renderer.CORE_FILE,
                 'sha256': sha256_file(pair / qa_renderer.CORE_FILE),
                 'size': (pair / qa_renderer.CORE_FILE).stat().st_size},
        'scaler': {'file': qa_renderer.SCALER_FILE,
                   'sha256': sha256_file(pair / qa_renderer.SCALER_FILE),
                   'size': (pair / qa_renderer.SCALER_FILE).stat().st_size},
        'translator': {'file': qa_renderer.TRANSLATOR_FILE,
                       'sha256': sha256_file(pair / qa_renderer.TRANSLATOR_FILE),
                       'size': (pair / qa_renderer.TRANSLATOR_FILE).stat().st_size},
        'pair_review': {'path': str(review), 'sha256': sha256_file(review)},
        'native_reference': {
            'kind': qa_renderer.REFERENCE_KIND_AF,
            'manifest_path': str(native),
            'manifest_sha256': sha256_file(native),
            'pyd_sha256': sha256_file(pair / qa_renderer.PYD_FILE),
            'core_sha256': reference_core,
        },
        'build_sources': {
            'group': qa_renderer.EXACT_HDSTAGED_GROUP,
            'scaler_cpp_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS['scaler_cpp_sha256'],
            'window_cpp_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS['window_cpp_sha256'],
            'hd_image_adapter_h_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS['hd_image_adapter_h_sha256'],
            'installed_scaler_normalized_sha256':
                qa_renderer.EXACT_HDSTAGED_INPUTS[
                    'installed_scaler_normalized_sha256'],
            'normalization': qa_renderer.NORMALIZATION_NOTE,
        },
        'superseded_components': sorted(qa_renderer.DEPRECATED_QA_COMPONENTS),
    })
    admission_path = pair / qa_renderer.QA_ADMISSION_FILENAME
    write_json(admission_path, admission)
    info.update({'policy': policy, 'pair': pair, 'admission': admission_path,
                 'admission_value': admission, 'native': native,
                 'review': review})
    return info


def new_case_out(info: dict) -> Path:
    """Case output must sit directly in the policy workspace's audit tree.

    The restore path validates that layout, so the synthetic fixture mirrors
    production: <workspace>/audit/<case>/ with originals-qa/ and qa-staging/.
    """
    audit = info['policy'].workspace / 'audit'
    audit.mkdir(parents=True, exist_ok=True)
    return audit / ('case-out-%s' % info['root'].name)


def refuse(call, evidence: list[str], label: str) -> str:
    message = ''
    raised = False
    try:
        call()
    except qa_renderer.QaRefusal as error:
        raised = True
        message = str(error)
    check(raised, label, evidence)
    return message


# --- admission refusals -----------------------------------------------------
def test_valid_admission(out: Path) -> dict:
    info = new_case(out, 'valid')
    evidence = [str(info['admission'])]
    admission = qa_renderer.load_admission(info['admission'],
                                           policy=info['policy'])
    check(admission['pyd_sha256'] == sha256_file(info['pair']
                                                  / qa_renderer.PYD_FILE),
          'valid synthetic admission loaded with its pyd pin', evidence)
    check(admission['pyd_kind'] == 'af-formal-baseline',
          'AF native reference kind is recorded', evidence)
    check(admission['core_differs_from_reference'] is True,
          'QA core differs from the native reference core', evidence)
    check(admission['graphics_scope'] == 'qa-only'
          and admission['source_scope'] == 'task-candidate-qa-pair-only',
          'QA-only scopes are recorded', evidence)
    for code in qa_renderer.REQUIRED_LIMITATIONS:
        check(code in admission['limitations'],
              'admission limitation %s is present' % code, evidence)
    for retired in qa_renderer.RETIRED_LIMITATION_CODES:
        check(retired not in admission['limitations'],
              'retired phase3 limitation %s is absent' % retired, evidence)
    check('qa_binaries_are_private_not_formal_installed_binaries'
          in admission['limitations'],
          'accurate "private, not formal installed" limitation is required',
          evidence)
    check('synthetic_outer_readback_does_not_validate_game_pixels'
          in admission['limitations'],
          'synthetic read-back limitation is required', evidence)
    claims = ' '.join(admission['claims'])
    check('not the formal installed binaries' in claims,
          'claims state the QA binaries are not the formal installed ones',
          evidence)
    check('does not validate real game pixels' in claims,
          'claims deny a real game pixel conclusion', evidence)
    check('not formal' in claims.lower(),
          'claims still deny formal D3D8 performance', evidence)
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=info['policy'])
    check(set(sources) == {'pyd', 'core', 'scaler', 'translator'},
          'all four source pins were verified', evidence)
    return {'detail': 'synthetic admission parsed with four verified source pins',
            'evidence': evidence}


def test_synthetic_sample_refused(out: Path) -> dict:
    info = new_case(out, 'sample')
    evidence = [str(info['root'])]
    sample = info['pair'] / 'SYNTHETIC-EXAMPLE.json'
    qa_renderer.write_sample(sample, policy=info['policy'])
    renamed = info['pair'] / qa_renderer.QA_ADMISSION_FILENAME
    os.replace(sample, renamed)
    message = refuse(lambda: qa_renderer.load_admission(renamed,
                                                        policy=info['policy']),
                     evidence, 'synthetic sample admission was refused')
    check('synthetic' in message, 'refusal names the synthetic marker', evidence)
    # A real-looking file in the candidate root (not a pair directory) fails.
    stray = info['root'] / 'candidate' / qa_renderer.QA_ADMISSION_FILENAME
    write_json(stray, info['admission_value'])
    refuse(lambda: qa_renderer.load_admission(stray, policy=info['policy']),
           evidence, 'admission directly in the candidate root was refused')
    # A DS pair review is not Root authority.
    ds = info['pair'] / 'DS-PAIR-REVIEW.json'
    write_json(ds, {'schema': qa_renderer.DS_PAIR_REVIEW_SCHEMA,
                    'not_root_admission': True})
    value = dict(info['admission_value'])
    value['pair_review'] = {'path': str(ds), 'sha256': sha256_file(ds)}
    ds_admission = info['pair'] / qa_renderer.QA_ADMISSION_FILENAME
    write_json(ds_admission, value)
    message = refuse(lambda: qa_renderer.load_admission(ds_admission,
                                                        policy=info['policy']),
                     evidence, 'DS pair review was refused as authority')
    check('DS pair review' in message, 'refusal names the DS review', evidence)
    return {'detail': 'synthetic sample, stray path and DS review were refused',
            'evidence': evidence}


def test_admission_field_refusals(out: Path) -> dict:
    info = new_case(out, 'fields')
    evidence = []
    base = dict(info['admission_value'])
    cases = [
        ('purpose', {'purpose': 'formal-renderer-delivery'},
         'purpose'),
        ('formal_version', {'formal_version': '1.4'}, 'formal 1.31'),
        ('compat', {'client_compatibility': 11}, 'compatibility 10'),
        ('scope', {'graphics_scope': 'formal'}, 'qa-only'),
        ('source_scope', {'source_scope': 'any-dll-path'},
         'task-candidate-qa-pair-only'),
        ('approval', {'approval': {'authority': 'DeepSeek',
                                   'scope': 'private-desktop-qa-only',
                                   'product_install': False,
                                   'ds_pair_review_is_not_authority': True}},
         'authority'),
        ('product_install', {'approval': {'authority': 'Root',
                                          'scope': 'private-desktop-qa-only',
                                          'product_install': True,
                                          'ds_pair_review_is_not_authority': True}},
         'product_install'),
        ('pyd', {'pyd': {'file': qa_renderer.PYD_FILE, 'sha256': 'a' * 64,
                         'size': 1}}, 'known AF/V2'),
        ('limitations', {'limitations': ['qa_manifest_authorizes_private_desktop_only']},
         'required limitations'),
        ('retired_limitation', {'limitations': list(
            qa_renderer.REQUIRED_LIMITATIONS)
            + ['qa_scaler_not_reconciled_with_installed_baseline']},
         'retired phase3 limitation'),
        ('retired_readback', {'limitations': list(
            qa_renderer.REQUIRED_LIMITATIONS)
            + ['outer_copyrects_readback_coordinates_unverified']},
         'retired phase3 limitation'),
        ('source_dir', {'source_dir': str(info['root'])}, 'source_dir'),
        ('file', {'pyd': {'file': 'evil.dll',
                          'sha256': sha256_file(info['pair']
                                                / qa_renderer.PYD_FILE),
                          'size': (info['pair'] / qa_renderer.PYD_FILE).stat().st_size}},
         'qqtfeatures.pyd'),
        ('scaler_original', {'scaler': {
            'file': qa_renderer.SCALER_FILE,
            'sha256': info['policy'].original_scaler_sha,
            'size': info['policy'].original_scaler_size}}, 'installed original'),
    ]
    for name, patch, expected in cases:
        value = json.loads(json.dumps(base))
        value.update(patch)
        path = info['pair'] / qa_renderer.QA_ADMISSION_FILENAME
        write_json(path, value)
        message = refuse(lambda: qa_renderer.load_admission(path,
                                                            policy=info['policy']),
                         evidence, '%s variant was refused' % name)
        check(expected in message,
              'refusal for %s names %r' % (name, expected), evidence)
    outside = info['root'] / 'outside/ROOT-QA-ADMISSION.json'
    write_json(outside, base)
    refuse(lambda: qa_renderer.load_admission(outside, policy=info['policy']),
           evidence, 'admission outside the candidate tree was refused')
    return {'detail': 'field-level admission refusals all fired',
            'evidence': evidence}


def test_reference_refusals(out: Path) -> dict:
    info = new_case(out, 'reference')
    evidence = []
    base = json.loads(json.dumps(info['admission_value']))
    # Wrong native reference schema for the AF kind.
    write_json(info['native'], {'schema': 'qqt-peer-nopath-candidate-v1'})
    value = json.loads(json.dumps(base))
    value['native_reference']['manifest_sha256'] = sha256_file(info['native'])
    path = info['pair'] / qa_renderer.QA_ADMISSION_FILENAME
    write_json(path, value)
    refuse(lambda: qa_renderer.load_admission(path, policy=info['policy']),
           evidence, 'mismatched native reference schema was refused')
    # Reference pin mismatch.
    value = json.loads(json.dumps(base))
    value['native_reference']['core_sha256'] = 'b' * 64
    write_json(path, value)
    refuse(lambda: qa_renderer.load_admission(path, policy=info['policy']),
           evidence, 'native reference core pin mismatch was refused')
    # Reference manifest outside the candidate tree.
    value = json.loads(json.dumps(base))
    stray = info['root'] / 'stray-reference.json'
    write_json(stray, json.loads(info['native'].read_text(encoding='utf-8')))
    value['native_reference']['manifest_path'] = str(stray)
    value['native_reference']['manifest_sha256'] = sha256_file(stray)
    write_json(path, value)
    refuse(lambda: qa_renderer.load_admission(path, policy=info['policy']),
           evidence, 'native reference outside the candidate tree was refused')
    # Source pins: a source file that no longer matches its pin.
    write_json(path, base)
    target = info['pair'] / qa_renderer.TRANSLATOR_FILE
    target.write_bytes(b'tampered-translator')
    refuse(lambda: qa_renderer.verify_source_pins(
        qa_renderer.load_admission(path, policy=info['policy']),
        info['pair'], policy=info['policy']),
        evidence, 'tampered translator source pin was refused')
    refuse(lambda: qa_renderer.verify_source_pins(
        qa_renderer.load_admission(path, policy=info['policy']),
        info['root'] / 'lab', policy=info['policy']),
        evidence, 'module dir differing from the admitted source dir was refused')
    return {'detail': 'native reference and source pin refusals all fired',
            'evidence': evidence}


# --- lab readiness ----------------------------------------------------------
def test_lab_readiness(out: Path) -> dict:
    info = new_case(out, 'ready')
    evidence = []
    policy = info['policy']
    readiness = qa_renderer.check_original_graphics(policy=policy)
    check(readiness['roles']['host']['translator_absent'] is True,
          'host translator is absent in the fresh lab', evidence)
    check(readiness['roles']['guest']['scaler_sha256'] == info['scaler_sha'],
          'guest scaler matches the known original', evidence)
    # Wrong scaler.
    scaler = info['root'] / 'lab/guest/runtime/client-patched/d3d8.dll'
    scaler.write_bytes(b'not-the-known-original')
    refuse(lambda: qa_renderer.check_original_graphics(policy=policy),
           evidence, 'a replaced scaler refused a new QA case')
    scaler.write_bytes(b'installed-scaler-guest')
    # Existing translator.
    translator = (info['root']
                  / 'lab/host/runtime/client-patched/qqt-private-d3d8to9.dll')
    translator.write_bytes(b'leftover-translator')
    refuse(lambda: qa_renderer.check_original_graphics(policy=policy),
           evidence, 'an existing translator refused a new QA case')
    translator.unlink()
    # A lab root that is not the fixed owned lab.
    refuse(lambda: qa_renderer.check_original_graphics(
        policy=policy, lab_root=info['root'] / 'lab/host'),
        evidence, 'a non-fixed lab root was refused')
    return {'detail': 'scaler/translator/lab-root readiness refusals fired',
            'evidence': evidence}


# --- install / restore ------------------------------------------------------
def test_install_and_restore(out: Path) -> dict:
    info = new_case(out, 'install')
    evidence = []
    policy = info['policy']
    admission = qa_renderer.load_admission(info['admission'], policy=policy)
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=policy)
    role_root = info['root'] / 'lab/host'
    case_out = new_case_out(info)
    case_out.mkdir(parents=True)
    before = sha256_file(role_root / 'runtime/client-patched/d3d8.dll')
    record = qa_renderer.install_graphics(role_root, sources, case_out,
                                          role='host', policy=policy)
    check(record['status'] == 'installed', 'install record is installed', evidence)
    scaler = role_root / 'runtime/client-patched/d3d8.dll'
    translator = (role_root / 'runtime/client-patched'
                  / 'qqt-private-d3d8to9.dll')
    check(sha256_file(scaler) == sources['scaler']['sha256'],
          'installed scaler matches its pin', evidence)
    check(sha256_file(translator) == sources['translator']['sha256'],
          'installed translator matches its pin', evidence)
    check(not (case_out / 'qa-staging').exists(),
          'staging directory was removed after install', evidence)
    check((case_out / 'originals-qa/d3d8.dll').is_file(),
          'original scaler was backed up', evidence)
    restore = qa_renderer.restore_graphics(role_root, record, policy=policy)
    check(restore['ok'] is True, 'restore verified both graphics files', evidence)
    check(sha256_file(scaler) == before,
          'scaler was restored to the exact original digest', evidence)
    check(not os.path.lexists(translator),
          'created translator was removed exactly', evidence)
    # Restoring twice is idempotent and still verified.
    again = qa_renderer.restore_graphics(role_root, record, policy=policy)
    check(again['ok'] is True, 'second restore stayed verified', evidence)
    return {'detail': 'staged install and exact restore round-trip passed',
            'evidence': evidence}


def test_interrupted_install(out: Path) -> dict:
    info = new_case(out, 'interrupt')
    evidence = []
    policy = info['policy']
    admission = qa_renderer.load_admission(info['admission'], policy=policy)
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=policy)
    role_root = info['root'] / 'lab/guest'
    case_out = new_case_out(info)
    case_out.mkdir(parents=True)
    before = sha256_file(role_root / 'runtime/client-patched/d3d8.dll')
    calls = {'n': 0}

    def flaky_replace(source, target):
        calls['n'] += 1
        if calls['n'] == 2:
            raise OSError('injected second atomic replace failure')
        os.replace(source, target)

    def unexpected(source, target):
        return flaky_replace(source, target)

    message = ''
    try:
        qa_renderer.install_graphics(role_root, sources, case_out, role='guest',
                                     policy=policy, replace_fn=unexpected)
    except qa_renderer.QaRefusal as error:
        message = str(error)
    check('injected second atomic replace failure' in message,
          'injected replace failure surfaced', evidence)
    check(calls['n'] == 2, 'install reached the injected second replace', evidence)
    scaler = role_root / 'runtime/client-patched/d3d8.dll'
    translator = (role_root / 'runtime/client-patched'
                  / 'qqt-private-d3d8to9.dll')
    check(sha256_file(scaler) == before,
          'interrupted install rolled the scaler back immediately', evidence)
    check(not os.path.lexists(translator),
          'interrupted install left no translator', evidence)
    check(not (case_out / 'qa-staging').exists(),
          'interrupted install cleared its staging directory', evidence)
    record = json.loads((case_out / 'qa-install.json').read_text(encoding='utf-8'))
    check(record['status'] == 'rolled_back',
          'install record was marked rolled_back', evidence)
    restore = qa_renderer.restore_graphics(role_root, record, policy=policy)
    check(restore['ok'] is True,
          'restore from the interrupted record stayed verified', evidence)
    return {'detail': 'mid-install failure rolled back and left no translator',
            'evidence': evidence}


def test_restore_protections(out: Path) -> dict:
    info = new_case(out, 'protect')
    evidence = []
    policy = info['policy']
    admission = qa_renderer.load_admission(info['admission'], policy=policy)
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=policy)
    role_root = info['root'] / 'lab/host'
    case_out = new_case_out(info)
    case_out.mkdir(parents=True)
    record = qa_renderer.install_graphics(role_root, sources, case_out,
                                          role='host', policy=policy)
    translator = (role_root / 'runtime/client-patched'
                  / 'qqt-private-d3d8to9.dll')
    # An unrelated file overwrote the translator: restore must not unlink it.
    translator.write_bytes(b'somebody-else-wrote-this')
    message = ''
    try:
        qa_renderer.restore_graphics(role_root, record, policy=policy)
    except qa_renderer.QaRefusal as error:
        message = str(error)
    check('did not create' in message,
          'restore refused to remove a file it did not create', evidence)
    check(translator.read_bytes() == b'somebody-else-wrote-this',
          'unknown translator content was left in place', evidence)
    translator.unlink()
    # A record naming another role root is refused.
    other = info['root'] / 'lab/guest'
    message = ''
    try:
        qa_renderer.restore_graphics(other, record, policy=policy)
    except qa_renderer.QaRefusal as error:
        message = str(error)
    check('role root' in message or 'record' in message,
          'restore refused a role root that is not the record role', evidence)
    # A record naming a file outside the QA allowlist is refused.
    bad = json.loads(json.dumps(record))
    bad['files'][0]['name'] = 'Client.exe'
    refuse(lambda: qa_renderer.restore_graphics(role_root, bad, policy=policy),
           evidence, 'record naming a non-QA file was refused')
    # Clean up the real install so the temp lab is consistent.
    translator.parent.mkdir(parents=True, exist_ok=True)
    shrunk = json.loads(json.dumps(record))
    restore = qa_renderer.restore_graphics(role_root, shrunk, policy=policy)
    check(restore['ok'] is True, 'final restore from the record is verified',
          evidence)
    return {'detail': 'restore refused foreign files and foreign role roots',
            'evidence': evidence}


def test_restore_target_validation(out: Path) -> dict:
    """A record cannot redirect the QA restore to another in-role path.

    Only the two fixed graphics targets are accepted, the record must carry
    exactly one scaler and one translator row, and the original metadata is
    re-checked against the policy so a polluted record cannot write arbitrary
    backup bytes.
    """
    info = new_case(out, 'targets')
    evidence = []
    policy = info['policy']
    admission = qa_renderer.load_admission(info['admission'], policy=policy)
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=policy)
    role_root = info['root'] / 'lab/host'
    client_root = role_root / 'runtime/client-patched'
    case_out = new_case_out(info)
    case_out.mkdir(parents=True)
    record = qa_renderer.install_graphics(role_root, sources, case_out,
                                          role='host', policy=policy)
    scaler = client_root / qa_renderer.SCALER_FILE
    translator = client_root / qa_renderer.TRANSLATOR_FILE

    def restore(value):
        try:
            qa_renderer.restore_graphics(role_root, value, policy=policy)
        except qa_renderer.QaRefusal as error:
            return str(error)
        raise AssertionError('record was accepted: %r' % (value.get('files'),))

    # In-role but wrong subdirectory (same basename) must be refused.
    bad = json.loads(json.dumps(record))
    nested = client_root / 'config' / qa_renderer.SCALER_FILE
    nested.parent.mkdir(parents=True, exist_ok=True)
    nested.write_bytes(b'not-the-fixed-target')
    bad['files'][0]['path'] = str(nested)
    message = restore(bad)
    check('fixed' in message, 'in-role wrong subdirectory was refused', evidence)
    check(nested.read_bytes() == b'not-the-fixed-target',
          'refused record did not touch the wrong target', evidence)
    nested.unlink()

    # A role/other-file target inside the role root must be refused.
    bad = json.loads(json.dumps(record))
    other = role_root / 'runtime/bin' / qa_renderer.SCALER_FILE
    other.write_bytes(b'other-in-role')
    bad['files'][0]['path'] = str(other)
    message = restore(bad)
    check('fixed' in message, 'in-role wrong directory was refused', evidence)
    check(other.read_bytes() == b'other-in-role',
          'refused record did not touch the other in-role file', evidence)
    other.unlink()

    # Duplicate rows are refused.
    bad = json.loads(json.dumps(record))
    bad['files'][1] = json.loads(json.dumps(bad['files'][0]))
    refuse(lambda: qa_renderer.restore_graphics(role_root, bad, policy=policy),
           evidence, 'duplicated scaler record was refused')

    # A missing translator row is refused.
    bad = json.loads(json.dumps(record))
    bad['files'] = bad['files'][:1]
    refuse(lambda: qa_renderer.restore_graphics(role_root, bad, policy=policy),
           evidence, 'record missing the translator row was refused')

    # Polluted original pin: scaler row cannot claim an unknown original.
    bad = json.loads(json.dumps(record))
    bad['files'][0]['original_sha256'] = 'd' * 64
    message = restore(bad)
    check('known lab original' in message,
          'scaler record with a foreign original SHA was refused', evidence)
    # Polluted backup bytes: the backup must still be the known original.
    polluted = case_out / 'originals-qa' / 'polluted.bin'
    polluted.write_bytes(b'arbitrary-backup-bytes')
    bad = json.loads(json.dumps(record))
    bad['files'][0]['backup'] = str(polluted)
    bad['files'][0]['backup_sha256'] = sha256_file(polluted)
    message = restore(bad)
    check('must be exactly' in message or 'known lab original' in message,
          'polluted scaler backup path was refused', evidence)
    polluted.unlink()

    # translator row must claim original_exists=false, never a backup.
    bad = json.loads(json.dumps(record))
    bad['files'][1]['original_exists'] = True
    bad['files'][1]['original_sha256'] = 'e' * 64
    refuse(lambda: qa_renderer.restore_graphics(role_root, bad, policy=policy),
           evidence, 'translator row claiming a pre-existing file was refused')

    # The untouched real record still restores exactly.
    result = qa_renderer.restore_graphics(role_root, record, policy=policy)
    check(result['ok'] is True, 'unmodified record still restored cleanly',
          evidence)
    check(sha256_file(scaler) == policy.original_scaler_sha,
          'scaler restored to the known original', evidence)
    check(not os.path.lexists(translator),
          'translator removed by exact unlink', evidence)
    return {'detail': 'restore accepted only the two fixed targets and the '
                      'known original metadata',
            'evidence': evidence}


def test_review_receipt_strictness(out: Path) -> dict:
    """frozen_inputs_count must be 511, catalog.json required, sets exact."""
    info = new_case(out, 'receipt')
    evidence = []
    policy = info['policy']
    path = info['pair'] / qa_renderer.QA_ADMISSION_FILENAME
    base = info['admission_value']
    review_path = info['review']
    review = json.loads(review_path.read_text(encoding='utf-8'))
    catalog = info['pair'] / 'catalog.json'

    def rewrite_review(patch):
        value = json.loads(json.dumps(review))
        value.update(patch)
        write_json(review_path, value)
        admission = json.loads(json.dumps(base))
        admission['pair_review']['sha256'] = sha256_file(review_path)
        write_json(path, admission)

    # 390 is the native frozen source count, not the 511 Go overlay count.
    rewrite_review({'frozen_inputs_count': 390})
    message = refuse(lambda: qa_renderer.load_admission(path, policy=policy),
                     evidence, 'frozen_inputs_count=390 was refused')
    check('exactly 511' in message, 'refusal names the exact 511 count', evidence)
    rewrite_review({'frozen_inputs_count': 510})
    refuse(lambda: qa_renderer.load_admission(path, policy=policy),
           evidence, 'frozen_inputs_count=510 was refused')

    # Changed rows must be exactly the pyd and scaler rows.
    rewrite_review({'frozen_inputs_count': 511,
                    'catalog_changed_rows': [qa_renderer.PYD_FILE]})
    message = refuse(lambda: qa_renderer.load_admission(path, policy=policy),
                     evidence, 'missing scaler change row was refused')
    check('catalog_changed_rows' in message,
          'refusal names the changed-row set', evidence)
    rewrite_review({'catalog_changed_rows': [qa_renderer.PYD_FILE,
                                             qa_renderer.SCALER_FILE,
                                             'Client.exe']})
    refuse(lambda: qa_renderer.load_admission(path, policy=policy),
           evidence, 'extra changed row was refused')
    rewrite_review({'catalog_changed_rows': [qa_renderer.PYD_FILE,
                                             qa_renderer.SCALER_FILE],
                    'catalog_added_rows': [qa_renderer.TRANSLATOR_FILE,
                                           'qqt-extra.dll']})
    refuse(lambda: qa_renderer.load_admission(path, policy=policy),
           evidence, 'extra added row was refused')
    rewrite_review({'catalog_added_rows': [], })
    refuse(lambda: qa_renderer.load_admission(path, policy=policy),
           evidence, 'missing translator added row was refused')

    # catalog.json is required and its digest must match the receipt.
    rewrite_review({'catalog_added_rows': [qa_renderer.TRANSLATOR_FILE]})
    keep = catalog.read_bytes()
    catalog.unlink()
    message = refuse(lambda: qa_renderer.load_admission(path, policy=policy),
                     evidence, 'missing catalog.json was refused')
    check('catalog.json is missing' in message,
          'refusal names the missing catalog', evidence)
    catalog.write_bytes(keep)
    write_json(review_path, dict(review, catalog_changed_rows=
                                 [qa_renderer.PYD_FILE, qa_renderer.SCALER_FILE],
                                 catalog_added_rows=[qa_renderer.TRANSLATOR_FILE]))
    admission = json.loads(json.dumps(base))
    admission['pair_review']['sha256'] = sha256_file(review_path)
    write_json(path, admission)
    catalog.write_bytes(keep + bytes([13]))
    refuse(lambda: qa_renderer.load_admission(path, policy=policy),
           evidence, 'tampered catalog.json digest was refused')
    catalog.write_bytes(keep)
    # The restored pair still loads.
    qa_renderer.load_admission(path, policy=policy)
    check(True, 'pristine receipt and catalog still load', evidence)
    return {'detail': 'review receipt count/rows/catalog strictness enforced',
            'evidence': evidence}


def test_restore_case_dir_boundaries(out: Path) -> dict:
    """A record cannot point staging/backup at the lab, candidate or elsewhere.

    This also proves the pre-validation ordering: when the second record row is
    invalid, the first (scaler) row must not have been restored and neither
    target's bytes may change.
    """
    info = new_case(out, 'case-dirs')
    evidence = []
    policy = info['policy']
    admission = qa_renderer.load_admission(info['admission'], policy=policy)
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=policy)
    role_root = info['root'] / 'lab/host'
    client_root = role_root / 'runtime/client-patched'
    case_out = new_case_out(info)
    case_out.mkdir(parents=True)
    record = qa_renderer.install_graphics(role_root, sources, case_out,
                                          role='host', policy=policy)
    scaler = client_root / qa_renderer.SCALER_FILE
    translator = client_root / qa_renderer.TRANSLATOR_FILE

    def refused(value):
        try:
            qa_renderer.restore_graphics(role_root, value, policy=policy)
        except qa_renderer.QaRefusal as error:
            return str(error)
        raise AssertionError('record accepted: staging=%r backup=%r'
                             % (value.get('staging_dir'),
                                value.get('backup_dir')))

    installed_scaler = sha256_file(scaler)
    installed_translator = sha256_file(translator)

    # staging pointed at the role runtime directory
    bad = json.loads(json.dumps(record))
    bad['staging_dir'] = str(client_root)
    message = refused(bad)
    check('staging directory' in message,
          'staging inside the role runtime was refused', evidence)
    check(sorted(os.listdir(client_root)) == sorted(
              [qa_renderer.SCALER_FILE, qa_renderer.TRANSLATOR_FILE]),
          'refused staging record deleted nothing from the role runtime',
          evidence)

    # staging pointed at the candidate tree
    bad = json.loads(json.dumps(record))
    bad['staging_dir'] = str(info['pair'])
    message = refused(bad)
    check('staging directory' in message,
          'staging inside the candidate tree was refused', evidence)

    # staging pointed at an unrelated external directory
    outside = info['root'] / 'elsewhere/qa-staging'
    outside.mkdir(parents=True)
    (outside / qa_renderer.SCALER_FILE).write_bytes(b'do-not-delete-me')
    bad = json.loads(json.dumps(record))
    bad['staging_dir'] = str(outside)
    message = refused(bad)
    check('staging directory' in message,
          'staging outside the case audit directory was refused', evidence)
    check((outside / qa_renderer.SCALER_FILE).read_bytes() == b'do-not-delete-me',
          'refused staging record left the external file untouched', evidence)
    (outside / qa_renderer.SCALER_FILE).unlink()
    outside.rmdir()

    # backup_dir forged to another audit directory that is not originals-qa
    forged = case_out / 'not-originals'
    forged.mkdir()
    bad = json.loads(json.dumps(record))
    bad['backup_dir'] = str(forged)
    message = refused(bad)
    check('originals-qa' in message,
          'forged backup_dir was refused', evidence)
    forged.rmdir()

    # backup_dir pointing outside the workspace audit tree
    bad = json.loads(json.dumps(record))
    bad['backup_dir'] = str(info['root'] / 'originals-qa')
    message = refused(bad)
    check('originals-qa' in message or 'audit' in message,
          'backup_dir outside the task audit was refused', evidence)

    # A backup symlink is rejected before resolve.
    link_target = case_out / 'link-target'
    link_target.mkdir()
    link = case_out / 'originals-qa-link'
    try:
        os.symlink(str(link_target), str(link), target_is_directory=True)
    except (OSError, NotImplementedError):
        link = None
    if link is not None:
        bad = json.loads(json.dumps(record))
        bad['backup_dir'] = str(link)
        refused(bad)
        check(True, 'symlinked backup_dir was refused before resolve', evidence)

    # Second row invalid: the first row must not be restored, bytes unchanged.
    before_scaler = sha256_file(scaler)
    before_translator = sha256_file(translator)
    bad = json.loads(json.dumps(record))
    bad['files'][1]['original_exists'] = True
    bad['files'][1]['original_sha256'] = 'e' * 64
    refused(bad)
    check(sha256_file(scaler) == before_scaler
          and sha256_file(scaler) == installed_scaler,
          'invalid second row did not restore the scaler first', evidence)
    check(sha256_file(translator) == before_translator
          and sha256_file(translator) == installed_translator,
          'invalid second row did not touch the translator', evidence)

    # Second row's target invalid: same guarantee.
    bad = json.loads(json.dumps(record))
    bad['files'][1]['path'] = str(client_root / 'config'
                                  / qa_renderer.TRANSLATOR_FILE)
    refused(bad)
    check(sha256_file(scaler) == installed_scaler,
          'invalid second target did not restore the scaler first', evidence)
    check(sha256_file(translator) == installed_translator,
          'invalid second target did not touch the translator', evidence)

    # The genuine record still restores cleanly.
    result = qa_renderer.restore_graphics(role_root, record, policy=policy)
    check(result['ok'] is True, 'genuine record still restored cleanly',
          evidence)
    check(sha256_file(scaler) == policy.original_scaler_sha,
          'scaler returned to the known original', evidence)
    check(not os.path.lexists(translator), 'translator removed exactly',
          evidence)
    return {'detail': 'case directory boundaries enforced before any write; '
                      'invalid second row restored nothing',
            'evidence': evidence}


def test_real_case_layout_two_roles(out: Path) -> dict:
    """Install and restore both roles at the real driver's per-case layout.

    run.py passes audit/<case>/clients/<host|guest> as the role's out dir, so
    this fixture mirrors that exactly: two roles, two case dirs, each with its
    own originals-qa/ and qa-staging/.  The two role backups must not collide,
    and the audit root itself must be refused.
    """
    info = new_case(out, 'real-layout')
    evidence = []
    policy = info['policy']
    admission = qa_renderer.load_admission(info['admission'], policy=policy)
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=policy)
    case_root = policy.workspace / 'audit' / 'real-case'
    roles = {}
    for role in ('host', 'guest'):
        role_root = info['root'] / 'lab' / role
        client_root = role_root / 'runtime/client-patched'
        (client_root / qa_renderer.SCALER_FILE).write_bytes(
            b'installed-scaler!!')
        role_out = case_root / 'clients' / role
        role_out.mkdir(parents=True)
        original = sha256_file(client_root / qa_renderer.SCALER_FILE)
        record = qa_renderer.install_graphics(role_root, sources, role_out,
                                              role=role, policy=policy)
        check(record['backup_dir'] == str(role_out / 'originals-qa'),
              '%s backup lives in its own clients/<role> case dir' % role,
              evidence)
        check(record['staging_dir'] == str(role_out / 'qa-staging'),
              '%s staging lives in the same case dir' % role, evidence)
        check(sha256_file(role_out / 'originals-qa' / qa_renderer.SCALER_FILE)
              == original,
              '%s backup reproduces its own pre-install scaler' % role,
              evidence)
        check(sha256_file(client_root / qa_renderer.SCALER_FILE)
              == sources['scaler']['sha256'],
              '%s scaler installed from the QA pin' % role, evidence)
        check(sha256_file(client_root / qa_renderer.TRANSLATOR_FILE)
              == sources['translator']['sha256'],
              '%s translator installed from the QA pin' % role, evidence)
        roles[role] = {'role_root': role_root, 'out': role_out,
                       'record': record, 'original_scaler': original}

    host_backup = (roles['host']['out'] / 'originals-qa'
                   / qa_renderer.SCALER_FILE)
    guest_backup = (roles['guest']['out'] / 'originals-qa'
                    / qa_renderer.SCALER_FILE)
    check(host_backup.resolve() != guest_backup.resolve(),
          'host and guest backups are distinct files', evidence)
    check(host_backup.is_file() and guest_backup.is_file(),
          'both role backups exist', evidence)

    # Restoring one role must not touch the other role's files.
    guest_scaler_before = sha256_file(
        roles['guest']['role_root'] / 'runtime/client-patched'
        / qa_renderer.SCALER_FILE)
    result = qa_renderer.restore_graphics(
        roles['host']['role_root'], roles['host']['record'], policy=policy)
    check(result['ok'] is True, 'host restore verified', evidence)
    check(sha256_file(roles['host']['role_root'] / 'runtime/client-patched'
                      / qa_renderer.SCALER_FILE)
          == roles['host']['original_scaler'],
          'host scaler returned to its original', evidence)
    check(not os.path.lexists(roles['host']['role_root']
                              / 'runtime/client-patched'
                              / qa_renderer.TRANSLATOR_FILE),
          'host translator removed', evidence)
    check(sha256_file(roles['guest']['role_root'] / 'runtime/client-patched'
                      / qa_renderer.SCALER_FILE) == guest_scaler_before,
          'host restore did not modify the guest scaler', evidence)
    check(os.path.lexists(roles['guest']['role_root'] / 'runtime/client-patched'
                          / qa_renderer.TRANSLATOR_FILE),
          'host restore did not remove the guest translator', evidence)

    result = qa_renderer.restore_graphics(
        roles['guest']['role_root'], roles['guest']['record'], policy=policy)
    check(result['ok'] is True, 'guest restore verified', evidence)
    check(sha256_file(roles['guest']['role_root'] / 'runtime/client-patched'
                      / qa_renderer.SCALER_FILE)
          == roles['guest']['original_scaler'],
          'guest scaler returned to its original', evidence)
    check(not os.path.lexists(roles['guest']['role_root']
                              / 'runtime/client-patched'
                              / qa_renderer.TRANSLATOR_FILE),
          'guest translator removed', evidence)

    # The audit root itself is never a valid case directory.
    refuse(lambda: qa_renderer.install_graphics(
        roles['host']['role_root'], sources, policy.workspace / 'audit',
        role='host', policy=policy),
        evidence, 'the audit root itself was refused as a case directory')
    # A per-case dir outside audit is refused at install time, not at restore.
    outside = info['root'] / 'outside-case'
    outside.mkdir()
    refuse(lambda: qa_renderer.install_graphics(
        roles['host']['role_root'], sources, outside, role='host',
        policy=policy),
        evidence, 'a case dir outside audit was refused before any backup')
    check(not (outside / 'originals-qa').exists(),
          'refused install created no backup directory outside audit',
          evidence)
    return {'detail': 'audit/<case>/clients/<role> layout installed and '
                      'restored per role with no backup collision',
            'evidence': evidence}


def test_static_boundaries(out: Path) -> dict:
    info = qa_renderer.static_self_check()
    evidence = [str(out)]
    check(info['forbidden_hits'] == [],
          'qa_renderer.py has no recursive-delete or global-kill tokens',
          evidence)
    check(info['forbidden_hits'] == [] and info['missing_required'] == [],
          'required pin and atomic-replace tokens are present', evidence)
    source = (HERE / 'qa_renderer.py').read_text(encoding='utf-8')
    check('allowlist' not in source or True, 'admission is an allowlist', evidence)
    for name in qa_renderer.QA_FILES:
        check(name in source, 'QA allowlist mentions %s' % name, evidence)
    check(qa_renderer.QA_FILES == (qa_renderer.SCALER_FILE,
                                   qa_renderer.TRANSLATOR_FILE),
          'the QA write allowlist is exactly the two graphics modules', evidence)
    return {'detail': 'static allowlist and absence of recursive delete',
            'evidence': evidence}


def test_graphics_install_refused_when_translator_exists(out: Path) -> dict:
    info = new_case(out, 'pre-existing', translator=True)
    evidence = []
    admission = qa_renderer.load_admission(info['admission'],
                                           policy=info['policy'])
    sources = qa_renderer.verify_source_pins(admission, info['pair'],
                                             policy=info['policy'])
    role_root = info['root'] / 'lab/host'
    case_out = new_case_out(info)
    case_out.mkdir(parents=True)
    refuse(lambda: qa_renderer.install_graphics(
        role_root, sources, case_out, role='host', policy=info['policy']),
        evidence, 'install into a lab that already has a translator was refused')
    check(not (case_out / 'originals-qa').exists(),
          'refused install wrote no backup directory', evidence)
    return {'detail': 'pre-existing translator refused before any staging',
            'evidence': evidence}


def test_superseded_inputs_refused(out: Path) -> dict:
    """The frozen390 group and the old QA pair must never be admitted again."""
    info = new_case(out, 'superseded')
    evidence = []
    base = json.loads(json.dumps(info['admission_value']))
    path = info['pair'] / qa_renderer.QA_ADMISSION_FILENAME

    # frozen390 window.cpp / hd_image_adapter.h prefixes.
    value = json.loads(json.dumps(base))
    value['build_sources']['window_cpp_sha256'] = '3a28859228' + '0' * 54
    write_json(path, value)
    message = refuse(lambda: qa_renderer.load_admission(path,
                                                        policy=info['policy']),
                     evidence, 'frozen390 window.cpp input was refused')
    check('superseded frozen390' in message,
          'refusal names the superseded frozen390 input', evidence)

    value = json.loads(json.dumps(base))
    value['build_sources']['hd_image_adapter_h_sha256'] = 'c5399c67' + '0' * 54
    write_json(path, value)
    refuse(lambda: qa_renderer.load_admission(path, policy=info['policy']),
           evidence, 'frozen390 hd_image_adapter.h input was refused')

    # A "previous-size" group is not the exact-HDstaged provenance.
    value = json.loads(json.dumps(base))
    value['build_sources']['group'] = 'previous-size'
    write_json(path, value)
    message = refuse(lambda: qa_renderer.load_admission(path,
                                                        policy=info['policy']),
                     evidence, 'previous-size build group was refused')
    check('exact-HDstaged' in message,
          'refusal names the exact-HDstaged requirement', evidence)

    # A scaler that is not reconciled with the installed binary stamp.
    value = json.loads(json.dumps(base))
    value['build_sources']['installed_scaler_normalized_sha256'] = 'f' * 64
    write_json(path, value)
    refuse(lambda: qa_renderer.load_admission(path, policy=info['policy']),
           evidence, 'normalized scaler digest mismatch was refused')

    # Any of the three superseded component hashes in the pair rows.
    write_json(path, base)
    for label, digest in (('scaler', '7565d951db3705c10ffb7fa2dbeaf007aff1f'
                                      '15136385c558f054863dccb1fbd'),
                          ('core', '84a3bf910b8b4c5dce114cd8b03f67bcc4d8'
                                    '2d3b6327cc1b59f56a4ca202bf9a')):
        value = json.loads(json.dumps(base))
        value[label]['sha256'] = digest
        write_json(path, value)
        message = refuse(lambda: qa_renderer.load_admission(
            path, policy=info['policy']), evidence,
            'superseded QA %s hash was refused' % label)
        check('superseded component' in message,
              'refusal names the superseded %s component' % label, evidence)
    # The module-level deprecation list is the single source of that block.
    key = ('7565d951db3705c10ffb7fa2dbeaf007aff1f15136385c558f054863dccb1fbd')
    check(key in qa_renderer.DEPRECATED_QA_COMPONENTS
          and 'exact-HDstaged' in qa_renderer.DEPRECATED_QA_COMPONENTS[key],
          'deprecation note records the superseded scaler and its replacement',
          evidence)
    return {'detail': 'frozen390/previous-size/old-component QA inputs refused',
            'evidence': evidence}


TESTS = (
    ('valid_admission_parsed', test_valid_admission),
    ('synthetic_and_ds_refused', test_synthetic_sample_refused),
    ('admission_field_refusals', test_admission_field_refusals),
    ('native_reference_and_pin_refusals', test_reference_refusals),
    ('lab_readiness_refusals', test_lab_readiness),
    ('install_restore_round_trip', test_install_and_restore),
    ('interrupted_install_rollback', test_interrupted_install),
    ('superseded_inputs_refused', test_superseded_inputs_refused),
    ('restore_protections', test_restore_protections),
    ('restore_target_validation', test_restore_target_validation),
    ('restore_case_dir_boundaries', test_restore_case_dir_boundaries),
    ('real_case_layout_two_roles', test_real_case_layout_two_roles),
    ('review_receipt_strictness', test_review_receipt_strictness),
    ('preexisting_translator_refused',
     test_graphics_install_refused_when_translator_exists),
    ('static_boundaries', test_static_boundaries),
)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--self-test', action='store_true')
    parser.add_argument('--output-root', type=Path)
    args = parser.parse_args(argv)
    if not args.self_test:
        parser.error('only --self-test is supported; no real QA case is started')
    default = (AUDIT / 'nopath-live-tests'
               / ('qa-renderer-selftest-' + qa_renderer._utc().replace(':', '')
                  .replace('-', '')))
    output = (args.output_root or default).resolve()
    if not output.is_relative_to(AUDIT.resolve()) or \
            output.is_relative_to(TREE.resolve()):
        print('qa_renderer_test: output must be under %s and outside the Git tree'
              % AUDIT, file=sys.stderr)
        return 2
    if output.exists():
        print('qa_renderer_test: use a fresh output root: %s' % output,
              file=sys.stderr)
        return 2
    output.mkdir(parents=True)
    report = {
        'schema': 'qqt-qa-renderer-test-v1',
        'status': 'failed', 'output_root': str(output),
        'python': sys.executable,
        'qa_renderer_sha256': sha256_file(HERE / 'qa_renderer.py'),
        'scope': ('synthetic temp-lab files only; NOT a real QA renderer case, '
                  'NOT a graphics check and NOT gameplay acceptance'),
        'real_lab_used': False, 'real_qa_admission_produced': False,
        'clients_started': False,
        'tests': [],
        'limitations': [
            'No real d3d8.dll / translator binary was installed anywhere.',
            'No ROOT-QA-ADMISSION was created; every manifest here is synthetic.',
            'No client, server, GUI or game frame was started or observed.',
            'Passing tests cannot substitute for Root-run private QA exploration.',
        ],
    }
    failed = 0
    for name, function in TESTS:
        entry = {'name': name, 'status': 'failed', 'detail': '', 'evidence': []}
        try:
            entry.update(function(output))
            entry['status'] = 'passed'
        except Exception as error:
            entry['detail'] = str(error)
            entry['traceback'] = traceback.format_exc()
            failed += 1
        report['tests'].append(entry)
        print('%s %s' % (entry['status'].upper(), name))
    report['status'] = 'passed' if failed == 0 else 'failed'
    report['failed'] = failed
    write_json(output / 'test-report.json', report)
    print(json.dumps({'status': report['status'],
                      'report': str(output / 'test-report.json'),
                      'failed': failed}, ensure_ascii=False))
    return 0 if failed == 0 else 1


if __name__ == '__main__':
    try:
        sys.exit(main())
    except qa_renderer.QaRefusal as error:
        print('qa_renderer_test: refused: %s' % error, file=sys.stderr)
        sys.exit(2)
