"""Summarize owned UI-thread snapshots. This program only reads a JSONL file.

These are completed native update intervals and inclusive LayerTick costs,
not successful Presents or monitor refresh rates. Quantiles are bin bounds.
"""
import argparse
import json
import math
from pathlib import Path


BOUNDS_US = (250, 500, 750, 1000, 1250, 1500, 2000, 4000,
             8000, 16000, 20000, 32000, 50000, 100000, 250000)
CHANNELS = ('player_completion_interval', 'world_completion_interval', 'layer_inclusive_cost')


def normalize(raw):
    if not isinstance(raw, (tuple, list)) or len(raw) != 15:
        raise ValueError('timing_status must contain exactly 15 fields')
    names = ('schema', 'session', 'active', 'frequency', 'clock_errors', 'scope_drops',
             'stale_returns', 'channel', 'completed', 'count', 'total_ticks',
             'min_ticks', 'max_ticks', 'bins', 'saturated')
    data = dict(zip(names, raw))
    for name in names:
        if name == 'bins':
            continue
        value = data[name]
        if isinstance(value, bool) or not isinstance(value, int) or not 0 <= value <= (1 << 64)-1:
            raise ValueError('invalid unsigned field: '+name)
    if data['schema'] != 1 or data['channel'] not in range(3) or data['active'] not in (0, 1):
        raise ValueError('unknown schema/channel/active value')
    bins = data['bins']
    if not isinstance(bins, (tuple, list)) or len(bins) != 16:
        raise ValueError('histogram must contain 16 bins')
    if any(isinstance(v, bool) or not isinstance(v, int) or not 0 <= v <= (1 << 64)-1 for v in bins):
        raise ValueError('invalid histogram counter')
    if not data['saturated'] and sum(bins) != data['count']:
        raise ValueError('histogram total does not equal interval count')
    if data['count'] and (not data['frequency'] or data['min_ticks'] > data['max_ticks']):
        raise ValueError('invalid populated distribution')
    if data['count'] and not data['saturated']:
        if not data['min_ticks'] * data['count'] <= data['total_ticks'] <= data['max_ticks'] * data['count']:
            raise ValueError('distribution sum lies outside its extrema')
    return data


def quantile_bin(bins, numerator, denominator=100):
    count = sum(bins)
    if not count:
        return None
    rank = (count * numerator + denominator - 1) // denominator
    cumulative = 0
    for index, value in enumerate(bins):
        cumulative += value
        if cumulative >= rank:
            return dict(lower_exclusive_us=BOUNDS_US[index-1] if index else None,
                        upper_inclusive_us=BOUNDS_US[index] if index < 15 else None,
                        overflow=index == 15)
    raise AssertionError('unreachable quantile rank')


def compare(before, after, wall_seconds):
    a, b = normalize(before), normalize(after)
    if not math.isfinite(wall_seconds) or wall_seconds <= 0:
        raise ValueError('sample timestamps must increase')
    if any(a[k] != b[k] for k in ('schema', 'session', 'frequency', 'channel')):
        return dict(usable=False, reason='measurement epoch/frequency/channel changed')
    if not b['session'] or not b['frequency']:
        return dict(usable=False, reason='measurement was not started')
    if a['saturated'] or b['saturated']:
        return dict(usable=False, reason='distribution arithmetic saturated')
    if any(a[k] != b[k] for k in ('clock_errors', 'scope_drops', 'stale_returns')):
        return dict(usable=False, reason='clock/scope/stale-return error occurred')
    delta = {k: b[k]-a[k] for k in ('completed', 'count', 'total_ticks')}
    bins = [y-x for x, y in zip(a['bins'], b['bins'])]
    if any(v < 0 for v in delta.values()) or any(v < 0 for v in bins) or sum(bins) != delta['count']:
        return dict(usable=False, reason='counters decreased or histogram delta is inconsistent')
    n, ticks, frequency = delta['count'], delta['total_ticks'], b['frequency']
    result = dict(usable=True, channel=CHANNELS[b['channel']], session=b['session'],
                  wall_seconds=wall_seconds, completed=delta['completed'], samples=n,
                  bins=bins, mean_us=ticks*1000000/frequency/n if n else None,
                  p95_bin=quantile_bin(bins, 95), p99_bin=quantile_bin(bins, 99),
                  session_max_us=b['max_ticks']*1000000/frequency if b['count'] else None,
                  stopped_at_end=not b['active'])
    if b['channel'] < 2:
        result['completed_per_wall_second'] = delta['completed']/wall_seconds
        result['inverse_mean_interval_hz'] = n*frequency/ticks if ticks else None
    result['strictly_over_ms'] = {
        str(ms): sum(bins[BOUNDS_US.index(ms*1000)+1:]) for ms in (2, 4, 8, 16, 20, 32, 50)
    }
    return result


def summarize(records):
    if len(records) < 2:
        raise ValueError('at least two sample records are required')
    for item in records:
        if not isinstance(item.get('channels'), (tuple, list)) or len(item['channels']) != 3:
            raise ValueError('each record needs all three channels from one UI callback')
        normalized = [normalize(raw) for raw in item['channels']]
        for index, data in enumerate(normalized):
            if data['channel'] != index:
                raise ValueError('channels must be ordered 0, 1, 2')
            if any(data[k] != normalized[0][k] for k in (
                    'schema', 'session', 'active', 'frequency', 'clock_errors', 'scope_drops', 'stale_returns')):
                raise ValueError('channels were not read in one stable UI callback')
    windows = []
    for a, b in zip(records, records[1:]):
        wall = b['monotonic_midpoint'] - a['monotonic_midpoint']
        windows.append([compare(a['channels'][c], b['channels'][c], wall) for c in range(3)])
    first, last = records[0], records[-1]
    overall = [compare(first['channels'][c], last['channels'][c],
                       last['monotonic_midpoint'] - first['monotonic_midpoint']) for c in range(3)]
    return dict(scope='completed update cadence / inclusive native LayerTick; not Present FPS',
                quantiles='histogram bounds; upper=None means above 250000us',
                extrema='session_max_us is cumulative; interval-window maxima cannot be subtracted',
                window_boundary='completion timestamps may straddle each read boundary',
                samples=len(records), maximum_poll_wall_seconds=max(r.get('poll_wall_seconds', 0) for r in records),
                overall=overall, windows=windows)


def self_test():
    def sample(channel, count=0, total=0, bins=None, minimum=0, maximum=0, **override):
        values = [1, 1, 1, 10000000, 0, 0, 0, channel,
                  count+1 if channel < 2 else count, count, total, minimum, maximum,
                  bins or [0]*16, 0]
        fields = dict(session=1, active=2, clock_errors=4, scope_drops=5, stale_returns=6, saturated=14)
        for name, value in override.items():
            values[fields[name]] = value
        return values
    bins = [0]*16
    bins[3] = 100
    a, b = sample(0), sample(0, 100, 1000000, bins, 10000, 10000)
    result = compare(a, b, 0.1)
    assert result['usable'] and result['mean_us'] == 1000
    assert result['inverse_mean_interval_hz'] == 1000
    assert result['p99_bin']['upper_inclusive_us'] == 1000
    assert result['strictly_over_ms']['2'] == 0
    jitter = [0]*16
    jitter[1], jitter[9] = 95, 5
    result = compare(a, sample(0, 100, 1000000, jitter, 5000, 105000), 0.1)
    assert result['mean_us'] == 1000 and result['strictly_over_ms']['8'] == 5
    assert result['p99_bin']['upper_inclusive_us'] == 16000
    assert not compare(a, sample(0, session=2), 1)['usable']
    assert not compare(a, sample(0, clock_errors=1), 1)['usable']
    assert not compare(a, sample(0, saturated=1), 1)['usable']
    assert compare(a, sample(0, active=0), 1)['usable']
    assert quantile_bin([0]*15+[1], 99)['overflow']
    try:
        normalize(sample(0, 1, 1))
    except ValueError:
        pass
    else:
        raise AssertionError('broken histogram was accepted')
    print('self-test passed: exact means, bounded tails, threshold counts, epoch/error rejection')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('input', type=Path, nargs='?')
    parser.add_argument('--output', type=Path)
    parser.add_argument('--self-test', action='store_true')
    args = parser.parse_args()
    if args.self_test:
        self_test()
        return
    if args.input is None:
        parser.error('input JSONL is required')
    records = [json.loads(line) for line in args.input.read_text('utf-8').splitlines() if line.strip()]
    result = json.dumps(summarize(records), ensure_ascii=False, indent=2)+'\n'
    if args.output:
        if args.output.exists():
            raise FileExistsError('refusing to overwrite an existing output')
        args.output.write_text(result, encoding='utf-8')
    else:
        print(result, end='')


if __name__ == '__main__':
    main()
