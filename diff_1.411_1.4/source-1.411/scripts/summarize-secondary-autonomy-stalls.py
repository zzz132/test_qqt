"""Summarize observed NoPath intervals by game clock, mode and moving flag.

Usage: python summarize-secondary-autonomy-stalls.py CAPTURE [CAPTURE ...]
       [--output SUMMARY.json] [--top 3]
Target HP/region observations are asynchronous. Missing target data, capture
gaps and short samples never establish normal live-player gameplay acceptance.
"""
import argparse
from bisect import bisect_left, bisect_right
from collections import Counter, OrderedDict, defaultdict
import importlib.util
import json
from pathlib import Path


def load_capture():
    spec = importlib.util.spec_from_file_location(
        'autonomy_capture', Path(__file__).with_name('capture-secondary-autonomy.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def identity(row):
    return tuple(row[key] for key in ('game', 'entity', 'sprite', 'controller', 'id'))


def pose(row):
    return dict(sequence=row['sequence'], tick=row['tick'],
                private_xy=[row['x'] / 1024, row['y'] / 1024],
                native_xy=[row['native_x'] / 1024, row['native_y'] / 1024],
                waypoint_xy=[row['next_x'] / 1024, row['next_y'] / 1024],
                mode=row['mode'], moving=row['moving'],
                reason=row['reason'], direction=row['direction'],
                extra_speed_px_s=row['extra_speed'] / 1024)


def clock_delta(a, b):
    value = (a - b) & 0xffffffff
    return value if value < 0x80000000 else value - 0x100000000


def motion_summary(draws, nearby, top):
    """Separate observed native stops/targets from stationary moving displays.

    A generation changes on *any* intervening tick/draw that is ineligible.
    Thus matching draw endpoints alone cannot hide a short native stop.
    """
    result = []
    for key, samples in sorted(draws.items()):
        counts, excluded = Counter(), Counter()
        intervals, zero_runs, turns = [], [], []
        zero = None
        previous_axis = None
        previous = None
        segment = 0

        def end_zero(censored=False):
            nonlocal zero
            if zero is not None:
                zero['censored_at_end'] = censored
                zero_runs.append(zero)
                zero = None

        for row, generation in samples:
            if previous is None:
                previous = (row, generation)
                continue
            before, before_generation = previous
            previous = (row, generation)
            dt = clock_delta(row['tick'], before['tick'])
            if generation[0] != before_generation[0] or not 0 <= dt <= 100:
                counts['draw_clock_gaps'] += 1
                end_zero(True)
                previous_axis = None
                segment += 1
                continue
            if dt == 0:
                if generation != before_generation:
                    end_zero(True)
                    previous_axis = None
                continue
            counts['draw_pairs'] += 1
            eligible = (generation == before_generation and
                        all(item['moving'] and item['reason'] in (0, 3)
                            for item in (before, row)))
            interval = dict(start=before['tick'], end=row['tick'], duration_ms=dt,
                            eligible=eligible, clock_segment=segment)
            intervals.append(interval)
            if not eligible:
                counts['excluded_ms'] += dt
                if any(not item['moving'] or item['reason'] == 1 for item in (before, row)):
                    label = 'observed_stop'
                elif any(item['reason'] == 2 for item in (before, row)):
                    label = 'observed_at_target'
                else:
                    label = 'intervening_or_other_ineligible_record'
                interval['excluded_reason'] = label
                excluded[label] += dt
                end_zero(True)
                previous_axis = None
                continue
            counts['eligible_ms'] += dt
            counts['eligible_draw_pairs'] += 1
            dx, dy = row['x'] - before['x'], row['y'] - before['y']
            if dx == 0 and dy == 0:
                counts['stationary_moving_ms'] += dt
                if zero is None:
                    zero = dict(start=pose(before), end=pose(row), duration_ms=0,
                                modes=[], reasons=[], clock_segment=segment)
                zero['end'] = pose(row)
                zero['duration_ms'] += dt
                zero['modes'] = sorted(set(zero['modes'] + [before['mode'], row['mode']]))
                zero['reasons'] = sorted(set(zero['reasons'] + [before['reason'], row['reason']]))
                continue
            end_zero()
            if dx and dy:
                counts['diagonal_chords'] += 1
                # A safe chord can combine legs. Its net vector cannot prove
                # which cardinal corner(s) actually occurred within the frame.
                previous_axis = None
                continue
            axis = 0 if dx > 0 else 2 if dx < 0 else 3 if dy > 0 else 1
            counts['axis_motion_pairs'] += 1
            if previous_axis is not None and (axis & 1) != (previous_axis & 1):
                turns.append(dict(tick=before['tick'], before_direction=previous_axis,
                                  after_direction=axis, corner=pose(before),
                                  first_outgoing_draw=pose(row), clock_segment=segment))
            previous_axis = axis
        end_zero(True)

        indexed_intervals = defaultdict(list)
        for interval in intervals:
            indexed_intervals[interval['clock_segment']].append(interval)
        indexes = {}
        for number, values in indexed_intervals.items():
            origin = values[0]['start']
            indexes[number] = (origin, values,
                               [clock_delta(item['start'], origin) for item in values],
                               [clock_delta(item['end'], origin) for item in values])
        for turn in turns:
            tick = turn['tick']
            window = dict(before_ms=100, after_ms=100, observed_ms=0,
                          eligible_ms=0, excluded_ms=0,
                          max_consecutive_stationary_ms=0)
            excluded_window = Counter()
            origin, values, starts, ends = indexes[turn['clock_segment']]
            offset = clock_delta(tick, origin)
            first = bisect_right(ends, offset - 100)
            last = bisect_left(starts, offset + 100)
            for interval in values[first:last]:
                start, end = clock_delta(interval['start'], tick), clock_delta(interval['end'], tick)
                overlap = max(0, min(100, end) - max(-100, start))
                if overlap:
                    window['observed_ms'] += overlap
                    window['eligible_ms' if interval['eligible'] else 'excluded_ms'] += overlap
                    if not interval['eligible']:
                        excluded_window[interval['excluded_reason']] += overlap
            for run in zero_runs:
                if run['clock_segment'] != turn['clock_segment']:
                    continue
                start = clock_delta(run['start']['tick'], tick)
                end = clock_delta(run['end']['tick'], tick)
                overlap = max(0, min(100, end) - max(-100, start))
                window['max_consecutive_stationary_ms'] = max(
                    window['max_consecutive_stationary_ms'], overlap)
            window['complete'] = window['observed_ms'] == 200
            window['entirely_eligible'] = window['complete'] and not window['excluded_ms']
            window['excluded_reasons_ms'] = dict(excluded_window)
            turn['window'] = window
            turn['nearest_async_target'] = nearby(key, tick)
            counts['axis_90_turns'] += 1
            if window['entirely_eligible']:
                counts['fully_eligible_90_turn_windows'] += 1
                if window['max_consecutive_stationary_ms'] >= 100:
                    counts['eligible_turn_windows_with_100ms_stationary'] += 1
                target = turn['nearest_async_target']
                if target and target['target_hp_positive'] and target.get('target_region_contains') is True:
                    counts['eligible_turn_windows_near_positive_hp_inside_target'] += 1
        counts['stationary_runs'] = len(zero_runs)
        counts['stationary_runs_at_least_100ms'] = sum(run['duration_ms'] >= 100 for run in zero_runs)
        counts['longest_stationary_ms'] = max((run['duration_ms'] for run in zero_runs), default=0)
        longest_zero = sorted(zero_runs, key=lambda item: item['duration_ms'], reverse=True)[:top]
        worst_turns = sorted(turns, key=lambda item: item['window']['max_consecutive_stationary_ms'],
                             reverse=True)[:top]
        result.append(dict(id=key[-1], game=key[0], entity=key[1], counts=dict(counts),
                           excluded_interval_ms=dict(excluded), longest_stationary_runs=longest_zero,
                           largest_stationary_turn_windows=worst_turns))
    return result


def analyze(path, top=3):
    capture = load_capture().analyze_file(path)
    previous, active, recent = {}, {}, OrderedDict()
    durations, run_counts, over100 = Counter(), Counter(), Counter()
    longest, targets, draws = defaultdict(list), defaultdict(list), defaultdict(list)
    generations = Counter()
    continuity_gaps = 0
    expected, epoch = None, 0

    def close(key, censored=False):
        run = active.pop(key, None)
        if run is None:
            return
        run['censored_at_end'] = censored
        group = (key, run['mode'], run['moving'])
        run_counts[group] += 1
        if run['duration_ms'] > 100:
            over100[group] += 1
        longest[group].append(run)
        longest[group].sort(key=lambda item: item['duration_ms'], reverse=True)
        del longest[group][top:]

    def clear():
        nonlocal epoch
        for key in list(active):
            close(key, True)
        previous.clear()
        epoch += 1

    with path.open(encoding='utf-8') as file:
        for line in file:
            row = json.loads(line)
            event = row.get('event')
            if event == 'gap':
                clear()
                expected = None
                continuity_gaps += 1
            elif event == 'record':
                if expected is not None and row['sequence'] != expected:
                    clear()
                    continuity_gaps += 1
                expected = row['sequence'] + 1
                key = identity(row)
                if not row['moving'] or row['reason'] not in (0, 3):
                    generations[key] += 1
                recent[row['sequence']] = key
                if len(recent) > 512:
                    recent.popitem(last=False)
                if row['kind'] != 1:
                    continue
                if len(draws[key]) >= 32768:
                    raise ValueError('Per-entity draw input exceeds bounded capture analysis')
                draws[key].append((row, (epoch, generations[key])))
                before = previous.get(key)
                if before is not None:
                    dt = clock_delta(row['tick'], before['tick'])
                    if not 0 <= dt <= 100:
                        close(key, True)
                        continuity_gaps += 1
                    elif dt:
                        durations[(key, before['reason'], before['mode'], before['moving'])] += dt
                        if before['reason'] == 3:
                            run = active.get(key)
                            if run and (run['mode'], run['moving']) != (before['mode'], before['moving']):
                                close(key)
                                run = None
                            if run is None:
                                run = dict(mode=before['mode'], moving=before['moving'],
                                           start=pose(before), end=pose(row), duration_ms=0)
                                active[key] = run
                            run['end'] = pose(row)
                            run['duration_ms'] += dt
                        else:
                            close(key)
                        if row['reason'] != 3 or (row['mode'], row['moving']) != (before['mode'], before['moving']):
                            close(key)
                previous[key] = row
            elif event == 'target_context' and row.get('status') == 'sampled_async':
                key = recent.get(row['record_sequence'])
                if key is not None:
                    if len(targets[key]) >= 16384:
                        raise ValueError('Target context input exceeds capture bound')
                    targets[key].append(row)
    clear()

    def nearby(key, tick):
        available = targets.get(key, [])
        if not available:
            return None
        result = min(available, key=lambda item: abs(clock_delta(item['context_game_tick'], tick)))
        offset = clock_delta(result['context_game_tick'], tick)
        if abs(offset) > 250:
            return None
        return dict(result, offset_ms=offset, association='nearest_async_target_sample')

    groups = []
    for group in sorted(run_counts):
        key, mode, moving = group
        details = []
        for run in longest[group]:
            details.append(dict(run,
                                nearest_target_at_start=nearby(key, run['start']['tick']),
                                nearest_target_at_end=nearby(key, run['end']['tick'])))
        groups.append(dict(id=key[-1], game=key[0], entity=key[1], mode=mode,
                           moving=moving, no_path_runs=run_counts[group],
                           no_path_runs_over_100ms=over100[group], longest_runs=details))
    target_counts = Counter()
    for samples in targets.values():
        for sample in samples:
            target_counts['samples'] += 1
            target_counts['hp_positive' if sample['target_hp_positive'] else 'zero_hp'] += 1
            region = sample.get('target_region_contains')
            target_counts['region_unclassified' if region is None else 'inside_region' if region else 'outside_region'] += 1
            if sample['target_hp_positive'] and region is True:
                target_counts['positive_hp_inside_region'] += 1
    missing = []
    if not target_counts['hp_positive']:
        missing.append('no_stable_target_HP_positive_sample')
    if not target_counts['inside_region']:
        missing.append('no_stable_target_inside_region_sample')
    if not target_counts['positive_hp_inside_region']:
        missing.append('no_stable_target_sample_with_positive_HP_and_inside_region_together')
    if capture['evidence_problems']:
        missing.append('capture_has_evidence_problems')
    duration_rows = [dict(id=key[-1], reason=reason, mode=mode, moving=moving,
                          duration_ms=milliseconds)
                     for (key, reason, mode, moving), milliseconds in sorted(durations.items())]
    return dict(path=str(path.resolve()), status='failed' if capture['violations'] else
                'insufficient_data' if missing else 'observations_only',
                missing_normal_moving_evidence=missing, target_context_counts=dict(target_counts),
                no_path_groups=groups, reason_durations=duration_rows,
                native_stop_reason_durations=[row for row in duration_rows if not row['moving']],
                stop_grace_reason_durations=[row for row in duration_rows if row['reason'] == 9],
                spatial_stop_reason_durations=[row for row in duration_rows if row['reason'] == 10],
                stop_boundary_reason_durations=[row for row in duration_rows if row['reason'] == 11],
                native_stop_display_counts={key: value for key, value in capture['counts'].items()
                                            if key.startswith(('native_stopped_', 'stop_grace_',
                                                               'post_grace_deadline_', 'spatial_stop_',
                                                               'stop_boundary_'))},
                moving_display=motion_summary(draws, nearby, top),
                timing_continuity_gaps=continuity_gaps,
                scalar_violations=capture['violations'], evidence_problems=capture['evidence_problems'])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('captures', type=Path, nargs='+')
    parser.add_argument('--output', type=Path)
    parser.add_argument('--top', type=int, default=3)
    args = parser.parse_args()
    if not 1 <= args.top <= 8:
        parser.error('--top must be in [1,8]')
    result = dict(status='observations_only', files=[analyze(path, args.top) for path in args.captures],
                  limitations=[
                      'Game-clock intervals use consecutive draws; gaps above100ms are censored, never bridged.',
                      'Nearest target samples may precede/follow the record by up to250ms and are not same-callback evidence.',
                      'Positive HP and rectangle inclusion do not prove full native AI eligibility or path traversability.',
                      'Moving intervals exclude every observed tick/draw Stop, AtTarget or other ineligible reason.',
                      'StopGrace remains native moving=0; its displayed travel and observed post-deadline freeze are separate counts.',
                      'Observed reason intervals can span an unseen deadline between draws; they are not measurements of the32ms grace timer.',
                      'C9 SpatialStop/StopBoundary remain native moving=0; autonomous displayed motion and boundary freezes are separate counts with no32ms deadline.',
                      'The current native30px radius permits longer total displayed travel; it does not classify real skill Stops.',
                      'Only successive cardinal displacements prove a90-degree axis turn; diagonal chords are counted separately.',
                      'Stationary spans use private Q10 draw coordinates, not rendered-pixel velocity or perceived smoothness.',
                      'This report never grants overall gameplay or smoothness acceptance.'])
    if any(file['status'] == 'failed' for file in result['files']):
        result['status'] = 'failed'
    elif any(file['status'] == 'insufficient_data' for file in result['files']):
        result['status'] = 'insufficient_data'
    encoded = json.dumps(result, ensure_ascii=True, indent=2)
    if args.output:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        with args.output.open('x', encoding='utf-8') as file:
            file.write(encoded + '\n')
    print(encoded)


if __name__ == '__main__':
    main()
