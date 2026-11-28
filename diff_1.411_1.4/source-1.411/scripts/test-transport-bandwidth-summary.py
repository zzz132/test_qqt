import importlib.util
import copy
import json
from pathlib import Path
import tempfile

spec = importlib.util.spec_from_file_location('summary', Path(__file__).with_name('summarize-transport-bandwidth.py'))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
start = module.timestamp('2026-10-11T00:00:00+09:00')
end = module.timestamp('2026-10-11T00:01:00+09:00')
old = dict(time='2026-10-10T15:00:10Z', event='room_peer_udp_multicast_routed_summary', result='target_player_2_packets_100_bytes_10000', message_length=100)
global_report = dict(time='2026-10-10T15:00:10Z', event='room_peer_udp_bandwidth_summary', room_peer_bandwidth=dict(datagrams=200, payload_bytes=20000, input_bytes=10000, window_ms=10000))
sample = dict(time='2026-10-10T15:00:11Z', event='room_peer_udp_routed', message_length=9999999)
with tempfile.TemporaryDirectory() as directory:
    path = Path(directory)/'rotation.jsonl'
    path.write_text('\n'.join(json.dumps(e) for e in [old, global_report, sample, old])+'\n', encoding='utf8')
    result = module.summarize([path, path], start, end)
    assert result['udp_output_payload_bytes'] == 20000
    assert result['udp_output_datagrams'] == 200
    assert result['independent_legacy_view']['payload_bytes'] == 20000
    assert result['duplicate_export_events_ignored'] == 0
    assert result['duplicate_input_paths_ignored'] == 1
    assert result['summary_deduplication']['unique_valid_summary_digests'] == 2
    assert result['global_udp_input_payload_bytes'] == 10000
    assert result['udp_ipv4_udp_estimate_average_mbps'] == 25600*8/60/1e6
    path.write_text(json.dumps(old)+'\n', encoding='utf8')
    result = module.summarize([path], start, end)
    assert result['udp_output_payload_bytes'] == 10000 and result['global_udp_input_payload_bytes'] is None
print('transport summary: repeated input path skipped; same-file repeats retained; old/global not added; sampled lengths ignored')


def summarize_events(events):
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory)/'review.jsonl'
        path.write_text('\n'.join(json.dumps(e) for e in events)+'\n', encoding='utf8')
        return module.summarize([path], start, end)


result = summarize_events([old, old])
assert result['udp_output_payload_bytes'] == 20000 and result['udp_output_datagrams'] == 200
assert result['independent_legacy_view']['events'] == 2 and result['duplicate_export_events_ignored'] == 0
assert result['summary_deduplication']['selected_summary_occurrences'] == 2
assert result['summary_deduplication']['same_file_repeated_summary_occurrences_observed'] == 1
assert result['udp_whole_interval_payload_bytes'] is None
assert result['udp_query_coverage']['whole_interval_total_status'] == 'unknown'
assert 'concatenated mirror exports' in result['summary_deduplication']['limits']

with tempfile.TemporaryDirectory() as directory:
    short, long = Path(directory)/'original.jsonl', Path(directory)/'mirror.jsonl'
    short.write_text((json.dumps(old)+'\n')*2, encoding='utf8')
    reordered_old = dict(reversed(list(old.items())))
    long.write_text((json.dumps(reordered_old)+'\n')*3, encoding='utf8')
    for paths in ([short, long], [long, short]):
        result = module.summarize(paths, start, end)
        assert result['udp_output_payload_bytes'] == 30000 and result['udp_output_datagrams'] == 300
        assert result['duplicate_export_events_ignored'] == 2 and result['invalid_lines'] == 0
        dedup = result['summary_deduplication']
        assert dedup['input_files_processed'] == 2 and dedup['unique_valid_summary_digests'] == 1
        assert dedup['valid_summary_occurrences_in_distinct_input_files'] == 5
        assert dedup['selected_summary_occurrences'] == 3 and dedup['same_file_repeated_summary_occurrences_observed'] == 3
    result = module.summarize([short, short], start, end)
    assert result['udp_output_payload_bytes'] == 20000
    assert result['duplicate_input_paths_ignored'] == 1 and result['duplicate_export_events_ignored'] == 0

    # Large duplicated unrelated logs neither occupy summary digest storage nor
    # inflate the summary mirror count. Only known valid summaries are tracked.
    short.write_text((json.dumps(sample)+'\n')*1000, encoding='utf8')
    long.write_text((json.dumps(sample)+'\n')*1001, encoding='utf8')
    result = module.summarize([short, long], start, end)
    assert result['udp_output_payload_bytes'] == 0 and result['duplicate_export_events_ignored'] == 0
    assert result['summary_deduplication']['unique_valid_summary_digests'] == 0
    assert result['summary_deduplication']['valid_summary_occurrences_in_distinct_input_files'] == 0
    assert result['invalid_lines'] == 0

    invalid_summary = copy.deepcopy(global_report)
    del invalid_summary['room_peer_bandwidth']['payload_bytes']
    for path in (short, long):
        path.write_text('\n'.join(json.dumps(e) for e in [invalid_summary, invalid_summary, global_report])+'\n', encoding='utf8')
    result = module.summarize([short, long], start, end)
    assert result['invalid_lines'] == 4 and len(result['invalid_records']) == 4
    assert result['udp_output_payload_bytes'] == 20000 and result['global_events'] == 1
    assert result['duplicate_export_events_ignored'] == 1
    assert result['summary_deduplication']['unique_valid_summary_digests'] == 1
    assert result['summary_deduplication']['valid_summary_occurrences_in_distinct_input_files'] == 2
print('transport summary: same-file 2 retained; mirrors 2 vs 3 retain 3 in either order; reordered keys and invalid/unrelated rows handled')


# Missing fields, wrong shapes and wrong numbers must invalidate the entire
# known summary before any of its otherwise valid counters are accumulated.
invalid_cases = [('missing_report', {'time': old['time'], 'event': 'room_peer_udp_bandwidth_summary'}),
                 ('nonobject', []), ('null', None), ('wrong_time', {'time': 1, 'event': 'test'}),
                 ('missing_kind', {'time': old['time']})]
for shape in (None, [], 7):
    invalid = copy.deepcopy(global_report)
    invalid['room_peer_bandwidth'] = shape
    invalid_cases.append(('global_report_shape', invalid))
for key, value in [('datagrams', -1), ('payload_bytes', -1), ('input_bytes', -1),
                   ('datagrams', True), ('datagrams', '100'), ('datagrams', 1.5),
                   ('payload_bytes', float('nan')), ('input_bytes', float('inf')),
                   ('datagrams', 1 << 64), ('window_ms', 0), ('window_ms', None),
                   ('window_ms', 1 << 64), ('saved_mbps', -0.5), ('payload_mbps', '1.0')]:
    invalid = copy.deepcopy(global_report)
    invalid['room_peer_bandwidth'][key] = value
    invalid_cases.append((key, invalid))
for result_value in (None, 123, 'target_player_2_packets_900_bytes_-1',
                     'target_player_2_packets_900_bytes_'+str(1 << 64)):
    invalid = copy.deepcopy(old)
    invalid['result'] = result_value
    invalid_cases.append(('legacy_result', invalid))
after = copy.deepcopy(global_report)
after['time'] = '2026-10-10T15:00:30Z'
after['room_peer_bandwidth']['payload_bytes'] = 30000
for name, invalid in invalid_cases:
    result = summarize_events([global_report, invalid, after])
    assert result['udp_output_payload_bytes'] == 50000, name
    assert result['udp_output_datagrams'] == 400 and result['global_udp_input_payload_bytes'] == 20000, name
    assert result['global_events'] == 2 and result['invalid_lines'] == 1, name
    assert result['invalid_records'][0]['line'] == 2 and result['invalid_records'][0]['reason'], name
    assert result['udp_query_coverage']['completeness'] == 'incomplete', name
print('transport summary: '+str(len(invalid_cases))+' malformed-record cases skipped atomically; parsing continues')

transport = {'time': old['time'], 'event': 'transport_traffic_summary',
             'transport_traffic': {'start_utc': '2026-10-10T15:00:00Z', 'end_utc': old['time'], 'window_ms': 10000,
                                  'peak_meaning': 'UTC calendar second; first/last may be partial',
                                  'coverage': 'covered socket payload paths',
                                  'lanes': {'adventure_udp_relay': {'output_payload_bytes': 10,
                                           'peak_utc_second_output_payload_bytes': 10, 'size_histogram': [1, 0]}}}}
bad_transport = copy.deepcopy(transport)
bad_transport['time'] = '2026-10-10T15:00:20Z'
bad_transport['transport_traffic']['lanes'] = {
    'adventure_udp_relay': {'output_payload_bytes': 900, 'size_histogram': [1, 2, 3]},
}
result = summarize_events([transport, bad_transport])
lane = result['covered_transport_lanes_separate_view_do_not_add_to_udp']['adventure_udp_relay']
assert lane['output_payload_bytes'] == 10 and lane['size_histogram'] == [1, 0]
assert result['invalid_lines'] == 1 and len(result['transport_report_windows']) == 1
for invalid_lane in (None, [], {'output_payload_bytes': -1}, {'output_payload_bytes': True}, {'size_histogram': [1, -1]}):
    bad_transport = copy.deepcopy(transport)
    bad_transport['time'] = '2026-10-10T15:00:20Z'
    bad_transport['transport_traffic']['lanes']['adventure_udp_relay']['output_payload_bytes'] = 900
    bad_transport['transport_traffic']['lanes']['second_lane'] = invalid_lane
    result = summarize_events([transport, bad_transport])
    lanes = result['covered_transport_lanes_separate_view_do_not_add_to_udp']
    assert list(lanes) == ['adventure_udp_relay'] and lanes['adventure_udp_relay']['output_payload_bytes'] == 10
    assert result['invalid_lines'] == 1
print('transport summary: bad second lanes/histogram versions cannot partially contaminate counters')
for shape in (None, [], {}, {'lanes': None}, {'lanes': []}):
    invalid = dict(time='2026-10-10T15:00:20Z', event='transport_traffic_summary', transport_traffic=shape)
    result = summarize_events([transport, invalid])
    assert result['invalid_lines'] == 1 and len(result['transport_report_windows']) == 1
    assert result['covered_transport_lanes_separate_view_do_not_add_to_udp']['adventure_udp_relay']['output_payload_bytes'] == 10

new_fragment = copy.deepcopy(global_report)
new_fragment['time'] = '2026-10-10T15:00:50Z'
result = summarize_events([old, new_fragment])
coverage = result['udp_query_coverage']
assert coverage['mixed_schema_views_present'] and coverage['completeness'] == 'incomplete'
assert result['udp_output_payload_bytes'] == 20000 and result['independent_legacy_view']['payload_bytes'] == 10000
assert result['udp_whole_interval_payload_bytes'] is None and result['udp_whole_interval_average_mbps'] is None
assert not coverage['whole_interval_total_verified'] and not result['udp_average_values_are_verified_whole_interval_rates']
assert coverage['unknown_intervals'] == [
    {'start_utc': start.isoformat(), 'end_utc': '2026-10-10T15:00:40+00:00'},
    {'start_utc': '2026-10-10T15:00:50+00:00', 'end_utc': end.isoformat()},
]
result = summarize_events([old])
assert result['udp_query_coverage']['completeness'] == 'unknown'
assert result['udp_query_coverage']['unknown_intervals'] == [{'start_utc': start.isoformat(), 'end_utc': end.isoformat()}]
straddling = copy.deepcopy(global_report)
straddling['room_peer_bandwidth']['window_ms'] = 30000
assert summarize_events([straddling])['udp_query_coverage']['selected_global_windows_straddle_query_start']
print('transport summary: mixed fragments/legacy bounds/tails stay unknown; no guessed old window or double counting')

first = copy.deepcopy(transport)
first['transport_traffic']['lanes']['adventure_udp_relay'] = {'output_payload_bytes': 600, 'peak_utc_second_output_payload_bytes': 600}
second = copy.deepcopy(first)
second['time'] = '2026-10-10T15:00:20Z'
second['transport_traffic']['start_utc'] = old['time']
second['transport_traffic']['end_utc'] = second['time']
second['transport_traffic']['lanes']['adventure_udp_relay'] = {'output_payload_bytes': 700, 'peak_utc_second_output_payload_bytes': 700}
result = summarize_events([first, second])
assert result['covered_transport_lanes_separate_view_do_not_add_to_udp']['adventure_udp_relay']['peak_utc_second_output_payload_bytes'] == 700
assert len(result['transport_report_windows']) == 2
assert result['transport_report_windows'][0]['peak_meaning'] == transport['transport_traffic']['peak_meaning']
assert result['transport_report_windows'][0]['start_utc'] == start.isoformat()
assert 'cannot be reconstructed' in result['transport_peak_limits']
print('transport summary: transport windows and original partial-peak qualification preserved')

full_first, full_second = copy.deepcopy(first), copy.deepcopy(second)
utc_second = int(start.timestamp())+10
for index, event in enumerate((full_first, full_second)):
    event['time'] = '2026-10-10T15:00:'+str((index+1)*10)+'.250000Z'
    report = event['transport_traffic']
    report['start_utc'] = '2026-10-10T15:00:'+str(index*10).zfill(2)+'.250000Z'
    report['end_utc'] = event['time']
    lane = report['lanes']['adventure_udp_relay']
    lane['output_writes'] = 1
    report['output_utc_second_bins_complete'] = True
    report['output_utc_second_bins'] = {'adventure_udp_relay': [
        {'utc_second': utc_second, 'output_payload_bytes': lane['output_payload_bytes'], 'output_writes': 1},
    ]}
result = summarize_events([full_first, full_second])
peak = result['transport_recorded_output_utc_second_peaks']['adventure_udp_relay']
assert peak['status'] == 'exact_for_selected_complete_reports' and peak['output_payload_bytes'] == 1300
assert peak['utc_second'] == utc_second and peak['observed_output_writes_in_peak_second'] == 2
assert result['covered_transport_lanes_separate_view_do_not_add_to_udp']['adventure_udp_relay']['peak_utc_second_output_payload_bytes'] == 700
assert result['transport_report_windows'][0]['output_utc_second_bins_complete']
for incomplete in (first, copy.deepcopy(full_first)):
    if 'output_utc_second_bins_complete' in incomplete['transport_traffic']:
        incomplete['transport_traffic']['output_utc_second_bins_complete'] = False
    result = summarize_events([incomplete, full_second])
    assert result['transport_recorded_output_utc_second_peaks']['adventure_udp_relay']['status'] == 'lower_bound'
print('transport summary: complete disjoint same-second bins join 600+700=1300; legacy/incomplete windows remain lower bounds')

with tempfile.TemporaryDirectory() as directory:
    original, mirror = Path(directory)/'all-summary-kinds.jsonl', Path(directory)/'all-summary-kinds-mirror.jsonl'
    kinds = [old, global_report, full_first]
    original.write_text('\n'.join(json.dumps(e) for e in kinds*2)+'\n', encoding='utf8')
    mirror.write_text('\n'.join(json.dumps(e, sort_keys=True) for e in kinds*3)+'\n', encoding='utf8')
    result = module.summarize([original, mirror], start, end)
    assert result['independent_legacy_view']['payload_bytes'] == 30000
    assert result['global_events'] == 3 and result['udp_output_payload_bytes'] == 60000
    assert result['global_udp_input_payload_bytes'] == 30000
    assert result['covered_transport_lanes_separate_view_do_not_add_to_udp']['adventure_udp_relay']['output_payload_bytes'] == 1800
    assert result['duplicate_export_events_ignored'] == 6
    assert result['summary_deduplication']['unique_valid_summary_digests'] == 3
    assert result['summary_deduplication']['selected_summary_occurrences'] == 9
    peak = result['transport_recorded_output_utc_second_peaks']['adventure_udp_relay']
    assert peak['output_payload_bytes'] == 1800 and peak['observed_output_writes_in_peak_second'] == 3
    assert 'same-file repetitions do not prove disjoint physical writes' in peak['scope']
    assert not result['udp_query_coverage']['whole_interval_total_verified']
    assert not result['udp_average_values_are_verified_whole_interval_rates']
    assert result['udp_whole_interval_average_mbps'] is None
print('transport summary: multiplicity applies to all three summary kinds; repeated windows never certify physical uniqueness or full coverage')

invalid_bins = []
for key, value in [('output_utc_second_bins_complete', 1), ('output_utc_second_bins', None),
                   ('output_utc_second_bins', []), ('output_utc_second_bins', {'unknown_lane': []})]:
    invalid = copy.deepcopy(full_first)
    invalid['transport_traffic'][key] = value
    invalid_bins.append(invalid)
for key, value in [('utc_second', True), ('utc_second', 1 << 63), ('output_payload_bytes', -1),
                   ('output_payload_bytes', 601), ('output_writes', '1'), ('output_writes', 2)]:
    invalid = copy.deepcopy(full_first)
    invalid['transport_traffic']['output_utc_second_bins']['adventure_udp_relay'][0][key] = value
    invalid_bins.append(invalid)
for change in ('missing_field', 'duplicate_second', 'too_many_bins', 'numeric_counter_as_list',
               'missing_counter', 'missing_flag', 'missing_bins'):
    invalid = copy.deepcopy(full_first)
    records = invalid['transport_traffic']['output_utc_second_bins']['adventure_udp_relay']
    if change == 'missing_field':
        del records[0]['output_writes']
    elif change == 'duplicate_second':
        records.append(copy.deepcopy(records[0]))
    elif change == 'too_many_bins':
        records[:] = [dict(utc_second=utc_second+i, output_payload_bytes=0, output_writes=0) for i in range(33)]
    elif change == 'numeric_counter_as_list':
        invalid['transport_traffic']['lanes']['adventure_udp_relay']['output_payload_bytes'] = [600]
    elif change == 'missing_counter':
        del invalid['transport_traffic']['lanes']['adventure_udp_relay']['output_writes']
    elif change == 'missing_flag':
        del invalid['transport_traffic']['output_utc_second_bins_complete']
    else:
        del invalid['transport_traffic']['output_utc_second_bins']
    invalid_bins.append(invalid)
for invalid in invalid_bins:
    invalid['time'] = '2026-10-10T15:00:25Z'
    result = summarize_events([full_second, invalid])
    assert result['invalid_lines'] == 1
    assert result['covered_transport_lanes_separate_view_do_not_add_to_udp']['adventure_udp_relay']['output_payload_bytes'] == 700
    assert result['transport_recorded_output_utc_second_peaks']['adventure_udp_relay']['output_payload_bytes'] == 700
    assert len(result['transport_report_windows']) == 1
print('transport summary: '+str(len(invalid_bins))+' malformed/inconsistent second-bin records rejected atomically')

bounded = copy.deepcopy(full_first)
bounded['time'] = '2026-10-10T15:00:45Z'
bounded['transport_traffic'].update(start_utc='2026-10-10T15:00:00Z', end_utc='2026-10-10T15:00:40Z', window_ms=40000)
bounded['transport_traffic']['lanes']['adventure_udp_relay'].update(output_payload_bytes=32, output_writes=32, peak_utc_second_output_payload_bytes=1)
bounded['transport_traffic']['output_utc_second_bins']['adventure_udp_relay'] = [
    dict(utc_second=int(start.timestamp())+i, output_payload_bytes=1, output_writes=1) for i in range(32)
]
result = summarize_events([bounded])
assert result['invalid_lines'] == 0
assert result['transport_recorded_output_utc_second_peaks']['adventure_udp_relay']['status'] == 'exact_for_selected_complete_reports'
assert result['transport_recorded_output_utc_second_peaks']['adventure_udp_relay']['output_payload_bytes'] == 1
print('transport summary: actual 32-slot producer schema accepted without assuming the earlier 11-slot limit')

result = summarize_events([None]*1005)
assert result['invalid_lines'] == 1005 and len(result['invalid_records']) == 1000 and result['invalid_records_omitted'] == 5
print('transport summary: invalid evidence retained with explicit bounded-record omission count')
