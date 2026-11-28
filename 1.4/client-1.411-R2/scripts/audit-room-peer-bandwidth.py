"""Independent relay-counter audit. Defaults to legacy per-target increments.

JSONL and gzip rotations are read without modifying them. Global per-write
counters require an explicit selection and installation/offline-test evidence;
the two views are never added. Summary times are not packet timestamps.
"""
import argparse
from collections import Counter
import datetime as dt
import gzip
import hashlib
import json
from pathlib import Path
import re

LEGACY = 'room_peer_udp_multicast_routed_summary'
GLOBAL = 'room_peer_udp_bandwidth_summary'
RESULT = re.compile(r'target_player_\d+_packets_(\d+)_bytes_(\d+)')


def timestamp(value):
    if not isinstance(value, str):
        raise ValueError('Timestamp must be a string with an explicit timezone')
    value = dt.datetime.fromisoformat(value.replace('Z', '+00:00'))
    if value.tzinfo is None:
        raise ValueError('Timestamp must include timezone')
    return value.astimezone(dt.timezone.utc)


def nonnegative(value):
    if type(value) is not int or value < 0:
        raise ValueError('Counter must be a nonnegative integer')
    return value


def file_hash(path):
    digest = hashlib.sha256()
    with path.open('rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            digest.update(chunk)
    return digest.hexdigest()


def coverage(windows, start, end):
    cursor, seconds, overlap = start, 0.0, 0
    gaps = []
    for left, right in sorted(windows):
        if left < cursor:
            overlap += 1
        if left > cursor:
            gaps.append([cursor.isoformat(), left.isoformat()])
        if right > cursor:
            seconds += (right - max(left, cursor)).total_seconds()
            cursor = right
    if cursor < end:
        gaps.append([cursor.isoformat(), end.isoformat()])
    return dict(covered_seconds=seconds, gaps_utc=gaps, overlapping_windows=overlap)


def audit(paths, start, end, source='legacy', global_evidence=None):
    if start.tzinfo is None or end.tzinfo is None or end <= start:
        raise ValueError('A nonempty, timezone-aware interval is required')
    start, end = start.astimezone(dt.timezone.utc), end.astimezone(dt.timezone.utc)
    if source not in ('legacy', 'global'):
        raise ValueError('Select legacy or global explicitly')
    if source == 'global' and not global_evidence:
        raise ValueError('Global counters need explicit installation or offline-test evidence')
    seconds = (end - start).total_seconds()
    totals = {name: dict(events=0, packets=0, payload_bytes=0) for name in ('legacy', 'global')}
    seen, duplicates, invalid, ignored_samples = Counter(), 0, 0, 0
    input_files, windows, window_rates = [], [], []
    hourly, boundary_windows = {}, []
    for raw_path in paths:
        path = Path(raw_path).resolve(strict=True)
        input_files.append(dict(path=str(path), sha256=file_hash(path), bytes=path.stat().st_size))
        opener = gzip.open if path.suffix.lower() == '.gz' else open
        # Preserve same-file multiplicity. Mirrored/overlapping exports count
        # the maximum occurrence count, not the sum across input files.
        local = Counter()
        with opener(path, 'rt', encoding='utf-8-sig') as stream:
            for line in stream:
                try:
                    event = json.loads(line)
                    if not isinstance(event, dict):
                        raise ValueError('Log line is not an object')
                    at = timestamp(event['time'])
                except (ValueError, TypeError, KeyError):
                    invalid += 1
                    continue
                kind = event.get('event')
                if kind not in (LEGACY, GLOBAL):
                    if kind == 'room_peer_udp_routed' and start <= at < end:
                        ignored_samples += 1
                    continue
                view = 'legacy' if kind == LEGACY else 'global'
                try:
                    if view == 'legacy':
                        if not start <= at < end:
                            continue
                        value = event.get('result')
                        match = RESULT.fullmatch(value) if isinstance(value, str) else None
                        if match is None:
                            raise ValueError('Invalid legacy result')
                        packets, payload = int(match[1]), int(match[2])
                        left = None
                    else:
                        report = event['room_peer_bandwidth']
                        ms = nonnegative(report['window_ms'])
                        if not ms:
                            raise ValueError('Empty global window')
                        left = at - dt.timedelta(milliseconds=ms)
                        if at <= start or left >= end:
                            continue
                        packets = nonnegative(report['datagrams'])
                        payload = nonnegative(report['payload_bytes'])
                except (ValueError, TypeError, KeyError, OverflowError):
                    invalid += 1
                    continue
                fingerprint = hashlib.sha256(json.dumps(event, sort_keys=True, ensure_ascii=False,
                    separators=(',', ':')).encode('utf8')).digest()
                local[fingerprint] += 1
                if local[fingerprint] <= seen[fingerprint]:
                    duplicates += 1
                    continue
                seen[fingerprint] = local[fingerprint]
                if view == 'global' and (left < start or at > end):
                    boundary_windows.append(dict(start_utc=left.isoformat(), end_utc=at.isoformat(),
                        payload_bytes=payload, packets=packets))
                    continue  # Never prorate a whole summary into an exact wire-time total.
                total = totals[view]
                total['events'] += 1
                total['packets'] += packets
                total['payload_bytes'] += payload
                if view == 'global':
                    windows.append((left, at))
                    window_rates.append(payload * 8 / (at-left).total_seconds() / 1e6)
                if view == source:
                    hour = at.replace(minute=0, second=0, microsecond=0)
                    # Global windows must fit a UTC hour to support an hourly
                    # counter total. An exact hour-end belongs to the prior hour.
                    if view == 'global':
                        hour = left.replace(minute=0, second=0, microsecond=0)
                        if at > hour + dt.timedelta(hours=1):
                            continue
                    key = hour.isoformat()
                    row = hourly.setdefault(key, dict(payload_bytes=0, datagrams=0))
                    row['payload_bytes'] += payload
                    row['datagrams'] += packets
    selected = totals[source]
    for key, row in hourly.items():
        hour = timestamp(key)
        row['requested_seconds_in_hour'] = (min(end, hour+dt.timedelta(hours=1))-max(start, hour)).total_seconds()
        row['reported_payload_average_mbps'] = row['payload_bytes'] * 8 / row['requested_seconds_in_hour'] / 1e6
    global_coverage = coverage(windows, start, end)
    return dict(
        schema='qqt2-relay-audit-v1', source=source, global_evidence_supplied=global_evidence,
        evidence_is_caller_assertion=True, start_utc=start.isoformat(), end_utc=end.isoformat(),
        requested_seconds=seconds, inputs=input_files,
        selected_reported_payload_bytes=selected['payload_bytes'], selected_reported_datagrams=selected['packets'],
        reported_payload_GB=selected['payload_bytes']/1e9, reported_payload_GiB=selected['payload_bytes']/(1 << 30),
        reported_payload_average_mbps=selected['payload_bytes']*8/seconds/1e6,
        ipv4_udp_estimate_average_mbps=(selected['payload_bytes']+28*selected['packets'])*8/seconds/1e6,
        separate_counter_views_do_not_add=totals, global_window_coverage=global_coverage,
        excluded_boundary_global_windows=boundary_windows,
        hourly_reported_counters_utc=hourly,
        max_global_report_window_average_mbps=max(window_rates, default=None),
        instantaneous_peak_mbps=None, one_second_peak_mbps=None, nic_bytes=None, peer_received_bytes=None,
        duplicate_export_occurrences_ignored=duplicates, invalid_log_lines_or_summaries=invalid,
        sampled_message_length_events_ignored=ignored_samples,
        complete_selected_window_proven=False,
        global_windows_nonoverlapping=global_coverage['overlapping_windows'] == 0,
        limitations=[
            'Legacy totals select summary emission times in [start,end), not individual packet times; windows may straddle the boundary.',
            'Legacy reporting gaps and unsent tail counters cannot be reconstructed from these logs; absence of reports is not proof of zero traffic.',
            'Global totals include only fully contained windows; overlapping reports or multiple servers require separate provenance before use.',
            'Hourly legacy totals use report-hour attribution; global windows crossing an hour are not allocated to hourly buckets.',
            'Hour/report-window averages are not one-second or instantaneous peaks. Global and legacy views are independent, never summed.',
            'Fanout copies are already counted. The +28-byte estimate excludes link/tunnel/TCP overhead and is not NIC measurement or player delivery.',
            'Deduplication preserves same-file identical-event multiplicity and ignores mirrored occurrences across files; concatenated mirrors need provenance.',
        ])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('logs', nargs='+', type=Path)
    parser.add_argument('--from', dest='start', required=True)
    parser.add_argument('--until', dest='end', required=True)
    parser.add_argument('--source', choices=('legacy', 'global'), default='legacy')
    parser.add_argument('--global-evidence', help='Installed build receipt or explicit offline-test identity; never inferred by this tool')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    report = audit(args.logs, timestamp(args.start), timestamp(args.end), args.source, args.global_evidence)
    # Candidate reports are new artifacts; never overwrite a raw log or an old receipt.
    with args.output.open('x', encoding='utf8') as stream:
        json.dump(report, stream, ensure_ascii=False, indent=2)
        stream.write('\n')
    print(json.dumps(dict(source=report['source'], bytes=report['selected_reported_payload_bytes'],
        invalid=report['invalid_log_lines_or_summaries'], output=str(args.output)), ensure_ascii=False))


if __name__ == '__main__':
    main()
