"""Offline (mock/fixture) tests for the QA private virtual direction input.

Nothing here starts Client/server/helper/GUI, posts a message, opens a process
or calls the native pyd.  The pyd/receipt files are synthetic fixtures whose
only job is to exercise the strict admission and session decisions.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import tempfile

import private_virtual_input as qvi
import qa_renderer

EVIDENCE: list[str] = []


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha_file(path: Path) -> str:
    return sha(Path(path).read_bytes())


def write_json(path: Path, value) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n',
                    encoding='utf-8')


def check(condition, message):
    if not condition:
        raise AssertionError(message)
    EVIDENCE.append(message)


def refuse(call, label):
    raised = False
    message = ''
    try:
        call()
    except (qa_renderer.QaRefusal, qvi.VirtualInputRefusal,
            RuntimeError) as error:
        raised = True
        message = str(error)
    check(raised, label)
    return message


# --- synthetic QA-input pair/admission --------------------------------------
def new_qa_input_case(out: Path, name: str = 'qa-input') -> dict:
    root = Path(tempfile.mkdtemp(prefix='qqt-qa-input-%s-' % name, dir=out))
    audit = root / 'audit'
    audit.mkdir(parents=True)
    pyd_blob = b'qa-input-pyd' * 256
    pair = root / 'candidate' / 'qa-renderer-input-pair-synthetic'
    pair.mkdir(parents=True)
    blobs = {
        qa_renderer.PYD_FILE: pyd_blob,
        qa_renderer.CORE_FILE: b'qa-core' * 512,
        qa_renderer.SCALER_FILE: b'qa-scaler' * 512,
        qa_renderer.TRANSLATOR_FILE: b'qa-translator' * 512,
    }
    for name, blob in blobs.items():
        (pair / name).write_bytes(blob)
    pyd_sha = sha_file(pair / qa_renderer.PYD_FILE)
    policy = qa_renderer.QaPolicy(
        workspace=root, lab_root=root / 'lab',
        candidate_root=root / 'candidate',
        original_scaler_sha='a' * 64, original_scaler_size=11,
        known_pyds={pyd_sha: qa_renderer.REFERENCE_KIND_QA_INPUT},
        client_sha='client-sha', login_sha='login-sha',
        ui_helper_sha='ui-sha')
    catalog = pair / 'catalog.json'
    write_json(catalog, [{'path': name, 'sha256': sha_file(pair / name)}
                         for name in blobs])
    review = pair / 'PAIR-REVIEW.json'
    write_json(review, {
        'schema': qa_renderer.QA_PAIR_REVIEW_SCHEMA,
        'qa_purpose': qa_renderer.QA_PURPOSE,
        'not_root_admission': False,
        'catalog_changed_rows': [qa_renderer.PYD_FILE, qa_renderer.SCALER_FILE],
        'catalog_added_rows': [qa_renderer.TRANSLATOR_FILE],
        'frozen_inputs_count': 511, 'frozen_inputs_verified': True,
        'artifacts': {
            'pyd_sha256': pyd_sha,
            'core_sha256': sha_file(pair / qa_renderer.CORE_FILE),
            'scaler_sha256': sha_file(pair / qa_renderer.SCALER_FILE),
            'translator_sha256': sha_file(pair / qa_renderer.TRANSLATOR_FILE),
            'catalog_sha256': sha_file(catalog)}})
    # Root's own independent macro build receipt, under this task audit tree.
    receipt = audit / 'root-input-synthetic' / 'ROOT-REVIEW.json'
    write_json(receipt, {
        'passed': True,
        'macro_on_module': {'sha256': pyd_sha, 'size': pair.joinpath(
            qa_renderer.PYD_FILE).stat().st_size, 'machine_name': 'i386'},
        'macro_off_comparison': {
            'identical_after_only_two_verified_stamp_fields': True},
        'steps': [{'name': 'full-macro-off', 'argv': ['features.cpp']},
                  {'name': 'full-macro-on',
                   'argv': ['features.cpp', '-DQQT_PRIVATE_INPUT_QA=1']}]})
    generator = audit / 'root-input-synthetic' / 'generated' / 'RECEIPT.json'
    write_json(generator, {
        'schema': qa_renderer.QA_INPUT_GENERATOR_SCHEMA,
        'baseline': {'sha256': qa_renderer.QA_INPUT_FROZEN_FEATURES_SHA},
        'patched': {'sha256': 'b' * 64},
        'header': {'sha256': qa_renderer.QA_INPUT_HEADER_SHA},
        'insertions': [{'start_line': i, 'end_line': i} for i in range(7)],
        'macro_off_stripped_equals_baseline': True,
        'all_insertions_guarded': True})
    reference = pair / 'NATIVE-REFERENCE.json'
    reference_value = {
        'schema': qa_renderer.QA_INPUT_REFERENCE_SCHEMA,
        'kind': qa_renderer.REFERENCE_KIND_QA_INPUT,
        'authority': 'Root', 'qa_only': True, 'product_install': False,
        'not_root_admission': False,
        'formal_version': '1.31', 'client_compatibility': 10,
        'pyd': {'sha256': pyd_sha,
                'size': pair.joinpath(qa_renderer.PYD_FILE).stat().st_size,
                'machine': 'i386', 'qa_macro': 'QQT_PRIVATE_INPUT_QA=1'},
        'build_proof': {
            'independent_of_ds': True,
            'macro_off_identical_after_verified_stamps': True,
            'source': {'frozen_features_sha256':
                       qa_renderer.QA_INPUT_FROZEN_FEATURES_SHA,
                       'patched_features_sha256': 'b' * 64,
                       'guarded_insertions': 7,
                       'generator_receipt': {
                           'path': str(generator),
                           'sha256': sha_file(generator)}},
            'receipt': {'path': str(receipt), 'sha256': sha_file(receipt)}},
        'qa_input': {
            'virtual_only': True, 'post_message': False, 'send_input': False,
            'hardware_keyboard': False, 'foreground_or_desktop_switch': False,
            'position_hp_time_ai_write': False,
            'device_buffer': 'practiceInputFillBuffer',
            'direction_bits': {'left': 1, 'right': 2, 'up': 4, 'down': 8},
            'ttl_ms_range': [1, 2000], 'arm_returns': 6, 'status_returns': 23,
            'status_samples': True},
        'movement': {
            'position_readback': 'local_actor+0x338/+0x33C',
            'min_displacement_px': 1.0, 'device_samples_required': True,
            'requires_stop_observation': True, 'ttl_bounded_holds': True},
        'bridge_symbols': {'receive': 'a', 'tick': 'b', 'advance': 'c',
                           'align': 'd'},
        'frame_symbol': 'e', 'frame_state_bytes': 96, 'draw_symbol': 'f',
        'diagnostics': {'layout': 'autonomy-v1'},
    }
    write_json(reference, reference_value)
    admission_value = qa_renderer.sample_admission(policy)
    admission_value.pop('synthetic_sample', None)
    admission_value.update({
        'source_dir': str(pair), 'client_sha256': policy.client_sha,
        'login_helper_sha256': policy.login_sha,
        'ui_helper_sha256': policy.ui_helper_sha,
        'pyd': {'file': qa_renderer.PYD_FILE, 'sha256': pyd_sha,
                'size': pair.joinpath(qa_renderer.PYD_FILE).stat().st_size},
        'core': {'file': qa_renderer.CORE_FILE,
                 'sha256': sha_file(pair / qa_renderer.CORE_FILE),
                 'size': pair.joinpath(qa_renderer.CORE_FILE).stat().st_size},
        'scaler': {'file': qa_renderer.SCALER_FILE,
                   'sha256': sha_file(pair / qa_renderer.SCALER_FILE),
                   'size': pair.joinpath(qa_renderer.SCALER_FILE).stat().st_size},
        'translator': {'file': qa_renderer.TRANSLATOR_FILE,
                       'sha256': sha_file(pair / qa_renderer.TRANSLATOR_FILE),
                       'size': pair.joinpath(qa_renderer.TRANSLATOR_FILE)
                       .stat().st_size},
        'pair_review': {'path': str(review), 'sha256': sha_file(review)},
        'native_reference': {
            'kind': qa_renderer.REFERENCE_KIND_QA_INPUT,
            'manifest_path': str(reference),
            'manifest_sha256': sha_file(reference),
            'pyd_sha256': pyd_sha,
            'core_sha256': sha_file(pair / qa_renderer.CORE_FILE)},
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
            'normalization': qa_renderer.NORMALIZATION_NOTE},
        'superseded_components': sorted(qa_renderer.DEPRECATED_QA_COMPONENTS),
    })
    admission_path = pair / qa_renderer.QA_ADMISSION_FILENAME
    write_json(admission_path, admission_value)
    return {'root': root, 'audit': audit, 'pair': pair, 'policy': policy,
            'generator': generator,
            'admission': admission_path, 'admission_value': admission_value,
            'reference': reference, 'reference_value': reference_value,
            'receipt': receipt, 'pyd_sha': pyd_sha}


def mutate_json(path: Path, mutate) -> None:
    value = json.loads(path.read_text(encoding='utf-8'))
    mutate(value)
    write_json(path, value)


# --- admission --------------------------------------------------------------
def test_qa_input_admission_positive(out):
    case = new_qa_input_case(out)
    admission = qa_renderer.load_admission(case['admission'],
                                          policy=case['policy'])
    check(admission['pyd_kind'] == qa_renderer.REFERENCE_KIND_QA_INPUT,
          'QA-input admission loads with its own native reference kind')
    overrides = qa_renderer.native_layout_overrides(admission,
                                                    policy=case['policy'])
    check(overrides['frame_state_bytes'] == 96
          and overrides['draw_symbol'] == 'f',
          'QA-input admission exposes bridge/frame/draw from its manifest')
    mapping = qvi.MASK_BITS
    check(mapping == {'left': 1, 'right': 2, 'up': 4, 'down': 8},
          'QA mask bit order is L/R/U/D = 1/2/4/8')
    EVIDENCE.append(str(case['admission']))


def test_qa_input_admission_negatives(out):
    case = new_qa_input_case(out, 'neg')
    policy = case['policy']
    admission_path = case['admission']

    def reload():
        return qa_renderer.load_admission(admission_path, policy=policy)

    def with_reference(mutate):
        value = dict(case['admission_value'])
        reference_value = json.loads(case['reference'].read_text('utf-8'))
        mutate(reference_value)
        write_json(case['reference'], reference_value)
        value['native_reference'] = dict(value['native_reference'])
        value['native_reference']['manifest_sha256'] = sha_file(
            case['reference'])
        write_json(admission_path, value)
        return reload()

    refuse(lambda: with_reference(
        lambda v: v['build_proof'].update(receipt={'path': '', 'sha256': ''})),
        'missing Root build receipt is refused')
    refuse(lambda: with_reference(
        lambda v: v['build_proof'].update(
            receipt={'path': str(case['root'] / 'elsewhere.json'),
                     'sha256': 'c' * 64})),
        'Root build receipt outside the audit tree is refused')
    refuse(lambda: with_reference(
        lambda v: v['build_proof']['source']['generator_receipt'].update(
            sha256='c' * 64)),
        'wrong patch generator pin is refused')
    refuse(lambda: with_reference(
        lambda v: v['build_proof']['source'].update(
            patched_features_sha256='d' * 64)),
        'wrong patched features SHA is refused')
    gen = json.loads(case['generator'].read_text('utf-8'))
    gen['header']['sha256'] = 'e' * 64
    write_json(case['generator'], gen)
    refuse(lambda: with_reference(lambda v: None),
           'wrong QA header SHA in the generator receipt is refused')
    gen['header']['sha256'] = qa_renderer.QA_INPUT_HEADER_SHA
    write_json(case['generator'], gen)
    refuse(lambda: with_reference(
        lambda v: v['build_proof']['source'].update(
            frozen_features_sha256='d' * 64)),
        'wrong frozen V2 source hash is refused')
    refuse(lambda: with_reference(
        lambda v: v['build_proof']['source'].update(guarded_insertions=6)),
        'wrong guarded insertion count is refused')
    refuse(lambda: with_reference(
        lambda v: v.update(authority='DeepSeek')),
        'non-Root reference authority is refused')
    refuse(lambda: with_reference(
        lambda v: v.update(product_install=True)),
        'product_install=true reference is refused')
    refuse(lambda: with_reference(
        lambda v: v.update(not_root_admission=True)),
        'self-declared not-Root reference is refused')
    refuse(lambda: with_reference(
        lambda v: v['pyd'].update(size=v['pyd']['size'] + 1)),
        'pyd size mismatch is refused')
    refuse(lambda: with_reference(
        lambda v: v['qa_input'].update(send_input=True)),
        'reference that allows SendInput is refused')
    refuse(lambda: with_reference(
        lambda v: v['movement'].update(min_displacement_px=0.5)),
        'min displacement below 1 px is refused')
    # A DS pair review is still not pair authority.
    ds = case['pair'] / 'DS-PAIR-REVIEW.json'
    write_json(ds, {'schema': qa_renderer.DS_PAIR_REVIEW_SCHEMA,
                    'not_root_admission': True})
    value = dict(case['admission_value'])
    value['pair_review'] = {'path': str(ds), 'sha256': sha_file(ds)}
    write_json(admission_path, value)
    refuse(reload, 'DS pair review is refused as pair authority')
    # An unknown pyd row is refused even if the admission is otherwise valid.
    write_json(admission_path, case['admission_value'])
    unknown = qa_renderer.QaPolicy(
        workspace=case['root'], lab_root=case['root'] / 'lab',
        candidate_root=case['root'] / 'candidate',
        original_scaler_sha='a' * 64, original_scaler_size=11,
        known_pyds={}, client_sha='client-sha', login_sha='login-sha',
        ui_helper_sha='ui-sha')
    refuse(lambda: qa_renderer.load_admission(admission_path, policy=unknown),
           'unknown pyd SHA is refused (no universal manifest allowance)')


def test_flag_gate():
    def args(flag, scenario):
        return argparse.Namespace(qa_virtual_input=flag, scenario=scenario)

    qa_input = {'pyd_kind': qa_renderer.REFERENCE_KIND_QA_INPUT}
    v2 = {'pyd_kind': qa_renderer.REFERENCE_KIND_V2}
    af = {'pyd_kind': qa_renderer.REFERENCE_KIND_AF}
    check(qvi.flag_admission_errors(args(True, 'move-probe'), qa_input) == [],
          'flag + QA-input admission + move-probe is allowed by the gate')
    check(bool(qvi.flag_admission_errors(args(True, 'move-probe'), None)),
          'flag without any Root QA admission is refused')
    check(bool(qvi.flag_admission_errors(args(True, 'move-probe'), v2))
          and bool(qvi.flag_admission_errors(args(True, 'stop-turn'), af)),
          'flag on an old AF/V2 pair is refused')
    check(bool(qvi.flag_admission_errors(args(True, 'passive'), qa_input)),
          'flag on a passive scenario is refused')
    check(bool(qvi.flag_admission_errors(args(False, 'move-probe'), qa_input)),
          'QA-input pyd without the explicit flag is refused')


def test_arm_and_parse():
    for mask in (-1, 16):
        refuse(lambda: qvi.validate_arm_args(mask, 100, 7),
               'mask %d is refused' % mask)
    for ttl in (0, 2001):
        refuse(lambda: qvi.validate_arm_args(1, ttl, 7),
               'ttl %d is refused' % ttl)
    refuse(lambda: qvi.validate_arm_args(1, 100, 0),
           'actor id 0 is refused')
    arm = qvi.parse_arm_result('(1, 0, 3, 1, 250, 1)')
    check(arm['ok'] and arm['sequence'] == 3, 'six-int arm tuple is parsed')
    refusal = qvi.parse_arm_result('(0, 16, 0, 0, 0, 1)')
    check(not refusal['ok'] and refusal['code'] == 16
          and refusal['installed'] == 1,
          'arm refusal keeps its pyd code and install flag')
    refuse(lambda: qvi.parse_arm_result('(1, 0, 3)'),
           'short arm tuple is refused')
    refuse(lambda: qvi.parse_arm_result('(1, 0, 3, 1, 250, 1, 0)'),
           'long arm tuple is refused')
    status_values = [1, 1, 1, 0, 0, 0, 1, 5, 1, 400, 12, 12, 100,
                     -1, 0, 200, 0, 3, 40, 0, 1, 2, 0]
    status = qvi.parse_status_result(str(tuple(status_values)))
    check(status['samples'] == 40 and status['zero_samples'] == 0,
          '23-int status tuple is parsed with device samples')
    check(status['scene_generation'] == 0xffffffff,
          'negative low context revision is read as unsigned 32-bit')
    refuse(lambda: qvi.parse_status_result(str(tuple(status_values[:-1]))),
           'short status tuple is refused')


# --- session mocks: accurate adapter state machine ---------------------------
ACTOR = 12
SCENE = 7


class AdapterFake:
    """Accurate mock of the QA adapter contract (cumulative counters)."""

    def __init__(self, *, rpc_ms=5):
        self.clock = 0.0
        self.rpc_ms = rpc_ms
        self.installed = 0
        self.armed = False
        self.pending = False
        self.mask = 0
        self.ttl = 0
        self.expected = 0
        self.deadline = 0.0
        self.sequence = 0
        self.samples = 0
        self.zeros = 0
        self.last_was_virtual = False
        self.calls = []
        self.arm_zero_calls = 0

    # time
    def sleep(self, seconds):
        self.clock += seconds

    def _tick(self):
        self.clock += self.rpc_ms / 1000.0

    def _poll(self):
        """Simulate one native poll consuming pending intent/zero or a fill."""
        if self.pending:
            self.zeros += 1
            self.pending = False
            self.armed = False
            self.expected = 0
            self.last_was_virtual = True
            return
        if self.armed and self.clock < self.deadline:
            self.samples += 1
            self.last_was_virtual = True

    def status_text(self):
        self._tick()
        self._poll()
        active = self.armed and self.clock < self.deadline
        bound = self.armed or self.pending
        remaining = int(max(0.0, self.deadline - self.clock) * 1000) \
            if self.armed else 0
        values = {
            'installed': self.installed,
            'armed': 1 if self.armed else 0,
            'active': 1 if active else 0,
            'release_pending': 1 if self.pending else 0,
            'last_code': 0, 'context_code': 0,
            'same_binding': 1 if bound else 0,
            'sequence': self.sequence, 'mask': self.mask if self.armed else 0,
            'ttl_ms': self.ttl if self.armed else 0,
            'expected_actor_id': self.expected if self.armed else 0,
            'actor_id': ACTOR, 'ui_thread_id': 100,
            'scene_generation_low': SCENE, 'scene_generation_high': 0,
            'remaining_ms': remaining, 'refusals': 0,
            'releases': self.arm_zero_calls,
            'samples': self.samples, 'zero_samples': self.zeros,
            'arm_clock': int(self.clock * 1000) if self.armed else 0,
            'last_poll_clock': int(self.clock * 1000), 'codes_packed': 0}
        return '(' + ', '.join(str(values[name])
                               for name in qvi.STATUS_FIELDS) + ')'

    def arm_text(self, mask, ttl_ms):
        self._tick()
        self.calls.append(('arm', mask, ttl_ms))
        if mask == 0:
            self.arm_zero_calls += 1
            had = self.armed or self.pending
            self.armed = False
            self.expected = 0
            self.pending = bool(had)
            return '(1, 0, %d, 0, 0, %d)' % (self.sequence, self.installed)
        if not 1 <= ttl_ms <= 2000:
            return '(0, 2, %d, 0, 0, %d)' % (self.sequence, self.installed)
        self.installed = 1
        self.armed = True
        self.mask = mask
        self.ttl = ttl_ms
        self.expected = ACTOR
        self.sequence += 1
        self.deadline = self.clock + ttl_ms / 1000.0
        return '(1, 0, %d, 1, %d, 1)' % (self.sequence, ttl_ms)

    def runner(self, kind, mask=None, ttl_ms=None, actor_id=None):
        if kind == 'status':
            return self.status_text()
        return self.arm_text(mask, ttl_ms)


def make_session(fake, *, positions, ttl_ms=400, deadline=None,
                 verify=None):
    reads = [0]

    def read_position():
        value = positions[min(reads[0], len(positions) - 1)]
        reads[0] += 1
        return dict(value)

    return qvi.VirtualInputSession(
        runner=fake.runner,
        verify_target=verify or (lambda: {'ok': True, 'reasons': []}),
        read_position=read_position, expected_actor_id=ACTOR,
        scene_generation=SCENE, clock=lambda: fake.clock,
        sleep=fake.sleep, ttl_ms=ttl_ms, deadline=deadline)


MOVING = [{'actor_id': ACTOR, 'x': 10.0, 'y': 20.0},
          {'actor_id': ACTOR, 'x': 18.0, 'y': 20.0},
          {'actor_id': ACTOR, 'x': 18.0, 'y': 20.0}]
STILL = [{'actor_id': ACTOR, 'x': 10.0, 'y': 20.0}]


def test_initial_unbound_state():
    fake = AdapterFake()
    session = make_session(fake, positions=STILL)
    status = session.initial()
    check(status['installed'] == 0 and status['same_binding'] == 0,
          'initial status is unarmed: installed 0 / same_binding 0 is accepted')
    check(status['expected_actor_id'] == 0,
          'initial status has an empty expected actor binding')
    check(status['context_code'] == 0 and status['scene_generation'] == SCENE,
          'initial status still requires the real context/actor/generation')
    check(int(status['scene_generation']) != 0,
          'initial context revision is non-zero')


def test_bad_initial_context_refused():
    fake = AdapterFake()
    session = make_session(fake, positions=STILL)
    fake.expected = 0
    # Wrong actor in status: simulate by making the reader disagree is not
    # possible through the real contract; use initial_verdict directly.
    status = qvi.parse_status_result(fake.status_text())
    bad = dict(status, actor_id=ACTOR + 1)
    verdict = qvi.initial_verdict(bad, expected_actor_id=ACTOR)
    check(not verdict['ok'] and 'actor_id_mismatch' in verdict['reasons'],
          'initial verdict refuses a mismatched native actor id')
    zero = dict(status, scene_generation=0, scene_generation_low=0,
                scene_generation_high=0)
    verdict = qvi.initial_verdict(zero, expected_actor_id=ACTOR)
    check(not verdict['ok'] and 'context_revision_zero' in verdict['reasons'],
          'initial verdict refuses a zero context revision')


def test_hold_counters_and_binding():
    fake = AdapterFake()
    session = make_session(fake, positions=MOVING, ttl_ms=400)
    step = session.hold(1, 600)
    check([row['chunk_ms'] for row in step['chunks']] == [400, 200],
          'hold is split into <= ttl chunks (600 -> 400+200)')
    check(step['moved'] is True,
          'real >= 1 px native delta counts as movement')
    for row in step['chunks']:
        check(row['samples_after'] > row['samples_before'],
              'each chunk proves a strict samples delta')
        check(row['zero_after'] == row['zero_before'],
              'each chunk proves the zero counter stayed unchanged')
        check(0 < row['sleep_ms'] < row['chunk_ms'],
              'sleep stays inside the chunk window minus reserve')
    check(all(row[2] <= qvi.TTL_MAX_MS for row in fake.calls
              if row[0] == 'arm'),
          'every arm call stays inside the 1..2000 ms TTL bound')
    check(fake.zeros == 2,
          'release zero writes are consumed by real polls (one per chunk)')
    check(session.armed is False and not session.unreleased,
          'explicit releases leave the adapter unbound and nothing pressed')


def test_second_direction_zero_baseline():
    fake = AdapterFake()
    session = make_session(fake, positions=STILL, ttl_ms=220)
    first = session.hold(1, 220)
    zeros_after_first = fake.zeros
    check(zeros_after_first > 0, 'first release consumed a zero sample')
    second = session.hold(2, 220)
    check(second['chunks'][0]['zero_before'] == zeros_after_first,
          'second direction records the post-release zero baseline (not 0)')
    check(second['chunks'][0]['zero_after'] == zeros_after_first,
          'second direction requires zero unchanged relative to its own base')
    check(second['chunks'][0]['samples_after']
          > second['chunks'][0]['samples_before'],
          'second direction still needs its own sample delta')


def test_rpc_delay_window_refused():
    # 150 ms of RPC inside a 220 ms TTL leaves no safe active window.
    fake = AdapterFake(rpc_ms=150)
    session = make_session(fake, positions=STILL, ttl_ms=220)
    refuse(lambda: session.hold(1, 220),
           'a hold whose RPC time exhausts the TTL window is refused')
    check(fake.armed is False and fake.zeros == 1,
          'the refused hold still releases on the proven target')
    check(session.unreleased == [],
          'a proven bounded release is not recorded as unreleased')


def test_zero_delta_fails_even_with_counters():
    fake = AdapterFake()
    session = make_session(fake, positions=STILL, ttl_ms=220)
    step = session.hold(1, 220)
    check(step['moved'] is False,
          'device samples without a real position delta are not movement')
    result = session.run_scenario('move-probe')
    check(result['status'] == 'input_unavailable',
          'move-probe without any real native delta is input_unavailable')
    check([row['detail']['mask'] for row in result['steps']
           if row.get('event') == 'hold'] == [1, 2, 4, 8],
          'move-probe covers the four direction masks in L/R/U/D order')
    # The final released state is observed through the accurate mock too.
    check(result['final_status']['same_binding'] == 0
          and result['final_status']['expected_actor_id'] == 0,
          'final status is unbound after release (no same_binding=1 fake)')


def test_release_zero_not_consumed():
    fake = AdapterFake()
    original_poll = fake._poll
    fake._poll = lambda: None          # no native poll consumes the zero
    session = make_session(fake, positions=STILL, ttl_ms=220)
    refuse(lambda: session.hold(1, 220),
           'a release whose zero was never consumed fails the hold')
    fake._poll = original_poll
    check(session.armed is False,
          'release is attempted once, not retried blind')


def test_identity_loss_never_writes():
    fake = AdapterFake()
    state = {'ok': True}
    verify = lambda: ({'ok': True, 'reasons': []} if state['ok'] else
                      {'ok': False, 'reasons': ['process_creation_time_mismatch']})
    session = make_session(fake, positions=STILL, ttl_ms=220, verify=verify)
    state['ok'] = False
    arm_calls = len(fake.calls)
    refuse(lambda: session.arm(1),
           'arm is refused before sending when the target no longer proves')
    check(len(fake.calls) == arm_calls,
          'no helper call was made after the identity check failed')
    state['ok'] = True
    session.arm(1)
    state['ok'] = False
    refuse(lambda: session.release(),
           'release is refused after the target identity changed')
    check(session.unreleased == [1] and session.armed is False,
          'unknown target is recorded unreleased, never written')


def test_delivery_may_have_occurred_releases():
    fake = AdapterFake()
    real_runner = fake.runner

    def runner(kind, mask=None, ttl_ms=None, actor_id=None):
        text = real_runner(kind, mask, ttl_ms, actor_id)
        if kind != 'status' and mask:
            raise RuntimeError('helper result file missing after delivery')
        return text

    session = qvi.VirtualInputSession(
        runner=runner, verify_target=lambda: {'ok': True, 'reasons': []},
        read_position=lambda: dict(STILL[0]), expected_actor_id=ACTOR,
        scene_generation=SCENE, clock=lambda: fake.clock, sleep=fake.sleep,
        ttl_ms=220)
    refuse(lambda: session.arm(1),
           'an arm whose helper result is lost still reports the refusal')
    check(session.armed or session.delivery_maybe,
          'a possibly delivered arm keeps cleanup ownership')
    session.release()
    check(session.armed is False and not session.unreleased,
          'the possibly delivered direction is released on the proven target')
    check(fake.zeros == 1,
          'the cleanup release consumed a real zero sample')


def test_deadline_and_cleanup_reserve():
    fake = AdapterFake()
    session = make_session(fake, positions=STILL, ttl_ms=220)
    session.arm(1)
    session.deadline = fake.clock
    refuse(lambda: session.release(),
           'release is refused when no cleanup reserve remains')
    check(session.unreleased == [1],
          'no new direction is sent past the reserve; unreleased recorded')


def test_move_loop_route_and_bounds():
    route = qvi.plan_scenario('move-loop', 300)
    check(route == [(qvi.MASK_BITS['right'], 900), (0, 200),
                    (qvi.MASK_BITS['left'], 900), (0, 200)],
          'move-loop is right 900 / pause 200 / left 900 / pause 200')
    check(route[0][0] == 2 and route[2][0] == 1,
          'move-loop masks are R=2 then L=1 (no other mask is invented)')
    holds = sum(millis for mask, millis in route if mask)
    total = sum(millis for _, millis in route)
    check(holds <= 3000, 'move-loop total direction hold stays <= 3000 ms')
    check(total <= 5000, 'move-loop total plan stays <= 5000 ms')
    check(qvi.plan_scenario('move-loop', 400) == route,
          'move-loop route length does not follow the probe TTL')


def test_move_loop_chunks_counters_and_release():
    fake = AdapterFake()
    positions = [{'actor_id': ACTOR, 'x': x, 'y': 20.0}
                 for x in (10.0, 10.0, 14.0, 14.0, 18.0, 22.0, 22.0, 22.0)]
    session = make_session(fake, positions=positions, ttl_ms=300)
    result = session.run_scenario('move-loop')
    holds = [row['detail'] for row in result['steps']
             if row.get('event') == 'hold']
    check([row['mask'] for row in holds] == [2, 1],
          'move-loop executes exactly the right then left leg')
    for leg in holds:
        check([chunk['chunk_ms'] for chunk in leg['chunks']] == [300, 300, 300],
              'each 900 ms leg is split into three 300 ms chunks')
        for chunk in leg['chunks']:
            check(chunk['samples_after'] > chunk['samples_before'],
                  'each chunk proves its own cumulative samples delta')
            check(chunk['zero_after'] == chunk['zero_before'],
                  'each chunk proves its zero baseline is unchanged')
            check(chunk['chunk_ms'] <= qvi.TTL_MAX_MS,
                  'each chunk stays inside the 1..2000 ms TTL bound')
        check(leg['moved'] is True,
              'a leg with a real native delta counts as movement')
    first_leg_zero = holds[0]['chunks'][-1]['zero_after']
    check(holds[1]['chunks'][0]['zero_before'] >= first_leg_zero,
          'the return leg starts from the post-release zero baseline')
    check(fake.zeros == 6,
          'six chunk releases were each consumed by a real poll')
    check(result['status'] == 'executed',
          'move-loop with real deltas is executed')
    check(result['stop_observation']['moved'] is False,
          'the final confirmed release is followed by a real stop')
    check(result['final_status']['same_binding'] == 0
          and result['final_status']['expected_actor_id'] == 0,
          'final status is unbound again after the last release')
    check(session.unreleased == [], 'no direction is left unreleased')


def test_move_loop_blocked_leg_still_executes():
    fake = AdapterFake()
    reads = [0]
    still = {'actor_id': ACTOR, 'x': 140.0, 'y': 100.0}
    moved = {'actor_id': ACTOR, 'x': 152.0, 'y': 100.0}

    def read_position():
        value = still if reads[0] < 5 else moved
        reads[0] += 1
        return dict(value)

    session = qvi.VirtualInputSession(
        runner=fake.runner,
        verify_target=lambda: {'ok': True, 'reasons': []},
        read_position=read_position, expected_actor_id=ACTOR,
        scene_generation=SCENE, clock=lambda: fake.clock,
        sleep=fake.sleep, ttl_ms=300)
    result = session.run_scenario('move-loop')
    holds = [row['detail'] for row in result['steps']
             if row.get('event') == 'hold']
    check(holds[0]['moved'] is False,
          'a wall-blocked first leg is allowed to show no displacement')
    check(holds[1]['moved'] is True,
          'the return leg still needs its own real >= 1 px delta')
    check(result['status'] == 'executed',
          'move-loop passes with at least one real moving leg')
    check(fake.zeros == 6, 'every blocked-leg chunk still released and consumed')
    check(result['stop_observation']['moved'] is False,
          'the actor is stopped after the last release')


def main() -> int:
    out = Path(tempfile.mkdtemp(prefix='qqt-qa-private-input-test-'))
    test_qa_input_admission_positive(out)
    test_qa_input_admission_negatives(out)
    test_flag_gate()
    test_arm_and_parse()
    test_initial_unbound_state()
    test_bad_initial_context_refused()
    test_hold_counters_and_binding()
    test_second_direction_zero_baseline()
    test_rpc_delay_window_refused()
    test_zero_delta_fails_even_with_counters()
    test_release_zero_not_consumed()
    test_identity_loss_never_writes()
    test_delivery_may_have_occurred_releases()
    test_deadline_and_cleanup_reserve()
    test_move_loop_route_and_bounds()
    test_move_loop_chunks_counters_and_release()
    test_move_loop_blocked_leg_still_executes()
    print(json.dumps({'status': 'passed', 'checks': len(EVIDENCE),
                      'evidence': EVIDENCE}, ensure_ascii=False, indent=2))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
