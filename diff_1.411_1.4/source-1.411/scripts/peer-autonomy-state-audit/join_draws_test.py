"""Synthetic tests for join_draws.py; no game, process, input or real audit write."""
from __future__ import annotations

import json
from collections import Counter
from pathlib import Path
import sys
import tempfile
import time
import unittest

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))
import join_draws  # noqa: E402


def q10(px):
    return int(round(px * 1024))


def ring_record(seq, kind, identity, epoch, npc_id, tick, x, y, native_x, native_y,
                serial=1, **extra):
    row = {
        'event': 'record', 'sequence': seq, 'kind': kind,
        'identity': identity, 'identity_epoch': epoch, 'scene_generation': epoch,
        'id': npc_id, 'tick': tick, 'x': x, 'y': y,
        'native_x': native_x, 'native_y': native_y, 'serial': serial,
    }
    row.update(extra)
    return row


def internal_row(tok, npc_id, clock, x, y, published=None, native=None,
                 moving=0, authority=0, scene_clock=1000, seconds=None):
    row = {
        'tok': tok, 'id': npc_id, 'clock': clock, 'x': x, 'y': y,
        'moving': moving, 'authorityAgeMs': authority, 'sceneClock': scene_clock,
    }
    if published is not None:
        row['publishedX'], row['publishedY'] = published
    if native is not None:
        row['native'] = {'x': native[0], 'y': native[1]}
    if seconds is not None:
        row['s'] = seconds
    return row


class Case:
    def __init__(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.audit = self.root / 'audit'
        self.ring = self.audit / 'ring' / 'autonomy-records.jsonl'
        self.internal = self.audit / 'internal' / 'samples.jsonl'
        self.out_dir = self.audit / 'fresh'
        self.out = self.out_dir / 'draw-correlation.json'
        for path in (self.ring, self.internal):
            path.parent.mkdir(parents=True, exist_ok=True)
        self.out_dir.mkdir(parents=True, exist_ok=True)

    def write(self, ring_rows, internal_rows):
        self.ring.write_text(''.join(json.dumps(row) + '\n' for row in ring_rows),
                             encoding='utf-8')
        self.internal.write_text(''.join(json.dumps(row) + '\n' for row in internal_rows),
                                 encoding='utf-8')

    def analyze(self, **kwargs):
        return join_draws.analyze(self.ring, self.internal,
                                  audit_root=self.audit, **kwargs)

    def close(self):
        self.temp.cleanup()


class JoinDrawsTest(unittest.TestCase):
    def case(self):
        case = Case()
        self.addCleanup(case.close)
        return case

    def test_kind0_only_is_private_not_continuous(self):
        case = self.case()
        rows = [ring_record(i, 0, 'g1-a1', 1, 30300, 1000 + i * 100,
                            q10(100), q10(200), q10(100), q10(200))
                for i in range(4)]
        samples = [internal_row('tok_a', 30300, 1000 + i * 100,
                                q10(100), q10(200), (q10(100), q10(200)),
                                (100.0, 200.0)) for i in range(4)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertEqual(result['ring']['draw_hold_count'], 0)
        self.assertEqual(result['internal']['hold_count'], 1)
        hold = result['internal']['holds'][0]
        self.assertEqual(hold['classification'], 'private_cursor_hold')
        self.assertEqual(hold['ring_kind1_count'], 0)
        self.assertEqual(hold['association'], 'weak_candidate')
        self.assertFalse(hold['ring_continuous_draw_hold'])

    def test_continuous_kind1_counts_native_move_and_stop(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30301, 1000, q10(100), q10(200), q10(100), q10(200)),
            ring_record(2, 1, 'g1-a1', 1, 30301, 1100, q10(100), q10(200), q10(100), q10(200)),
            ring_record(3, 1, 'g1-a1', 1, 30301, 1200, q10(100), q10(200), q10(110), q10(200)),
            ring_record(4, 1, 'g1-a1', 1, 30301, 1300, q10(100), q10(200), q10(120), q10(200)),
        ]
        samples = [internal_row('tok_a', 30301, 1000 + i * 100,
                                q10(100), q10(200), (q10(100), q10(200)),
                                (100.0, 200.0)) for i in range(4)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertEqual(result['ring']['draw_hold_count'], 1)
        hold = result['ring']['draw_holds'][0]
        self.assertEqual(hold['classification'], 'continuous_draw_hold')
        self.assertEqual(hold['duration_ms'], 300)
        self.assertEqual(hold['native_stopped_ms'], 100)
        self.assertEqual(hold['native_moving_ms'], 200)
        self.assertEqual(hold['native_travel_px'], 20.0)
        self.assertEqual(hold['native_max_step_px'], 10.0)
        internal = result['internal']['holds'][0]
        self.assertEqual(internal['classification'], 'private_cursor_hold')
        self.assertTrue(internal['ring_continuous_draw_hold'])
        self.assertEqual(internal['ring_kind1_count'], 4)

    def test_q10_and_pixel_units(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 1000, q10(1), q10(2), q10(10), q10(20)),
            ring_record(2, 1, 'g1-a1', 1, 30300, 1100, q10(1), q10(2), q10(10), q10(20)),
        ]
        samples = [
            internal_row('tok_a', 30300, 1000, q10(2), q10(3), (q10(2), q10(3)), (10.5, 20.25)),
            internal_row('tok_a', 30300, 1100, q10(2), q10(3), (q10(2), q10(3)), (10.5, 20.25)),
        ]
        case.write(rows, samples)
        result = case.analyze()
        segment = result['ring']['draw_holds'][0]
        self.assertEqual(segment['position_px'], [1.0, 2.0])
        self.assertEqual(segment['native_start_px'], [10.0, 20.0])
        hold = result['internal']['holds'][0]
        self.assertEqual(hold['cursor_px'], [2.0, 3.0])
        self.assertEqual(hold['native_first_px'], [10.5, 20.25])

    def test_same_id_multiple_epoch_is_ambiguous(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 1000, q10(100), q10(100), q10(100), q10(100)),
            ring_record(2, 1, 'g1-a1', 1, 30300, 1100, q10(100), q10(100), q10(100), q10(100)),
            ring_record(3, 1, 'g1-a1', 1, 30300, 1200, q10(100), q10(100), q10(100), q10(100)),
            ring_record(4, 0, 'g1-a2', 2, 30300, 1050, q10(100), q10(100), q10(100), q10(100)),
            ring_record(5, 0, 'g1-a2', 2, 30300, 1150, q10(100), q10(100), q10(100), q10(100)),
        ]
        samples = [internal_row('tok_a', 30300, 1000 + i * 100,
                                q10(100), q10(100), (q10(100), q10(100)),
                                (100.0, 100.0)) for i in range(4)]
        case.write(rows, samples)
        result = case.analyze()
        hold = result['internal']['holds'][0]
        self.assertEqual(hold['association'], 'ambiguous')
        self.assertEqual(len(hold['ring_identity_candidates']), 2)
        self.assertFalse(hold['ring_continuous_draw_hold'])
        self.assertEqual(result['internal']['association_counts']['ambiguous'], 1)

    def test_future_target_context_is_not_used(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 1000, q10(100), q10(100), q10(100), q10(100)),
            ring_record(2, 1, 'g1-a1', 1, 30300, 1100, q10(100), q10(100), q10(100), q10(100)),
            {'event': 'target_context', 'identity': 'g1-a1', 'identity_epoch': 1,
             'scene_generation': 1, 'id': 30300, 'record_tick': 900, 'target_health': 77},
            {'event': 'target_context', 'identity': 'g1-a1', 'identity_epoch': 1,
             'scene_generation': 1, 'id': 30300, 'record_tick': 1400, 'target_health': 0},
        ]
        samples = [internal_row('tok_a', 30300, 1000 + i * 100,
                                q10(100), q10(100), (q10(100), q10(100)),
                                (100.0, 100.0)) for i in range(3)]
        case.write(rows, samples)
        result = case.analyze()
        segment = result['ring']['draw_holds'][0]
        self.assertEqual(segment['local_player_hp'], 77)
        self.assertEqual(segment['target_context_tick'], 900)
        self.assertEqual(segment['target_context_age_ms'], 200)

    def test_gap_and_time_reversal_split(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 1000, q10(100), q10(100), q10(100), q10(100)),
            ring_record(2, 1, 'g1-a1', 1, 30300, 1100, q10(100), q10(100), q10(100), q10(100)),
            {'event': 'gap', 'first_sequence': 3, 'last_sequence': 3},
            ring_record(4, 1, 'g1-a1', 1, 30300, 1200, q10(100), q10(100), q10(100), q10(100)),
            ring_record(5, 1, 'g1-a1', 1, 30300, 1300, q10(100), q10(100), q10(100), q10(100)),
        ]
        samples = [
            internal_row('tok_a', 30300, 1000, q10(100), q10(100), (q10(100), q10(100)), (100.0, 100.0)),
            internal_row('tok_a', 30300, 1100, q10(100), q10(100), (q10(100), q10(100)), (100.0, 100.0)),
            internal_row('tok_a', 30300, 1050, q10(100), q10(100), (q10(100), q10(100)), (100.0, 100.0)),
            internal_row('tok_a', 30300, 1150, q10(100), q10(100), (q10(100), q10(100)), (100.0, 100.0)),
        ]
        case.write(rows, samples)
        result = case.analyze()
        self.assertEqual(result['ring']['draw_hold_count'], 2)
        self.assertEqual(result['internal']['hold_count'], 2)

    def test_missing_fields_are_unknown(self):
        case = self.case()
        rows = [
            {'event': 'record', 'sequence': 1, 'kind': 1, 'identity': 'g1-a1',
             'identity_epoch': 1, 'id': 30300, 'tick': 1000},
            ring_record(2, 1, 'g1-a1', 1, 30300, 1100, q10(100), q10(100), q10(100), q10(100)),
            ring_record(3, 1, 'g1-a1', 1, 30300, 1200, q10(100), q10(100), q10(100), q10(100)),
        ]
        samples = [internal_row('tok_a', 30300, 1000 + i * 100,
                                q10(100), q10(100), None, (100.0, 100.0))
                   for i in range(3)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertGreaterEqual(result['ring']['unknown_records'], 1)
        hold = result['internal']['holds'][0]
        self.assertEqual(hold['published_state'], 'unknown')
        self.assertIsNone(hold['published_q10'])

    def test_input_output_refusals(self):
        case = self.case()
        case.write([], [])
        outside = case.root / 'outside' / 'autonomy-records.jsonl'
        outside.parent.mkdir(parents=True)
        outside.write_text('', encoding='utf-8')
        with self.assertRaises(join_draws.InputError):
            join_draws._resolve_input(outside, join_draws.RING_NAME,
                                      audit_root=case.audit)
        wrong = case.audit / 'ring' / 'other.jsonl'
        wrong.write_text('', encoding='utf-8')
        with self.assertRaises(join_draws.InputError):
            join_draws._resolve_input(wrong, join_draws.RING_NAME,
                                      audit_root=case.audit)
        case.out.write_text('{}', encoding='utf-8')
        with self.assertRaises(join_draws.OutputError):
            join_draws._resolve_output(case.out, (case.ring, case.internal),
                                       audit_root=case.audit)

    def test_limits_and_timeout(self):
        case = self.case()
        case.write([
            ring_record(1, 1, 'g1-a1', 1, 30300, 1000, q10(100), q10(100), q10(100), q10(100)),
            ring_record(2, 1, 'g1-a1', 1, 30300, 1200, q10(100), q10(100), q10(100), q10(100)),
        ], [
            internal_row('tok_a', 30300, 1000, q10(100), q10(100), (q10(100), q10(100)), (100.0, 100.0)),
            internal_row('tok_a', 30300, 1200, q10(100), q10(100), (q10(100), q10(100)), (100.0, 100.0)),
        ])
        with self.assertRaises(join_draws.InputError):
            case.analyze(limits={'max_lines': 1})
        with self.assertRaises(join_draws.InputError):
            case.analyze(limits={'max_bytes': 10})
        with self.assertRaises(join_draws.AnalysisTimeout):
            case.analyze(deadline=time.monotonic() - 1)
        with self.assertRaises(join_draws.OutputError):
            join_draws.write_output(case.out, {'x': 1}, limits={'max_output_bytes': 1})

    def test_no_raw_pointer_or_target_health_dump(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 1000, q10(100), q10(100), q10(100), q10(100),
                        game=111, entity=222, sprite=333, controller=444),
            ring_record(2, 1, 'g1-a1', 1, 30300, 1200, q10(100), q10(100), q10(100), q10(100),
                        game=111, entity=222, sprite=333, controller=444),
            {'event': 'target_context', 'identity': 'g1-a1', 'identity_epoch': 1,
             'scene_generation': 1, 'id': 30300, 'record_tick': 1100, 'target_health': 50},
        ]
        samples = [internal_row('tok_a', 30300, 1000 + i * 100,
                                q10(100), q10(100), (q10(100), q10(100)),
                                (100.0, 100.0)) for i in range(3)]
        case.write(rows, samples)
        text = json.dumps(case.analyze(), ensure_ascii=False)
        for key in ('"entity"', '"sprite"', '"controller"', '"game"', '"target_health"'):
            self.assertNotIn(key, text)
        self.assertIn('local_player_hp', text)

    def test_output_lists_are_capped_at_twenty(self):
        case = self.case()
        rows = []
        samples = []
        for index in range(25):
            start = 1000 + index * 400
            rows.extend([
                ring_record(index * 2 + 1, 1, 'g1-a1', 1, 30300, start,
                            q10(index * 10), q10(100), q10(index * 10), q10(100)),
                ring_record(index * 2 + 2, 1, 'g1-a1', 1, 30300, start + 100,
                            q10(index * 10), q10(100), q10(index * 10), q10(100)),
            ])
            samples.extend([
                internal_row('tok_a', 30300, start, q10(index * 10), q10(100),
                             (q10(index * 10), q10(100)), (index * 10.0, 100.0)),
                internal_row('tok_a', 30300, start + 100, q10(index * 10), q10(100),
                             (q10(index * 10), q10(100)), (index * 10.0, 100.0)),
            ])
        case.write(rows, samples)
        result = case.analyze()
        self.assertEqual(result['ring']['draw_hold_count'], 25)
        self.assertEqual(len(result['ring']['draw_holds']), 20)
        self.assertTrue(result['ring']['draw_holds_truncated'])
        self.assertEqual(result['internal']['hold_count'], 25)
        self.assertEqual(len(result['internal']['holds']), 20)
        self.assertTrue(result['internal']['holds_truncated'])

    def test_file_order_rollback_is_not_sorted(self):
        case = self.case()
        rows = [
            ring_record(2, 1, 'g1-a1', 1, 30300, 100, q10(100), q10(100), q10(100), q10(100)),
            ring_record(1, 1, 'g1-a1', 1, 30300, 0, q10(100), q10(100), q10(100), q10(100)),
            ring_record(3, 1, 'g1-a1', 1, 30300, 200, q10(100), q10(100), q10(100), q10(100)),
        ]
        samples = [internal_row('tok_a', 30300, tick, q10(100), q10(100),
                                (q10(100), q10(100)), (100.0, 100.0))
                   for tick in (0, 100, 200)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertEqual(result['ring']['draw_hold_count'], 0)

    def test_bad_kind1_without_sequence_breaks_segment(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 0, q10(100), q10(100), q10(100), q10(100)),
            {'event': 'record', 'kind': 1, 'identity': 'g1-a1',
             'identity_epoch': 1, 'scene_generation': 1, 'id': 30300,
             'tick': 50, 'x': q10(100), 'y': q10(100),
             'native_x': q10(100), 'native_y': q10(100)},
            ring_record(2, 1, 'g1-a1', 1, 30300, 100, q10(100), q10(100), q10(100), q10(100)),
            ring_record(3, 1, 'g1-a1', 1, 30300, 200, q10(100), q10(100), q10(100), q10(100)),
        ]
        samples = [internal_row('tok_a', 30300, tick, q10(100), q10(100),
                                (q10(100), q10(100)), (100.0, 100.0))
                   for tick in (0, 100, 200)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertGreaterEqual(result['ring']['unknown_records'], 1)
        self.assertEqual(result['ring']['draw_hold_count'], 1)
        hold = result['ring']['draw_holds'][0]
        self.assertEqual(hold['start_tick'], 100)
        self.assertEqual(hold['duration_ms'], 100)

    def test_target_context_requires_same_identity_epoch(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 0, q10(100), q10(100), q10(100), q10(100)),
            ring_record(2, 1, 'g1-a1', 1, 30300, 100, q10(100), q10(100), q10(100), q10(100)),
            ring_record(3, 1, 'g1-a1', 1, 30300, 200, q10(100), q10(100), q10(100), q10(100)),
            {'event': 'target_context', 'identity': 'g1-a1', 'identity_epoch': 1,
             'scene_generation': 1, 'id': 30300, 'record_tick': 0, 'target_health': 300},
            {'event': 'target_context', 'identity': 'g1-a1', 'identity_epoch': 2,
             'scene_generation': 2, 'id': 30300, 'record_tick': 150, 'target_health': 0},
            {'event': 'target_context', 'record_tick': 100, 'target_health': 999},
        ]
        samples = [internal_row('tok_a', 30300, tick, q10(100), q10(100),
                                (q10(100), q10(100)), (100.0, 100.0))
                   for tick in (0, 100, 200)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertEqual(result['ring']['draw_hold_count'], 1)
        segment = result['ring']['draw_holds'][0]
        self.assertEqual(segment['local_player_hp'], 300)
        self.assertEqual(segment['target_context_tick'], 0)
        self.assertEqual(result['target_context']['events'], 2)
        self.assertEqual(result['target_context']['unknown_events'], 1)

    def test_conflicting_epoch_is_unknown(self):
        case = self.case()
        rows = [
            {'event': 'record', 'sequence': 1, 'kind': 1, 'identity': 'g1-a1',
             'identity_epoch': 1, 'scene_generation': 2, 'id': 30300, 'tick': 0,
             'x': q10(100), 'y': q10(100), 'native_x': q10(100), 'native_y': q10(100)},
            {'event': 'record', 'sequence': 2, 'kind': 1, 'identity': 'g1-a1',
             'identity_epoch': 1, 'scene_generation': 2, 'id': 30300, 'tick': 100,
             'x': q10(100), 'y': q10(100), 'native_x': q10(100), 'native_y': q10(100)},
            {'event': 'target_context', 'identity': 'g1-a1', 'identity_epoch': 1,
             'scene_generation': 2, 'id': 30300, 'record_tick': 0, 'target_health': 10},
        ]
        samples = [internal_row('tok_a', 30300, tick, q10(100), q10(100),
                                (q10(100), q10(100)), (100.0, 100.0))
                   for tick in (0, 100)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertGreaterEqual(result['ring']['unknown_records'], 2)
        self.assertEqual(result['ring']['draw_hold_count'], 0)
        self.assertEqual(result['target_context']['events'], 0)
        self.assertEqual(result['target_context']['unknown_events'], 1)

    def test_fixed_audit_root_rejects_other_audit(self):
        case = self.case()
        case.write([], [])
        with self.assertRaises(join_draws.InputError):
            join_draws._resolve_input(case.ring, join_draws.RING_NAME)
        resolved = join_draws._resolve_input(case.ring, join_draws.RING_NAME,
                                            audit_root=case.audit)
        self.assertEqual(resolved, case.ring.resolve())
        with self.assertRaises(join_draws.OutputError):
            join_draws._resolve_output(case.out, (case.ring, case.internal))

    def test_analysis_stage_timeout(self):
        past = time.monotonic() - 1
        with self.assertRaises(join_draws.AnalysisTimeout):
            join_draws._build_ring_segments(
                {'gaps': [], 'draws_by_group': {}, 'barriers': []}, deadline=past)
        with self.assertRaises(join_draws.AnalysisTimeout):
            join_draws._attach_contexts([], [], deadline=past)
        with self.assertRaises(join_draws.AnalysisTimeout):
            join_draws._build_internal_holds(
                {'groups': {}, 'counts': Counter()}, deadline=past)
        with self.assertRaises(join_draws.AnalysisTimeout):
            join_draws._annotate_internal_holds(
                [], {'events_by_id': {}}, [], deadline=past)

    def test_gap_without_range_breaks_segment(self):
        case = self.case()
        rows = [
            ring_record(1, 1, 'g1-a1', 1, 30300, 0, q10(100), q10(100), q10(100), q10(100)),
            ring_record(2, 1, 'g1-a1', 1, 30300, 100, q10(100), q10(100), q10(100), q10(100)),
            {'event': 'gap'},
            ring_record(3, 1, 'g1-a1', 1, 30300, 200, q10(100), q10(100), q10(100), q10(100)),
            ring_record(4, 1, 'g1-a1', 1, 30300, 300, q10(100), q10(100), q10(100), q10(100)),
        ]
        samples = [internal_row('tok_a', 30300, tick, q10(100), q10(100),
                                (q10(100), q10(100)), (100.0, 100.0))
                   for tick in (0, 100, 200, 300)]
        case.write(rows, samples)
        result = case.analyze()
        self.assertGreaterEqual(result['ring']['unknown_records'], 1)
        self.assertEqual(result['ring']['draw_hold_count'], 2)
        durations = sorted(item['duration_ms'] for item in result['ring']['draw_holds'])
        self.assertEqual(durations, [100, 100])


if __name__ == '__main__':
    unittest.main(verbosity=2)
