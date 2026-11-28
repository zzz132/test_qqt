"""QA-only renderer pairing for peer-nopath-live (private desktop exploration).

This module admits one optional, explicitly marked Root QA admission and then
installs the two extra graphics modules into the two owned native-lab client
copies.  It is not a general file replacer:

  * only `d3d8.dll` (scaler) and `qqt-private-d3d8to9.dll` (translator) may be
    written, plus their exact backup/restore records;
  * the QA admission must be a `ROOT-QA-ADMISSION.json` living directly in a
    directory under this task's `candidate/` tree; formal installs, arbitrary
    DLL paths and reviewed-pair receipts from another directory are refused;
  * the served pyd must be one of the two known AF/V2 native pyd hashes and
    must match the named native reference; only the core row (the controller
    rebuild that changed the catalog) plus the two graphics rows get separate
    QA approval;
  * the live lab must still be at the known original scaler with the
    translator absent, otherwise the case never opens;
  * install is stage -> hash -> atomic replace with an immediate rollback and
    an explicit backup of both files for the driver's cleanup.

A DeepSeek pair review (schema `qqt-ds-pair-review-v1`, `not_root_admission`)
is never accepted as authority.  The QA pair itself has no Root admission, so
without an explicit QA admission the ordinary paths refuse to start.

No product install, no deployment and no formal D3D8 performance claim comes
from this module or from a QA case.  Frame timing and screenshots taken under
the translator cannot be reported as formal D3D8 behaviour.
"""
from __future__ import annotations

import hashlib
import json
import os
from dataclasses import dataclass
from pathlib import Path
import shutil
from typing import Any, Mapping, Sequence

HERE = Path(__file__).resolve().parent
TREE = HERE.parents[1]
WORKSPACE = HERE.parents[2]
LAB = WORKSPACE / 'native-lab'
CANDIDATE = WORKSPACE / 'candidate'

QA_ADMISSION_SCHEMA = 'qqt-root-qa-renderer-admission-v1'
QA_ADMISSION_FILENAME = 'ROOT-QA-ADMISSION.json'
QA_PAIR_REVIEW_SCHEMA = 'qqt-qa-renderer-pair-review-v1'
DS_PAIR_REVIEW_SCHEMA = 'qqt-ds-pair-review-v1'
QA_PURPOSE = 'private-renderer-exploration'
FORMAL_VERSION = '1.31'
CLIENT_COMPATIBILITY = 10

PYD_FILE = 'qqtfeatures.pyd'
CORE_FILE = 'qqt-launcher-core.exe'
SCALER_FILE = 'd3d8.dll'
TRANSLATOR_FILE = 'qqt-private-d3d8to9.dll'
QA_FILES = (SCALER_FILE, TRANSLATOR_FILE)

# The bundled QA pair from 2026-11-13 is superseded: Root's 2026-11-14
# rebuild shows the old scaler came from older scaler inputs (frozen390
# window.cpp/header) and the exact-HDstaged inputs reproduce the installed
# 270043b3 binary apart from the PE TimeDateStamp/.buildid stamp.  These
# components must not run again; a new prompt root QA pair is required.
DEPRECATED_QA_COMPONENTS = {
    '7565d951db3705c10ffb7fa2dbeaf007aff1f15136385c558f054863dccb1fbd':
        'old QA scaler built from frozen390 inputs; superseded by the '
        'exact-HDstaged rebuild (installed 270043b3 differs only by the PE '
        'TimeDateStamp/.buildid stamp, normalized 9bfa017e...853c1b)',
    '84a3bf910b8b4c5dce114cd8b03f67bcc4d82d3b6327cc1b59f56a4ca202bf9a':
        'old AF QA core paired with the superseded QA scaler',
    '064744c02d3e670a7b717c3c6bbc9bb29111e836a6952493976828ca73fef6d6':
        'old V2 QA core paired with the superseded QA scaler',
}

# Source provenance of the only accepted QA scaler build.  Root's independent
# rebuild (audit/root-scaler-recipe-r1/ROOT-REVIEW.json) proved the exact-HDstaged
# input group reproduces the installed scaler apart from two pre-verified PE
# timestamps, so these are full SHA-256 equalities, not prefixes.  A missing or
# partial value is a refusal.
EXACT_HDSTAGED_INPUTS = {
    'scaler_cpp_sha256':
        '74dfdbcb098b82c2144b080e9355f3788cb2aad836fc68415d6e4e53fffaa5f5',
    'window_cpp_sha256':
        '1bf2dd842613212316482e10d43d2b54ba1a1882adce8e7f60eb54960f3a7273',
    'hd_image_adapter_h_sha256':
        '01686e933d13b57a076922e00e1d17c1fbb3a5108db997c60e240ae538100024',
    'installed_scaler_normalized_sha256':
        '9bfa017e7000d3eb4f72c9d81a338dd5affe6c14b6056d615fdf15f6da853c1b',
}
EXACT_HDSTAGED_GROUP = 'exact-HDstaged'
SUPERSEDED_INPUTS = {
    'window_cpp_sha256': '3a28859228',
    'hd_image_adapter_h_sha256': 'c5399c67',
}
NORMALIZATION_NOTE = ('only the two pre-verified PE timestamps '
                      '(TimeDateStamp and .buildid stamp) were normalized')

# The installed lab scaler.  Only this exact binary may be replaced, and it
# must be restored byte for byte.
ORIGINAL_SCALER_SHA = ('270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d'
                       '89b1f3abcfa')
ORIGINAL_SCALER_SIZE = 1739776

CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
LOGIN_SHA = '02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'
UI_HELPER_SHA = '03f135f9994b3b075753b85e2942a5391c26a34702436d5a92219e66a52328ab'

# Known native pyd rows.  A QA case may not introduce another pyd.
QA_INPUT_PYD_SHA = ('e16eadd64097b1ea9858f06150488b9b15233ecf683fa5447445e41d'
                    'a8ecadd9')
QA_INPUT_PYD_SIZE = 3060736
REFERENCE_KIND_QA_INPUT = 'v2-private-input-qa-root-build'
QA_INPUT_REFERENCE_SCHEMA = 'qqt-root-qa-private-input-reference-v1'
# Frozen V2 features.cpp baseline the guarded QQT_PRIVATE_INPUT_QA adapter was
# inserted into.  A QA input reference must name this exact source baseline.
QA_INPUT_FROZEN_FEATURES_SHA = (
    'e1c2bb5e0e85bb3be91df4836d400f0c6f4cea92affe4085574eee2f2ef42931')
QA_INPUT_HEADER_SHA = (
    '049969f1e9f99c0d89baa16e86252384cb794cfeb27b3d55aab5b75645743bb9')
QA_INPUT_GENERATOR_SCHEMA = 'qqt-private-input-qa-patch-v1'
QA_INPUT_GUARDED_INSERTIONS = 7
KNOWN_QA_PYDS = {
    'af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75':
        'af-formal-baseline',
    '61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819':
        'v2-root-admission',
    QA_INPUT_PYD_SHA: REFERENCE_KIND_QA_INPUT,
}
REFERENCE_KIND_V2 = 'v2-root-admission'
REFERENCE_KIND_AF = 'af-formal-baseline'
REFERENCE_SCHEMAS = {
    REFERENCE_KIND_AF: (QA_PAIR_REVIEW_SCHEMA,),
    REFERENCE_KIND_V2: ('qqt-peer-nopath-candidate-v1',),
    REFERENCE_KIND_QA_INPUT: (QA_INPUT_REFERENCE_SCHEMA,),
}

# Limitations the admission must state and that every report repeats.
# Limitations every QA admission and every report must carry.  These describe
# what the QA pairing is NOT evidence for; they must stay accurate as Root's
# rebuild evidence advances and must never claim a native pass early.
REQUIRED_LIMITATIONS = (
    # The QA scaler/translator are privately modified binaries, not the formal
    # installed binaries.  Root's exact-source rebuild shows the installed
    # scaler reproduces from exact-HDstaged inputs (normalized 9bfa017e...) and
    # Root's private build matches DS at f894e414..., which is why the old
    # "not reconciled" wording is no longer accurate.
    'qa_binaries_are_private_not_formal_installed_binaries',
    # Synthetic outer read-back only proves the synthetic device path; it says
    # nothing about real game pixels.
    'synthetic_outer_readback_does_not_validate_game_pixels',
    'no_formal_d3d8_frame_time_or_screenshot_claim',
    'qa_pair_has_no_root_product_admission',
    'qa_manifest_authorizes_private_desktop_only',
    'translator_absent_before_and_after_the_case',
    'qa_scaler_source_exact_hdstaged_only',
    'old_qa_pair_components_superseded',
    # Nothing in this layer claims a real native/game run has passed.
    'no_native_game_run_verified_by_this_manifest',
)

# Retired limitation codes: an admission that still carries one of these is
# describing the superseded phase3 state and is refused, so nobody can copy an
# outdated receipt forward.
RETIRED_LIMITATION_CODES = (
    'qa_scaler_not_reconciled_with_installed_baseline',
    'outer_copyrects_readback_coordinates_unverified',
)


class QaRefusal(RuntimeError):
    pass


def require(value: Any, message: str) -> None:
    if not value:
        raise QaRefusal(message)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            digest.update(chunk)
    return digest.hexdigest()


def write_json(path: Path, value: Any) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temp = path.with_suffix(path.suffix + '.tmp')
    temp.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n',
                    encoding='utf-8')
    os.replace(temp, path)


def read_json(path: Path) -> Any:
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def _norm(path: Path) -> str:
    return os.path.normcase(os.path.abspath(str(path)))


def _inside(path: Path, root: Path) -> bool:
    try:
        Path(path).resolve().relative_to(Path(root).resolve())
        return True
    except ValueError:
        return False


def _hash_field(value: Any, label: str) -> str:
    require(isinstance(value, str) and len(value) == 64
            and all(char in '0123456789abcdef' for char in value),
            '%s must be a lowercase SHA-256' % label)
    return value


def _bare_name(value: Any, label: str, expected: str) -> str:
    require(value == expected,
            '%s must be exactly %s, got %r' % (label, expected, value))
    return expected


@dataclass(frozen=True)
class QaPolicy:
    workspace: Path
    lab_root: Path
    candidate_root: Path
    original_scaler_sha: str = ORIGINAL_SCALER_SHA
    original_scaler_size: int = ORIGINAL_SCALER_SIZE
    known_pyds: Mapping[str, str] = None  # type: ignore[assignment]
    client_sha: str = CLIENT_SHA
    login_sha: str = LOGIN_SHA
    ui_helper_sha: str = UI_HELPER_SHA

    def __post_init__(self) -> None:
        if self.known_pyds is None:
            object.__setattr__(self, 'known_pyds', dict(KNOWN_QA_PYDS))


DEFAULT_POLICY = QaPolicy(workspace=WORKSPACE, lab_root=LAB,
                          candidate_root=CANDIDATE)


def _check_file(path: Path, label: str, *, size: int | None = None,
                digest: str | None = None) -> dict[str, Any]:
    path = Path(path)
    require(path.is_file(), '%s is missing: %s' % (label, path))
    require(not os.path.islink(path), '%s must not be a link: %s' % (label, path))
    actual_size = path.stat().st_size
    actual_sha = sha256_file(path)
    if size is not None:
        require(actual_size == size,
                '%s size %d != pinned %d' % (label, actual_size, size))
    if digest is not None:
        require(actual_sha == digest,
                '%s SHA %s != pinned %s' % (label, actual_sha, digest))
    return {'file': path.name, 'path': str(path), 'size': actual_size,
            'sha256': actual_sha}


# --- admission --------------------------------------------------------------
def load_admission(path: Path, *, policy: QaPolicy = DEFAULT_POLICY) -> dict[str, Any]:
    """Parse and verify one Root QA admission.  Read-only and fail closed."""
    path = Path(path).resolve()
    require(path.is_file(), 'QA admission is missing: %s' % path)
    require(path.name == QA_ADMISSION_FILENAME,
            'QA admission must be named %s, got %r'
            % (QA_ADMISSION_FILENAME, path.name))
    candidate_root = Path(policy.candidate_root).resolve()
    require(_inside(path, candidate_root),
            'QA admission must live under %s' % candidate_root)
    source_dir = path.parent
    require(source_dir != candidate_root,
            'QA admission must sit inside one candidate pair directory')

    value = read_json(path)
    require(isinstance(value, dict), 'QA admission must be a JSON object')
    require(value.get('synthetic_sample') is not True
            and value.get('synthetic') is not True,
            'a synthetic sample admission is not executable')
    require(value.get('schema') == QA_ADMISSION_SCHEMA,
            'QA admission schema must be %s, got %r'
            % (QA_ADMISSION_SCHEMA, value.get('schema')))
    require(value.get('purpose') == QA_PURPOSE,
            'QA admission purpose must be %s' % QA_PURPOSE)
    require(value.get('purpose_note') is None
            or isinstance(value.get('purpose_note'), str),
            'purpose_note must be a string when present')
    require(str(value.get('formal_version')) == FORMAL_VERSION,
            'QA admission must pin formal 1.31')
    require(int(value.get('client_compatibility') or 0)
            == CLIENT_COMPATIBILITY,
            'QA admission must pin client compatibility 10')
    require(value.get('client_sha256') == policy.client_sha,
            'QA admission Client.exe SHA is not the frozen dd27a8')
    require(value.get('login_helper_sha256') == policy.login_sha,
            'QA admission login helper SHA is not 02fe2190')
    require(value.get('ui_helper_sha256') == policy.ui_helper_sha,
            'QA admission UI helper SHA is not 03f135f9')

    approval = value.get('approval')
    require(isinstance(approval, dict), 'QA admission must carry an approval block')
    require(approval.get('authority') == 'Root',
            'QA admission approval.authority must be Root')
    require(approval.get('scope') == 'private-desktop-qa-only',
            'QA admission approval.scope must be private-desktop-qa-only')
    require(approval.get('product_install') is False,
            'QA admission approval.product_install must be false')
    require(approval.get('ds_pair_review_is_not_authority') is True,
            'QA admission must state that a DS pair review is not authority')

    declared_source = value.get('source_dir')
    require(isinstance(declared_source, str) and declared_source,
            'QA admission source_dir is required')
    require(_norm(Path(declared_source)) == _norm(source_dir),
            'QA admission source_dir %r is not its own directory'
            % (declared_source,))

    pyd = value.get('pyd')
    core = value.get('core')
    scaler = value.get('scaler')
    translator = value.get('translator')
    for label, item in (('pyd', pyd), ('core', core), ('scaler', scaler),
                        ('translator', translator)):
        require(isinstance(item, dict), 'QA admission %s must be an object' % label)
    _bare_name(pyd.get('file'), 'pyd.file', PYD_FILE)
    _bare_name(core.get('file'), 'core.file', CORE_FILE)
    _bare_name(scaler.get('file'), 'scaler.file', SCALER_FILE)
    _bare_name(translator.get('file'), 'translator.file', TRANSLATOR_FILE)
    pyd_sha = _hash_field(pyd.get('sha256'), 'pyd.sha256')
    core_sha = _hash_field(core.get('sha256'), 'core.sha256')
    scaler_sha = _hash_field(scaler.get('sha256'), 'scaler.sha256')
    translator_sha = _hash_field(translator.get('sha256'), 'translator.sha256')
    for label, item in (('pyd', pyd), ('core', core), ('scaler', scaler),
                        ('translator', translator)):
        require(int(item.get('size') or 0) > 0,
                'QA admission %s.size must be positive' % label)
    require(pyd_sha in policy.known_pyds,
            'QA admission pyd %s is not a known AF/V2 native pyd' % pyd_sha[:12])
    require(scaler_sha != policy.original_scaler_sha,
            'QA admission scaler equals the installed original; that is not a QA pair')
    require(scaler_sha != translator_sha,
            'QA admission scaler and translator must differ')
    for digest, reason in DEPRECATED_QA_COMPONENTS.items():
        require(digest not in (scaler_sha, core_sha, translator_sha),
                'QA admission reuses a superseded component (%s): %s'
                % (digest[:12], reason))
    scope = value.get('graphics_scope')
    require(scope == 'qa-only',
            'QA admission graphics_scope must be exactly qa-only')
    source_scope = value.get('source_scope')
    require(source_scope == 'task-candidate-qa-pair-only',
            'QA admission source_scope must be task-candidate-qa-pair-only')

    limitations = value.get('limitations')
    require(isinstance(limitations, list) and limitations,
            'QA admission limitations must be a non-empty list')
    missing = [code for code in REQUIRED_LIMITATIONS if code not in limitations]
    require(not missing, 'QA admission misses required limitations: %s' % missing)
    retired = [code for code in RETIRED_LIMITATION_CODES if code in limitations]
    require(not retired,
            'QA admission still carries retired phase3 limitation code(s) '
            '%s; reissue with the current accurate limitations' % retired)

    build_sources = value.get('build_sources')
    require(isinstance(build_sources, dict),
            'QA admission build_sources is required')
    require(build_sources.get('group') == EXACT_HDSTAGED_GROUP,
            'QA admission build_sources.group must be %s (the only group that '
            'reproduces the installed scaler inputs)' % EXACT_HDSTAGED_GROUP)
    # Superseded frozen390 inputs are rejected first so the refusal names the
    # actual cause rather than a generic equality mismatch.
    for label, prefix in SUPERSEDED_INPUTS.items():
        digest = str(build_sources.get(label) or '')
        require(not digest.startswith(prefix),
                'build_sources.%s uses the superseded frozen390 input %s'
                % (label, prefix))
    for label, expected in EXACT_HDSTAGED_INPUTS.items():
        require(build_sources.get(label) == expected,
                'build_sources.%s must equal the exact-HDstaged pin %s'
                % (label, expected))
    require(build_sources.get('normalization') == NORMALIZATION_NOTE,
            'build_sources.normalization must state: %s' % NORMALIZATION_NOTE)
    superseded = value.get('superseded_components')
    require(isinstance(superseded, list) and superseded,
            'QA admission must list the superseded old QA components')
    require(set(superseded) == set(DEPRECATED_QA_COMPONENTS),
            'QA admission superseded_components must be exactly the three '
            'retired 2026-11-13 rows')

    pair_review = value.get('pair_review')
    require(isinstance(pair_review, dict), 'QA admission pair_review is required')
    review_path = pair_review.get('path')
    require(isinstance(review_path, str) and review_path,
            'QA admission pair_review.path is required')
    review = Path(review_path).resolve()
    require(_inside(review, source_dir),
            'QA admission pair_review must stay in the pair directory')
    require(review.is_file(), 'pair review is missing: %s' % review)
    review_sha = sha256_file(review)
    require(pair_review.get('sha256') == review_sha,
            'pair review SHA does not match the admission pin')
    review_value = read_json(review)
    require(isinstance(review_value, dict), 'pair review must be a JSON object')
    require(review_value.get('schema') != DS_PAIR_REVIEW_SCHEMA,
            'a DS pair review is not Root authority')
    require(review_value.get('schema') == QA_PAIR_REVIEW_SCHEMA,
            'pair review schema must be %s' % QA_PAIR_REVIEW_SCHEMA)
    require(review_value.get('qa_purpose') == QA_PURPOSE,
            'pair review qa_purpose must be %s' % QA_PURPOSE)
    require(review_value.get('not_root_admission') is not True,
            'a pair review that declares itself not Root authority is refused')
    artifacts = review_value.get('artifacts') or {}
    require(isinstance(artifacts, dict), 'pair review artifacts must be an object')
    for label, expected in (('pyd_sha256', pyd_sha), ('core_sha256', core_sha),
                            ('scaler_sha256', scaler_sha),
                            ('translator_sha256', translator_sha)):
        require(artifacts.get(label) == expected,
                'pair review %s does not match the admission pin' % label)
    changed = review_value.get('catalog_changed_rows')
    added = review_value.get('catalog_added_rows')
    require(isinstance(changed, list) and isinstance(added, list),
            'pair review catalog rows must be lists')
    # Exact sets, not "contains": the QA pair may change only the pyd and the
    # scaler rows, and may add only the translator row.
    require(sorted(changed) == sorted([PYD_FILE, SCALER_FILE])
            and len(changed) == 2,
            'pair review catalog_changed_rows must be exactly %r, got %r'
            % ([PYD_FILE, SCALER_FILE], changed))
    require(sorted(added) == [TRANSLATOR_FILE] and len(added) == 1,
            'pair review catalog_added_rows must be exactly %r, got %r'
            % ([TRANSLATOR_FILE], added))
    require(review_value.get('frozen_inputs_verified') is True,
            'pair review frozen inputs are not verified')
    # 511 is the frozen Go controller overlay input count.  A different native
    # source count (e.g. 390) is a different layer and cannot close this.
    require(review_value.get('frozen_inputs_count') == 511,
            'pair review frozen_inputs_count must be exactly 511 (frozen Go '
            'overlay), got %r' % (review_value.get('frozen_inputs_count'),))
    # catalog.json is required, not optional: every QA pair ships one and its
    # digest must match the receipt.
    catalog = source_dir / 'catalog.json'
    require(catalog.is_file(),
            'QA pair catalog.json is missing: %s' % catalog)
    require(artifacts.get('catalog_sha256') == sha256_file(catalog),
            'pair review catalog SHA does not match catalog.json')

    native = value.get('native_reference')
    require(isinstance(native, dict), 'QA admission native_reference is required')
    kind = native.get('kind')
    require(kind in REFERENCE_SCHEMAS,
            'native_reference.kind must be one of %s' % sorted(REFERENCE_SCHEMAS))
    require(policy.known_pyds.get(pyd_sha) == kind,
            'native_reference.kind %r does not match the admitted pyd' % (kind,))
    reference_path = native.get('manifest_path')
    require(isinstance(reference_path, str) and reference_path,
            'native_reference.manifest_path is required')
    reference = Path(reference_path).resolve()
    require(_inside(reference, candidate_root),
            'native reference manifest must stay under %s' % candidate_root)
    require(reference.is_file(), 'native reference manifest is missing: %s' % reference)
    reference_sha = sha256_file(reference)
    require(native.get('manifest_sha256') == reference_sha,
            'native reference manifest SHA does not match the admission pin')
    reference_value = read_json(reference)
    require(isinstance(reference_value, dict),
            'native reference manifest must be a JSON object')
    require(reference_value.get('schema') in REFERENCE_SCHEMAS[kind],
            'native reference schema %r is not valid for %s'
            % (reference_value.get('schema'), kind))
    reference_pyd = native.get('pyd_sha256')
    reference_core = native.get('core_sha256')
    _hash_field(reference_pyd, 'native_reference.pyd_sha256')
    _hash_field(reference_core, 'native_reference.core_sha256')
    require(reference_pyd == pyd_sha,
            'native reference pyd pin differs from the admitted pyd')
    if kind == REFERENCE_KIND_V2:
        require(reference_value.get('pyd', {}).get('sha256') == pyd_sha,
                'V2 reference manifest does not pin the admitted pyd')
        require(reference_value.get('pyd', {}).get('size') == int(pyd['size']),
                'V2 reference manifest pyd size differs')
        require(reference_value.get('core', {}).get('sha256') == reference_core,
                'V2 reference manifest core pin differs from the admission')
        require(str(reference_value.get('client_compatibility')) == '10',
                'V2 reference manifest must pin compatibility 10')
        require(reference_value.get('client_sha256') == policy.client_sha,
                'V2 reference manifest Client.exe SHA is not the frozen dd27a8')
        require(int(reference_value.get('frame_state_bytes') or 0) >= 64,
                'V2 reference frame_state_bytes is missing')
    elif kind == REFERENCE_KIND_QA_INPUT:
        verify_qa_input_reference(reference_value, reference=reference,
                                  pyd_sha=pyd_sha,
                                  pyd_size=int(pyd['size']),
                                  policy=policy)
    else:
        require(reference_value.get('artifacts', {}).get('pyd_sha256') == pyd_sha,
                'AF reference receipt does not pin the admitted pyd')
        require(reference_value.get('artifacts', {}).get('core_sha256')
                == reference_core,
                'AF reference receipt core pin differs from the admission')
    require(value.get('diagnostics_layout') == 'autonomy-v1',
            'QA admission diagnostics_layout must be autonomy-v1')

    return {
        'schema': QA_ADMISSION_SCHEMA,
        'admission_path': str(path),
        'admission_sha256': sha256_file(path),
        'source_dir': str(source_dir),
        'purpose': QA_PURPOSE,
        'pyd_kind': kind,
        'pyd_sha256': pyd_sha,
        'pyd_size': int(pyd['size']),
        'core_sha256': core_sha,
        'core_size': int(core['size']),
        'scaler_sha256': scaler_sha,
        'scaler_size': int(scaler['size']),
        'translator_sha256': translator_sha,
        'translator_size': int(translator['size']),
        'pair_review_path': str(review),
        'pair_review_sha256': review_sha,
        'native_reference_path': str(reference),
        'native_reference_sha256': reference_sha,
        'native_reference_kind': kind,
        'native_reference_pyd_sha256': reference_pyd,
        'native_reference_core_sha256': reference_core,
        'core_differs_from_reference': core_sha != reference_core,
        'client_compatibility': CLIENT_COMPATIBILITY,
        'formal_version': FORMAL_VERSION,
        'limitations': list(limitations),
        'graphics_scope': 'qa-only',
        'source_scope': 'task-candidate-qa-pair-only',
        'build_sources': dict(value['build_sources']),
        'superseded_components': list(value['superseded_components']),
        'deprecated_components_rejected': sorted(DEPRECATED_QA_COMPONENTS),
        'approval': dict(approval),
        'created_utc': value.get('created_utc'),
        'source_commit': value.get('source_commit'),
        'notes': value.get('notes'),
        'claims': [
            'QA renderer pairing is a private-desktop exploration only.',
            'Frame timing and screenshots under the translator are not formal '
            'D3D8 performance and are not a delivered version.',
            'The QA scaler/translator are privately modified binaries, not the '
            'formal installed binaries; no byte equivalence with a release is '
            'claimed.',
            'Synthetic outer read-back exercises the synthetic device path only '
            'and does not validate real game pixels or in-game presentation.',
            'No real Client, server, GUI or gameplay run is verified by this '
            'manifest or by this layer\'s synthetic tests.',
        ],
    }


def _require_root_owned_file(path: Path, label: str, *, policy: QaPolicy
                             ) -> Path:
    """A Root build proof must be a plain file under this task's audit tree."""
    raw = Path(path)
    require(not os.path.islink(raw), '%s is a link; refusing: %s' % (label, raw))
    resolved = raw.resolve()
    audit_root = (Path(policy.workspace).resolve() / 'audit').resolve()
    require(_inside(resolved, audit_root),
            '%s must stay under %s, got %s' % (label, audit_root, resolved))
    require(resolved.is_file(), '%s is missing: %s' % (label, resolved))
    return resolved


def verify_qa_input_reference(value: Mapping[str, Any], *, reference: Path,
                              pyd_sha: str, pyd_size: int,
                              policy: QaPolicy = DEFAULT_POLICY) -> dict[str, Any]:
    """Strictly verify the Root native reference for the private-input pyd.

    The pyd is a Root-only macro-on build of the frozen V2 source plus the
    guarded QQT_PRIVATE_INPUT_QA insertions.  Without Root's own independent
    macro-off/macro-on build receipt, the exact frozen source pin, the pyd
    code hash/size, compatibility 10 and the bridge/frame/draw symbols, the
    reference is refused.  This layer never signs or upgrades Root authority.
    """
    require(isinstance(value, Mapping), 'QA input reference must be an object')
    require(value.get('schema') == QA_INPUT_REFERENCE_SCHEMA,
            'QA input reference schema must be %s' % QA_INPUT_REFERENCE_SCHEMA)
    require(value.get('kind') == REFERENCE_KIND_QA_INPUT,
            'QA input reference kind must be %s' % REFERENCE_KIND_QA_INPUT)
    require(value.get('authority') == 'Root',
            'QA input reference authority must be Root')
    require(value.get('qa_only') is True,
            'QA input reference must state qa_only=true')
    require(value.get('product_install') is False,
            'QA input reference must state product_install=false')
    require(value.get('not_root_admission') is not True,
            'a reference that declares itself not Root authority is refused')
    pyd = value.get('pyd')
    require(isinstance(pyd, Mapping), 'QA input reference pyd block is required')
    require(pyd.get('sha256') == pyd_sha,
            'QA input reference pyd SHA is not the admitted pyd')
    require(int(pyd.get('size') or 0) == pyd_size,
            'QA input reference pyd size differs from the admitted pyd')
    require(pyd.get('machine') == 'i386',
            'QA input reference pyd must be i386')
    require(pyd.get('qa_macro') == 'QQT_PRIVATE_INPUT_QA=1',
            'QA input reference pyd must record the QQT_PRIVATE_INPUT_QA=1 build')
    require(str(value.get('client_compatibility')) == str(CLIENT_COMPATIBILITY),
            'QA input reference must pin client compatibility 10')
    require(str(value.get('formal_version')) == FORMAL_VERSION,
            'QA input reference must pin formal 1.31')

    build = value.get('build_proof')
    require(isinstance(build, Mapping),
            'QA input reference build_proof is required')
    require(build.get('independent_of_ds') is True,
            'QA input reference must state an independent Root build')
    require(build.get('macro_off_identical_after_verified_stamps') is True,
            'QA input reference must prove macro-off equals the frozen V2 pyd')
    source = build.get('source')
    require(isinstance(source, Mapping), 'build_proof.source is required')
    require(source.get('frozen_features_sha256') == QA_INPUT_FROZEN_FEATURES_SHA,
            'build_proof.source.frozen_features_sha256 is not the frozen V2 '
            'features.cpp baseline')
    _hash_field(source.get('patched_features_sha256'),
                'build_proof.source.patched_features_sha256')
    generator = source.get('generator_receipt')
    require(isinstance(generator, Mapping),
            'build_proof.source.generator_receipt is required')
    generator_path = _require_root_owned_file(
        Path(str(generator.get('path') or '')), 'patch generator receipt',
        policy=policy)
    require(generator.get('sha256') == sha256_file(generator_path),
            'patch generator receipt SHA does not match the reference pin')
    generated = read_json(generator_path)
    require(isinstance(generated, dict),
            'patch generator receipt must be a JSON object')
    require(generated.get('schema') == QA_INPUT_GENERATOR_SCHEMA,
            'patch generator receipt schema must be %s'
            % QA_INPUT_GENERATOR_SCHEMA)
    baseline = generated.get('baseline') or {}
    require(baseline.get('sha256') == QA_INPUT_FROZEN_FEATURES_SHA,
            'patch generator baseline is not the exact frozen V2 features.cpp')
    patched = generated.get('patched') or {}
    require(patched.get('sha256') == source.get('patched_features_sha256'),
            'patch generator patched SHA differs from the reference source pin')
    require((generated.get('header') or {}).get('sha256')
            == QA_INPUT_HEADER_SHA,
            'patch generator header SHA is not the reviewed QA header')
    require(len(generated.get('insertions') or [])
            == QA_INPUT_GUARDED_INSERTIONS,
            'patch generator must record exactly 7 guarded insertions')
    require(generated.get('macro_off_stripped_equals_baseline') is True,
            'patch generator did not prove macro-off strips to the baseline')
    require(generated.get('all_insertions_guarded') is True,
            'patch generator did not prove every insertion is guarded')
    require(int(source.get('guarded_insertions') or 0)
            == QA_INPUT_GUARDED_INSERTIONS,
            'build_proof.source.guarded_insertions must be exactly %d'
            % QA_INPUT_GUARDED_INSERTIONS)
    receipt = build.get('receipt')
    require(isinstance(receipt, Mapping), 'build_proof.receipt is required')
    receipt_path = _require_root_owned_file(
        Path(str(receipt.get('path') or '')), 'Root build receipt',
        policy=policy)
    require(receipt.get('sha256') == sha256_file(receipt_path),
            'Root build receipt SHA does not match the reference pin')
    receipt_value = read_json(receipt_path)
    require(isinstance(receipt_value, dict),
            'Root build receipt must be a JSON object')
    require(receipt_value.get('passed') is True,
            'Root build receipt is not passed')
    module = receipt_value.get('macro_on_module') or {}
    require(module.get('sha256') == pyd_sha
            and int(module.get('size') or 0) == pyd_size,
            'Root build receipt does not pin this exact macro-on pyd')
    require((receipt_value.get('macro_off_comparison') or {}).get(
        'identical_after_only_two_verified_stamp_fields') is True,
        'Root build receipt lacks the macro-off frozen-V2 comparison')
    steps = receipt_value.get('steps') or []
    names = [step.get('name') for step in steps if isinstance(step, dict)]
    require('full-macro-off' in names and 'full-macro-on' in names,
            'Root build receipt must contain both full builds')
    on_argv = ' '.join(steps[names.index('full-macro-on')].get('argv') or [])
    require('-DQQT_PRIVATE_INPUT_QA=1' in on_argv,
            'Root macro-on build argv does not define QQT_PRIVATE_INPUT_QA=1')

    api = value.get('qa_input')
    require(isinstance(api, Mapping), 'QA input reference qa_input block is required')
    require(api.get('virtual_only') is True,
            'qa_input.virtual_only must be true')
    for flag in ('post_message', 'send_input', 'hardware_keyboard',
                 'foreground_or_desktop_switch', 'position_hp_time_ai_write'):
        require(api.get(flag) is False,
                'qa_input.%s must be false for a virtual-only source' % flag)
    require(api.get('device_buffer') == 'practiceInputFillBuffer',
            'qa_input.device_buffer must name the frozen practiceInputFillBuffer')
    require(api.get('direction_bits') == {'left': 1, 'right': 2, 'up': 4,
                                          'down': 8},
            'qa_input.direction_bits must be left=1 right=2 up=4 down=8')
    require(api.get('ttl_ms_range') == [1, 2000],
            'qa_input.ttl_ms_range must be [1, 2000]')
    require(int(api.get('arm_returns') or 0) == 6,
            'qa_input.arm_returns must be 6')
    require(int(api.get('status_returns') or 0) == 23,
            'qa_input.status_returns must be 23')
    require(api.get('status_samples') is True,
            'qa_input.status_samples must be true')

    movement = value.get('movement')
    require(isinstance(movement, Mapping),
            'QA input reference movement block is required')
    require(movement.get('position_readback') == 'local_actor+0x338/+0x33C',
            'movement.position_readback must be local_actor+0x338/+0x33C')
    require(float(movement.get('min_displacement_px') or 0) >= 1.0,
            'movement.min_displacement_px must be at least 1.0')
    require(movement.get('device_samples_required') is True,
            'movement.device_samples_required must be true')
    require(movement.get('requires_stop_observation') is True,
            'movement.requires_stop_observation must be true')
    require(movement.get('ttl_bounded_holds') is True,
            'movement.ttl_bounded_holds must be true')
    return {'schema': QA_INPUT_REFERENCE_SCHEMA,
            'reference': str(reference),
            'reference_sha256': sha256_file(reference),
            'root_build_receipt': str(receipt_path),
            'root_build_receipt_sha256': sha256_file(receipt_path),
            'frozen_features_sha256': QA_INPUT_FROZEN_FEATURES_SHA}


def native_layout_overrides(admission: Mapping[str, Any], *,
                            policy: QaPolicy = DEFAULT_POLICY
                            ) -> dict[str, Any]:
    """Return the native pyd layout fields the QA case must use.

    The AF pair reuses the harness defaults.  A V2 admission (or the private
    input QA pyd, which is the same frozen V2 HUD/bridge module built with the
    guarded input adapter) must name the bridge/frame/draw fields from its own
    reviewed manifest, so the dynamic RVAs are resolved from the actual pyd and
    never guessed here.
    """
    kind = admission['native_reference_kind']
    if kind == REFERENCE_KIND_AF:
        return {}
    reference = Path(admission['native_reference_path'])
    require(_inside(reference, Path(policy.candidate_root).resolve()),
            'native reference manifest escaped the candidate tree')
    value = read_json(reference)
    require(isinstance(value, dict),
            'native reference manifest must be a JSON object')
    symbols = value.get('bridge_symbols')
    require(isinstance(symbols, dict)
            and set(symbols) == {'receive', 'tick', 'advance', 'align'},
            'native reference must name receive/tick/advance/align bridge symbols')
    for role in ('receive', 'tick', 'advance', 'align'):
        require(isinstance(symbols[role], str) and symbols[role],
                'native reference bridge symbol %s must be a string' % role)
    frame_symbol = value.get('frame_symbol')
    draw_symbol = value.get('draw_symbol')
    require(isinstance(frame_symbol, str) and frame_symbol,
            'native reference frame_symbol is required')
    require(isinstance(draw_symbol, str) and draw_symbol,
            'native reference draw_symbol is required')
    frame_bytes = int(value.get('frame_state_bytes') or 0)
    require(64 <= frame_bytes <= 4096,
            'native reference frame_state_bytes must stay in 64..4096')
    diagnostics = value.get('diagnostics') or {'layout': 'autonomy-v1'}
    require(isinstance(diagnostics, dict),
            'V2 reference diagnostics must be an object')
    return {'bridge_symbols': dict(symbols), 'frame_symbol': frame_symbol,
            'frame_state_bytes': frame_bytes, 'draw_symbol': draw_symbol,
            'diagnostics': dict(diagnostics)}


def qa_policy(lab_root: Path, *, client_sha: str, login_sha: str,
              ui_helper_sha: str, original_scaler_sha: str,
              original_scaler_size: int = ORIGINAL_SCALER_SIZE,
              known_pyds: Mapping[str, str] | None = None,
              candidate_root: Path | None = None) -> QaPolicy:
    """Derive the QA policy from an existing lab root.

    By default the candidate tree is always the sibling `candidate/` of the
    owned lab, so a QA admission can never point the harness at an unrelated
    directory.  The optional candidate_root is a test seam only; it is derived
    from the lab policy, never from a CLI argument.
    """
    lab = Path(lab_root).resolve()
    return QaPolicy(
        workspace=lab.parent, lab_root=lab,
        candidate_root=(Path(candidate_root).resolve() if candidate_root
                        else lab.parent / 'candidate'),
        original_scaler_sha=original_scaler_sha,
        original_scaler_size=original_scaler_size,
        known_pyds=dict(known_pyds) if known_pyds is not None
        else dict(KNOWN_QA_PYDS),
        client_sha=client_sha, login_sha=login_sha,
        ui_helper_sha=ui_helper_sha)


# --- lab readiness ----------------------------------------------------------
def _owned_role_root(role_root: Path, policy: QaPolicy, role: str) -> Path:
    lab_root = Path(policy.lab_root).resolve()
    expected = (lab_root / role).resolve()
    resolved = Path(role_root).resolve()
    require(resolved == expected,
            '%s role root %s is not the fixed owned lab %s'
            % (role, resolved, expected))
    require(resolved.is_dir(), '%s role root is missing: %s' % (role, resolved))
    return resolved


def graphics_paths(role_root: Path, policy: QaPolicy, role: str) -> tuple[Path, Path]:
    role_root = _owned_role_root(role_root, policy, role)
    client_root = role_root / 'runtime/client-patched'
    require(client_root.is_dir(), '%s client root is missing' % role)
    return client_root / SCALER_FILE, client_root / TRANSLATOR_FILE


def check_original_graphics(*, policy: QaPolicy = DEFAULT_POLICY,
                            lab_root: Path | None = None) -> dict[str, Any]:
    """Read-only: both roles must hold the known original scaler, no translator."""
    lab = Path(lab_root if lab_root is not None else policy.lab_root).resolve()
    require(lab == Path(policy.lab_root).resolve(),
            'unknown lab root %s; only %s is owned' % (lab, policy.lab_root))
    require(lab.is_dir(), 'owned lab root is missing: %s' % lab)
    roles: dict[str, Any] = {}
    for role in ('host', 'guest'):
        scaler, translator = graphics_paths(lab / role, policy, role)
        require(scaler.is_file(), '%s scaler is missing: %s' % (role, scaler))
        require(not os.path.islink(scaler),
                '%s scaler is a link; refusing an aliased lab file' % role)
        require(_inside(scaler, lab / role),
                '%s scaler escapes the owned role root' % role)
        size = scaler.stat().st_size
        digest = sha256_file(scaler)
        require(size == policy.original_scaler_size
                and digest == policy.original_scaler_sha,
                '%s scaler is not the known original (%s/%d); restore the owned '
                'lab before a QA renderer case'
                % (role, digest, size))
        require(not os.path.lexists(translator),
                '%s translator already exists; only a lab without it may open '
                'a QA renderer case' % role)
        roles[role] = {'scaler_path': str(scaler), 'scaler_sha256': digest,
                       'scaler_size': size,
                       'translator_path': str(translator),
                       'translator_absent': True}
    return {'schema': 'qqt-qa-renderer-lab-readiness-v1',
            'lab_root': str(lab), 'roles': roles}


def verify_source_pins(admission: Mapping[str, Any], module_dir: Path, *,
                       policy: QaPolicy = DEFAULT_POLICY) -> dict[str, Any]:
    """Verify every source file pin before the first lab write."""
    module_dir = Path(module_dir).resolve()
    source_dir = Path(admission['source_dir']).resolve()
    require(module_dir == source_dir,
            '--module-dir %s is not the admitted QA source dir %s'
            % (module_dir, source_dir))
    require(_inside(module_dir, Path(policy.candidate_root).resolve()),
            'QA sources must stay under %s' % policy.candidate_root)
    sources = {}
    for label, name, size, digest in (
            ('pyd', PYD_FILE, int(admission['pyd_size']),
             admission['pyd_sha256']),
            ('core', CORE_FILE, int(admission['core_size']),
             admission['core_sha256']),
            ('scaler', SCALER_FILE, int(admission['scaler_size']),
             admission['scaler_sha256']),
            ('translator', TRANSLATOR_FILE, int(admission['translator_size']),
             admission['translator_sha256'])):
        path = module_dir / name
        record = _check_file(path, 'QA source %s' % label, size=size,
                             digest=digest)
        record['label'] = label
        sources[label] = record
    return sources


# --- install / restore ------------------------------------------------------
def _atomic_write(target: Path, data: bytes, digest: str) -> None:
    temp = target.with_name(target.name + '.qa-renderer-tmp')
    if temp.exists():
        require(temp.is_file() and not os.path.islink(temp),
                'unexpected non-file staging temp: %s' % temp)
        temp.unlink()
    try:
        with open(temp, 'wb') as stream:
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        require(sha256_file(temp) == digest,
                'staged bytes for %s do not reproduce the pin' % target.name)
        os.replace(temp, target)
    finally:
        if temp.exists() and temp.is_file() and not os.path.islink(temp):
            temp.unlink()


def install_graphics(role_root: Path, sources: Mapping[str, Any],
                     out_dir: Path, *, role: str,
                     policy: QaPolicy = DEFAULT_POLICY,
                     replace_fn=None, on_record=None) -> dict[str, Any]:
    """Back up, stage and atomically install the two QA graphics modules."""
    replace = replace_fn or os.replace
    role_root = _owned_role_root(role_root, policy, role)
    scaler, translator = graphics_paths(role_root, policy, role)
    # The same case-directory rule the restore path enforces is checked here,
    # before any backup copy or replace, so a wrong layout fails at install
    # time instead of surfacing only when the case tries to restore.
    out_dir = _validate_case_out(Path(out_dir), policy=policy)
    require(not _inside(out_dir, role_root),
            'staging must stay outside the lab role')
    require(not os.path.lexists(translator),
            '%s translator must be absent before install' % role)
    original = _check_file(scaler, '%s scaler' % role,
                           size=policy.original_scaler_size,
                           digest=policy.original_scaler_sha)
    staging = out_dir / 'qa-staging'
    require(not staging.exists(), 'QA staging directory already exists: %s' % staging)
    try:
        if os.stat(str(out_dir)).st_dev != os.stat(str(scaler.parent)).st_dev:
            require(False,
                    'case output and lab are on different volumes; atomic '
                    'replace cannot be guaranteed and staging inside the lab '
                    'is not allowed')
    except OSError as error:
        require(False, 'cannot compare volumes for atomic staging: %s' % error)

    backup_dir = out_dir / 'originals-qa'
    backup_dir.mkdir(parents=True, exist_ok=True)
    backup = backup_dir / SCALER_FILE
    shutil.copy2(scaler, backup)
    require(sha256_file(backup) == original['sha256'],
            'scaler backup did not reproduce the original digest')
    record = {
        'schema': 'qqt-qa-renderer-install-v1',
        'role': role,
        'role_root': str(role_root),
        'created_utc': _utc(),
        'status': 'prepared',
        'staging_dir': str(staging),
        'backup_dir': str(backup_dir),
        'files': [
            {'name': SCALER_FILE, 'path': str(scaler),
             'original_exists': True,
             'original_sha256': original['sha256'],
             'original_size': original['size'],
             'backup': str(backup),
             'installed_sha256': sources['scaler']['sha256'],
             'installed_size': sources['scaler']['size']},
            {'name': TRANSLATOR_FILE, 'path': str(translator),
             'original_exists': False,
             'backup': None,
             'installed_sha256': sources['translator']['sha256'],
             'installed_size': sources['translator']['size']},
        ],
    }
    staged: dict[str, Path] = {}
    installed: list[dict[str, Any]] = []
    # Publish the record before the first replace so that a caller which has
    # already registered the role context can still restore from it.
    write_json(out_dir / 'qa-install.json', record)
    if on_record is not None:
        on_record(record)
    try:
        staging.mkdir(parents=True, exist_ok=False)
        for label in ('scaler', 'translator'):
            item = sources[label]
            target = staging / item['file']
            shutil.copy2(item['path'], target)
            require(sha256_file(target) == item['sha256'],
                    'staged %s did not reproduce its pin' % label)
            require(target.stat().st_size == int(item['size']),
                    'staged %s size differs from its pin' % label)
            staged[label] = target
        for label, target in (('scaler', scaler),
                              ('translator', translator)):
            if label == 'translator':
                require(not os.path.lexists(target),
                        '%s translator appeared during staging' % role)
            item = sources[label]
            replace(str(staged[label]), str(target))
            require(sha256_file(target) == item['sha256'],
                    '%s %s install did not reproduce its pin'
                    % (role, label))
            installed.append({'name': item['file'], 'sha256': item['sha256'],
                              'size': int(item['size'])})
    except BaseException as error:
        # Immediate rollback of whatever this call replaced/created.
        rollback = rollback_graphics_record(role_root, record, policy=policy)
        record['rollback'] = rollback
        record['rollback_utc'] = _utc()
        record['status'] = 'rolled_back' if rollback.get('ok') else 'rollback_failed'
        write_json(out_dir / 'qa-install.json', record)
        raise QaRefusal('QA graphics install failed and was rolled back: %s'
                        % error) from error
    finally:
        _clear_staging(staging)
    record['installed'] = installed
    record['installed_utc'] = _utc()
    record['status'] = 'installed'
    write_json(out_dir / 'qa-install.json', record)
    return record


def _clear_staging(staging: Path) -> dict[str, Any]:
    """Remove only the exact staged files and the directory this call made."""
    result = {'dir': str(staging), 'removed': [], 'error': None}
    if not staging.exists():
        result['status'] = 'absent'
        return result
    try:
        require(staging.is_dir() and not os.path.islink(staging),
                'staging path is not a plain directory: %s' % staging)
        for name in QA_FILES:
            path = staging / name
            if not os.path.lexists(path):
                continue
            require(path.is_file() and not os.path.islink(path),
                    'refusing to remove a non-file staged entry: %s' % path)
            path.unlink()
            result['removed'].append(path.name)
        require(not any(staging.iterdir()),
                'staging directory holds entries this case did not create: %s'
                % staging)
        staging.rmdir()
        result['status'] = 'removed'
    except Exception as error:
        result['status'] = 'left_in_place'
        result['error'] = str(error)
    return result


def rollback_graphics_record(role_root: Path, record: Mapping[str, Any], *,
                             policy: QaPolicy = DEFAULT_POLICY) -> dict[str, Any]:
    role_root = _owned_role_root(role_root, policy, str(record.get('role')))
    return _restore_records(role_root, record, policy=policy,
                            remove_only_installed=True)


def restore_graphics(role_root: Path, record: Mapping[str, Any], *,
                     policy: QaPolicy = DEFAULT_POLICY) -> dict[str, Any]:
    role_root = _owned_role_root(role_root, policy, str(record.get('role')))
    return _restore_records(role_root, record, policy=policy,
                            remove_only_installed=True)


def _audit_root(policy: QaPolicy) -> Path:
    audit_root = (Path(policy.workspace).resolve() / 'audit').resolve()
    require(audit_root.is_dir(),
            'task audit root is missing: %s' % audit_root)
    return audit_root


def _validate_case_out(case_out: Path, *, policy: QaPolicy,
                       label: str = 'case output') -> Path:
    """One case directory must be strictly inside this task's audit tree.

    The real driver puts a role's per-case directory at
    `audit/<case>/clients/<host|guest>`, so any depth below audit is allowed.
    What is refused: the audit root itself (or anything outside it), a link,
    and any path inside the owned lab or the candidate tree.
    """
    audit_root = _audit_root(policy)
    raw = Path(case_out)
    require(str(raw), '%s directory is required' % label)
    require(not os.path.islink(raw),
            '%s directory is a link; refusing: %s' % (label, raw))
    resolved = raw.resolve()
    require(resolved.is_dir(), '%s directory is missing: %s' % (label, resolved))
    require(resolved != audit_root,
            '%s directory must not be the audit root itself: %s'
            % (label, resolved))
    require(_inside(resolved, audit_root),
            '%s directory must stay under %s, got %s'
            % (label, audit_root, resolved))
    lab_root = Path(policy.lab_root).resolve()
    candidate_root = Path(policy.candidate_root).resolve()
    require(not _inside(resolved, lab_root),
            '%s directory must stay outside the owned lab: %s'
            % (label, resolved))
    require(not _inside(resolved, candidate_root),
            '%s directory must stay outside the candidate tree: %s'
            % (label, resolved))
    return resolved


def _case_dir(record: Mapping[str, Any], policy: QaPolicy) -> Path:
    """Resolve and validate the one case output directory a record may use.

    A record's backup and staging directories are not trusted: both must be the
    two fixed children of a case directory that sits strictly inside
    policy.workspace/audit (any depth, e.g. audit/<case>/clients/host),
    outside the lab and the candidate tree, and is not a link.  This runs
    before any target is written or removed.
    """
    raw_backup = str(record.get('backup_dir') or '')
    require(raw_backup, 'record must name the case backup directory')
    backup_root = Path(raw_backup)
    require(not os.path.islink(backup_root),
            'case backup directory is a link; refusing: %s' % backup_root)
    backup_dir = backup_root.resolve()
    require(backup_dir.name == 'originals-qa',
            'case backup directory must be named originals-qa, got %r'
            % backup_dir.name)
    case_out = _validate_case_out(backup_dir.parent, policy=policy)
    require(backup_dir == case_out / 'originals-qa',
            'case backup directory is not the fixed %s child'
            % (case_out / 'originals-qa'))

    raw_staging = str(record.get('staging_dir') or '')
    require(raw_staging, 'record must name the case staging directory')
    staging_root = Path(raw_staging)
    require(not os.path.islink(staging_root),
            'case staging directory is a link; refusing: %s' % staging_root)
    staging_dir = staging_root.resolve()
    require(staging_dir == case_out / 'qa-staging',
            'case staging directory must be exactly %s, got %s'
            % (case_out / 'qa-staging', staging_dir))
    return case_out


def _restore_records(role_root: Path, record: Mapping[str, Any], *,
                     policy: QaPolicy,
                     remove_only_installed: bool) -> dict[str, Any]:
    """Restore the two fixed QA graphics targets from this case's record.

    The record is never trusted to name paths.  The whole record is validated
    first -- case directories, both targets, both backup relations and the
    original metadata -- and only then is any target written or removed, so an
    invalid second row can never leave the first row already restored.  The
    only accepted targets are the two paths from graphics_paths() for this
    role, and the record must hold exactly one entry per QA_FILES member.
    """
    require(record.get('schema') == 'qqt-qa-renderer-install-v1',
            'unknown QA install record schema')
    role = str(record.get('role'))
    require(role in ('host', 'guest'),
            'record role must be host or guest, got %r' % (role,))
    scaler, translator = graphics_paths(role_root, policy, role)
    fixed = {SCALER_FILE: scaler, TRANSLATOR_FILE: translator}

    # --- phase 1: validate everything, mutate nothing ----------------------
    case_out = _case_dir(record, policy)
    backup_dir = (case_out / 'originals-qa').resolve()
    staging_dir = case_out / 'qa-staging'
    files = record.get('files')
    require(isinstance(files, list), 'record files must be a list')
    names = [item.get('name') for item in files if isinstance(item, dict)]
    require(len(files) == 2 and len(names) == 2,
            'record must contain exactly two files, got %d' % len(files))
    require(sorted(names) == sorted(QA_FILES) and len(set(names)) == 2,
            'record files must be exactly one scaler and one translator, '
            'got %r' % (names,))
    plan: list[dict[str, Any]] = []
    for item in files:
        name = item['name']
        raw = Path(str(item.get('path') or ''))
        require(str(item.get('path') or ''),
                'record entry for %s must name a path' % name)
        target = Path(fixed[name])
        if os.path.lexists(raw):
            require(raw.is_file() and not os.path.islink(raw),
                    'record target is a link or not a plain file: %s' % raw)
        fixed_resolved = target.resolve()
        require(raw.resolve() == fixed_resolved,
                'record target %s is not the fixed %s target %s'
                % (raw.resolve(), name, fixed_resolved))
        require(fixed_resolved.name == name,
                'record target name changed: %s' % fixed_resolved)
        if os.path.lexists(fixed_resolved):
            require(fixed_resolved.is_file()
                    and not os.path.islink(fixed_resolved),
                    'restore target is a link or not a plain file: %s'
                    % fixed_resolved)
        entry = {'name': name, 'path': str(fixed_resolved),
                 'original_exists': bool(item.get('original_exists'))}
        if name == SCALER_FILE:
            require(item.get('original_exists') is True,
                    'scaler record must state original_exists=true')
            require(item.get('original_sha256') == policy.original_scaler_sha,
                    'scaler record original SHA is not the known lab original '
                    '%s' % policy.original_scaler_sha[:12])
            require(int(item.get('original_size') or 0)
                    == int(policy.original_scaler_size),
                    'scaler record original size %r is not the known %d'
                    % (item.get('original_size'), policy.original_scaler_size))
            raw_backup = str(item.get('backup') or '')
            require(raw_backup, 'scaler record must name its backup file')
            backup_raw = Path(raw_backup)
            require(not os.path.islink(backup_raw),
                    'scaler backup is a link; refusing: %s' % backup_raw)
            backup = backup_raw.resolve()
            require(backup == backup_dir / SCALER_FILE,
                    'scaler backup must be exactly %s, got %s'
                    % (backup_dir / SCALER_FILE, backup))
            require(backup.is_file(), 'backup is missing: %s' % backup)
            require(sha256_file(backup) == policy.original_scaler_sha,
                    'scaler backup does not reproduce the known lab original')
            plan.append(dict(entry, kind='scaler', backup=backup,
                             target=fixed_resolved))
        else:
            require(item.get('original_exists') is False,
                    'translator record must state original_exists=false; a '
                    'pre-existing translator never opens a QA case')
            require(item.get('backup') in (None, ''),
                    'translator record must not name a backup file')
            plan.append(dict(entry, kind='translator', installed_sha256=
                             item.get('installed_sha256'),
                             target=fixed_resolved))

    # --- phase 2: apply, now that every boundary and pin is proven ---------
    results = []
    for step in plan:
        entry = {'name': step['name'], 'path': step['path'],
                 'original_exists': step['original_exists']}
        if step['kind'] == 'scaler':
            target = step['target']
            current = sha256_file(target) if target.is_file() else None
            if current == policy.original_scaler_sha:
                entry['action'] = 'unchanged'
            else:
                _atomic_write(target, step['backup'].read_bytes(),
                              policy.original_scaler_sha)
                entry['action'] = 'restored'
            entry['restored_sha256'] = sha256_file(target)
            entry['verified'] = (entry['restored_sha256']
                                 == policy.original_scaler_sha)
            require(entry['verified'], 'restore digest mismatch: %s' % target)
        else:
            target = step['target']
            if os.path.lexists(target):
                require(target.is_file() and not os.path.islink(target),
                        'created file is not a plain file; refusing to remove: %s'
                        % target)
                if remove_only_installed:
                    current = sha256_file(target)
                    require(current == step['installed_sha256'],
                            'refusing to remove a file this case did not '
                            'create: %s (%s)' % (target, current))
                target.unlink()
                entry['action'] = 'removed_created'
            else:
                entry['action'] = 'unchanged_absent'
            entry['verified'] = not os.path.lexists(target)
            require(entry['verified'],
                    'created file was not removed: %s' % target)
        results.append(entry)
    staging_cleanup = _clear_staging(staging_dir)
    return {'schema': 'qqt-qa-renderer-restore-v1',
            'role': role, 'created_utc': _utc(),
            'files': results, 'staging': staging_cleanup,
            'ok': all(entry['verified'] for entry in results)}


def _utc() -> str:
    import time
    return time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())


# --- synthetic sample (never executable) ------------------------------------
def sample_admission(policy: QaPolicy = DEFAULT_POLICY) -> dict[str, Any]:
    """Return an explicitly synthetic schema sample.  It cannot be loaded."""
    source = Path(policy.candidate_root) / 'qa-renderer-pair-SYNTHETIC-EXAMPLE'
    return {
        'synthetic_sample': True,
        'warning': ('SYNTHETIC SCHEMA SAMPLE ONLY. This file is not a Root '
                    'admission, must not be renamed to ROOT-QA-ADMISSION.json '
                    'and would be refused by qa_renderer.load_admission.'),
        'schema': QA_ADMISSION_SCHEMA,
        'created_utc': 'YYYY-MM-DDTHH:MM:SSZ',
        'purpose': QA_PURPOSE,
        'formal_version': FORMAL_VERSION,
        'client_compatibility': CLIENT_COMPATIBILITY,
        'client_sha256': CLIENT_SHA,
        'login_helper_sha256': LOGIN_SHA,
        'ui_helper_sha256': UI_HELPER_SHA,
        'source_dir': str(source),
        'source_scope': 'task-candidate-qa-pair-only',
        'graphics_scope': 'qa-only',
        'approval': {
            'authority': 'Root',
            'scope': 'private-desktop-qa-only',
            'product_install': False,
            'ds_pair_review_is_not_authority': True,
        },
        'pyd': {'file': PYD_FILE, 'sha256': '<known AF or V2 pyd sha256>',
                'size': 0},
        'core': {'file': CORE_FILE, 'sha256': '<QA core sha256>', 'size': 0},
        'scaler': {'file': SCALER_FILE, 'sha256': '<QA scaler sha256>',
                   'size': 0},
        'translator': {'file': TRANSLATOR_FILE,
                       'sha256': '<QA translator sha256>', 'size': 0},
        'pair_review': {'path': str(source / 'PAIR-REVIEW.json'),
                        'sha256': '<sha256 of that receipt>'},
        'native_reference': {
            'kind': REFERENCE_KIND_V2,
            'manifest_path': str(Path(policy.candidate_root)
                                 / 'nopath-pair-v2' / 'ROOT-ADMISSION.json'),
            'manifest_sha256': '<sha256 of that native reference>',
            'pyd_sha256': '<same as pyd.sha256>',
            'core_sha256': '<native reference core sha256>',
        },
        'diagnostics_layout': 'autonomy-v1',
        'build_sources': {
            'group': EXACT_HDSTAGED_GROUP,
            'scaler_cpp_sha256': EXACT_HDSTAGED_INPUTS['scaler_cpp_sha256'],
            'window_cpp_sha256': EXACT_HDSTAGED_INPUTS['window_cpp_sha256'],
            'hd_image_adapter_h_sha256':
                EXACT_HDSTAGED_INPUTS['hd_image_adapter_h_sha256'],
            'installed_scaler_normalized_sha256':
                EXACT_HDSTAGED_INPUTS['installed_scaler_normalized_sha256'],
            'normalization': NORMALIZATION_NOTE,
            'evidence': ('audit/root-scaler-recipe-r1/ROOT-REVIEW.json'),
        },
        'superseded_components': sorted(DEPRECATED_QA_COMPONENTS),
        'limitations': list(REQUIRED_LIMITATIONS),
        'claims': [
            'QA renderer pairing is a private-desktop exploration only.',
            'Frame timing and screenshots under the translator are not formal '
            'D3D8 performance.',
            'The QA binaries are privately modified, not the formal installed '
            'binaries; no byte equivalence with a release is claimed.',
            'Synthetic outer read-back does not validate real game pixels.',
            'No native game run is verified by this manifest.',
        ],
        'notes': ('Root-authored example only; the real admission belongs in '
                  'the QA pair directory as ROOT-QA-ADMISSION.json.'),
    }


def write_sample(path: Path, *, policy: QaPolicy = DEFAULT_POLICY) -> Path:
    path = Path(path)
    require(not path.exists(), 'use a fresh sample path: %s' % path)
    write_json(path, sample_admission(policy))
    return path


def static_self_check() -> dict[str, Any]:
    """Static boundaries: no shell, no recursive delete, no global kill."""
    source = Path(__file__).read_text(encoding='utf-8')
    # Built from parts so the guard list itself is not a false positive.
    forbidden = (('task' + 'kill'), ('shutil.' + 'rmtree'),
                 ('os.' + 'removedirs'), ('/IM' + ' '), ('shell' + '=True'),
                 ('subprocess' + '.'), ('SetForeground' + 'Window'),
                 ('Send' + 'Input'), ('keybd' + '_event'))
    hits = [token for token in forbidden if token in source]
    required = ('os.replace', 'fsync', 'original_scaler_sha',
                'ROOT-QA-ADMISSION.json', 'qqt-private-d3d8to9.dll')
    missing = [token for token in required if token not in source]
    require(not hits, 'qa_renderer.py has forbidden tokens: %s' % hits)
    require(not missing, 'qa_renderer.py misses required tokens: %s' % missing)
    return {'forbidden_hits': hits, 'missing_required': missing,
            'writes_only': list(QA_FILES)}
