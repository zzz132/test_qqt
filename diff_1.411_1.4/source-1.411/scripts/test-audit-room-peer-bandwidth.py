"""Independent known-counter fixtures for QQ堂2's relay audit."""
import gzip
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name('audit-room-peer-bandwidth.py')
spec = importlib.util.spec_from_file_location('qqt2_bandwidth_audit', SCRIPT)
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)
START = audit.timestamp('2026-10-11T00:00:00Z')
END = audit.timestamp('2026-10-11T00:01:00Z')


def old(at='2026-10-11T00:00:10Z', packets=100, payload=10000, target=2):
    return dict(time=at, event=audit.LEGACY,
        result='target_player_%d_packets_%d_bytes_%d' % (target, packets, payload), message_length=999999999)


def new(at='2026-10-11T00:00:10Z', packets=100, payload=10000, ms=10000):
    return dict(time=at, event=audit.GLOBAL, room_peer_bandwidth=dict(
        datagrams=packets, payload_bytes=payload, input_bytes=5000, window_ms=ms))


class AuditTests(unittest.TestCase):
    def setUp(self):
        self.base = (SCRIPT.resolve().parents[1] / 'build' / 'qqt2-bandwidth-audit-tests').resolve()
        self.base.mkdir(parents=True, exist_ok=True)
        self.temporary = tempfile.TemporaryDirectory(prefix='case-', dir=self.base)
        self.directory = Path(self.temporary.name).resolve()
        self.assertTrue(self.directory.is_relative_to(self.base))

    def tearDown(self):
        # Verify the exact disposable path before the TemporaryDirectory cleanup.
        self.assertTrue(self.directory.resolve().is_relative_to(self.base))
        self.temporary.cleanup()

    def write(self, name, events):
        path = self.directory / name
        data = '\n'.join(json.dumps(e, ensure_ascii=False) for e in events) + '\n'
        if path.suffix == '.gz':
            with gzip.open(path, 'wt', encoding='utf8') as stream:
                stream.write(data)
        else:
            path.write_text(data, encoding='utf8')
        return path

    def report(self, *paths, **kwargs):
        return audit.audit(paths, START, END, **kwargs)

    def test_partial_global_does_not_silently_replace_legacy(self):
        path = self.write('mixed.jsonl', [old(payload=60000), new(payload=10000)])
        result = self.report(path)
        self.assertEqual(result['source'], 'legacy')
        self.assertEqual(result['selected_reported_payload_bytes'], 60000)
        self.assertEqual(result['separate_counter_views_do_not_add']['global']['payload_bytes'], 10000)

    def test_global_requires_evidence_and_never_adds_legacy(self):
        path = self.write('mixed.jsonl', [old(payload=60000), new(payload=10000)])
        with self.assertRaisesRegex(ValueError, 'evidence'):
            self.report(path, source='global')
        result = self.report(path, source='global', global_evidence='offline fixture')
        self.assertEqual(result['selected_reported_payload_bytes'], 10000)
        self.assertEqual(result['global_window_coverage']['covered_seconds'], 10)
        self.assertEqual(result['global_window_coverage']['gaps_utc'], [
            ['2026-10-11T00:00:10+00:00', '2026-10-11T00:01:00+00:00']])

    def test_gzip_mirrors_keep_same_file_multiplicity(self):
        events = [old(), old(), old(at='2026-10-11T00:00:20Z', payload=20000)]
        a = self.write('first.jsonl', events)
        b = self.write('mirror.jsonl.gz', events)
        result = self.report(a, b, a)
        self.assertEqual(result['selected_reported_payload_bytes'], 40000)
        self.assertEqual(result['selected_reported_datagrams'], 300)
        self.assertEqual(result['duplicate_export_occurrences_ignored'], 6)

    def test_overlapping_rotations_add_only_new_occurrences(self):
        a = self.write('one.jsonl', [old(), old(target=3)])
        b = self.write('two.jsonl', [old(target=3), old(target=4)])
        result = self.report(a, b)
        self.assertEqual(result['selected_reported_payload_bytes'], 30000)
        self.assertEqual(result['duplicate_export_occurrences_ignored'], 1)

    def test_fanout_already_counted_and_sample_length_ignored(self):
        path = self.write('fanout.jsonl', [old(target=i) for i in range(2, 9)] + [
            dict(time='2026-10-11T00:00:11Z', event='room_peer_udp_routed', message_length=10**15)])
        result = self.report(path)
        self.assertEqual(result['selected_reported_payload_bytes'], 70000)
        self.assertEqual(result['selected_reported_datagrams'], 700)
        self.assertEqual(result['sampled_message_length_events_ignored'], 1)
        self.assertAlmostEqual(result['reported_payload_average_mbps'], 70000 * 8 / 60 / 1e6)
        self.assertAlmostEqual(result['ipv4_udp_estimate_average_mbps'], (70000 + 700*28)*8/60/1e6)

    def test_timezone_and_half_open_legacy_interval(self):
        path = self.write('time.jsonl', [old(at='2026-10-11T09:00:00+09:00'),
            old(at='2026-10-11T00:01:00Z'), old(at='2026-10-10T23:59:59Z')])
        self.assertEqual(self.report(path)['selected_reported_payload_bytes'], 10000)
        with self.assertRaisesRegex(ValueError, 'timezone'):
            audit.timestamp('2026-10-11T00:00:00')

    def test_global_exact_end_included_and_partial_window_not_prorated(self):
        path = self.write('bounds.jsonl', [new(at='2026-10-11T00:00:05Z'),
            new(at='2026-10-11T00:01:00Z'), new(at='2026-10-11T00:01:05Z')])
        result = self.report(path, source='global', global_evidence='offline fixture')
        self.assertEqual(result['selected_reported_payload_bytes'], 10000)
        self.assertEqual(len(result['excluded_boundary_global_windows']), 2)

    def test_global_overlapping_windows_are_flagged(self):
        path = self.write('overlap.jsonl', [new(), new(at='2026-10-11T00:00:15Z')])
        result = self.report(path, source='global', global_evidence='offline fixture')
        self.assertFalse(result['global_windows_nonoverlapping'])
        self.assertEqual(result['global_window_coverage']['covered_seconds'], 15)
        self.assertFalse(result['complete_selected_window_proven'])

    def test_bad_records_rejected_without_using_sample_size(self):
        events = [old(), new(packets=-1), new(payload=True), new(payload=1.5), new(ms=0),
            dict(time='2026-10-11T00:00:10Z', event=audit.LEGACY, result=None, message_length=999999),
            dict(time='bad', event=audit.LEGACY), ['not', 'an', 'object']]
        path = self.write('bad.jsonl', events)
        with path.open('a', encoding='utf8') as stream:
            stream.write('{truncated\n')
        result = self.report(path)
        self.assertEqual(result['selected_reported_payload_bytes'], 10000)
        self.assertEqual(result['invalid_log_lines_or_summaries'], 8)

    def test_empty_logs_do_not_prove_zero_traffic(self):
        result = self.report(self.write('empty.jsonl', []))
        self.assertEqual(result['selected_reported_payload_bytes'], 0)
        self.assertFalse(result['complete_selected_window_proven'])
        self.assertIsNone(result['instantaneous_peak_mbps'])
        self.assertIsNone(result['nic_bytes'])
        self.assertIsNone(result['peer_received_bytes'])

    def test_zero_timestamp_global_fixture_is_invalid_not_bandwidth(self):
        path = self.write('zero-time.jsonl', [new(at='0001-01-01T00:00:00Z')])
        result = self.report(path)
        self.assertEqual(result['invalid_log_lines_or_summaries'], 1)
        self.assertEqual(result['separate_counter_views_do_not_add']['global']['events'], 0)

    def test_cross_hour_global_window_not_guessed_into_hourly_totals(self):
        path = self.write('cross-hour.jsonl', [new(at='2026-10-11T01:00:05Z', ms=10000)])
        result = audit.audit([path], START, audit.timestamp('2026-10-11T02:00:00Z'),
            source='global', global_evidence='offline fixture')
        self.assertEqual(result['selected_reported_payload_bytes'], 10000)
        self.assertEqual(result['hourly_reported_counters_utc'], {})

    def test_units_and_window_peak_are_separate(self):
        path = self.write('units.jsonl', [new(payload=1 << 30)])
        result = self.report(path, source='global', global_evidence='offline fixture')
        self.assertEqual(result['reported_payload_GiB'], 1)
        self.assertEqual(result['reported_payload_GB'], 1.073741824)
        self.assertEqual(result['max_global_report_window_average_mbps'], (1 << 30)*8/10/1e6)
        self.assertIsNone(result['one_second_peak_mbps'])

    def test_input_hashes_and_hourly_attribution(self):
        path = self.write('hour.jsonl', [old()])
        result = self.report(path)
        self.assertEqual(result['inputs'][0]['sha256'], hashlib.sha256(path.read_bytes()).hexdigest())
        hourly = result['hourly_reported_counters_utc']['2026-10-11T00:00:00+00:00']
        self.assertEqual(hourly['payload_bytes'], 10000)
        self.assertEqual(hourly['requested_seconds_in_hour'], 60)

    def test_cli_refuses_to_overwrite_input_or_existing_receipt(self):
        path = self.write('source.jsonl', [old()])
        original = path.read_bytes()
        common = [sys.executable, str(SCRIPT), str(path), '--from', START.isoformat(), '--until', END.isoformat()]
        denied = subprocess.run(common + ['--output', str(path)], capture_output=True)
        self.assertNotEqual(denied.returncode, 0)
        self.assertEqual(path.read_bytes(), original)
        output = self.directory / 'receipt.json'
        success = subprocess.run(common + ['--output', str(output)], capture_output=True)
        self.assertEqual(success.returncode, 0, success.stderr.decode('utf8', errors='replace'))
        self.assertEqual(json.loads(output.read_text(encoding='utf8'))['selected_reported_payload_bytes'], 10000)


if __name__ == '__main__':
    unittest.main(verbosity=2)
