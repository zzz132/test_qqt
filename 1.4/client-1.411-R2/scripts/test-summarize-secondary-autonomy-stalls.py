"""Offline tests for distinguishing displayed stalls from native stop/target state."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest


SPEC = importlib.util.spec_from_file_location(
    'autonomy_stalls', Path(__file__).with_name('summarize-secondary-autonomy-stalls.py'))
M = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(M)
C = M.load_capture()


def record(sequence, tick, **changes):
    row = dict.fromkeys(C.NAMES, 0)
    row.update(event='record', sequence=sequence, kind=1, id=20001, serial=1,
               game=0x100000, entity=0x200000, sprite=0x300000, controller=0x400000,
               tick=tick, native_tick=tick, native_x=100 * C.Q, native_y=100 * C.Q,
               x=100 * C.Q, y=100 * C.Q, next_x=140 * C.Q, next_y=100 * C.Q,
               moving=1)
    row.update(changes)
    return row


def target(sequence, tick, hp=100, inside=True):
    return dict(event='target_context', record_sequence=sequence, record_tick=tick,
                id=20001, relation='asynchronous_after_diagnostic_record',
                status='sampled_async', context_game_tick=tick, context_age_ms=0,
                target_xy=[100.0, 100.0], target_grid=[2, 2], target_health=hp,
                target_hp_positive=hp > 0, target_region_contains=inside)


class EvidenceTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)

    def analyze(self, rows):
        path = Path(self.directory.name) / 'sample.jsonl'
        count = sum(row.get('event') == 'record' for row in rows)
        events = [dict(event='start', schema=C.SCHEMA, layout=dict(sha256='a' * 64))]
        events.extend(rows)
        events.append(dict(event='end', schema=C.SCHEMA, reason='duration_reached',
                           emitted_records=count, reader=dict(overwritten=0, invalid_records=0,
                                                             unresolved_incomplete=0,
                                                             uncollected_at_end=0)))
        path.write_text(''.join(json.dumps(row) + '\n' for row in events), encoding='utf-8')
        return M.analyze(path)

    def test_no_path_duration_and_nearest_async_context_preserve_provenance(self):
        result = self.analyze([record(1, 1000, reason=3), record(2, 1040, reason=3),
                               target(2, 1040), record(3, 1080, reason=3),
                               record(4, 1120, x=101 * C.Q)])
        run = result['no_path_groups'][0]['longest_runs'][0]
        self.assertEqual(run['duration_ms'], 120)
        self.assertEqual(run['nearest_target_at_start']['offset_ms'], 40)
        self.assertEqual(run['nearest_target_at_start']['relation'],
                         'asynchronous_after_diagnostic_record')
        self.assertEqual(run['nearest_target_at_start']['association'], 'nearest_async_target_sample')

    def test_intervening_stop_tick_cannot_be_hidden_by_moving_draw_endpoints(self):
        result = self.analyze([record(1, 1000), record(2, 1040, kind=0, moving=0, reason=1),
                               record(3, 1080), record(4, 1120, x=101 * C.Q)])
        counts = result['moving_display'][0]['counts']
        self.assertEqual(counts['excluded_ms'], 80)
        self.assertEqual(counts['eligible_ms'], 40)
        self.assertEqual(counts['longest_stationary_ms'], 0)

    def test_at_target_wait_is_not_a_moving_display_stall(self):
        result = self.analyze([record(1, 1000), record(2, 1100, reason=2),
                               record(3, 1200), record(4, 1300, x=101 * C.Q)])
        output = result['moving_display'][0]
        self.assertEqual(output['excluded_interval_ms']['observed_at_target'], 200)
        self.assertEqual(output['counts']['stationary_runs_at_least_100ms'], 0)

    def test_real_axis_corner_has_complete_window_and_positive_target_association(self):
        result = self.analyze([record(1, 900, x=98 * C.Q), record(2, 1000),
                               record(3, 1020, x=102 * C.Q), target(3, 1020),
                               record(4, 1040, x=102 * C.Q, y=102 * C.Q),
                               record(5, 1140, x=102 * C.Q, y=112 * C.Q)])
        output = result['moving_display'][0]
        self.assertEqual(output['counts']['axis_90_turns'], 1)
        self.assertEqual(output['counts']['fully_eligible_90_turn_windows'], 1)
        self.assertEqual(output['counts']['eligible_turn_windows_near_positive_hp_inside_target'], 1)
        self.assertEqual(output['largest_stationary_turn_windows'][0]['window']['observed_ms'], 200)

    def test_diagonal_chord_does_not_claim_a_single_cardinal_corner(self):
        result = self.analyze([record(1, 1000), record(2, 1010, x=101 * C.Q),
                               record(3, 1020, x=102 * C.Q, y=101 * C.Q),
                               record(4, 1030, x=102 * C.Q, y=102 * C.Q)])
        counts = result['moving_display'][0]['counts']
        self.assertEqual(counts['diagonal_chords'], 1)
        self.assertEqual(counts.get('axis_90_turns', 0), 0)

    def test_reused_game_clock_after_reset_cannot_merge_two_turn_windows(self):
        first = [record(1, 900, x=98 * C.Q), record(2, 1000),
                 record(3, 1020, x=102 * C.Q),
                 record(4, 1040, x=102 * C.Q, y=102 * C.Q),
                 record(5, 1140, x=102 * C.Q, y=112 * C.Q)]
        second = [dict(row, sequence=row['sequence'] + 5) for row in first]
        output = self.analyze(first + second)['moving_display'][0]
        self.assertEqual(output['counts']['axis_90_turns'], 2)
        self.assertEqual(output['counts']['fully_eligible_90_turn_windows'], 2)
        self.assertEqual([turn['window']['observed_ms']
                          for turn in output['largest_stationary_turn_windows']], [200, 200])

    def test_uint32_clock_wrap_preserves_short_continuity(self):
        result = self.analyze([record(1, 0xfffffff0), record(2, 0x10),
                               record(3, 0x30, x=101 * C.Q)])
        counts = result['moving_display'][0]['counts']
        self.assertEqual(counts['longest_stationary_ms'], 32)
        self.assertEqual(counts.get('draw_clock_gaps', 0), 0)

    def test_subpixel_progress_is_not_rounded_into_a_100ms_freeze(self):
        result = self.analyze([record(1, 1000), record(2, 1100, x=100 * C.Q + 1)])
        self.assertEqual(result['moving_display'][0]['counts']['longest_stationary_ms'], 0)

    def test_stationary_100ms_is_reported_without_being_excused_as_a_turn(self):
        result = self.analyze([record(1, 1000), record(2, 1050), record(3, 1100),
                               record(4, 1150, x=101 * C.Q)])
        counts = result['moving_display'][0]['counts']
        self.assertEqual(counts['longest_stationary_ms'], 100)
        self.assertEqual(counts['stationary_runs_at_least_100ms'], 1)

    def test_hp_positive_and_inside_must_be_in_the_same_sample(self):
        result = self.analyze([record(1, 1000), target(1, 1000, inside=False),
                               record(2, 1010), target(2, 1010, hp=0)])
        self.assertEqual(result['status'], 'insufficient_data')
        self.assertIn('no_stable_target_sample_with_positive_HP_and_inside_region_together',
                      result['missing_normal_moving_evidence'])

    def test_capture_gap_does_not_bridge_stationary_or_no_path_runs(self):
        result = self.analyze([record(1, 1000, reason=3), record(2, 1050, reason=3),
                               dict(event='gap', count=1), record(4, 1100, reason=3),
                               record(5, 1150, reason=3)])
        runs = result['no_path_groups'][0]['longest_runs']
        self.assertEqual([run['duration_ms'] for run in runs], [50, 50])
        self.assertEqual(result['moving_display'][0]['counts']['longest_stationary_ms'], 50)
        self.assertEqual(result['status'], 'insufficient_data')

    def test_stop_grace_is_native_stop_and_not_a_normal_moving_turn_sample(self):
        result = self.analyze([record(1, 1000), record(2, 1001, kind=0, moving=0, reason=9),
                               record(3, 1017, moving=0, reason=9, x=102 * C.Q),
                               record(4, 1033, moving=0, reason=1, x=104 * C.Q),
                               record(5, 1049, moving=0, reason=1, x=104 * C.Q)])
        self.assertTrue(result['native_stop_reason_durations'])
        self.assertTrue(result['stop_grace_reason_durations'])
        self.assertEqual(result['native_stop_display_counts']['native_stopped_draw_records'], 3)
        self.assertEqual(result['native_stop_display_counts']['stop_grace_private_motion_draw_pairs'], 1)
        self.assertEqual(result['native_stop_display_counts']['post_grace_deadline_frozen_observed_ms'], 16)
        self.assertEqual(result['moving_display'][0]['counts'].get('eligible_ms', 0), 0)

    def test_spatial_stop_is_native_stop_with_separate_boundary_freeze_and_no_deadline(self):
        result = self.analyze([record(1, 1000), record(2, 1001, kind=0, moving=0, reason=10, extra_speed=80 * C.Q),
                               record(3, 1017, moving=0, reason=10, x=102 * C.Q),
                               record(4, 1081, moving=0, reason=10, x=112 * C.Q),
                               record(5, 1120, moving=0, reason=11, x=130 * C.Q),
                               record(6, 1200, moving=0, reason=11, x=130 * C.Q)])
        self.assertTrue(result['native_stop_reason_durations'])
        self.assertTrue(result['spatial_stop_reason_durations'])
        self.assertTrue(result['stop_boundary_reason_durations'])
        self.assertFalse(result['stop_grace_reason_durations'])
        counts = result['native_stop_display_counts']
        self.assertEqual(counts['native_stopped_draw_records'], 4)
        self.assertEqual(counts['spatial_stop_private_motion_draw_pairs'], 2)
        self.assertEqual(counts['stop_boundary_frozen_observed_ms'], 80)
        self.assertNotIn('post_grace_deadline_frozen_observed_ms', counts)
        self.assertEqual(result['moving_display'][0]['counts'].get('eligible_ms', 0), 0)


if __name__ == '__main__':
    unittest.main(verbosity=2)
