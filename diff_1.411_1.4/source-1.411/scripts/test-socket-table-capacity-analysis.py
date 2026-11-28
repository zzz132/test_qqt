#!/usr/bin/env python3
"""Offline evidence-boundary tests; no process, network, game or filesystem writes."""
import copy
import importlib.util
import json
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location('capacity_analysis', Path(__file__).with_name('analyze-socket-table-capacity.py'))
analysis = importlib.util.module_from_spec(spec)
spec.loader.exec_module(analysis)
CREATED = str(2**63 + 101)


def attached():
    return {'event': 'reader_attached', 'pid': 123, 'created': CREATED}


def sample(sequence, tick, occupancy=12, released=0, peak=None, refused=0, first=None):
    peak = occupancy if peak is None else peak
    tables = []
    for name, capacity in [('QURTransportHistory', 64), ('SocketGenerations', 256)]:
        seen = peak == capacity
        tables.append({'table': name, 'known': True, 'flags': 3 if seen else 1,
                       'countsUsable': True, 'fresh': True, 'sampledAt': str(tick),
                       'capacity': capacity, 'occupancy': occupancy, 'peak': peak,
                       'releasedSlots': released, 'capacityRefusals': refused if seen else 0,
                       'logicalAdmissionsSinceConstruction': occupancy + released,
                       'firstFullSeen': seen, 'firstFullAt': str(first if first is not None else tick) if seen else None})
    return {'event': 'socket_observation_read', 'pid': 123, 'created': CREATED,
            'sequence': str(sequence), 'observerTickMs': tick + 10, 'scope': 2,
            'sourceSampleTick': str(tick), 'publishedTick': str(tick + 1),
            'status': 'Ok', 'enabled': True, 'stopped': False, 'sequenceState': 'New',
            'isNewSourceSample': True,
            'payloadValidation': 'ValidRSV2', 'countersPresented': True,
            'processAlive': True, 'transportSnapshotValid': True,
            'sourceFresh': True, 'publicationFresh': True,
            'isNewPublication': True, 'capacityTables': tables}


def table(report, name='QURTransportHistory', run=0):
    return report['readerRuns'][run]['tables'][name]


def intervals(report, name='QURTransportHistory'):
    return sum(item['intervals'] for item in table(report, name)['segments'])


class CapacityAnalysisTest(unittest.TestCase):
    def test_growth_uses_independent_table_time(self):
        second = sample(2, 2000, 20)
        second['capacityTables'][1]['sampledAt'] = '1500'
        result = analysis.analyze_records([attached(), sample(1, 1000), second])
        self.assertEqual(result['status'], 'CAPACITY_INTERVALS_AVAILABLE')
        q, g = [table(result, name)['segments'][0] for name in analysis.TABLES]
        self.assertEqual((q['admittedSlots'], q['releasedSlots'], q['netOccupancyChange']), (8, 0, 8))
        self.assertEqual((q['admissionsPerSecond'], g['admissionsPerSecond']), (8, 16))

    def test_same_handle_replacement_is_admission_and_release_not_net_growth(self):
        result = analysis.analyze_records([attached(), sample(1, 1000), sample(2, 2000, released=1)])
        segment = table(result)['segments'][0]
        self.assertEqual((segment['admittedSlots'], segment['releasedSlots'], segment['netOccupancyChange']), (1, 1, 0))

    def test_release_can_make_net_growth_negative_without_negative_admission(self):
        result = analysis.analyze_records([attached(), sample(1, 1000), sample(2, 2000, 2, 10, peak=12)])
        segment = table(result)['segments'][0]
        self.assertEqual((segment['admittedSlots'], segment['releasedSlots'], segment['netOccupancyChange']), (0, 10, -10))

    def test_unknown_breaks_only_its_table_and_does_not_become_zero(self):
        unknown = sample(2, 2000)
        unknown['capacityTables'][0].update(known=False, countsUsable=False, fresh=None, occupancy=None)
        result = analysis.analyze_records([attached(), sample(1, 1000), unknown, sample(3, 3000)])
        self.assertEqual(intervals(result), 0)
        self.assertEqual(intervals(result, 'SocketGenerations'), 2)
        self.assertEqual(table(result)['maxObservedOccupancy'], 12)

    def test_stale_breaks_both_tables(self):
        stale = sample(2, 2000)
        stale['sourceFresh'] = False
        result = analysis.analyze_records([attached(), sample(1, 1000), stale, sample(3, 3000)])
        self.assertEqual(result['intervals'], 0)
        self.assertEqual(table(result)['issues']['UnavailableOrStaleSnapshotGap'], 1)

    def test_repeated_publication_is_not_an_extra_sample_or_interval(self):
        first = sample(1, 1000)
        repeated = copy.deepcopy(first)
        repeated['observerTickMs'] = 1500
        repeated['isNewPublication'] = False
        repeated.update(countersPresented=False, capacityTables=[], sequenceState='Repeated', isNewSourceSample=False)
        result = analysis.analyze_records([attached(), first, repeated, sample(2, 2000, 13)])
        self.assertEqual(table(result)['validSamples'], 2)
        self.assertEqual(intervals(result), 1)
        self.assertEqual(table(result)['segments'][0]['admissionsPerSecond'], 1)

    def test_hidden_repeat_with_conflicting_publication_time_breaks(self):
        first = sample(1, 1000)
        repeated = copy.deepcopy(first)
        repeated.update(isNewPublication=False, isNewSourceSample=False, countersPresented=False,
                        capacityTables=[], sequenceState='Repeated', publishedTick='1100')
        result = analysis.analyze_records([attached(), first, repeated, sample(2, 2000, 13)])
        self.assertEqual(result['intervals'], 0)

    def test_stale_hidden_repeat_breaks(self):
        first = sample(1, 1000)
        repeated = copy.deepcopy(first)
        repeated.update(isNewPublication=False, isNewSourceSample=False, countersPresented=False,
                        capacityTables=[], sequenceState='Repeated', sourceFresh=False)
        result = analysis.analyze_records([attached(), first, repeated, sample(2, 2000, 13)])
        self.assertEqual(result['intervals'], 0)

    def test_conflicting_repeated_sequence_breaks_continuity(self):
        result = analysis.analyze_records([attached(), sample(1, 1000), sample(1, 1500, 13), sample(2, 2000, 14)])
        self.assertEqual(result['intervals'], 0)
        self.assertEqual(result['readerRuns'][0]['issues']['ConflictingRepeatedSequence'], 1)

    def test_counter_reset_starts_fresh_segment_without_negative_rate(self):
        result = analysis.analyze_records([attached(), sample(1, 1000, released=5),
                                          sample(2, 2000), sample(3, 3000, released=1)])
        segments = table(result)['segments']
        self.assertEqual(len(segments), 2)
        self.assertEqual(segments[0]['intervals'], 0)
        self.assertEqual((segments[1]['intervals'], segments[1]['admittedSlots']), (1, 1))

    def test_new_attachment_never_joins_even_with_identical_process_identity(self):
        result = analysis.analyze_records([attached(), sample(1, 1000), attached(), sample(2, 2000, 60)])
        self.assertEqual(len(result['readerRuns']), 2)
        self.assertEqual(result['intervals'], 0)
        self.assertEqual(result['readerRuns'][1]['created'], CREATED)

    def test_wrong_identity_breaks_continuity(self):
        other = sample(2, 2000)
        other['created'] = str(int(CREATED) + 1)
        result = analysis.analyze_records([attached(), sample(1, 1000), other, sample(3, 3000)])
        self.assertEqual(result['intervals'], 0)

    def test_malformed_json_breaks_continuity(self):
        data = '\n'.join(json.dumps(row) for row in [attached(), sample(1, 1000)])
        data += '\nNOT JSON\n' + json.dumps(sample(2, 2000))
        result = analysis.analyze_bytes(b'\xef\xbb\xbf' + data.encode())
        self.assertEqual(result['invalidJSONLines'], 1)
        self.assertEqual(result['intervals'], 0)

    def test_legacy_payload_has_unknown_capacity_not_zero(self):
        legacy = sample(1, 1000)
        legacy.update(payloadValidation='ValidRSV1', capacityTables=[])
        result = analysis.analyze_records([attached(), legacy])
        self.assertEqual(result['status'], 'NO_USABLE_CAPACITY_INTERVALS')
        self.assertIsNone(table(result)['maxObservedOccupancy'])

    def test_saturation_flag_cannot_be_overridden_by_counts_usable_claim(self):
        bad = sample(2, 2000)
        bad['capacityTables'][0]['flags'] = 7
        result = analysis.analyze_records([attached(), sample(1, 1000), bad])
        self.assertEqual(intervals(result), 0)
        self.assertEqual(table(result)['issues']['UnusableFlags'], 1)

    def test_inconsistent_admission_count_is_not_used(self):
        bad = sample(2, 2000)
        bad['capacityTables'][0]['logicalAdmissionsSinceConstruction'] += 1
        result = analysis.analyze_records([attached(), sample(1, 1000), bad])
        self.assertEqual(intervals(result), 0)

    def test_regressed_clock_cannot_use_old_start_time(self):
        result = analysis.analyze_records([attached(), sample(1, 1000), sample(2, 900), sample(3, 2000, 13)])
        self.assertEqual(len(table(result)['segments']), 2)
        self.assertEqual(intervals(result), 0)
        self.assertEqual(table(result)['issues']['PublicationClockRegressed'], 1)

    def test_header_clock_regression_cannot_hide_behind_increasing_table_tick(self):
        for clock in ['observerTickMs', 'sourceSampleTick', 'publishedTick']:
            with self.subTest(clock=clock):
                first, second = sample(1, 1000), sample(2, 1100)
                first.update(observerTickMs=3000, publishedTick='2000')
                second.update(observerTickMs=3100, publishedTick='2100')
                if clock == 'observerTickMs':
                    second[clock] = 2500
                else:
                    second[clock] = '900' if clock == 'sourceSampleTick' else '1900'
                result = analysis.analyze_records([attached(), first, second])
                self.assertEqual(result['intervals'], 0)

    def test_current_r15_table_capacities_cannot_be_confused_with_diagnostic_rows(self):
        first, second = sample(1, 1000), sample(2, 2000)
        first['capacityTables'][0]['capacity'] = second['capacityTables'][0]['capacity'] = 16
        result = analysis.analyze_records([attached(), first, second])
        self.assertEqual(intervals(result), 0)

    def test_duplicate_table_names_reject_whole_snapshot(self):
        bad = sample(2, 2000)
        bad['capacityTables'][1]['table'] = 'QURTransportHistory'
        result = analysis.analyze_records([attached(), sample(1, 1000), bad, sample(3, 3000)])
        self.assertEqual(result['intervals'], 0)

    def test_first_full_zero_is_valid_but_not_time_to_full(self):
        result = analysis.analyze_records([attached(), sample(1, 1000, 64, peak=64, first=0),
                                          sample(2, 2000, 64, peak=64, first=0)])
        self.assertEqual(table(result)['reportedFirstFullTicks'], ['0'])
        self.assertEqual(table(result)['fullSampleCount'], 2)
        self.assertIsNone(result['firstFullDuration'])

    def test_unattached_and_reader_errors_cannot_create_capacity_interval(self):
        result = analysis.analyze_records([sample(1, 1000), sample(2, 2000, 60),
                                          {'event': 'reader_open_failed', 'status': 'Win32Failure', 'win32Error': 2}])
        self.assertEqual(result['status'], 'NO_USABLE_CAPACITY_INTERVALS')
        self.assertEqual(result['readerRuns'], [])

    def test_nonfinite_json_and_line_budget_are_rejected_or_gapped(self):
        result = analysis.analyze_bytes(b'{"event":NaN}\n')
        self.assertEqual(result['invalidJSONLines'], 1)
        with self.assertRaises(ValueError):
            analysis.analyze_bytes(b'\n' * (analysis.MAX_LINES + 1))
        with self.assertRaises(ValueError):
            analysis.analyze_bytes(b'x' * (analysis.MAX_LINE_BYTES + 1))


if __name__ == '__main__':
    unittest.main(verbosity=2)
