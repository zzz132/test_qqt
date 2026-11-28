"""Mock-only self test for the autonomy state audit decoders and guards.

No process is opened, no Win32 handle, no game/native-lab file is touched:
every case below is plain bytes, a temporary directory, or a stub object whose
``QueryFullProcessImageNameW``/``GetProcessTimes`` are Python callables.
Run:  python selftest.py            (exit 0 = all checks passed)
"""
from __future__ import annotations

import ctypes
import hashlib
import json
import math
import struct
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import decode  # noqa: E402
import observe  # noqa: E402

CHECKS = []


def check(name, condition, detail=''):
    CHECKS.append((name, bool(condition), detail))
    if not condition:
        print('FAIL %s %s' % (name, detail))


def expect_error(name, error_types, call):
    try:
        call()
    except error_types as error:
        check(name, True, str(error))
        return error
    except Exception as error:  # wrong exception type is a failure
        check(name, False, 'unexpected %s: %s' % (type(error).__name__, error))
        return error
    check(name, False, 'no exception raised')
    return None


ABI = decode.load_abi()


def entry_bytes(**overrides):
    values = {name: 0 for name in decode.ABI_FIELDS}
    values.update({
        'game': 0x1000000, 'entity': 0x2000000, 'sprite': 0x3000000,
        'controller': 0x4000000, 'id': 7, 'clock': 5000, 'nativeTick': 4900,
        'authorityTick': 4800, 'x': 100, 'y': 120, 'nextX': 104, 'nextY': 120,
        'publishedX': 100, 'publishedY': 120, 'lastNativeX': 101,
        'lastNativeY': 121, 'lastNativeClock': 4980, 'finderCalls': 3,
        'modeChanges': 1, 'active': 1, 'moving': 1, 'regionKnown': 1,
        'regionBoundsKnown': 1, 'nativePending': 1, 'nativeProved': 1,
        'native44': 1, 'reason': 3})
    values.update(overrides)
    raw = bytearray(ABI['sizeof'])
    for item in ABI['fields']:
        struct.pack_into(item['format'], raw, item['offset'],
                         values[item['name']] & ((1 << (8 * item['size'])) - 1))
    return bytes(raw)


def array_bytes(entries):
    block = bytearray(ABI['array_bytes'])
    for slot, raw in entries.items():
        block[slot * ABI['sizeof']:(slot + 1) * ABI['sizeof']] = raw
    return bytes(block)


def test_abi():
    check('abi_sizeof_184', ABI['sizeof'] == 184)
    check('abi_align8', ABI['alignof'] == 8)
    check('abi_count_256', ABI['count'] == 256)
    check('abi_reason_offset_176', ABI['reason_offset'] == 176)
    check('abi_array_bytes', ABI['array_bytes'] == 256 * 184)
    check('abi_offsets_are_the_proof',
          ABI['by_name']['lastNativeClock']['offset'] == 132
          and ABI['by_name']['native44']['offset'] == 173)


def test_layout_rejects():
    proof = json.loads(decode.LAYOUT_PATH.read_text(encoding='utf-8'))
    with tempfile.TemporaryDirectory() as temp:
        temp = Path(temp)

        def bad(mutate, name):
            value = json.loads(json.dumps(proof))
            mutate(value)
            path = temp / (name + '.json')
            path.write_text(json.dumps(value), encoding='utf-8')
            expect_error('layout_rejects_' + name, (decode.DecodeError,),
                         lambda: decode.load_abi(path))

        bad(lambda v: v.update(sizeof=192), 'wrong_sizeof')
        bad(lambda v: v.update(alignof=4), 'wrong_alignof')
        bad(lambda v: v.update(array_count=512), 'wrong_count')
        bad(lambda v: v.update(symbol='real_turn::other'), 'wrong_symbol')
        bad(lambda v: v['source_sha256'].update({'features.cpp': '0' * 64}),
            'wrong_source')
        bad(lambda v: v['fields']['reason'].update(offset=184), 'field_outside')
        bad(lambda v: v['fields']['regionSignature'].update(offset=81),
            'field_misaligned')
        bad(lambda v: v['fields']['clock'].update(offset=24), 'field_overlap')
        bad(lambda v: v['fields'].pop('native44'), 'field_missing')


def test_records():
    raw = entry_bytes()
    entry = decode.decode_entry(raw, ABI, slot=5)
    check('record_roundtrip', entry['values']['lastNativeClock'] == 4980)
    check('record_slot', entry['slot'] == 5)
    expect_error('record_truncated', (decode.DecodeError,),
                 lambda: decode.decode_entry(raw[:183], ABI))
    expect_error('record_oversized', (decode.DecodeError,),
                 lambda: decode.decode_entry(raw + b'\0', ABI))
    expect_error('array_truncated', (decode.DecodeError,),
                 lambda: decode.decode_array(raw[:184 * 255], ABI))

    idle = array_bytes({0: entry_bytes(active=0), 9: entry_bytes(active=0)})
    rows, stats = decode.decode_array(idle, ABI)
    check('no_active_yields_no_rows', not rows)
    check('no_active_counts', stats['active'] == 0 and stats['inactive'] == 256)

    rows, stats = decode.decode_array(array_bytes({3: raw}), ABI,
                                      expected_game=0x1000000)
    check('active_row_emitted', len(rows) == 1 and stats['active'] == 1)
    rows, stats = decode.decode_array(array_bytes({3: raw}), ABI,
                                      expected_game=0x9990000)
    check('wrong_source_excluded',
          not rows and stats['wrong_scene'] == 1)

    bad_direction = entry_bytes(direction=9)
    entry = decode.decode_entry(bad_direction, ABI)
    check('invalid_direction_flagged',
          'invalid_direction' in entry['flags'] and not entry['all_fields_known'])
    row = decode.public_row(entry, ABI, 0.02)
    check('invalid_direction_not_exported', row['direction'] is None)

    bad_reason = decode.decode_entry(entry_bytes(reason=99), ABI)
    check('invalid_reason_flagged', 'invalid_reason' in bad_reason['flags'])
    check('invalid_reason_not_exported',
          decode.public_row(bad_reason, ABI, 0.0)['reason'] is None)

    bad_bool = decode.decode_entry(entry_bytes(moving=2), ABI)
    check('non_bool_flagged', 'non_bool:moving' in bad_bool['flags'])
    bad_ptr = decode.decode_entry(entry_bytes(entity=0xff), ABI)
    check('bad_pointer_flagged', 'bad_pointer:entity' in bad_ptr['flags'])
    bad_id = decode.decode_entry(entry_bytes(id=70000), ABI)
    check('id_range_flagged', 'id_out_of_u16' in bad_id['flags'])

    row = decode.public_row(decode.decode_entry(raw, ABI, slot=1), ABI, 0.05)
    check('no_raw_addresses_exported',
          not ({'game', 'entity', 'sprite', 'controller'} & set(row)))
    check('token_is_observer_only',
          row['tok'].startswith('tok_') and len(row['tok']) == 20)
    check('relation_label', row['relation'] == observe.RELATION)
    check('age_from_clock', row['authorityAgeMs'] == 200
          and row['nativeAgeMs'] == 100 and row['lastNativeAgeMs'] == 20)
    check('age_marks_regression',
          decode.tick_age(4800, 4900) is None)
    check('region_aabb_exported', row['regionAabb'] == [0, 0, 0, 0])


def test_native_pose():
    check('q10_same_pose_zero_pixel_offset',
          observe.display_delta_px({'x': 60.0, 'y': 100.0},
                                   (60 * 1024, 100 * 1024)) == 0.0)
    check('q10_30_pixel_boundary',
          observe.display_delta_px({'x': 90.0, 'y': 100.0},
                                   (60 * 1024, 100 * 1024)) == 30.0)
    check('q10_31_pixel_outside',
          observe.display_delta_px({'x': 91.0, 'y': 100.0},
                                   (60 * 1024, 100 * 1024)) == 31.0)
    pose, note = decode.native_pose(struct.pack('<ff', 60.0, 100.0))
    check('native_finite', pose == (60.0, 100.0) and note is None)
    pose, note = decode.native_pose(struct.pack('<ff', float('nan'), 100.0))
    check('native_nan_unknown', pose is None and note == 'non_finite')
    pose, note = decode.native_pose(struct.pack('<ff', float('inf'), 100.0))
    check('native_inf_unknown', pose is None and note == 'non_finite')
    pose, note = decode.native_pose(struct.pack('<ff', 1600.0, 10.0))
    check('native_out_of_map_unknown', pose is None and note == 'out_of_map')
    pose, note = decode.native_pose(None)
    check('native_unreadable_unknown', pose is None and note == 'unreadable')
    check('jump_rejected',
          not decode.pose_jump_ok((10.0, 10.0), (900.0, 900.0), 512.0))
    check('small_step_ok',
          decode.pose_jump_ok((10.0, 10.0), (20.0, 14.0), 512.0))


def test_scene_and_role():
    good = {'status': 'sampled_async', 'map_id': 1800, 'scene_state': 1,
            'practice': 0, 'scene_clock_ms': 2033, 'hostflag': 0,
            'global_mode_flag': 0, 'layer_scene_mode': 1}
    check('scene_live_ok', observe.scene_ok(good) == (True, None))
    check('scene_guest_ok', observe.guest_flag_ok(good))
    check('scene_host_rejected', not observe.guest_flag_ok(dict(good, hostflag=1)))
    check('scene_practice_rejected',
          observe.scene_ok(dict(good, practice=1))[0] is False)
    check('scene_clock_rejected',
          observe.scene_ok(dict(good, scene_clock_ms=2000))[0] is False)
    check('scene_map_rejected',
          observe.scene_ok(dict(good, map_id=1799))[0] is False)
    check('scene_state_rejected',
          observe.scene_ok(dict(good, scene_state=2))[0] is False)
    check('scene_no_scene_rejected',
          observe.scene_ok({'status': 'no_scene'})[1] == 'scene_no_scene')
    check('scene_playback_rejected',
          observe.scene_ok(dict(good, layer_scene_mode=3))[0] is False)

    with tempfile.TemporaryDirectory() as temp:
        case = Path(temp) / 'audit' / 'nopath-live' / 'fake-case'
        (case / 'clients' / 'guest').mkdir(parents=True)
        (case / 'clients' / 'host').mkdir(parents=True)
        role = observe.check_role(case)
        check('role_guest_dir', role.name == 'guest')
        (role / 'sample.json').write_text(json.dumps({'role': 'guest'}),
                                          encoding='utf-8')
        check('role_declared_guest', observe.check_role(case).name == 'guest')
        (role / 'sample.json').write_text(json.dumps({'role': 'host'}),
                                          encoding='utf-8')
        expect_error('role_mismatch_rejected', (observe.ObserverError,),
                     lambda: observe.check_role(case))


def test_pinned_guards():
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp) / 'client-patched'
        root.mkdir()
        client = root / 'Client.exe'
        pyd = root / 'qqtfeatures.pyd'
        client.write_bytes(b'fake-client')
        pyd.write_bytes(b'fake-pyd')
        client_sha = hashlib.sha256(client.read_bytes()).hexdigest()
        pyd_sha = hashlib.sha256(pyd.read_bytes()).hexdigest()
        role = Path(temp) / 'guest'
        role.mkdir()
        pinned = {'pid': 1234, 'created_filetime': 134390814190976206,
                  'executable': str(client), 'client_sha256': client_sha}
        (role / 'process.json').write_text(json.dumps(pinned), encoding='utf-8')
        ok = observe.load_pinned(role, client_root=root, client_sha=client_sha,
                                 pyd_sha=pyd_sha)
        check('pinned_accepts_exact', ok['pid'] == 1234)

        bad = dict(pinned, executable=str(Path(temp) / 'elsewhere' / 'Client.exe'))
        (role / 'process.json').write_text(json.dumps(bad), encoding='utf-8')
        expect_error('pinned_path_mismatch', (observe.ObserverError,),
                     lambda: observe.load_pinned(role, client_root=root,
                                                 client_sha=client_sha,
                                                 pyd_sha=pyd_sha))

        (role / 'process.json').write_text(json.dumps(pinned), encoding='utf-8')
        expect_error('pinned_pyd_sha_mismatch', (observe.ObserverError,),
                     lambda: observe.load_pinned(role, client_root=root,
                                                 client_sha=client_sha,
                                                 pyd_sha='0' * 64))
        expect_error('pinned_client_sha_mismatch', (observe.ObserverError,),
                     lambda: observe.load_pinned(role, client_root=root,
                                                 client_sha='0' * 64,
                                                 pyd_sha=pyd_sha))
        (role / 'process.json').write_text(json.dumps(
            {'pid': 1}), encoding='utf-8')
        expect_error('pinned_missing_keys', (observe.ObserverError,),
                     lambda: observe.load_pinned(role, client_root=root,
                                                 client_sha=client_sha,
                                                 pyd_sha=pyd_sha))


class StubKernel:
    def __init__(self, path, created):
        self.path = path
        self.created = created

    def QueryFullProcessImageNameW(self, handle, flags, buffer, size_ref):
        buffer.value = self.path
        size_ref._obj.value = len(self.path)
        return 1

    def GetProcessTimes(self, handle, creation, exit_time, kernel, user):
        high, low = divmod(self.created, 1 << 32)
        creation._obj.dwHighDateTime = high
        creation._obj.dwLowDateTime = low
        for item in (exit_time, kernel, user):
            item._obj.dwHighDateTime = 0
            item._obj.dwLowDateTime = 0
        return 1


class StubProcess:
    def __init__(self, path, created):
        self.handle = 1
        self.k = StubKernel(path, created)


def test_identity_recheck():
    path = str(Path(tempfile.gettempdir()) / 'Client.exe')
    process = StubProcess(path, 1000)
    ok, why = observe.recheck_identity(process, path, 1000)
    check('identity_unchanged_ok', ok is True and why is None)
    ok, why = observe.recheck_identity(process, path, 2000)
    check('identity_creationtime_changed',
          ok is False and why == 'creationtime_changed')
    ok, why = observe.recheck_identity(process, path + '.other', 1000)
    check('identity_source_changed', ok is False and why == 'source_changed')


def test_output_and_budget():
    with tempfile.TemporaryDirectory() as temp:
        temp = Path(temp)
        existing = temp / 'exists'
        existing.mkdir()
        expect_error('output_exists_refused', (observe.ObserverError,),
                     lambda: observe.prepare_output(existing))
        expect_error('output_parent_refused', (observe.ObserverError,),
                     lambda: observe.prepare_output(temp / 'nested' / 'x'))
        expect_error('output_eq_case_refused', (observe.ObserverError,),
                     lambda: observe.prepare_output(existing, existing))

    with tempfile.TemporaryDirectory() as temp:
        budget = observe.JsonlBudget(Path(temp) / 'samples.jsonl', limit_bytes=200)
        budget.write({'a': 'x' * 80})
        expect_error('jsonl_limit_stops', (observe.OutputLimit,),
                     lambda: budget.write({'a': 'x' * 200}))
        budget.close()
        check('jsonl_limit_bytes', budget.written <= 200)


def make_state(**overrides):
    state = {'samples': 2, 'first_clock': 5000, 'last_clock': 5100,
             'clock_regressions': 0, 'authority_tick_regressions': 0,
             'native_tick_regressions': 0, 'age_min': 100, 'age_max': 200,
             'reasons': {'NoPath'}, 'reason_transitions': 0,
             'mode_changes_first': 0, 'mode_changes_last': 1,
             'finder_calls_first': 3, 'finder_calls_last': 9,
             'cursor_x_span': 0, 'cursor_y_span': 0, 'native_x_span': 0,
             'native_y_span': 0, 'cursor_moves': 0, 'native_moves': 0,
             'native_unknown': 0, 'invalid_samples': 0, 'display_gt30': 0,
             'display_max': None}
    state.update(overrides)
    return state


def test_summary_verdict():
    meta = observe.summarize({'tok_a': make_state()},
                             {'status': 'duration_reached', 'rows': 2})
    check('no_displacement_not_passed', meta['passed'] is False)
    check('no_displacement_reason',
          'no_displacement_samples' in meta['fail_reasons'])
    meta = observe.summarize(
        {'tok_a': make_state(native_moves=3, native_x_span=12.5)},
        {'status': 'duration_reached', 'rows': 2})
    check('displacement_passes', meta['passed'] is True)
    check('summary_derived', meta['tokens']['tok_a']['finder_calls_delta'] == 6)
    meta = observe.summarize(
        {'tok_a': make_state(native_moves=3)},
        {'status': 'identity_changed', 'rows': 2})
    check('identity_change_not_passed', meta['passed'] is False)
    meta = observe.summarize({'tok_a': make_state(native_moves=3)},
                             {'status': 'deadline_reached', 'rows': 2})
    check('deadline_not_passed', meta['passed'] is False)


def test_cli_rejects():
    base = ['--case', 'x', '--output', 'y']
    for args, name in (
            (base + ['--seconds', '5'], 'cli_seconds_low'),
            (base + ['--seconds', '61'], 'cli_seconds_high'),
            (base + ['--interval-ms', '9'], 'cli_interval_low'),
            (base + ['--interval-ms', '1001'], 'cli_interval_high'),
            (base + ['--max-samples', '6001'], 'cli_samples_high'),
            (base + ['--attach-wait', '91'], 'cli_attach_wait'),
            (base + ['--deadline-utc', '2026-11-15T00:00:00Z'], 'cli_deadline_late')):
        try:
            observe.main(args)
        except SystemExit as error:
            check(name, error.code == 2, 'exit %r' % (error.code,))
        else:
            check(name, False, 'parser accepted %r' % (args,))


def main():
    test_abi()
    test_layout_rejects()
    test_records()
    test_native_pose()
    test_scene_and_role()
    test_pinned_guards()
    test_identity_recheck()
    test_output_and_budget()
    test_summary_verdict()
    test_cli_rejects()
    failed = [name for name, ok, _ in CHECKS if not ok]
    print(json.dumps({'checks': len(CHECKS), 'failed': len(failed),
                      'failures': failed}, ensure_ascii=False))
    return 0 if not failed else 1


if __name__ == '__main__':
    raise SystemExit(main())
