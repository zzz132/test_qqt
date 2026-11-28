#!/usr/bin/env python3
"""Offline r15 RSV2 capacity evidence; never opens a process or joins capture files."""

import argparse
from collections import Counter
import hashlib
import json
from pathlib import Path
import sys

TABLES = ('QURTransportHistory', 'SocketGenerations')
EXPECTED_CAPACITY = {'QURTransportHistory': 64, 'SocketGenerations': 256}
MAX_BYTES = 64 * 1024 * 1024
MAX_LINES = 10000
MAX_LINE_BYTES = 1024 * 1024


def uint(value, maximum):
    if isinstance(value, str):
        if not value or not value.isascii() or not value.isdecimal():
            raise ValueError('unsigned integer text required')
        value = int(value)
    if type(value) is not int or not 0 <= value <= maximum:
        raise ValueError('unsigned integer out of bounds')
    return value


def identity(row):
    pid = uint(row.get('pid'), 0xffffffff)
    created = uint(row.get('created'), 0xffffffffffffffff)
    if not pid or not created:
        raise ValueError('complete PID and creation time required')
    return pid, created


def point(table, observer_tick, published_tick):
    if table.get('known') is not True or table.get('countsUsable') is not True or table.get('fresh') is not True:
        raise ValueError('UnknownOrUnusableTable')
    flags = uint(table.get('flags'), 0xffff)
    if flags not in (1, 3):
        raise ValueError('UnusableFlags')
    result = {name: uint(table.get(name), maximum) for name, maximum in (
        ('sampledAt', 0xffffffffffffffff), ('capacity', 0xffff),
        ('occupancy', 0xffff), ('peak', 0xffff),
        ('releasedSlots', 0xffffffff), ('capacityRefusals', 0xffffffff),
        ('logicalAdmissionsSinceConstruction', 0xffffffff + 0xffff))}
    if result['capacity'] != EXPECTED_CAPACITY.get(table.get('table')):
        raise ValueError('CapacityDiffersFromExpectedR15Build')
    if not 0 <= result['occupancy'] <= result['peak'] <= result['capacity'] or not result['capacity']:
        raise ValueError('InvalidCapacityBounds')
    if result['logicalAdmissionsSinceConstruction'] != result['occupancy'] + result['releasedSlots']:
        raise ValueError('InvalidAdmissionAccounting')
    if result['sampledAt'] > min(observer_tick, published_tick):
        raise ValueError('FutureTableSample')
    seen = table.get('firstFullSeen')
    if type(seen) is not bool or seen != (flags == 3) or seen != (result['peak'] == result['capacity']):
        raise ValueError('InvalidFirstFullEvidence')
    first = uint(table.get('firstFullAt'), 0xffffffffffffffff) if seen else None
    if (seen and first > result['sampledAt']) or (not seen and table.get('firstFullAt') is not None):
        raise ValueError('InvalidFirstFullTime')
    if result['capacityRefusals'] and not seen:
        raise ValueError('RefusalWithoutFullEvidence')
    result.update(firstFullSeen=seen, firstFullAt=first)
    return result


def clocks(row):
    values = tuple(uint(row.get(name), 0xffffffffffffffff)
                   for name in ('observerTickMs', 'sourceSampleTick', 'publishedTick'))
    if not values[1] <= values[2] <= values[0]:
        raise ValueError('inconsistent source/publication/observer clocks')
    return values


def new_table():
    return {'validSamples': 0, 'repeatedTableSamples': 0, 'maxObservedOccupancy': None,
            'highestReportedLifetimePeak': None, 'fullSampleCount': 0, 'reportedFirstFullTicks': [],
            'segments': [], 'issues': Counter(), '_last': None}


def reset(run, reason):
    for table in run['tables'].values():
        table['_last'] = None
        table['issues'][reason] += 1


def add_point(table, current):
    previous = table['_last']
    if previous == current:
        table['repeatedTableSamples'] += 1
        return
    reason = None
    if previous:
        if current['sampledAt'] <= previous['sampledAt']:
            reason = 'NonIncreasingTableClock'
        elif current['capacity'] != previous['capacity'] or any(current[key] < previous[key] for key in (
                'releasedSlots', 'capacityRefusals', 'logicalAdmissionsSinceConstruction', 'peak')):
            reason = 'CounterOrCapacityDiscontinuity'
        elif previous['firstFullSeen'] and (not current['firstFullSeen'] or current['firstFullAt'] != previous['firstFullAt']):
            reason = 'FirstFullHistoryDiscontinuity'
    if reason:
        table['issues'][reason] += 1
        previous = None
    if previous is None:
        table['segments'].append({'firstSampledAt': str(current['sampledAt']),
                                  'lastSampledAt': str(current['sampledAt']), 'validSamples': 0,
                                  'intervals': 0, 'observedDurationMs': 0,
                                  'admittedSlots': 0, 'releasedSlots': 0,
                                  'netOccupancyChange': 0, 'capacityRefusals': 0})
    segment = table['segments'][-1]
    if previous:
        segment['intervals'] += 1
        segment['observedDurationMs'] += current['sampledAt'] - previous['sampledAt']
        segment['admittedSlots'] += current['logicalAdmissionsSinceConstruction'] - previous['logicalAdmissionsSinceConstruction']
        segment['releasedSlots'] += current['releasedSlots'] - previous['releasedSlots']
        segment['netOccupancyChange'] += current['occupancy'] - previous['occupancy']
        segment['capacityRefusals'] += current['capacityRefusals'] - previous['capacityRefusals']
    segment['lastSampledAt'] = str(current['sampledAt'])
    segment['validSamples'] += 1
    table['validSamples'] += 1
    table['maxObservedOccupancy'] = max(table['maxObservedOccupancy'] or 0, current['occupancy'])
    table['highestReportedLifetimePeak'] = max(table['highestReportedLifetimePeak'] or 0, current['peak'])
    table['fullSampleCount'] += current['occupancy'] == current['capacity']
    if current['firstFullSeen'] and str(current['firstFullAt']) not in table['reportedFirstFullTicks']:
        table['reportedFirstFullTicks'].append(str(current['firstFullAt']))
    table['_last'] = current


def analyze_records(records):
    runs, issues = [], Counter()
    run = None
    for row in records:
        if not isinstance(row, dict):
            issues['NonObjectRecord'] += 1
            if run:
                reset(run, 'InvalidRecordGap')
            continue
        event = row.get('event')
        if event == 'reader_attached':
            run = None
            try:
                pid, created = identity(row)
            except ValueError:
                issues['InvalidAttachedIdentity'] += 1
                continue
            run = {'readerRun': len(runs) + 1, 'pid': pid, 'created': str(created), 'completed': False,
                   'tables': {name: new_table() for name in TABLES}, 'issues': Counter(),
                   '_identity': (pid, created), '_sequence': None, '_clocks': None, '_stamp': None}
            runs.append(run)
            continue
        if not run:
            issues['OutsideAttachedReaderRun'] += 1
            continue
        try:
            if identity(row) != run['_identity']:
                raise ValueError('identity changed')
        except ValueError:
            reset(run, 'IdentityGap')
            run['issues']['IdentityMismatchOrMissing'] += 1
            continue
        if event == 'reader_complete':
            run['completed'] = True
            run['readerExitCode'] = row.get('exitCode')
            run = None
            continue
        if event != 'socket_observation_read':
            reset(run, 'ReaderErrorOrOtherEventGap')
            run['issues'][str(event or 'MissingEvent')] += 1
            continue
        if (row.get('payloadValidation') != 'ValidRSV2' or row.get('status') != 'Ok' or
                row.get('stopped') is not False or any(row.get(key) is not True for key in (
                    'processAlive', 'transportSnapshotValid', 'sourceFresh', 'publicationFresh', 'enabled'))):
            reset(run, 'UnavailableOrStaleSnapshotGap')
            run['issues']['UnavailableOrStaleSnapshot'] += 1
            continue
        try:
            sequence = uint(row.get('sequence'), 0xffffffffffffffff)
            current_clocks = clocks(row)
            stamp = (*current_clocks[1:], uint(row.get('scope'), 0xffffffffffffffff))
            if not sequence:
                raise ValueError('zero sequence')
        except ValueError:
            reset(run, 'MalformedPublicationClocks')
            run['issues']['MalformedPublicationClocks'] += 1
            continue
        if run['_clocks'] and any(now < old for now, old in zip(current_clocks, run['_clocks'])):
            reset(run, 'PublicationClockRegressed')
            run['_clocks'] = None
            run['issues']['PublicationClockRegressed'] += 1
            continue
        # Actual Reader repeats intentionally omit all counters/tables. They
        # can preserve continuity only when its already-validated publication
        # identity and clocks still match; they never add an interval/sample.
        if (row.get('countersPresented') is False and row.get('isNewPublication') is False and
                row.get('sequenceState') == 'Repeated' and row.get('isNewSourceSample') is False and
                row.get('capacityTables') == []):
            if sequence == run['_sequence'] and stamp == run['_stamp']:
                run['_clocks'] = current_clocks
                run['issues']['RepeatedPublicationIgnored'] += 1
            else:
                reset(run, 'UnmatchedRepeatedPublication')
                run['issues']['UnmatchedRepeatedPublication'] += 1
            continue
        if row.get('countersPresented') is not True:
            reset(run, 'CountersUnavailableGap')
            run['issues']['CountersUnavailable'] += 1
            continue
        try:
            tables = row.get('capacityTables')
            if not isinstance(tables, list) or len(tables) != len(TABLES):
                raise ValueError('invalid table set')
            by_name = {item['table']: item for item in tables if isinstance(item, dict)}
            if set(by_name) != set(TABLES):
                raise ValueError('missing, duplicate or unexpected table')
        except (ValueError, KeyError, TypeError):
            reset(run, 'MalformedSnapshotGap')
            run['issues']['MalformedSnapshot'] += 1
            continue
        if sequence == run['_sequence']:
            reset(run, 'ConflictingRepeatedSequence')
            run['issues']['ConflictingRepeatedSequence'] += 1
            continue
        if run['_sequence'] is not None and sequence < run['_sequence']:
            reset(run, 'SequenceRegressed')
            run['issues']['SequenceRegressed'] += 1
            continue
        if row.get('isNewPublication') is not True or row.get('sequenceState') != 'New':
            reset(run, 'UnconfirmedNewPublication')
            run['issues']['UnconfirmedNewPublication'] += 1
            continue
        run['_sequence'], run['_clocks'], run['_stamp'] = sequence, current_clocks, stamp
        for name in TABLES:
            target = run['tables'][name]
            try:
                sample = point(by_name[name], current_clocks[0], current_clocks[2])
            except (ValueError, TypeError) as error:
                target['_last'] = None
                target['issues'][str(error)] += 1
                continue
            add_point(target, sample)
    intervals = 0
    for item in runs:
        for table in item['tables'].values():
            del table['_last']
            for segment in table['segments']:
                seconds = segment['observedDurationMs'] / 1000
                segment['admissionsPerSecond'] = segment['admittedSlots'] / seconds if seconds else None
                segment['netOccupancyChangePerSecond'] = segment['netOccupancyChange'] / seconds if seconds else None
                intervals += segment['intervals']
            table['issues'] = dict(table['issues'])
        item['issues'] = dict(item['issues'])
        for key in ('_identity', '_sequence', '_clocks', '_stamp'):
            del item[key]
    return {'status': 'CAPACITY_INTERVALS_AVAILABLE' if intervals else 'NO_USABLE_CAPACITY_INTERVALS',
            'readerRuns': runs, 'issues': dict(issues), 'intervals': intervals,
            'meaning': 'Recorded logical slots only; release includes replacement and clear, not just OS close. Intervals are within one attached Reader run and independent table segments.',
            'firstFullDuration': None, 'fieldCause': 'Unknown', 'gameApplication': 'Unknown',
            'limits': ['Files and Reader attachments never joined; discontinuities and Unknown/stale samples break intervals.',
                       'No construction tick: first-full tick is not a time-to-full measurement.',
                       'No inference of packet count, traffic, game rounds, full socket lifetime pin or real game application.',
                       'Source/publication freshness and process identity are Reader claims; provenance/version still require their original evidence.']}


def analyze_bytes(data):
    if len(data) > MAX_BYTES:
        raise ValueError('capture exceeds 64 MiB limit')
    lines = data.decode('utf-8-sig', errors='strict').splitlines()
    if len(lines) > MAX_LINES:
        raise ValueError('capture exceeds 10000-line limit')
    records = []
    invalid = 0
    for line in lines:
        if len(line.encode('utf-8')) > MAX_LINE_BYTES:
            raise ValueError('capture line exceeds 1 MiB limit')
        if not line.strip():
            continue
        try:
            records.append(json.loads(line, parse_constant=lambda _: (_ for _ in ()).throw(ValueError('nonfinite JSON'))))
        except ValueError:
            records.append(None)  # A damaged line must break continuity.
            invalid += 1
    result = analyze_records(records)
    result.update(bytes=len(data), sha256=hashlib.sha256(data).hexdigest(), invalidJSONLines=invalid)
    return result


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('captures', nargs='+', type=Path)
    parser.add_argument('--output', type=Path, help='Create new JSON; refuses an existing file.')
    args = parser.parse_args(argv)
    files, hashes = [], {}
    try:
        for path in args.captures:
            with path.open('rb') as stream:
                data = stream.read(MAX_BYTES + 1)
            result = analyze_bytes(data)
            result['input'] = str(path.resolve())
            if result['sha256'] in hashes:
                result = {'status': 'IDENTICAL_CAPTURE_IGNORED', 'input': result['input'],
                          'sha256': result['sha256'], 'sameContentAs': hashes[result['sha256']]}
            else:
                hashes[result['sha256']] = result['input']
            files.append(result)
        report = {'schema': 'qqt-table-capacity-analysis/v1', 'captures': files,
                  'filesAnalyzedIndependently': True, 'crossFileRatesOrTotals': None,
                  'gameOrProcessOrNetworkOrDatabaseActions': False}
        text = json.dumps(report, ensure_ascii=False, indent=2, allow_nan=False) + '\n'
        if args.output:
            with args.output.open('x', encoding='utf-8') as stream:
                stream.write(text)
        else:
            sys.stdout.write(text)
        return 0 if any(item['status'] == 'CAPACITY_INTERVALS_AVAILABLE' for item in files) else 3
    except (OSError, ValueError) as error:
        print('Capacity analysis failed: ' + str(error), file=sys.stderr)
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
