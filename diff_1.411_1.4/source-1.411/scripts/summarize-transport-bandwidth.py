"""Count disjoint UDP summary deltas; never sum sampled message_length.

Supply original rotated JSONL files, with explicit UTC/offset start and end.
Retain repeated summaries within a file; across mirror files retain the largest
occurrence count per canonical summary. Repeated input paths are read once.
This cannot distinguish original repeats from mirrors concatenated in one file,
restore an unreported legacy tail, or prove NIC traffic from payload counters.
Existing byte/rate fields retain observed selected counter values. Exact whole
query totals stay unknown; complete second bins describe selected reports only.
"""
import argparse
import datetime as dt
import hashlib
import json
import math
from pathlib import Path
import re

UINT64_MAX = (1 << 64)-1
INVALID_RECORD_LIMIT = 1000
MAX_SECOND_BINS_PER_LANE = 32
SUMMARY_KINDS = {'room_peer_udp_multicast_routed_summary', 'room_peer_udp_bandwidth_summary',
                 'transport_traffic_summary'}
TRANSPORT_COUNTER_FIELDS = {'input_packets', 'input_payload_bytes', 'output_writes', 'output_payload_bytes',
                            'write_errors', 'repeated_native_outer_sequences', 'audit_retries',
                            'confirmed_offloaded_payload_bytes'}


def timestamp(value):
    if not isinstance(value, str):
        raise ValueError('Timestamp must be a string')
    parsed = dt.datetime.fromisoformat(value.replace('Z', '+00:00'))
    if parsed.tzinfo is None:
        raise ValueError('Timestamp must include timezone')
    return parsed.astimezone(dt.timezone.utc)


def unsigned(value, field):
    if type(value) is not int or not 0 <= value <= UINT64_MAX:
        raise ValueError(field+' must be a uint64 JSON integer')
    return value


def object_value(value, field):
    if not isinstance(value, dict):
        raise ValueError(field+' must be an object')
    return value


def reject_nonfinite(value):
    raise ValueError('Nonfinite JSON number')


def finite_float(value):
    number = float(value)
    if not math.isfinite(number):
        raise ValueError('Nonfinite JSON number')
    return number


def global_delta(event, at):
    report = object_value(event['room_peer_bandwidth'], 'room_peer_bandwidth')
    values = tuple(unsigned(report[key], key) for key in ('datagrams', 'payload_bytes', 'input_bytes', 'window_ms'))
    if not values[3]:
        raise ValueError('window_ms must be positive')
    for key in ('source_datagrams', 'compacted_datagrams', 'route_bytes_saved', 'write_errors'):
        if key in report:
            unsigned(report[key], key)
    for key in ('payload_mbps', 'ipv4_udp_estimate_mbps', 'saved_mbps'):
        if key in report and (type(report[key]) not in (int, float) or not math.isfinite(report[key]) or report[key] < 0):
            raise ValueError(key+' must be a finite nonnegative JSON number')
    window = {'end_utc': at.isoformat(), 'window_ms': values[3],
              'estimated_start_utc': (at-dt.timedelta(milliseconds=values[3])).isoformat(),
              'bounds_source': 'log_time_minus_integer_window_ms', 'bounds_are_exact': False}
    return values, window


def second_bins(report, updates):
    present = 'output_utc_second_bins' in report or 'output_utc_second_bins_complete' in report
    if not present:
        return {}, False
    bins = object_value(report['output_utc_second_bins'], 'output_utc_second_bins')
    complete = report['output_utc_second_bins_complete']
    if type(complete) is not bool:
        raise ValueError('output_utc_second_bins_complete must be a boolean')
    for name, records in bins.items():
        if name not in updates or not isinstance(records, list) or len(records) > MAX_SECOND_BINS_PER_LANE:
            raise ValueError('Invalid bounded second bins for '+name)
        seen_seconds = set()
        for record in records:
            object_value(record, 'second bin')
            second = record['utc_second']
            if type(second) is not int or not -(1 << 63) <= second < (1 << 63) or second in seen_seconds:
                raise ValueError('Invalid or repeated UTC second')
            seen_seconds.add(second)
            unsigned(record['output_payload_bytes'], 'second output_payload_bytes')
            unsigned(record['output_writes'], 'second output_writes')
    for name, lane in updates.items():
        records = bins.get(name, [])
        size = sum(record['output_payload_bytes'] for record in records)
        writes = sum(record['output_writes'] for record in records)
        expected = lane['output_payload_bytes'], lane['output_writes']
        if size > expected[0] or writes > expected[1] or (complete and (size, writes) != expected):
            raise ValueError('Second bins do not match lane counters: '+name)
    return bins, complete


def transport_delta(event, at, accumulated):
    report = object_value(event['transport_traffic'], 'transport_traffic')
    updates = object_value(report['lanes'], 'lanes')
    # Validate every lane before changing any accumulated value. A malformed
    # second lane or histogram version must not leave the first one counted.
    for name, delta in updates.items():
        previous = accumulated.get(name, {})
        object_value(delta, 'lane '+name)
        for key, value in delta.items():
            if isinstance(value, list):
                if not value or key.startswith('peak_') or key in TRANSPORT_COUNTER_FIELDS:
                    raise ValueError('Invalid histogram '+key)
                for count in value:
                    unsigned(count, key)
                if key in previous and (not isinstance(previous[key], list) or len(previous[key]) != len(value)):
                    raise ValueError('Histogram version changed: '+key)
            else:
                unsigned(value, key)
                if key in previous and isinstance(previous[key], list):
                    raise ValueError('Counter shape changed: '+key)
    first, last = report.get('start_utc'), report.get('end_utc')
    if 'start_utc' in report or 'end_utc' in report:
        first, last = timestamp(first), timestamp(last)
        if last <= first:
            raise ValueError('Transport window must have positive duration')
    window_ms = report.get('window_ms')
    if 'window_ms' in report and not unsigned(window_ms, 'window_ms'):
        raise ValueError('window_ms must be positive')
    for key in ('peak_meaning', 'coverage'):
        if key in report and not isinstance(report[key], str):
            raise ValueError(key+' must be a string')
    bins, complete = second_bins(report, updates)
    window = {'log_time_utc': at.isoformat(), 'start_utc': first.isoformat() if first else None,
              'end_utc': last.isoformat() if last else None, 'window_ms': window_ms,
              'peak_meaning': report.get('peak_meaning'), 'coverage': report.get('coverage'),
              'output_utc_second_bins_available': 'output_utc_second_bins' in report,
              'output_utc_second_bins_complete': complete}
    return updates, window, bins, complete


def recorded_second_peaks(lanes, bins, incomplete_windows):
    result = {}
    for name, lane in lanes.items():
        records = bins.get(name, {})
        second = max(records, key=lambda value: records[value][0]) if records else None
        known_peak = records[second][0] if second is not None else 0
        partial_peak = lane.get('peak_utc_second_output_payload_bytes', 0)
        complete = incomplete_windows.get(name, 0) == 0
        peak = known_peak if complete else max(known_peak, partial_peak)
        if peak > known_peak:
            second = None
        result[name] = {
            'status': 'exact_for_selected_complete_reports' if complete else 'lower_bound',
            'output_payload_bytes': peak, 'payload_mbps': peak*8/1e6,
            'utc_second': second, 'incomplete_or_legacy_windows': incomplete_windows.get(name, 0),
            'observed_output_writes_in_peak_second': records[second][1] if second is not None else None,
            'largest_legacy_partial_second_output_payload_bytes': partial_peak,
            'scope': 'accepted selected report occurrences only; retained same-file repetitions do not prove disjoint physical writes; exactness does not certify whole query/NIC traffic or missing rotations',
        }
    return result


def query_coverage(windows, start, end, legacy_events, invalid):
    intervals = []
    for window in windows:
        first, last = max(start, timestamp(window['estimated_start_utc'])), min(end, timestamp(window['end_utc']))
        if first < last:
            intervals.append((first, last))
    merged = []
    for first, last in sorted(intervals):
        if merged and first <= merged[-1][1]:
            merged[-1] = (merged[-1][0], max(last, merged[-1][1]))
        else:
            merged.append((first, last))
    cursor, gaps = start, []
    for first, last in merged:
        if cursor < first:
            gaps.append({'start_utc': cursor.isoformat(), 'end_utc': first.isoformat()})
        cursor = last
    if cursor < end:
        gaps.append({'start_utc': cursor.isoformat(), 'end_utc': end.isoformat()})
    reasons = ['counter_report_selection_does_not_prove_exact_query_packet_coverage']
    if windows:
        reasons.append('global_window_bounds_inferred_from_log_time_and_integer_window_ms')
        if gaps:
            reasons.append('query_intervals_without_selected_global_report_windows')
    if legacy_events:
        reasons.append('legacy_window_starts_and_unreported_tails_unknown')
        if windows:
            reasons.append('independent_legacy_view_excluded_from_global_selection_not_merged')
    if invalid:
        reasons.append('invalid_input_records_present')
    return {
        'completeness': 'incomplete' if invalid or (windows and gaps) or not (windows or legacy_events) else 'unknown',
        'whole_interval_total_status': 'unknown', 'whole_interval_total_verified': False,
        'mixed_schema_views_present': bool(windows and legacy_events),
        'global_report_bounds_are_estimates': bool(windows),
        'estimated_global_covered_intervals': [{'start_utc': a.isoformat(), 'end_utc': b.isoformat()} for a, b in merged],
        'unknown_intervals': gaps,
        'unknown_intervals_meaning': 'no selected global report window estimate; legacy window starts are never inferred; even estimated covered intervals do not certify exact query boundaries',
        'selected_global_windows_straddle_query_start': any(timestamp(w['estimated_start_utc']) < start for w in windows),
        'reasons': reasons,
    }


def summarize(paths, start, end):
    if not isinstance(start, dt.datetime) or not isinstance(end, dt.datetime) or start.tzinfo is None or end.tzinfo is None:
        raise ValueError('Query timestamps must include timezone')
    start, end = start.astimezone(dt.timezone.utc), end.astimezone(dt.timezone.utc)
    if end <= start:
        raise ValueError('End must be after start')
    maximum_counts = {}
    processed_paths = set()
    repeated_paths = valid_occurrences = repeated_file_occurrences = 0
    old_packets = old_bytes = new_packets = new_bytes = input_bytes = 0
    old_events = new_events = duplicates = invalid = 0
    lanes = {}
    covered_windows = []
    transport_windows = []
    output_seconds = {}
    incomplete_second_windows = {}
    invalid_records = []

    def invalid_record(path, line_number, error):
        nonlocal invalid
        invalid += 1
        if len(invalid_records) < INVALID_RECORD_LIMIT:
            invalid_records.append({'path': str(path), 'line': line_number, 'reason': str(error)})

    for path in paths:
        resolved_path = Path(path).resolve()
        if resolved_path in processed_paths:
            repeated_paths += 1
            continue
        processed_paths.add(resolved_path)
        file_counts = {}
        with resolved_path.open(encoding='utf-8-sig') as stream:
            for line_number, line in enumerate(stream, 1):
                try:
                    event = object_value(json.loads(line, parse_constant=reject_nonfinite, parse_float=finite_float), 'event')
                    at = timestamp(event['time'])
                    if not isinstance(event.get('event'), str):
                        raise ValueError('event name must be a string')
                except (ValueError, KeyError, TypeError, OverflowError) as error:
                    invalid_record(path, line_number, error)
                    continue
                if not start <= at < end:
                    continue
                kind = event.get('event')
                if kind not in SUMMARY_KINDS:
                    continue
                try:
                    if kind == 'room_peer_udp_multicast_routed_summary':
                        result = event.get('result')
                        matched = re.fullmatch(r'target_player_\d+_packets_(\d+)_bytes_(\d+)', result) if isinstance(result, str) else None
                        if not matched or any(len(value) > 20 for value in matched.groups()):
                            raise ValueError('Invalid legacy packets_N_bytes_N result')
                        packets_delta = unsigned(int(matched[1]), 'packets')
                        bytes_delta = unsigned(int(matched[2]), 'bytes')
                    elif kind == 'room_peer_udp_bandwidth_summary':
                        values, window = global_delta(event, at)
                    elif kind == 'transport_traffic_summary':
                        updates, window, bins, bins_complete = transport_delta(event, at, lanes)
                except (ValueError, KeyError, TypeError, OverflowError) as error:
                    invalid_record(path, line_number, error)
                    continue
                # Count only fully validated summaries. Unrelated packet logs
                # never enter digest storage, and an invalid occurrence cannot
                # change the per-file or cross-file multiplicity of valid rows.
                digest = hashlib.sha256(json.dumps(event, sort_keys=True, separators=(',', ':'), ensure_ascii=False).encode('utf8')).digest()
                occurrence = file_counts.get(digest, 0)+1
                file_counts[digest] = occurrence
                valid_occurrences += 1
                if occurrence > 1:
                    repeated_file_occurrences += 1
                if occurrence <= maximum_counts.get(digest, 0):
                    duplicates += 1
                    continue
                maximum_counts[digest] = occurrence
                if kind == 'room_peer_udp_multicast_routed_summary':
                    old_packets += packets_delta
                    old_bytes += bytes_delta
                    old_events += 1
                elif kind == 'room_peer_udp_bandwidth_summary':
                    new_packets += values[0]
                    new_bytes += values[1]
                    input_bytes += values[2]
                    new_events += 1
                    covered_windows.append(window)
                elif kind == 'transport_traffic_summary':
                    for name, delta in updates.items():
                        lane = lanes.setdefault(name, {})
                        for key, value in delta.items():
                            if isinstance(value, list):
                                current = lane.setdefault(key, [0]*len(value))
                                for i, count in enumerate(value):
                                    current[i] += count
                            elif key.startswith('peak_'):
                                lane[key] = max(lane.get(key, 0), value)
                            else:
                                lane[key] = lane.get(key, 0)+value
                        if not bins_complete:
                            incomplete_second_windows[name] = incomplete_second_windows.get(name, 0)+1
                        seconds_for_lane = output_seconds.setdefault(name, {})
                        for record in bins.get(name, []):
                            counts = seconds_for_lane.setdefault(record['utc_second'], [0, 0])
                            counts[0] += record['output_payload_bytes']
                            counts[1] += record['output_writes']
                    transport_windows.append(window)
    # Prefer the global per-write increments. The independent old view is
    # reported for checking; differing reporting boundaries prevent a blind
    # equality test and it must NEVER be added to the selected total.
    packets, payload = (new_packets, new_bytes) if new_events else (old_packets, old_bytes)
    seconds = (end-start).total_seconds()
    return {
        'start_utc': start.isoformat(), 'end_utc': end.isoformat(), 'seconds': seconds,
        'udp_selected_source': 'global_per_write' if new_events else 'legacy_per_target_increments',
        'udp_output_payload_bytes': payload, 'udp_output_datagrams': packets,
        'udp_output_payload_GB': payload/1e9, 'udp_output_payload_GiB': payload/(1 << 30),
        'udp_output_payload_average_mbps': payload*8/seconds/1e6,
        'udp_ipv4_udp_estimate_average_mbps': (payload+28*packets)*8/seconds/1e6,
        'udp_average_values_are_verified_whole_interval_rates': False,
        'udp_average_values_meaning': 'observed selected counter bytes divided by requested seconds; may include straddling reports or exclude unreported intervals; not verified whole-interval traffic',
        'udp_whole_interval_payload_bytes': None, 'udp_whole_interval_datagrams': None,
        'udp_whole_interval_average_mbps': None,
        'udp_query_coverage': query_coverage(covered_windows, start, end, old_events, invalid),
        'global_udp_input_payload_bytes': input_bytes if new_events else None,
        'independent_legacy_view': {'events': old_events, 'packets': old_packets, 'payload_bytes': old_bytes},
        'global_events': new_events, 'global_report_windows': covered_windows,
        'covered_transport_lanes_separate_view_do_not_add_to_udp': lanes,
        'transport_report_windows': transport_windows,
        'transport_recorded_output_utc_second_peaks': recorded_second_peaks(lanes, output_seconds, incomplete_second_windows),
        'transport_peak_limits': 'legacy maxima are per-report partial UTC-second counts; exact cross-window peaks cannot be reconstructed from maxima alone. Validated complete second bins can be summed for the same UTC second to give exact recorded peaks for accepted selected report occurrences; retained same-file repetitions do not prove disjoint physical writes; legacy or incomplete windows give lower bounds; missing rotations/query boundaries remain unknown; not instantaneous NIC peaks',
        'duplicate_export_events_ignored': duplicates, 'duplicate_input_paths_ignored': repeated_paths,
        'summary_deduplication': {
            'policy': 'maximum canonical summary multiplicity across distinct input paths; repeated occurrences within one file retained',
            'input_files_processed': len(processed_paths), 'summary_event_kinds': sorted(SUMMARY_KINDS),
            'unique_valid_summary_digests': len(maximum_counts),
            'valid_summary_occurrences_in_distinct_input_files': valid_occurrences,
            'selected_summary_occurrences': sum(maximum_counts.values()),
            'same_file_repeated_summary_occurrences_observed': repeated_file_occurrences,
            'limits': 'identical records within one file cannot distinguish original repeated increments from concatenated mirror exports; repeated report windows do not prove disjoint writes or complete query coverage',
        },
        'invalid_lines': invalid,
        'invalid_records': invalid_records, 'invalid_records_omitted': invalid-len(invalid_records),
        'limits': 'selected summary occurrences are recorded counter deltas; uniqueness/disjointness of identical occurrences within one file is not proven; not a verified total for the requested interval; reporting boundaries can straddle selection; global coverage bounds are estimates; legacy starts/unreported tails/missing rotations unknown; independent old/global views never added; sparse sampled message_length ignored; per-report partial-second peaks cannot reconstruct cross-window peaks; payload+28 excludes link/TCP/TLS/NIC overhead; no production measurements inferred',
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('logs', nargs='+', type=Path)
    parser.add_argument('--from', dest='start', required=True)
    parser.add_argument('--until', dest='end', required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    report = summarize(args.logs, timestamp(args.start), timestamp(args.end))
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf8')
    print('output_payload_bytes='+str(report['udp_output_payload_bytes']))
    print('whole_interval_total=unknown; completeness='+report['udp_query_coverage']['completeness'])


if __name__ == '__main__':
    main()
