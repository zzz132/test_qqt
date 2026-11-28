"""Offline adversarial tests for the C5 reader; never opens a game process."""
import importlib.util
import hashlib
import io
import json
from pathlib import Path
import struct
import sys
import tempfile
import time
import types
import unittest
from unittest import mock

SPEC = importlib.util.spec_from_file_location(
    'autonomy_capture', Path(__file__).with_name('capture-secondary-autonomy.py'))
M = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(M)


def record(sequence=1, **changes):
    row = dict(zip(M.NAMES, [0] * len(M.NAMES)))
    row.update(sequence=sequence, kind=0, id=20001, serial=1, game=0x100000,
               entity=0x200000, sprite=0x300000, controller=0x400000, tick=1000,
               native_x=100 * M.Q, native_y=100 * M.Q, x=100 * M.Q,
               y=100 * M.Q, next_x=140 * M.Q, next_y=100 * M.Q,
               native_tick=1000, moving=1)
    row.update(changes)
    return M.RECORD.pack(*(row[name] for name in M.NAMES))


def buffer(rows):
    data = bytearray(M.CAPACITY * M.RECORD.size)
    for seq, raw in rows.items():
        at = (seq - 1) % M.CAPACITY * M.RECORD.size
        data[at:at + M.RECORD.size] = raw
    return bytes(data)


class Reads:
    def __init__(self, headers, first, second=None):
        self.items = [M.HEADER.pack(headers[0], *([0] * 7)), first,
                      M.HEADER.pack(headers[1], *([0] * 7)),
                      first if second is None else second,
                      M.HEADER.pack(headers[2], *([0] * 7))]

    def __call__(self, address, length):
        item = self.items.pop(0)
        if item is not None:
            assert len(item) == length
        return item


class HeaderReads:
    def __init__(self, headers):
        self.items = [M.HEADER.pack(value, *([0] * 7)) for value in headers]

    def __call__(self, address, length):
        item = self.items.pop(0)
        assert len(item) == length
        return item


class RepeatingPoll:
    """Repeat one header/body sequence so a drain attempt can be retried."""
    def __init__(self, h1, h2, h3, first, second=None):
        self.items = [M.HEADER.pack(h1, *([0] * 7)), first,
                      M.HEADER.pack(h2, *([0] * 7)),
                      first if second is None else second,
                      M.HEADER.pack(h3, *([0] * 7))]
        self.index = 0

    def __call__(self, address, length):
        item = self.items[self.index % len(self.items)]
        self.index += 1
        assert len(item) == length
        return item


class RingTests(unittest.TestCase):
    def test_reused_pid_is_rejected_before_module_reads_and_handle_is_closed(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            client = root / 'Client.exe'
            client.write_bytes(b'owned fixture, not executed')
            process = types.SimpleNamespace(path=client.resolve(), created_filetime=100,
                                            modules=mock.Mock(), close=mock.Mock())
            diagnostics = types.SimpleNamespace(WindowsProcess=mock.Mock(return_value=process))
            args = types.SimpleNamespace(pid=7, client_root=root, created_filetime=101)
            with mock.patch.object(M, 'load_diagnostics', return_value=diagnostics):
                with self.assertRaisesRegex(ValueError, 'creation identity'):
                    M.capture(args, {})
            process.modules.assert_not_called()
            process.close.assert_called_once_with()

    def test_abi_and_signed_coordinates(self):
        self.assertEqual((M.HEADER.size, M.RECORD.size, M.TOTAL_SIZE), (32, 96, 49184))
        row = M.decode_record(record(x=-123, next_x=-1024))
        self.assertEqual((row['x'], row['next_x']), (-123, -1024))

    def test_stable_double_read(self):
        reader = M.RingReader()
        rows = buffer({1: record(), 2: record(2, kind=1)})
        emitted = reader.poll(Reads((2, 2, 2), rows), 0x123000)
        self.assertEqual([r['sequence'] for r in emitted], [1, 2])
        self.assertEqual(reader.summary()['uncollected_at_end'], 0)

    def test_torn_body_with_same_sequence_is_retried(self):
        reader = M.RingReader()
        a, b = buffer({1: record()}), buffer({1: record(x=101 * M.Q)})
        self.assertEqual(reader.poll(Reads((1, 1, 1), a, b), 0), [])
        self.assertEqual(reader.next_sequence, 1)
        self.assertEqual(reader.summary()['unresolved_incomplete'], 1)
        emitted = reader.poll(Reads((1, 1, 1), a), 0)
        self.assertEqual(len(emitted), 1)
        self.assertEqual(emitted[0]['x'], 100 * M.Q)
        self.assertEqual(reader.summary()['incomplete_attempts'], 1)
        self.assertEqual(reader.summary()['unresolved_incomplete'], 0)

    def test_initial_history_is_distinct_from_capture_loss(self):
        reader = M.RingReader()
        rows = buffer({seq: record(seq) for seq in range(89, 601)})
        emitted = reader.poll(Reads((600, 600, 600), rows), 0)
        self.assertEqual(len(emitted), 512)
        self.assertEqual(reader.summary()['baseline_omitted'], 88)
        self.assertEqual(reader.summary()['overwritten'], 0)

    def test_overwrite_during_copy_is_counted(self):
        reader = M.RingReader()
        a = buffer({seq: record(seq) for seq in range(1, 513)})
        b = buffer({seq: record(seq) for seq in range(2, 514)})
        emitted = reader.poll(Reads((512, 513, 513), a, b), 0)
        self.assertEqual(emitted[0]['event'], 'gap')
        self.assertEqual(emitted[0]['count'], 1)
        self.assertEqual(len(emitted[1:]), 511)
        self.assertEqual(reader.summary()['overwritten'], 1)
        self.assertEqual(reader.next_sequence, 513)

    def test_uncommitted_zero_is_not_emitted_then_loss_is_counted(self):
        reader = M.RingReader()
        rows = {seq: record(seq) for seq in range(2, 513)}
        a = buffer(rows)
        self.assertEqual(reader.poll(Reads((512, 512, 512), a), 0), [])
        rows[513] = record(513)
        emitted = reader.poll(Reads((513, 513, 513), buffer(rows)), 0)
        self.assertEqual(emitted[0]['count'], 1)
        self.assertEqual(reader.summary()['incomplete_overwritten'], 1)
        self.assertEqual(len(emitted[1:]), 512)

    def test_published_rollback_stops_instead_of_reusing_serials(self):
        reader = M.RingReader()
        with self.assertRaisesRegex(RuntimeError, 'reset/wrap/race'):
            reader.poll(Reads((2, 1, 1), buffer({})), 0)

    def test_short_read_fails_closed(self):
        reader = M.RingReader()
        with self.assertRaisesRegex(RuntimeError, 'ReadProcessMemory'):
            reader.poll(lambda address, length: None, 0)

    def test_empty_ring_has_no_records(self):
        reader = M.RingReader()
        self.assertEqual(reader.poll(Reads((0, 0, 0), buffer({})), 0), [])
        self.assertEqual(reader.summary()['uncollected_at_end'], 0)

    def test_root_repro_final_poll_leaves_tail_two(self):
        """Root's 1/2/3 header repro: only h1 is consumable in one poll."""
        reader = M.RingReader()
        rows = buffer({seq: record(seq) for seq in (1, 2, 3)})
        emitted = reader.poll(Reads((1, 2, 3), rows), 0)
        self.assertEqual([row['sequence'] for row in emitted], [1])
        summary = reader.summary()
        self.assertEqual(summary['final_published'], 3)
        self.assertEqual(summary['next_sequence'], 2)
        self.assertEqual(summary['uncollected_at_end'], 2)
        self.assertIsNone(summary['capture_cutoff'])

    def test_real_scale_final_poll_tail_29161_to_29163(self):
        """The live guest shape: cursor at 29161 but last poll sees 29163."""
        reader = M.RingReader()
        reader.next_sequence = 29161
        reader.previous_published = 29160
        reader.initial_published = 1
        rows = buffer({seq: record(seq) for seq in (29161, 29162, 29163)})
        emitted = reader.poll(Reads((29161, 29162, 29163), rows), 0)
        self.assertEqual([row['sequence'] for row in emitted], [29161])
        summary = reader.summary()
        self.assertEqual(summary['final_published'], 29163)
        self.assertEqual(summary['next_sequence'], 29162)
        self.assertEqual(summary['uncollected_at_end'], 2)
        cutoff = reader.freeze(HeaderReads((29163, 29163, 29163)), 0)
        emitted = reader.drain(Reads((29163, 29163, 29163), rows), 0, cutoff,
                               deadline=time.monotonic() + .05)
        self.assertEqual([row['sequence'] for row in emitted], [29162, 29163])
        summary = reader.summary()
        self.assertEqual(summary['final_published'], 29163)
        self.assertEqual(summary['next_sequence'], 29164)
        self.assertEqual(summary['uncollected_at_end'], 0)
        self.assertEqual(summary['capture_cutoff'], 29163)
        self.assertEqual(summary['end_sequence'], 29163)
        self.assertEqual(summary['published_after_cutoff'], 0)

    def test_final_drain_uses_a_fixed_cutoff_and_collects_tail(self):
        reader = M.RingReader()
        rows = buffer({seq: record(seq) for seq in (1, 2, 3)})
        reader.poll(Reads((1, 2, 3), rows), 0)
        cutoff = reader.freeze(HeaderReads((3, 3, 3)), 0)
        self.assertEqual(cutoff, 3)
        emitted = reader.drain(Reads((3, 3, 3), rows), 0, cutoff,
                               deadline=time.monotonic() + .05)
        self.assertEqual([row['sequence'] for row in emitted], [2, 3])
        summary = reader.summary()
        self.assertEqual(summary['final_published'], 3)
        self.assertEqual(summary['capture_cutoff'], 3)
        self.assertEqual(summary['end_sequence'], 3)
        self.assertEqual(summary['published_after_cutoff'], 0)
        self.assertEqual(summary['uncollected_at_end'], 0)
        self.assertEqual(summary['final_drain']['status'], 'complete')

    def test_drain_does_not_chase_publication_after_the_cutoff(self):
        reader = M.RingReader()
        reader.poll(Reads((1, 2, 3), buffer({seq: record(seq) for seq in (1, 2, 3)})), 0)
        cutoff = reader.freeze(HeaderReads((3, 3, 3)), 0)
        later = buffer({seq: record(seq) for seq in range(1, 7)})
        emitted = reader.drain(Reads((4, 5, 6), later), 0, cutoff,
                               deadline=time.monotonic() + .05)
        self.assertEqual([row['sequence'] for row in emitted], [2, 3])
        summary = reader.summary()
        self.assertEqual(summary['final_published'], 6)
        self.assertEqual(summary['capture_cutoff'], 3)
        self.assertEqual(summary['end_sequence'], 3)
        self.assertEqual(summary['published_after_cutoff'], 3)
        self.assertEqual(summary['uncollected_at_end'], 0)
        self.assertEqual(summary['next_sequence'], 4)
        self.assertEqual(reader.drain_attempts, 1)

    def test_drain_counts_overwrite_inside_the_frozen_window(self):
        reader = M.RingReader()
        reader.poll(Reads((1, 1, 1), buffer({1: record(1)})), 0)
        reader.freeze(HeaderReads((3, 3, 3)), 0)
        later = buffer({seq: record(seq) for seq in range(90, 601)})
        emitted = reader.drain(Reads((600, 600, 600), later), 0, 3,
                               deadline=time.monotonic() + .05)
        self.assertEqual(emitted[0]['event'], 'gap')
        self.assertEqual(emitted[0]['count'], 2)
        summary = reader.summary()
        self.assertEqual(summary['overwritten'], 2)
        self.assertEqual(summary['incomplete_overwritten'], 0)
        self.assertEqual(summary['end_sequence'], 3)

    def test_drain_deadline_leaves_the_tail_uncollected(self):
        reader = M.RingReader()
        reader.poll(Reads((1, 2, 3), buffer({1: record(1)})), 0)
        reader.freeze(HeaderReads((3, 3, 3)), 0)
        first = buffer({2: record(2), 3: record(3)})
        second = buffer({2: record(2, x=101 * M.Q), 3: record(3)})
        emitted = reader.drain(RepeatingPoll(3, 3, 3, first, second), 0, 3,
                               deadline=time.monotonic() + .03)
        self.assertEqual(emitted, [])
        summary = reader.summary()
        self.assertEqual(summary['final_drain']['status'], 'deadline')
        self.assertEqual(summary['unresolved_incomplete'], 1)
        self.assertEqual(summary['uncollected_at_end'], 2)
        self.assertGreater(summary['incomplete_attempts'], 1)
        self.assertLessEqual(reader.drain_attempts, M.FINAL_DRAIN_MAX_ATTEMPTS)

    def test_drain_read_failure_is_still_an_error(self):
        reader = M.RingReader()
        with self.assertRaisesRegex(RuntimeError, 'ReadProcessMemory'):
            reader.drain(lambda address, length: None, 0, 3,
                         deadline=time.monotonic() + .05)
        self.assertEqual(reader.drain_status, 'error')

    def test_drain_rejects_published_rollback(self):
        reader = M.RingReader()
        with self.assertRaisesRegex(RuntimeError, 'reset/wrap/race'):
            reader.drain(Reads((2, 1, 1), buffer({})), 0, 3,
                         deadline=time.monotonic() + .05)

    def test_drain_stop_preempts_the_tail_read(self):
        reader = M.RingReader()
        emitted = reader.drain(Reads((3, 3, 3), buffer({})), 0, 3,
                               deadline=time.monotonic() + .05,
                               stop=lambda: 'stop_requested')
        self.assertEqual(emitted, [])
        self.assertEqual(reader.drain_status, 'stop_requested')
        self.assertEqual(reader.stats['polls'], 0)

    def test_drain_expired_deadline_never_polls(self):
        reader = M.RingReader()
        reader.next_sequence = 2
        reader.freeze(HeaderReads((3, 3, 3)), 0)

        def unreadable(address, length):
            raise AssertionError('expired deadline must not read')

        emitted = reader.drain(unreadable, 0, 3,
                               deadline=time.monotonic() - .01)
        self.assertEqual(emitted, [])
        self.assertEqual(reader.drain_status, 'deadline')
        self.assertEqual(reader.drain_attempts, 0)
        self.assertEqual(reader.stats['polls'], 0)
        self.assertEqual(reader.summary()['uncollected_at_end'], 2)

    def test_drain_complete_tail_does_not_poll_again(self):
        reader = M.RingReader()
        reader.next_sequence = 4
        reader.previous_published = 3

        def unreadable(address, length):
            raise AssertionError('a complete tail must not read again')

        emitted = reader.drain(unreadable, 0, 3,
                               deadline=time.monotonic() + .05)
        self.assertEqual(emitted, [])
        self.assertEqual(reader.drain_status, 'complete')
        self.assertEqual(reader.drain_attempts, 0)
        self.assertEqual(reader.stats['polls'], 0)

    def test_drain_crossing_deadline_after_collecting_tail_is_not_green(self):
        reader = M.RingReader()
        reader.poll(Reads((1, 2, 3), buffer({1: record(1)})), 0)
        reader.freeze(HeaderReads((3, 3, 3)), 0)
        rows = buffer({seq: record(seq) for seq in (1, 2, 3)})
        base = Reads((3, 3, 3), rows)
        calls = []

        def slow(address, length):
            calls.append(address)
            if len(calls) == 2:
                time.sleep(.02)
            return base(address, length)

        emitted = reader.drain(slow, 0, 3,
                               deadline=time.monotonic() + .005)
        self.assertEqual([row['sequence'] for row in emitted], [2, 3])
        self.assertEqual(reader.drain_status, 'deadline')
        self.assertEqual(reader.drain_attempts, 1)
        summary = reader.summary()
        self.assertEqual(summary['uncollected_at_end'], 0)
        self.assertEqual(summary['stable_records'], 3)
        self.assertEqual(summary['final_drain']['status'], 'deadline')

    def test_invalid_stable_record_becomes_explicit_gap(self):
        reader = M.RingReader()
        rows = buffer({1: record(kind=4)})
        emitted = reader.poll(Reads((1, 1, 1), rows), 0)
        self.assertEqual(emitted[0]['reason'], 'invalid_scalar_record')
        self.assertEqual(reader.summary()['invalid_records'], 1)
        self.assertEqual(reader.summary()['stable_records'], 0)

    def test_output_limit_reserves_end_record(self):
        raw = io.BytesIO()
        out = M.BoundedOutput(raw, 65536)
        while out.emit(dict(event='record', payload='x' * 2000)):
            pass
        self.assertTrue(out.emit(dict(event='end', counters='x' * 12000), final=True))
        self.assertLessEqual(len(raw.getvalue()), 65536)


class RuntimeBindingTests(unittest.TestCase):
    def setUp(self):
        self.header = bytearray(256)
        struct.pack_into('<I', self.header, 28, 0x10000000)
        self.layout = dict(header_probe_bytes=256, image_base_field_offset=28,
                           image_base=0x10000000,
                           header_probe_sha256=hashlib.sha256(self.header).hexdigest())

    def test_preferred_header_is_exact(self):
        self.assertTrue(M.normalized_header_matches(bytes(self.header), 0x78240000, self.layout))

    def test_only_proven_loader_image_base_change_is_normalized(self):
        struct.pack_into('<I', self.header, 28, 0x78240000)
        self.assertTrue(M.normalized_header_matches(bytes(self.header), 0x78240000, self.layout))

    def test_unexplained_image_base_is_rejected(self):
        struct.pack_into('<I', self.header, 28, 0x70000000)
        self.assertFalse(M.normalized_header_matches(bytes(self.header), 0x78240000, self.layout))

    def test_any_other_header_change_is_rejected(self):
        struct.pack_into('<I', self.header, 28, 0x78240000)
        self.header[40] ^= 1
        self.assertFalse(M.normalized_header_matches(bytes(self.header), 0x78240000, self.layout))

    def test_exact_highlow_relocation_preserves_other_code(self):
        code = b'\x90' * 4 + struct.pack('<I', 0x10012340) + b'\x90' * 4
        result, count = M.relocate_executable(code, 0x1000, [(3, 0x1004)], 0x68240000)
        self.assertEqual(result, code[:4] + struct.pack('<I', 0x78252340) + code[8:])
        self.assertEqual(count, 1)

    def test_relocation_wrap_is_x86_arithmetic(self):
        result, _ = M.relocate_executable(struct.pack('<I', 0xfffffff0), 0x1000, [(3, 0x1000)], 32)
        self.assertEqual(struct.unpack('<I', result)[0], 16)

    def test_unsupported_relocation_fails_closed(self):
        with self.assertRaisesRegex(ValueError, 'Unsupported'):
            M.relocate_executable(bytes(16), 0x1000, [(4, 0x1004)], 0)

    def test_cross_section_relocation_fails_closed(self):
        with self.assertRaisesRegex(ValueError, 'Unsupported'):
            M.relocate_executable(bytes(16), 0x1000, [(3, 0x100e)], 0)


class AnalysisTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)

    def tearDown(self):
        self.temp.cleanup()

    def write_capture(self, name, rows, digest='a' * 64, end=True, policy=None, **reader_stats):
        path = self.root / name
        events = [dict(event='start', schema=M.SCHEMA, layout=dict(sha256=digest))]
        if policy is not None:
            events[0]['policy'] = policy
        events.extend(M.decode_record(row) for row in rows)
        if end:
            events.append(dict(event='end', schema=M.SCHEMA, reason='duration_reached',
                               emitted_records=len(rows), reader=reader_stats))
        path.write_text(''.join(json.dumps(row) + '\n' for row in events), encoding='utf-8')
        return path

    def coverage(self):
        rows = []
        for seq in range(1, 9):
            outside = seq in (3, 4)
            stopped = seq >= 7
            rows.append(record(seq, tick=1000 + seq, kind=(seq + 1) % 2,
                               native_x=(160 if outside else 100) * M.Q,
                               x=100 * M.Q + min(seq, 6) * 160,
                               mode=int(outside), mode_changes=0 if seq < 3 else 1 if seq < 5 else 2,
                               moving=int(not stopped), reason=int(stopped)))
        return rows

    def test_no_data_never_passes(self):
        result = M.summarize([self.write_capture('empty.jsonl', [])])
        self.assertEqual(result['status'], 'insufficient_data')
        self.assertIn('draw_records', result['missing_coverage'])

    def test_missing_end_is_incomplete_evidence(self):
        result = M.summarize([self.write_capture('partial.jsonl', self.coverage(), end=False)])
        self.assertEqual(result['status'], 'insufficient_data')

    def test_missing_required_scenarios_never_passes(self):
        result = M.summarize([self.write_capture('inside.jsonl', [record(), record(2, kind=1)])])
        self.assertEqual(result['status'], 'insufficient_data')
        self.assertIn('outside_moving_draws', result['missing_coverage'])

    def test_complete_synthetic_coverage_has_scoped_pass(self):
        result = M.summarize([self.write_capture('all.jsonl', self.coverage())])
        self.assertEqual(result['status'], 'observed_checks_pass')
        self.assertEqual(result['violations'], {})

    def test_known_mode_violation_is_not_hidden_by_other_coverage(self):
        rows = self.coverage()
        rows[1] = record(2, kind=1, mode=1, tick=1002)
        result = M.summarize([self.write_capture('bad.jsonl', rows)])
        self.assertEqual(result['status'], 'failed')
        self.assertGreater(result['violations']['mode_band_mismatch'], 0)

    def sample_coverage(self):
        return self.coverage() + [record(9, tick=1009, kind=1, native_x=160 * M.Q,
                                         mode=0, mode_changes=2)]

    def test_unlabelled_traces_keep_legacy_mode_rule_by_default(self):
        path = self.write_capture('unlabelled.jsonl', self.sample_coverage())
        result = M.summarize([path])
        self.assertEqual(result['policy'], 'legacy-c9')
        self.assertEqual(result['status'], 'failed')
        self.assertEqual(result['violations']['mode_band_mismatch'], 1)
        self.assertEqual(result['files'][0]['policy_source'], 'legacy_default')
        self.assertIsNone(result['files'][0]['recorded_policy'])

    def test_explicit_sample_override_does_not_rewrite_old_trace(self):
        path = self.write_capture('override.jsonl', self.sample_coverage())
        digest = hashlib.sha256(path.read_bytes()).hexdigest()
        result = M.summarize([path], policy='sample-driven')
        self.assertEqual(result['status'], 'observed_checks_pass')
        self.assertEqual(result['policy'], 'sample-driven')
        self.assertEqual(result['policy_override'], 'sample-driven')
        self.assertEqual(result['counts']['sample_driven_outside_mode0_records'], 1)
        self.assertEqual(result['counts']['sample_driven_outside_mode0_draw_records'], 1)
        self.assertEqual(result['files'][0]['policy_source'], 'override')
        self.assertIsNone(result['files'][0]['recorded_policy'])
        self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(), digest)
        self.assertTrue(any('cannot verify each correction startup' in text for text in result['limitations']))

    def test_recorded_sample_policy_selects_new_rule_without_override(self):
        path = self.write_capture('tagged.jsonl', self.sample_coverage(), policy='sample-driven')
        result = M.summarize([path])
        self.assertEqual(result['status'], 'observed_checks_pass')
        self.assertEqual(result['files'][0]['policy_source'], 'metadata')
        self.assertEqual(result['files'][0]['recorded_policy'], 'sample-driven')
        self.assertIsNone(result['policy_override'])
        legacy = M.summarize([path], policy='legacy-c9')
        self.assertEqual(legacy['status'], 'failed')
        self.assertEqual(legacy['files'][0]['recorded_policy'], 'sample-driven')
        self.assertEqual(legacy['files'][0]['policy_source'], 'override')

    def test_sample_policy_still_rejects_inside_correction(self):
        rows = self.coverage() + [record(9, tick=1009, kind=1, mode=1, mode_changes=3)]
        result = M.summarize([self.write_capture('inside-correction.jsonl', rows, policy='sample-driven')])
        self.assertEqual(result['status'], 'failed')
        self.assertEqual(result['violations']['mode_band_mismatch'], 1)

    def test_sample_policy_does_not_relax_stopped_mode_or_fixed_stop(self):
        rows = self.coverage() + [record(9, tick=1009, kind=1, moving=0, reason=1,
                                         native_x=160 * M.Q, mode=0, mode_changes=2, x=102 * M.Q)]
        result = M.summarize([self.write_capture('sample-stop.jsonl', rows, policy='sample-driven')])
        self.assertEqual(result['status'], 'failed')
        self.assertEqual(result['violations']['mode_band_mismatch'], 1)
        self.assertEqual(result['violations']['stopped_position_changed'], 1)

    def test_sample_policy_keeps_spatial_stop_flags_and_speed_ceiling(self):
        path = self.write_capture('sample-spatial.jsonl', [record(1, moving=1, reason=10)], policy='sample-driven')
        self.assertEqual(M.analyze_file(path)['violations']['spatial_stop_invalid_flags'], 1)
        path = self.write_capture('sample-fast.jsonl', [record()], policy='sample-driven')
        # An imported JSONL must be revalidated too, independently of the
        # live writer which already rejects this scalar before emission.
        events = [json.loads(line) for line in path.read_text(encoding='utf-8').splitlines()]
        events[1]['extra_speed'] = 100 * M.Q + 1
        path.write_text(''.join(json.dumps(row) + '\n' for row in events), encoding='utf-8')
        with self.assertRaisesRegex(ValueError, 'scalar ABI'):
            M.analyze_file(path)

    def test_mixed_metadata_policies_do_not_pass_aggregate(self):
        legacy = self.write_capture('legacy.jsonl', self.coverage(), policy='legacy-c9')
        sample = self.write_capture('sample.jsonl', self.coverage(), policy='sample-driven')
        result = M.summarize([legacy, sample])
        self.assertEqual(result['status'], 'insufficient_data')
        self.assertIn('captures_must_share_one_analysis_policy', result['evidence_problems'])
        self.assertIsNone(result['policy'])
        self.assertEqual(M.summarize([legacy, sample], policy='sample-driven')['status'], 'observed_checks_pass')

    def test_unknown_policy_fails_closed_even_with_override(self):
        path = self.write_capture('future-policy.jsonl', self.coverage(), policy='unverified-future')
        with self.assertRaisesRegex(ValueError, 'unsupported recorded policy'):
            M.summarize([path], policy='sample-driven')
        with self.assertRaisesRegex(ValueError, 'Unsupported analysis policy'):
            M.summarize([path], policy='unverified-future')

    def test_summary_cli_exposes_policy_override(self):
        path = self.write_capture('cli.jsonl', self.sample_coverage())
        output = io.StringIO()
        argv = [str(SPEC.origin), '--summarize', str(path), '--policy', 'sample-driven']
        with mock.patch.object(sys, 'argv', argv), mock.patch.object(sys, 'stdout', output):
            self.assertEqual(M.main(), 0)
        self.assertEqual(json.loads(output.getvalue())['policy'], 'sample-driven')

    def test_capture_cli_supplies_default_or_explicit_policy_label(self):
        for policy in (None, 'sample-driven'):
            with self.subTest(policy=policy):
                argv = [str(SPEC.origin), '--pid', '1', '--client-root', str(self.root),
                        '--sha256', 'a' * 64, '--nm', sys.executable, '--output', str(self.root / 'unused.jsonl')]
                if policy:
                    argv += ['--policy', policy]
                with mock.patch.object(sys, 'argv', argv), mock.patch.object(M, 'pinned_layout', return_value={}), \
                        mock.patch.object(M, 'capture') as capture:
                    self.assertEqual(M.main(), 0)
                self.assertEqual(capture.call_args.args[0].policy, policy or 'legacy-c9')
        self.assertFalse((self.root / 'unused.jsonl').exists())

    def test_stopped_cursor_change_is_reported(self):
        rows = self.coverage()
        rows[-1] = record(8, kind=1, tick=1008, moving=0, reason=1,
                          x=102 * M.Q, mode_changes=2)
        result = M.summarize([self.write_capture('stop.jsonl', rows)])
        self.assertEqual(result['status'], 'failed')
        self.assertEqual(result['violations']['stopped_position_changed'], 1)

    def test_quantized_boundary_is_not_declared_wrong(self):
        row = M.decode_record(record(native_x=130 * M.Q))
        self.assertEqual(M.band(row), 'boundary')
        row['native_x'] -= 2
        self.assertEqual(M.band(row), 'within')
        row['native_x'] += 4
        self.assertEqual(M.band(row), 'outside')

    def test_gaps_do_not_pass(self):
        result = M.summarize([self.write_capture('lost.jsonl', self.coverage(), overwritten=2)])
        self.assertEqual(result['status'], 'insufficient_data')

    def test_uncollected_tail_still_fails(self):
        result = M.summarize([self.write_capture('tail.jsonl', self.coverage(),
                                                 uncollected_at_end=2)])
        self.assertEqual(result['status'], 'insufficient_data')
        self.assertTrue(any('uncollected_at_end=2' in item
                            for item in result['evidence_problems']))

    def test_cutoff_fields_do_not_weaken_analysis(self):
        result = M.summarize([self.write_capture(
            'drained.jsonl', self.coverage(), uncollected_at_end=0,
            capture_cutoff=8, end_sequence=8, published_after_cutoff=2,
            final_drain=dict(status='complete', attempts=1, seconds=.01))])
        self.assertEqual(result['status'], 'observed_checks_pass')
        self.assertEqual(result['violations'], {})

    def test_multi_capture_mixed_builds_do_not_pass(self):
        first = self.write_capture('first.jsonl', self.coverage())
        second = self.write_capture('second.jsonl', self.coverage(), digest='b' * 64)
        result = M.summarize([first, second])
        self.assertEqual(result['status'], 'insufficient_data')
        self.assertIn('captures_must_share_one_pinned_module_digest', result['evidence_problems'])

    def test_stop_grace_keeps_native_stop_and_separates_motion_from_expired_freeze(self):
        rows = [record(1, tick=1000), record(2, tick=1001, moving=0, reason=9),
                record(3, tick=1017, kind=1, moving=0, reason=9, x=102 * M.Q),
                record(4, tick=1033, kind=1, moving=0, reason=1, x=104 * M.Q),
                record(5, tick=1049, kind=1, moving=0, reason=1, x=104 * M.Q),
                record(6, tick=1065, kind=1, moving=0, reason=1, x=104 * M.Q)]
        result = M.analyze_file(self.write_capture('grace.jsonl', rows))
        counts = result['counts']
        self.assertEqual(M.decode_record(rows[1])['reason_name'], 'stop_grace')
        self.assertEqual(counts['native_stopped_tick_records'], 1)
        self.assertEqual(counts['native_stopped_draw_records'], 4)
        self.assertEqual(counts['stop_grace_private_motion_draw_pairs'], 1)
        self.assertEqual(counts['stop_grace_private_travel_q_l1'], 2 * M.Q)
        self.assertEqual(counts['post_grace_deadline_frozen_observed_ms'], 32)
        self.assertEqual(result['violations'], {})

    def test_stop_grace_cannot_certify_moving_catchup_or_extra_speed(self):
        for changes in (dict(moving=1), dict(mode=1), dict(extra_speed=M.Q)):
            with self.subTest(changes=changes):
                values = dict(tick=1001, moving=0, reason=9)
                values.update(changes)
                path = self.write_capture('grace-' + next(iter(changes)) + '.jsonl', [record(1, **values)])
                result = M.analyze_file(path)
                self.assertEqual(result['violations']['stop_grace_invalid_flags'], 1)

    def test_missing_stop_boundary_does_not_invent_an_expiry_time(self):
        rows = [record(1, tick=1000, kind=1, moving=0, reason=9),
                record(2, tick=1100, kind=1, moving=0, reason=1),
                record(3, tick=1200, kind=1, moving=0, reason=1)]
        result = M.analyze_file(self.write_capture('unknown-start.jsonl', rows))
        self.assertNotIn('post_grace_deadline_frozen_draw_pairs', result['counts'])

    def test_spatial_stop_and_boundary_keep_native_stop_without_a_deadline(self):
        rows = [record(1, tick=1000), record(2, tick=1001, kind=1, moving=0, reason=10, extra_speed=20 * M.Q),
                record(3, tick=1065, kind=1, moving=0, reason=10, x=110 * M.Q, extra_speed=0),
                record(4, tick=1200, kind=1, moving=0, reason=11, x=130 * M.Q),
                record(5, tick=1300, kind=1, moving=0, reason=11, x=130 * M.Q),
                record(6, tick=1316, kind=1, moving=0, mode=1, reason=0, native_x=200 * M.Q, x=132 * M.Q)]
        result = M.analyze_file(self.write_capture('spatial.jsonl', rows))
        counts = result['counts']
        self.assertEqual(M.decode_record(rows[1])['reason_name'], 'spatial_stop')
        self.assertEqual(M.decode_record(rows[3])['reason_name'], 'stop_boundary')
        self.assertEqual(counts['native_stopped_draw_records'], 5)
        self.assertEqual(counts['native_stopped_correction_draw_records'], 1)
        self.assertEqual(counts['spatial_stop_draw_records'], 2)
        self.assertEqual(counts['stop_boundary_draw_records'], 2)
        self.assertEqual(counts['spatial_stop_private_motion_draw_pairs'], 3)
        self.assertEqual(counts['stop_boundary_frozen_observed_ms'], 100)
        self.assertNotIn('post_grace_deadline_frozen_draw_pairs', counts)
        self.assertEqual(result['violations'], {})

    def test_spatial_stop_flags_reject_native_moving_or_correction_but_allow_extra_speed(self):
        for reason in (10, 11):
            for change in (dict(moving=1), dict(mode=1)):
                with self.subTest(reason=reason, change=change):
                    values = dict(moving=0, reason=reason, extra_speed=80 * M.Q)
                    values.update(change)
                    result = M.analyze_file(self.write_capture(f'spatial-{reason}-{next(iter(change))}.jsonl',
                                                              [record(1, **values)]))
                    self.assertEqual(result['violations']['spatial_stop_invalid_flags'], 1)

    def test_spatial_stop_supplies_native_stop_coverage_without_legacy_stopped_reason(self):
        rows = self.coverage()
        rows[-2] = record(7, tick=1007, kind=0, moving=0, reason=10, mode_changes=2)
        rows[-1] = record(8, tick=1008, kind=1, moving=0, reason=11, mode_changes=2)
        result = M.summarize([self.write_capture('spatial-coverage.jsonl', rows)])
        self.assertEqual(result['status'], 'observed_checks_pass')
        self.assertNotIn('stopped_pairs', result['counts'])
        self.assertEqual(result['counts']['native_stopped_pairs'], 1)

    def test_future_reason_does_not_bypass_fixed_abi_validation(self):
        with self.assertRaises(ValueError):
            M.decode_record(record(reason=12))


class ContextTests(unittest.TestCase):
    def setUp(self):
        self.record = M.decode_record(record())
        self.data = {}
        self.current = 0x80724c
        self.game, self.entity = self.record['game'], self.record['entity']
        self.sprite, self.controller = self.record['sprite'], self.record['controller']
        self.stats, self.members = 0x500000, 0x600000
        self.put(self.current, '<I', self.game)
        self.put(self.controller + 4, '<I', self.entity)
        self.put(self.entity + 0x31c, '<I', self.sprite)
        self.put(self.entity + 0x328, '<H', self.record['id'])
        self.put(self.entity + 0x400, '<I', self.stats)
        self.put(self.stats + 0xe0, '<i', 100 ^ 0x1234)
        self.put(self.game + 0x264c, '<II', self.members, self.members + 4)
        self.put(self.members, '<I', self.entity)
        self.put(self.game + 0x4b48, '<I', 1000)
        self.put(self.controller + 0x3c, '<I', 1)
        self.put(self.controller + 0x1c, '<i', 1)
        self.put(self.controller + 0x14, '<I', 2)
        self.put(self.controller + 0x20, '<B', 2)
        self.put(self.controller + 0x44, '<i', 2)
        self.put(self.entity + 0x338, '<ff', 100, 100)

    def put(self, address, fmt, *values):
        self.data[address] = struct.pack(fmt, *values)

    def read(self, address, length):
        value = self.data.get(address)
        if value is not None:
            assert len(value) == length
        return value

    def context(self, read=None):
        return M.read_context(read or self.read, self.current, self.record)

    def test_context_is_explicitly_asynchronous(self):
        result = self.context()
        self.assertEqual(result['status'], 'sampled_async')
        self.assertEqual(result['context_native_heading'], 2)
        self.assertEqual(result['context_native44'], 2)
        self.assertEqual(result['context_queue_count'], 2)
        self.assertEqual(result['relation'], 'asynchronous_after_diagnostic_record')

    def test_replaced_scene_rejects_context(self):
        self.put(self.current, '<I', 0x700000)
        self.assertEqual(self.context()['status'], 'identity_changed_or_unreadable')

    def test_non_member_rejects_context(self):
        self.put(self.members, '<I', 0x700000)
        self.assertNotEqual(self.context()['status'], 'sampled_async')

    def test_oversized_membership_list_is_not_read(self):
        self.put(self.game + 0x264c, '<II', self.members, self.members + 1028)
        self.assertNotEqual(self.context()['status'], 'sampled_async')

    def test_dead_entity_rejects_context(self):
        self.put(self.stats + 0xe0, '<i', 0 ^ 0x1234)
        self.assertNotEqual(self.context()['status'], 'sampled_async')

    def test_torn_heading_does_not_look_stable(self):
        calls = 0
        def read(address, length):
            nonlocal calls
            if address == self.controller + 0x20:
                calls += 1
                return bytes([calls])
            return self.read(address, length)
        self.assertEqual(self.context(read)['status'], 'unstable_context')

    def test_queue_count_is_double_read_without_reading_nodes(self):
        for count in (0, 1, 2, 0xffffffff):
            self.put(self.controller + 0x14, '<I', count)
            self.assertEqual(self.context()['context_queue_count'], count)
        calls = 0
        def read(address, length):
            nonlocal calls
            if address == self.controller + 0x14:
                calls += 1
                return struct.pack('<I', calls)
            return self.read(address, length)
        self.assertEqual(self.context(read)['status'], 'unstable_context')

    def test_clock_advancing_during_context_is_rejected(self):
        calls = 0
        def read(address, length):
            nonlocal calls
            if address == self.game + 0x4b48:
                calls += 1
                return struct.pack('<I', 1000 + calls)
            return self.read(address, length)
        self.assertEqual(self.context(read)['status'], 'unstable_context')

    def test_old_record_is_not_pretended_current(self):
        self.put(self.game + 0x4b48, '<I', 1251)
        self.assertEqual(self.context()['status'], 'diagnostic_record_not_current')


class TargetContextTests(ContextTests):
    def setUp(self):
        super().setUp()
        self.player, self.player_stats, self.region = 0x700000, 0x710000, 0x730000
        self.put(self.game + 0x4b34, '<I', self.player)
        self.put(self.player + 0x400, '<I', self.player_stats)
        self.put(self.player + 0x31c, '<I', 0x720000)
        self.put(self.player + 0x338, '<ff', 739.2, 300.8)
        self.put(self.player_stats + 0xe0, '<i', 100 ^ 0x1234)
        self.put(self.entity + 0x91c, '<4I', 0, self.region, self.region + 12, self.region + 12)
        self.data[self.region] = bytes((12, 1, 0, 23, 1, 0, 23, 11, 0, 12, 11, 0))

    def target(self, read=None):
        return M.read_target_context(read or self.read, self.current, self.record)

    def test_target_positive_hp_and_inside_region(self):
        result = self.target()
        self.assertEqual(result['status'], 'sampled_async')
        self.assertTrue(result['target_hp_positive'])
        self.assertTrue(result['target_region_contains'])
        self.assertEqual(result['target_grid'], [18, 7])

    def test_target_zero_hp_is_reported(self):
        self.put(self.player_stats + 0xe0, '<i', 0 ^ 0x1234)
        self.assertFalse(self.target()['target_hp_positive'])

    def test_target_outside_region_is_reported(self):
        self.put(self.player + 0x338, '<ff', 820, 500)
        result = self.target()
        self.assertEqual(result['target_grid'], [20, 12])
        self.assertFalse(result['target_region_contains'])

    def test_target_torn_position_is_not_classified(self):
        calls = 0
        def read(address, length):
            nonlocal calls
            if address == self.player + 0x338:
                calls += 1
                return struct.pack('<ff', 700 + calls, 300)
            return self.read(address, length)
        self.assertEqual(self.target(read)['status'], 'unstable_target_context')

    def test_non_rectangular_region_is_explicitly_unclassified(self):
        self.data[self.region] = bytes((12, 1, 0, 23, 1, 0, 20, 11, 0, 12, 11, 0))
        self.assertIsNone(self.target()['target_region_contains'])

    def test_target_unreadable_health_is_not_data(self):
        self.data.pop(self.player_stats + 0xe0)
        self.assertNotEqual(self.target()['status'], 'sampled_async')


class CaptureWire:
    """Single main poll then a frozen final phase for the capture pipeline."""
    def __init__(self, base, address, main_rows, final_rows,
                 final_headers=(3, 3, 3), unstable=None, grow=False,
                 header_probe_bytes=256, freeze_delay=0.0,
                 drain_delay=0.0):
        self.base = base
        self.address = address
        self.main_rows = main_rows
        self.final_rows = final_rows
        self.final_headers = list(final_headers)
        self.unstable = unstable
        self.grow = grow
        self.header_probe_bytes = header_probe_bytes
        self.freeze_delay = freeze_delay
        self.drain_delay = drain_delay
        self.phase = 'main'
        self.main_header = 0
        self.final_header = 0
        self.body = 0
        self.on_freeze = None

    def __call__(self, at, length):
        if at == self.base:
            return bytes(self.header_probe_bytes)
        if at == self.address:
            if self.phase == 'main':
                value = (1, 2, 3)[self.main_header % 3]
                self.main_header += 1
            else:
                index = self.final_header
                if index < 3 and self.freeze_delay:
                    time.sleep(self.freeze_delay)
                self.final_header += 1
                if index < len(self.final_headers):
                    value = self.final_headers[index]
                elif self.grow:
                    value = self.final_headers[-1] + (
                        index - len(self.final_headers) + 1)
                else:
                    value = self.final_headers[-1]
            return M.HEADER.pack(value, *([0] * 7))
        if at == self.address + M.HEADER.size:
            if self.phase == 'main':
                return self.main_rows
            index = self.body
            if index == 0 and self.drain_delay:
                time.sleep(self.drain_delay)
            self.body += 1
            if self.unstable is not None:
                return self.unstable[index % 2]
            return self.final_rows
        raise AssertionError('unexpected diagnostic read at 0x%X' % at)


class CaptureReader(M.RingReader):
    """Mark the fake wire as frozen when capture asks for the cutoff."""
    def freeze(self, read, address):
        read.phase = 'final'
        value = super().freeze(read, address)
        if callable(getattr(read, 'on_freeze', None)):
            read.on_freeze()
        return value


class FakeProcess:
    def __init__(self, root, layout, wire):
        self.path = (root / 'Client.exe').resolve()
        self.created_filetime = 100
        self.layout = layout
        self.base = wire.base
        self.wire = wire
        self.read = wire
        self.alive_flag = True
        self.close = mock.Mock()

    def modules(self):
        return [(Path(self.layout['module']), self.base,
                 self.layout['image_size'])]

    def alive(self):
        return self.alive_flag


class CapturePipelineTests(unittest.TestCase):
    """Exercise capture(), not RingReader directly, with a fake ring wire."""
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        (self.root / 'Client.exe').write_bytes(b'owned fixture, not executed')
        self.module = self.root / 'qqtfeatures.pyd'
        self.module.write_bytes(b'pinned module fixture')
        self.sha = hashlib.sha256(self.module.read_bytes()).hexdigest()
        self.base = 0x20000000
        self.address = self.base + 0x100
        self.layout = dict(
            module=str(self.module), sha256=self.sha, image_size=0x4000,
            header_probe_bytes=256, header_probe_sha256='b' * 64,
            image_base_field_offset=28, image_base=0x10000000,
            symbol=M.SYMBOL, symbol_rva=0x100, header_bytes=M.HEADER.size,
            record_bytes=M.RECORD.size, capacity=M.CAPACITY,
            total_bytes=M.TOTAL_SIZE, q=M.Q, bridge_rvas={})

    def tearDown(self):
        self.temp.cleanup()

    def run_capture(self, wire, reader_class=None, seconds=.02, interval=.1,
                    final_drain_seconds=.05, max_bytes=65536,
                    max_records=1000, stop_file=None,
                    deadline_monotonic=None, on_freeze=None):
        process = FakeProcess(self.root, self.layout, wire)
        if on_freeze is not None:
            wire.on_freeze = lambda: on_freeze(process)
        diagnostics = types.SimpleNamespace(
            WindowsProcess=lambda pid: process, READ_ACCESS=0x10)
        output = self.root / 'capture.jsonl'
        args = types.SimpleNamespace(
            pid=7, client_root=self.root, created_filetime=100,
            output=output, seconds=seconds, interval=interval,
            max_bytes=max_bytes, max_records=max_records, context=False,
            target_context=False, policy='legacy-c9', stop_file=stop_file,
            sha256=self.sha, final_drain_seconds=final_drain_seconds,
            deadline_monotonic=deadline_monotonic)
        with mock.patch.object(M, 'load_diagnostics', return_value=diagnostics), \
                mock.patch.object(M, 'normalized_header_matches', return_value=True), \
                mock.patch.object(M, 'verify_runtime_code', return_value=[]), \
                mock.patch.object(M, 'native_binding', return_value=(0x80724c, [])), \
                mock.patch.object(M, 'RingReader', reader_class or CaptureReader), \
                mock.patch.object(sys, 'stdout', io.StringIO()):
            M.capture(args, self.layout)
        lines = [json.loads(line) for line in
                 output.read_text(encoding='utf-8').splitlines()]
        return args, lines, process

    def rows(self, sequences):
        return buffer({seq: record(seq) for seq in sequences})

    def test_capture_drains_the_last_poll_tail_and_counts_it(self):
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)))
        args, lines, _ = self.run_capture(wire)
        end = lines[-1]
        records = [row for row in lines if row.get('event') == 'record']
        self.assertEqual(end['event'], 'end')
        self.assertEqual(end['reason'], 'duration_reached')
        self.assertEqual(end['emitted_records'], 3)
        self.assertEqual([row['sequence'] for row in records], [1, 2, 3])
        self.assertEqual(end['reader']['final_published'], 3)
        self.assertEqual(end['reader']['capture_cutoff'], 3)
        self.assertEqual(end['reader']['end_sequence'], 3)
        self.assertEqual(end['reader']['published_after_cutoff'], 0)
        self.assertEqual(end['reader']['uncollected_at_end'], 0)
        self.assertEqual(end['final_drain']['status'], 'complete')
        self.assertEqual(end['final_drain']['emitted_records'], 2)

    def test_capture_cutoff_does_not_chase_later_publications(self):
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows(range(1, 7)), grow=True)
        args, lines, _ = self.run_capture(wire)
        end = lines[-1]
        records = [row for row in lines if row.get('event') == 'record']
        self.assertEqual(end['reason'], 'duration_reached')
        self.assertEqual([row['sequence'] for row in records], [1, 2, 3])
        self.assertEqual(end['reader']['final_published'], 6)
        self.assertEqual(end['reader']['capture_cutoff'], 3)
        self.assertEqual(end['reader']['published_after_cutoff'], 3)
        self.assertEqual(end['reader']['uncollected_at_end'], 0)
        self.assertEqual(end['final_drain']['attempts'], 1)
        # Freeze reads three headers; one drain poll reads two bodies. A
        # continuously publishing producer cannot extend that fixed cutoff.
        self.assertEqual(wire.final_header, 6)
        self.assertEqual(wire.body, 2)

    def test_capture_hard_deadline_before_freeze_reads_no_tail(self):
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)))
        args, lines, _ = self.run_capture(
            wire, deadline_monotonic=time.monotonic() - 1.0)
        end = lines[-1]
        self.assertEqual(end['reason'], 'final_drain_deadline')
        self.assertEqual(end['final_drain']['status'], 'deadline')
        self.assertEqual(end['final_drain']['attempts'], 0)
        self.assertIsNone(end['final_drain']['cutoff'])
        self.assertEqual(end['reader']['polls'], 1)
        self.assertEqual(end['reader']['stable_records'], 1)
        self.assertEqual(end['reader']['uncollected_at_end'], 2)
        self.assertEqual(wire.final_header, 0)
        self.assertEqual(wire.body, 0)

    def test_capture_freeze_consuming_budget_prevents_tail_poll(self):
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)), freeze_delay=.01)
        args, lines, _ = self.run_capture(wire, final_drain_seconds=.02)
        end = lines[-1]
        self.assertEqual(end['reason'], 'final_drain_deadline')
        self.assertEqual(end['final_drain']['status'], 'deadline')
        self.assertEqual(end['final_drain']['attempts'], 0)
        self.assertEqual(end['final_drain']['cutoff'], 3)
        self.assertGreaterEqual(end['final_drain']['freeze_seconds'], .025)
        self.assertEqual(end['reader']['stable_records'], 1)
        self.assertEqual(wire.final_header, 3)
        self.assertEqual(wire.body, 0)

    def test_capture_poll_crossing_budget_is_not_green(self):
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)), drain_delay=.06)
        args, lines, _ = self.run_capture(wire, final_drain_seconds=.05)
        end = lines[-1]
        self.assertEqual(end['reason'], 'final_drain_deadline')
        self.assertEqual(end['final_drain']['status'], 'deadline')
        self.assertEqual(end['final_drain']['attempts'], 1)
        self.assertEqual(end['reader']['stable_records'], 3)
        self.assertEqual(end['reader']['uncollected_at_end'], 0)
        self.assertEqual(end['emitted_records'], 3)
        self.assertNotEqual(end['reason'], 'duration_reached')

    def test_capture_unstable_tail_stops_at_the_drain_deadline(self):
        stable = self.rows((1, 2, 3))
        first = self.rows((1, 2, 3))
        second = buffer({1: record(1), 2: record(2, x=101 * M.Q),
                         3: record(3)})
        wire = CaptureWire(self.base, self.address, stable, stable,
                           unstable=(first, second))
        args, lines, _ = self.run_capture(wire, final_drain_seconds=.02)
        end = lines[-1]
        self.assertEqual(end['reason'], 'final_drain_deadline')
        self.assertEqual(end['reader']['unresolved_incomplete'], 1)
        self.assertEqual(end['reader']['uncollected_at_end'], 2)
        self.assertEqual(end['final_drain']['status'], 'deadline')

    def test_capture_record_limit_during_drain_is_not_success(self):
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)))
        args, lines, _ = self.run_capture(wire, max_records=2)
        end = lines[-1]
        self.assertEqual(end['reason'], 'output_record_limit')
        self.assertEqual(end['emitted_records'], 2)
        self.assertEqual(end['reader']['stable_records'], 3)
        self.assertEqual(end['final_drain']['emitted_records'], 1)
        self.assertNotEqual(end['reason'], 'duration_reached')

    def test_capture_byte_limit_during_drain_is_not_success(self):
        rows = self.rows(range(1, 201))
        wire = CaptureWire(self.base, self.address, rows, rows,
                           final_headers=(200, 200, 200))
        args, lines, _ = self.run_capture(wire, max_bytes=65536,
                                          final_drain_seconds=.1)
        end = lines[-1]
        self.assertEqual(end['reason'], 'output_byte_limit')
        self.assertLess(end['emitted_records'], 200)
        self.assertEqual(end['reader']['stable_records'], 200)
        self.assertNotEqual(end['reason'], 'duration_reached')

    def test_capture_stop_file_before_drain_prevents_tail_read(self):
        stop_file = self.root / 'STOP'
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)))
        args, lines, _ = self.run_capture(
            wire, stop_file=stop_file,
            on_freeze=lambda process: stop_file.write_text('stop'))
        end = lines[-1]
        self.assertEqual(end['reason'], 'stop_requested')
        self.assertEqual(end['final_drain']['status'], 'stop_requested')
        self.assertEqual(end['final_drain']['attempts'], 0)
        self.assertEqual(end['reader']['uncollected_at_end'], 2)
        self.assertEqual(end['reader']['capture_cutoff'], 3)

    def test_capture_process_exit_before_drain_prevents_tail_read(self):
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)))
        args, lines, _ = self.run_capture(
            wire, on_freeze=lambda process: setattr(process, 'alive_flag', False))
        end = lines[-1]
        self.assertEqual(end['reason'], 'process_exited')
        self.assertEqual(end['final_drain']['status'], 'process_exited')
        self.assertEqual(end['final_drain']['attempts'], 0)

    def test_capture_stop_file_at_start_never_polls(self):
        stop_file = self.root / 'STOP'
        stop_file.write_text('stop')
        wire = CaptureWire(self.base, self.address, self.rows((1, 2, 3)),
                           self.rows((1, 2, 3)))
        args, lines, _ = self.run_capture(wire, stop_file=stop_file)
        end = lines[-1]
        self.assertEqual(end['reason'], 'stop_requested')
        self.assertEqual(end['reader']['polls'], 0)
        self.assertIsNone(end['reader']['capture_cutoff'])

    def test_capture_optional_deadline_caps_the_drain(self):
        stable = self.rows((1, 2, 3))
        first = self.rows((1, 2, 3))
        second = buffer({1: record(1), 2: record(2, x=101 * M.Q),
                         3: record(3)})
        wire = CaptureWire(self.base, self.address, stable, stable,
                           unstable=(first, second))
        args, lines, _ = self.run_capture(
            wire, final_drain_seconds=.2,
            deadline_monotonic=time.monotonic() + .08)
        end = lines[-1]
        self.assertEqual(end['reason'], 'final_drain_deadline')
        self.assertEqual(end['final_drain']['status'], 'deadline')


if __name__ == '__main__':
    unittest.main(verbosity=2)
