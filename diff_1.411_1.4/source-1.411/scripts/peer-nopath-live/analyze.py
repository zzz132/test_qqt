"""Bounded analysis of peer-nopath-live ring captures.

The capture format is JSONL.  Records from the collector carry an anonymous
`identity` token and a `scene_generation`; raw game/entity/controller/sprite
pointers never leave the collector.  This module only uses those tokens plus
the scalar fields published by the pinned module.

Important separation:
  * A "display freeze" is measured from consecutive kind==1 (draw) records of
    the same identity, same scene generation, continuous scene ticks and no
    lost reader range.  kind==0 (tick) records are counted but never used as
    draw samples or as freeze duration.
  * A NoPath interval is measured separately from kind==1 reason codes.  It is
    not added to a display freeze and a NoPath count is never presented as
    residence time.
  * A freeze only qualifies as "display frozen / native moving" when the
    display position is exactly unchanged and the native position advances in
    small steps.  A native jump larger than --max-native-step-px is reported
    separately.

Usage:
  python analyze.py --capture autonomy-records.jsonl \
      --output nopath-summary.json [--segments-output freeze-segments.jsonl]
  python analyze.py --self-test
"""
import argparse
from bisect import bisect_right
from collections import Counter
from datetime import datetime, timezone
import json
import math
from pathlib import Path
import sys

Q = 1024
REASONS = ('moving', 'stopped', 'at_target', 'no_path', 'no_target', 'bad_speed',
           'stale', 'clock_gap', 'explicit', 'stop_grace', 'spatial_stop',
           'stop_boundary')
SCHEMA = 'qqt-peer-nopath-summary-v1'
DEFAULT_MAX_TICK_GAP_MS = 100.0
DEFAULT_MAX_NATIVE_STEP_PX = 16.0
DEFAULT_MIN_NATIVE_MOVE_PX = 0.5
DEFAULT_LARGE_DISPLAY_STEP_PX = 16.0
DEFAULT_MIN_DURATION_MS = 50.0


def utc():
    return datetime.now(timezone.utc).isoformat()


def px(value):
    return value / float(Q)


def epoch_of(event):
    """Observation identity epoch; legacy scene_generation is only an alias."""
    return int(event.get('identity_epoch', event.get('scene_generation')))


def tick_delta(new, old):
    value = (int(new) - int(old)) & 0xffffffff
    return value if value < 0x80000000 else value - 0x100000000


def distance(a, b):
    return math.hypot(a[0] - b[0], a[1] - b[1])


def percentile(values, fraction):
    if not values:
        return None
    ordered = sorted(values)
    index = min(len(ordered) - 1, max(0, int(round((len(ordered) - 1) * fraction))))
    return round(ordered[index], 3)


def histogram(counts, buckets=(50, 100, 250, 500, 1000, 2000)):
    result = Counter()
    for value in counts:
        label = next(('<=%dms' % bucket for bucket in buckets if value <= bucket),
                     '>%dms' % buckets[-1])
        result[label] += 1
    return dict(result)


class Group:
    """Per (observation identity epoch, identity), processed in sequence order."""

    def __init__(self, identity, identity_epoch, npc_id):
        self.identity = identity
        self.identity_epoch = identity_epoch
        # Legacy output alias; NOT a real scene lifecycle generation.
        self.scene_generation = identity_epoch
        self.npc_id = npc_id
        self.first_sequence = None
        self.last_sequence = None
        self.first_tick = None
        self.last_tick = None
        self.draw_records = 0
        self.tick_records = 0
        self.reasons = Counter()
        self.offsets = []
        self.large_display_steps = []
        self.no_path_dwell_ms = 0.0
        self.no_path_longest_ms = 0.0
        self.no_path_current_ms = 0.0
        self.no_path_transitions = 0
        self.no_path_draw_records = 0
        self.display_changes = 0
        self.serial_rollbacks = 0
        self.tick_gaps = 0
        self.reader_gap_splits = 0
        self.tick_back_splits = 0
        self.id_changes = 0
        self.previous = None
        self.current_run = None
        self.freeze_segments = 0
        self.freeze_total_ms = 0.0
        self.freeze_max_ms = 0.0
        self.frozen_both_segments = 0
        self.frozen_native_jump_segments = 0
        self.freeze_segments_detail = []
        self.no_path_points = []
        self.target_region_counts = Counter()
        self.no_path_target_counts = Counter()
        self.freeze_target_counts = Counter()
        self.context_status_counts = Counter()

    def note_tick(self, row):
        tick = int(row['tick'])
        if self.first_tick is None:
            self.first_tick = tick
        self.last_tick = tick
        if self.first_sequence is None:
            self.first_sequence = int(row['sequence'])
        self.last_sequence = int(row['sequence'])

    def finish(self, summary):
        self.finish_run(summary, None, censored=True)
        return {
            'identity': self.identity,
            'identity_epoch': self.identity_epoch,
            'scene_generation': self.scene_generation,
            'npc_id': self.npc_id,
            'draw_records': self.draw_records,
            'tick_records': self.tick_records,
            'first_sequence': self.first_sequence,
            'last_sequence': self.last_sequence,
            'span_ms': tick_delta(self.last_tick, self.first_tick)
            if self.first_tick is not None and self.last_tick is not None else None,
            'reasons': dict(self.reasons),
            'offset_p50_px': percentile(self.offsets, 0.50),
            'offset_p95_px': percentile(self.offsets, 0.95),
            'offset_max_px': round(max(self.offsets), 3) if self.offsets else None,
            'large_display_steps': len(self.large_display_steps),
            'large_display_step_top': sorted(
                self.large_display_steps, key=lambda row: row['step_px'],
                reverse=True)[:5],
            'no_path_dwell_ms': round(self.no_path_dwell_ms, 3),
            'no_path_longest_ms': round(self.no_path_longest_ms, 3),
            'no_path_transitions': self.no_path_transitions,
            'no_path_draw_records': self.no_path_draw_records,
            'display_changes': self.display_changes,
            'freeze_segments': self.freeze_segments,
            'freeze_total_ms': round(self.freeze_total_ms, 3),
            'freeze_max_ms': round(self.freeze_max_ms, 3),
            'frozen_both_segments': self.frozen_both_segments,
            'frozen_native_jump_segments': self.frozen_native_jump_segments,
            'split_counts': {
                'reader_gap': self.reader_gap_splits,
                'serial_rollback': self.serial_rollbacks,
                'tick_gap': self.tick_gaps,
                'tick_back': self.tick_back_splits,
                'id_change': self.id_changes,
            },
            'target_region': {
                'contexts': sum(self.target_region_counts.values()),
                'counts': dict(self.target_region_counts),
                'no_path': dict(self.no_path_target_counts),
                'freeze_segments': dict(self.freeze_target_counts),
                'context_status': dict(self.context_status_counts),
            },
        }

    def finish_run(self, summary, end_row, censored=False, split=None):
        run = self.current_run
        self.current_run = None
        if run is None:
            return
        if end_row is not None:
            run.end_sequence = int(end_row['sequence'])
            run.end_tick = int(end_row['tick'])
        elif run.end_sequence is None:
            run.end_sequence = self.last_sequence
            run.end_tick = self.last_tick
        run.censored_end = censored
        run.split = split
        run.duration_ms = max(0, tick_delta(run.end_tick, run.start_tick))
        run.native_endpoint_px = round(distance(run.native_end, run.native_start) / float(Q), 3)
        run.native_travel_px = round(run.native_travel, 3)
        run.native_max_step_px = round(run.max_native_step, 3)
        run.native_mean_step_px = (round(run.native_travel / run.native_steps, 3)
                                   if run.native_steps else None)
        run.native_zero_delta_ms = round(run.native_zero_ms, 3)
        run.native_zero_delta_intervals = run.native_zero_intervals
        run.native_advancing_ms = round(run.native_advancing_ms, 3)
        run.native_advancing_intervals = run.native_advancing_intervals
        run.native_advancing_mean_step_px = (
            round(run.native_travel / run.native_advancing_intervals, 3)
            if run.native_advancing_intervals else None)
        run.native_advancing_ratio = (
            round(run.native_advancing_intervals
                  / float(run.native_advancing_intervals
                          + run.native_zero_intervals), 4)
            if (run.native_advancing_intervals + run.native_zero_intervals)
            else None)
        run.offset_start_px = round(distance(run.native_start, run.display) / float(Q), 3)
        run.offset_end_px = round(distance(run.native_end, run.display) / float(Q), 3)
        run.offset_min_px = round(run.offset_min, 3)
        run.offset_max_px = round(run.offset_max, 3)
        run.reasons = dict(run.reasons)
        run.moving = dict(run.moving)
        run.samples = run.samples
        run.display_unique_positions = 1
        run.native_unique_positions = len(run.native_unique)
        qualifying = (
            run.samples >= 2
            and run.duration_ms >= summary['thresholds']['min_duration_ms']
            and run.native_travel >= summary['thresholds']['min_native_move_px']
            and run.max_native_step <= summary['thresholds']['max_native_step_px']
        )
        run.qualifies_display_frozen_native_moving = qualifying
        if qualifying:
            self.freeze_segments += 1
            self.freeze_total_ms += run.duration_ms
            self.freeze_max_ms = max(self.freeze_max_ms, run.duration_ms)
            summary['freeze_durations'].append(run.duration_ms)
            run.dict_ref = run.as_dict()
            summary['segments'].append(run.dict_ref)
            self.freeze_segments_detail.append(run)
            summary['freeze_total_ms'] += run.duration_ms
            summary['freeze_native_advancing_ms'] += run.native_advancing_ms
            summary['freeze_native_zero_ms'] += run.native_zero_ms
            summary['freeze_native_advancing_intervals'] += run.native_advancing_intervals
            summary['freeze_native_zero_intervals'] += run.native_zero_intervals
            summary['freeze_max_ms'] = max(summary['freeze_max_ms'], run.duration_ms)
        elif run.native_travel <= summary['thresholds']['min_native_move_px']:
            self.frozen_both_segments += 1
            summary['frozen_both_total_ms'] += run.duration_ms
        elif run.max_native_step > summary['thresholds']['max_native_step_px']:
            self.frozen_native_jump_segments += 1
            summary['frozen_native_jump_total_ms'] += run.duration_ms
        else:
            summary['short_or_unqualified_total_ms'] += run.duration_ms

    def start_run(self, row):
        run = Run(row.get('identity'), self.scene_generation, int(row['id']))
        run.start_sequence = int(row['sequence'])
        run.end_sequence = run.start_sequence
        run.start_tick = int(row['tick'])
        run.end_tick = run.start_tick
        run.display = (int(row['x']), int(row['y']))
        run.native_start = (int(row['native_x']), int(row['native_y']))
        run.native_end = run.native_start
        run.native_last = run.native_start
        run.native_unique = {run.native_last}
        run.offset_min = distance(run.native_start, run.display) / float(Q)
        run.offset_max = run.offset_min
        run.reasons[int(row.get('reason', -1))] += 1
        run.moving[int(row.get('moving', 0))] += 1
        run.finder_start = row.get('finder_calls')
        run.finder_end = run.finder_start
        self.current_run = run

    def observe(self, row, summary, gap_ranges):
        sequence = int(row['sequence'])
        kind = int(row['kind'])
        if kind == 0:
            self.tick_records += 1
            self.note_tick(row)
            if self.current_run is not None:
                self.current_run.kind0_interleaved += 1
            return
        if kind != 1:
            return
        self.draw_records += 1
        self.note_tick(row)
        display = (int(row['x']), int(row['y']))
        native = (int(row['native_x']), int(row['native_y']))
        offset = distance(native, display) / float(Q)
        reason = int(row.get('reason', -1))
        self.offsets.append(offset)
        summary['offset_values'].append(offset)
        self.reasons[reason] += 1
        summary['kind1_reason_counts'][REASONS[reason]
                                         if 0 <= reason < len(REASONS)
                                         else str(row.get('reason'))] += 1
        if reason == 3:
            self.no_path_draw_records += 1
            self.no_path_points.append((int(row['sequence']), int(row['tick'])))
        previous = self.previous
        if previous is None:
            if self.current_run is not None:
                self.finish_run(summary, None, split='scene_or_identity_reset')
            self.start_run(row)
            if reason == 3:
                self.no_path_transitions += 1
            self.previous = row
            return
        dt = tick_delta(int(row['tick']), int(previous['tick']))
        gap_hit = (ranges_intersect(gap_ranges, int(previous['sequence']) + 1,
                                    sequence - 1)
                   if sequence > previous['sequence'] else True)
        serial_rollback = int(row['serial']) < int(previous['serial'])
        id_change = int(row['id']) != int(previous['id'])
        scene_change = int(row['scene_generation']) != int(previous['scene_generation'])
        tick_back = dt < 0
        tick_gap = dt > summary['thresholds']['max_tick_gap_ms']
        display_step = distance(display, (int(previous['x']), int(previous['y']))) / float(Q)
        continuity = not (gap_hit or serial_rollback or id_change or scene_change
                          or tick_back or tick_gap)
        if display_step > summary['thresholds']['large_display_step_px']:
            item = {'identity_epoch': epoch_of(row),
                    'scene_generation': epoch_of(row),
                    'identity': self.identity, 'npc_id': self.npc_id,
                    'from_sequence': int(previous['sequence']),
                    'to_sequence': sequence,
                    'step_px': round(display_step, 3),
                    'reason': REASONS[reason] if 0 <= reason < len(REASONS)
                    else str(row.get('reason'))}
            self.large_display_steps.append(item)
            summary['large_display_steps'].append(item)
        if not continuity:
            split = ('reader_gap' if gap_hit else 'serial_rollback'
                     if serial_rollback else 'id_change'
                     if id_change else 'tick_gap'
                     if tick_gap else 'tick_back')
            if gap_hit:
                self.reader_gap_splits += 1
            if serial_rollback:
                self.serial_rollbacks += 1
            if id_change:
                self.id_changes += 1
            if tick_gap:
                self.tick_gaps += 1
            if tick_back:
                self.tick_back_splits += 1
            self.no_path_current_ms = 0.0
            if self.current_run is not None:
                self.finish_run(summary, previous, split=split)
            self.start_run(row)
            self.previous = row
            return
        # Continuous pair.  A NoPath sample persists until the next draw:
        # the previous row's reason labels the interval [previous, current].
        dt_positive = max(0, dt)
        if int(previous.get('reason', -1)) == 3:
            self.no_path_dwell_ms += dt_positive
            summary['no_path_dwell_ms'] += dt_positive
            self.no_path_current_ms += dt_positive
            self.no_path_longest_ms = max(self.no_path_longest_ms,
                                          self.no_path_current_ms)
            summary['no_path_longest_ms'] = max(
                summary['no_path_longest_ms'], self.no_path_current_ms)
        else:
            self.no_path_current_ms = 0.0
            if reason == 3:
                self.no_path_transitions += 1
        if self.current_run is not None and display == self.current_run.display:
            step = distance(native, self.current_run.native_last) / float(Q)
            self.current_run.native_travel += step
            if dt > 0:
                if step <= 0.05:
                    self.current_run.native_zero_ms += dt
                    self.current_run.native_zero_intervals += 1
                else:
                    self.current_run.native_advancing_ms += dt
                    self.current_run.native_advancing_intervals += 1
                    self.current_run.native_steps += 1
            elif dt == 0:
                self.current_run.same_tick_samples += 1
            self.current_run.max_native_step = max(
                self.current_run.max_native_step, step)
            self.current_run.native_last = native
            self.current_run.native_unique.add(native)
            self.current_run.native_end = native
            self.current_run.offset_min = min(self.current_run.offset_min, offset)
            self.current_run.offset_max = max(self.current_run.offset_max, offset)
            self.current_run.samples += 1
            self.current_run.end_sequence = sequence
            self.current_run.end_tick = int(row['tick'])
            self.current_run.reasons[reason] += 1
            self.current_run.moving[int(row.get('moving', 0))] += 1
            self.current_run.finder_end = row.get('finder_calls')
        else:
            # The current row's display already changed.  Finish the old run
            # at the previous row only; the changed row must not contribute its
            # native displacement to the old display-frozen span.
            self.display_changes += 1
            if self.current_run is not None:
                self.finish_run(summary, previous, split='display_step')
            self.start_run(row)
        self.previous = row


class Run:
    def __init__(self, identity, identity_epoch, npc_id):
        self.identity = identity
        self.identity_epoch = identity_epoch
        # Legacy alias; not a real scene lifecycle generation.
        self.scene_generation = identity_epoch
        self.npc_id = npc_id
        self.start_sequence = None
        self.end_sequence = None
        self.start_tick = None
        self.end_tick = None
        self.display = (0, 0)
        self.native_start = (0, 0)
        self.native_end = (0, 0)
        self.native_last = (0, 0)
        self.native_unique = set()
        self.samples = 1
        self.same_tick_samples = 0
        self.kind0_interleaved = 0
        self.native_travel = 0.0
        self.native_steps = 0
        self.native_zero_ms = 0.0
        self.native_zero_intervals = 0
        self.native_advancing_ms = 0.0
        self.native_advancing_intervals = 0
        self.max_native_step = 0.0
        self.offset_min = 0.0
        self.offset_max = 0.0
        self.reasons = Counter()
        self.moving = Counter()
        self.finder_start = None
        self.finder_end = None
        self.censored_end = False
        self.split = None

    def as_dict(self):
        return {
            'identity_epoch': self.identity_epoch,
            'scene_generation': self.scene_generation,
            'identity': self.identity,
            'npc_id': self.npc_id,
            'start_sequence': self.start_sequence,
            'end_sequence': self.end_sequence,
            'start_tick': self.start_tick,
            'end_tick': self.end_tick,
            'duration_ms': self.duration_ms,
            'samples': self.samples,
            'same_tick_samples': self.same_tick_samples,
            'kind0_interleaved': self.kind0_interleaved,
            'display_px': [round(px(self.display[0]), 3), round(px(self.display[1]), 3)],
            'native_start_px': [round(px(self.native_start[0]), 3),
                                round(px(self.native_start[1]), 3)],
            'native_end_px': [round(px(self.native_end[0]), 3),
                              round(px(self.native_end[1]), 3)],
            'native_travel_px': self.native_travel_px,
            'native_endpoint_px': self.native_endpoint_px,
            'native_max_step_px': self.native_max_step_px,
            'native_mean_step_px': self.native_mean_step_px,
            'native_zero_delta_ms': self.native_zero_delta_ms,
            'native_zero_delta_intervals': self.native_zero_delta_intervals,
            'native_advancing_ms': self.native_advancing_ms,
            'native_advancing_intervals': self.native_advancing_intervals,
            'native_advancing_mean_step_px': self.native_advancing_mean_step_px,
            'native_advancing_ratio': self.native_advancing_ratio,
            'native_unique_positions': self.native_unique_positions,
            'offset_start_px': self.offset_start_px,
            'offset_end_px': self.offset_end_px,
            'offset_min_px': self.offset_min_px,
            'offset_max_px': self.offset_max_px,
            'reasons': self.reasons,
            'moving': self.moving,
            'finder_calls_start': self.finder_start,
            'finder_calls_end': self.finder_end,
            'finder_calls_delta': (self.finder_end - self.finder_start
                                   if isinstance(self.finder_start, int)
                                   and isinstance(self.finder_end, int) else None),
            'censored_end': self.censored_end,
            'split': self.split,
            'qualifies_display_frozen_native_moving':
                self.qualifies_display_frozen_native_moving,
        }


def ranges_intersect(ranges, first, last):
    """ranges: sorted list of (first_sequence, last_sequence)."""
    if first > last or not ranges:
        return False
    starts = [item[0] for item in ranges]
    index = bisect_right(starts, last) - 1
    while index >= 0:
        low, high = ranges[index]
        if high >= first and low <= last:
            return True
        if high < first:
            break
        index -= 1
    return False


def summarize_events(events, args):
    summary = {
        'schema': SCHEMA,
        'generated_utc': utc(),
        'source': str(args.capture) if getattr(args, 'capture', None) else '<memory>',
        'thresholds': {
            'max_tick_gap_ms': args.max_tick_gap_ms,
            'max_native_step_px': args.max_native_step_px,
            'min_native_move_px': args.min_native_move_px,
            'large_display_step_px': args.large_display_step_px,
            'min_duration_ms': args.min_duration_ms,
        },
        'start': None,
        'end': None,
        'records_total': 0,
        'kind1_records': 0,
        'kind0_records': 0,
        'groups': {},
        'segments': [],
        'freeze_durations': [],
        'freeze_total_ms': 0.0,
        'freeze_max_ms': 0.0,
        'freeze_native_advancing_ms': 0.0,
        'freeze_native_zero_ms': 0.0,
        'freeze_native_advancing_intervals': 0,
        'freeze_native_zero_intervals': 0,
        'frozen_both_total_ms': 0.0,
        'frozen_native_jump_total_ms': 0.0,
        'short_or_unqualified_total_ms': 0.0,
        'offset_values': [],
        'large_display_steps': [],
        'kind1_reason_counts': Counter(),
        'no_path_dwell_ms': 0.0,
        'no_path_longest_ms': 0.0,
        'reader_gaps': [],
        'reader_stats': None,
        'header_first': None,
        'header_last': None,
        'identity_epochs': set(),
        'scene_generations': set(),
        'split_counts': Counter(),
        'context_events': [],
        'context_by_group': {},
        'context_counts': Counter(),
        'context_without_identity': 0,
    }
    groups = summary['groups']
    gap_ranges = []
    for event in events:
        if not isinstance(event, dict):
            continue
        kind = event.get('event')
        if kind == 'start':
            summary['start'] = {key: event[key] for key in
                                ('schema', 'utc', 'role', 'variant', 'layout')
                                if key in event}
        elif kind == 'end':
            summary['end'] = event
            summary['reader_stats'] = event.get('reader')
        elif kind == 'header':
            if summary['header_first'] is None:
                summary['header_first'] = event
            summary['header_last'] = event
        elif kind == 'gap':
            try:
                first, last = int(event['first_sequence']), int(event['last_sequence'])
            except (KeyError, TypeError, ValueError):
                continue
            gap_ranges.append((first, last))
            if len(summary['reader_gaps']) < 20:
                summary['reader_gaps'].append(event)
        elif kind in ('context', 'target_context'):
            identity = event.get('identity')
            scene_generation = event.get('scene_generation')
            summary['context_counts'][kind] += 1
            if identity is None or scene_generation is None:
                summary['context_without_identity'] += 1
                continue
            if len(summary['context_events']) < args.max_context_events:
                summary['context_events'].append(event)
            key = (int(scene_generation), str(identity))
            summary['context_by_group'].setdefault(key, []).append(event)
        elif kind == 'record':
            summary['records_total'] += 1
            record_kind = int(event.get('kind', -1))
            if record_kind == 1:
                summary['kind1_records'] += 1
            elif record_kind == 0:
                summary['kind0_records'] += 1
            identity = event.get('identity')
            epoch = event.get('identity_epoch', event.get('scene_generation'))
            if identity is None or epoch is None:
                # Older id-only captures cannot prove one entity; leave them
                # out of identity statistics rather than guessing.
                summary.setdefault('records_without_identity', 0)
                summary['records_without_identity'] += 1
                continue
            key = (int(epoch), str(identity))
            group = groups.get(key)
            if group is None:
                group = Group(str(identity), int(epoch), int(event.get('id', 0)))
                groups[key] = group
            summary['identity_epochs'].add(int(epoch))
            summary['scene_generations'].add(int(epoch))
            group.observe(event, summary, gap_ranges)
    for group in groups.values():
        summary['split_counts'].update({
            'reader_gap': group.reader_gap_splits,
            'serial_rollback': group.serial_rollbacks,
            'tick_gap': group.tick_gaps,
            'tick_back': group.tick_back_splits,
            'id_change': group.id_changes,
        })
        item = group.finish(summary)
        group.row = item
        summary.setdefault('group_rows', []).append(item)
    summary['no_path_transitions_total'] = sum(group.no_path_transitions
                                                for group in groups.values())
    summary['no_path_draw_records_total'] = sum(group.no_path_draw_records
                                                 for group in groups.values())
    summary['display_changes_total'] = sum(group.display_changes
                                            for group in groups.values())
    summary['no_path_censored_end'] = sum(
        1 for group in groups.values()
        if group.previous is not None and int(group.previous.get('reason', -1)) == 3)
    associate_contexts(summary, groups, args)
    summary['identity_epochs'] = sorted(summary['identity_epochs'])
    # Legacy alias; not a real scene lifecycle.
    summary['scene_generations'] = list(summary['identity_epochs'])
    freeze = summary['freeze_total_ms']
    draw_span = 0.0
    for row in summary.get('group_rows', []):
        if row.get('span_ms') is not None:
            draw_span += row['span_ms']
    summary['freeze_summary'] = {
        'segments': len(summary['segments']),
        'total_ms': round(freeze, 3),
        'max_ms': round(summary['freeze_max_ms'], 3),
        'total_observed_draw_span_ms': round(draw_span, 3),
        'total_observed_draw_span_note': ('Sum of per-identity draw spans; '
                                         'not wall-clock capture duration.'),
        'native_advancing_ms_total': round(summary['freeze_native_advancing_ms'], 3),
        'native_zero_delta_ms_total': round(summary['freeze_native_zero_ms'], 3),
        'native_advancing_intervals': summary['freeze_native_advancing_intervals'],
        'native_zero_delta_intervals': summary['freeze_native_zero_intervals'],
        'native_advancing_ratio': (round(summary['freeze_native_advancing_intervals']
                                         / float(summary['freeze_native_advancing_intervals']
                                                 + summary['freeze_native_zero_intervals']), 4)
                                   if (summary['freeze_native_advancing_intervals']
                                       + summary['freeze_native_zero_intervals']) else None),
        'note': ('Display-frozen/native-moving durations from kind==1 records '
                 'of one anonymous identity and observation identity epoch with '
                 'continuous scene ticks and no reader gap. kind==0 records '
                 'are excluded. The freeze span can include native stationary '
                 'intervals; native_zero_delta_ms_total is not continuous '
                 'native motion. A NoPath count is not a duration.'),
        'duration_histogram': histogram(summary['freeze_durations']),
    }
    summary['no_path_summary'] = {
        'dwell_ms_previous_sample_to_next': round(summary['no_path_dwell_ms'], 3),
        'longest_observed_dwell_ms': round(summary['no_path_longest_ms'], 3),
        'draw_records_with_no_path': summary['no_path_draw_records_total'],
        'rising_edges': summary['no_path_transitions_total'],
        'last_sample_no_path_censored': summary['no_path_censored_end'],
        'display_changes': summary['display_changes_total'],
        'note': ('A kind==1 NoPath sample persists until the next kind==1 '
                 'draw; the previous sample labels the interval. The last '
                 'sample has no next draw and is reported as censored. This '
                 'is not server-side residence time and is not added to '
                 'display freeze duration.'),
    }
    summary['offset_summary'] = {
        'p50_px': percentile(summary['offset_values'], 0.50),
        'p95_px': percentile(summary['offset_values'], 0.95),
        'max_px': round(max(summary['offset_values']), 3)
        if summary['offset_values'] else None,
        'samples': len(summary['offset_values']),
    }
    top_large = sorted(summary['large_display_steps'],
                       key=lambda row: row['step_px'], reverse=True)[:20]
    summary['large_display_steps'] = {
        'count': len(summary['large_display_steps']),
        'top': top_large,
    }
    summary['kind1_reason_counts'] = dict(summary['kind1_reason_counts'])
    stats = summary.get('reader_stats') or {}
    first_header = (summary.get('header_first') or {}).get('non_atomic_counters') or {}
    last_header = (summary.get('header_last') or {}).get('non_atomic_counters') or {}
    start_draws = first_header.get('draws')
    end_draws = last_header.get('draws')
    header_delta = (end_draws - start_draws
                    if isinstance(start_draws, int) and isinstance(end_draws, int)
                    else None)
    covered = summary['kind1_records']
    coverage = None
    if header_delta is not None and header_delta > 0:
        coverage = round(min(1.0, covered / float(header_delta)), 4)
    summary['coverage'] = {
        'header_draws_first': start_draws,
        'header_draws_last': end_draws,
        'header_draws_delta': header_delta,
        'captured_kind1': covered,
        'ratio_capped': coverage,
        'missed_draw_estimate': (max(0, header_delta - covered)
                                 if header_delta is not None else None),
        'reader_overwritten': stats.get('overwritten'),
        'reader_invalid_records': stats.get('invalid_records'),
        'reader_incomplete_records': stats.get('incomplete_records'),
        'reader_uncollected_at_end': stats.get('uncollected_at_end'),
        'reader_baseline_omitted': stats.get('baseline_omitted'),
        'note': ('Header counters are non-atomic and the first header is '
                 'taken after capture start; coverage is an indicator, not '
                 'a frame-accurate loss measurement.'),
    }
    summary['split_counts'] = dict(summary['split_counts'])
    summary['groups_count'] = len(groups)
    del summary['groups']
    summary['top_groups'] = sorted(
        summary.pop('group_rows', []),
        key=lambda row: (row['freeze_total_ms'], row['draw_records']),
        reverse=True)[:20]
    summary['freeze_segments_total'] = len(summary['segments'])
    summary['segments'] = sorted(
        summary['segments'], key=lambda row: row['duration_ms'],
        reverse=True)[:args.max_summary_segments]
    summary['limitations'] = [
        'Display freeze is a scalar ring observation, not visual acceptance.',
        'NoPath dwell is derived from kind==1 reason labels, not server or '
        'authority residence.',
        'Header counters are asynchronous; coverage is indicative.',
        'identity_epoch advances on observed game pointer/header resets; it '
        'is not a real scene lifecycle and same-address rebuild may be '
        'invisible.',
        'Only the pinned Client.exe module and the manifest-declared record '
        'layout are read.',
        'A freeze ending at the capture boundary is marked censored_end; its '
        'true duration may be longer.',
        'Kind0 records are counted but never used as draw samples or freeze '
        'duration.',
    ]
    return summary


def _nearest_context(contexts, sequence, tick, limit_ms):
    if not contexts:
        return None
    ordered = sorted(contexts, key=lambda row: int(row.get('record_sequence', 0)))
    sequences = [int(row.get('record_sequence', 0)) for row in ordered]
    index = bisect_right(sequences, sequence) - 1
    candidates = []
    for position in (index, index + 1):
        if 0 <= position < len(ordered):
            row = ordered[position]
            source_tick = int(row.get('record_tick', tick))
            distance = tick_delta(source_tick, tick)
            if abs(distance) <= limit_ms:
                candidates.append((abs(distance),
                                   abs(int(row.get('record_sequence', 0)) - sequence),
                                   row))
    if not candidates:
        return None
    _, _, row = min(candidates, key=lambda item: (item[0], item[1]))
    return {
        'status': row.get('status'),
        'relation': row.get('relation'),
        'source_record_sequence': row.get('record_sequence'),
        'source_record_tick': row.get('record_tick'),
        'tick_distance_ms': tick_delta(int(row.get('record_tick', tick)), tick),
        'sequence_distance': int(row.get('record_sequence', 0)) - sequence,
        'target_region_contains': row.get('target_region_contains'),
        'target_health': row.get('target_health'),
        'target_hp_positive': row.get('target_hp_positive'),
        'region_bounds': row.get('region_bounds'),
        'region_node_count': row.get('region_node_count'),
        'region_classification': row.get('region_classification'),
        'context_game_tick': row.get('context_game_tick'),
        'context_age_ms': row.get('context_age_ms'),
    }


def _region_label(row):
    if row is None:
        return 'no_context'
    if row.get('status') != 'sampled_async':
        return 'context_unavailable'
    value = row.get('target_region_contains')
    if value is True:
        return 'inside'
    if value is False:
        return 'outside'
    return 'unclassified_region'


def associate_contexts(summary, groups, args):
    """Attach asynchronous target-region observations to NoPath draws/segments.

    The driver samples the existing read_context/read_target_context
    allowlist about every 100 ms.  These observations are explicitly
    asynchronous: the context is read after the diagnostic record.  Counts are
    evidence about the observed local target/region, not a causal proof for
    every NoPath wait.
    """
    total_no_path = Counter()
    total_freeze = Counter()
    for key, group in groups.items():
        contexts = summary['context_by_group'].get(key, [])
        target_contexts = [row for row in contexts
                           if row.get('event') == 'target_context']
        for row in contexts:
            group.context_status_counts[str(row.get('status'))] += 1
        for row in target_contexts:
            group.target_region_counts[_region_label(row)] += 1
        for sequence, tick in group.no_path_points:
            match = _nearest_context(target_contexts, sequence, tick,
                                     args.context_match_ms)
            label = _region_label(match)
            group.no_path_target_counts[label] += 1
            total_no_path[label] += 1
        for segment in group.freeze_segments_detail:
            start = _nearest_context(target_contexts, segment.start_sequence,
                                     segment.start_tick, args.context_match_ms)
            end = _nearest_context(target_contexts, segment.end_sequence,
                                   segment.end_tick, args.context_match_ms)
            segment.target_region = {
                'start': _region_label(start),
                'end': _region_label(end),
                'start_context': start,
                'end_context': end,
                'relation': 'asynchronous_after_diagnostic_record',
                'match_window_ms': args.context_match_ms,
            }
            if getattr(segment, 'dict_ref', None) is not None:
                segment.dict_ref['target_region'] = segment.target_region
            group.freeze_target_counts[segment.target_region['start']] += 1
            total_freeze[segment.target_region['start']] += 1
    for group in groups.values():
        if getattr(group, 'row', None) is not None:
            group.row['target_region'] = {
                'contexts': sum(group.target_region_counts.values()),
                'counts': dict(group.target_region_counts),
                'no_path': dict(group.no_path_target_counts),
                'freeze_segments': dict(group.freeze_target_counts),
                'context_status': dict(group.context_status_counts),
            }
    summary['context_summary'] = {
        'events': dict(summary['context_counts']),
        'without_identity_token': summary['context_without_identity'],
        'target_context_available': bool(summary['context_counts'].get('target_context')),
        'no_path_association': dict(total_no_path),
        'freeze_start_association': dict(total_freeze),
        'match_window_ms': args.context_match_ms,
        'relation': 'asynchronous_after_diagnostic_record',
        'note': ('The driver sampled the existing context/read_target_context '
                 'allowlist about every 100 ms. Association is by nearest '
                 'anonymous identity token and record tick/sequence, not a '
                 'synchronized callback. NoPath counts outside the region are '
                 'observations for this run, not a proof for every wait.'),
    }
    del summary['context_by_group']
    del summary['context_events']


def summarize_file(capture, output, args, segments_output=None):
    events = []
    with Path(capture).open('r', encoding='utf-8', errors='replace') as stream:
        for line in stream:
            line = line.strip()
            if not line:
                continue
            try:
                events.append(json.loads(line))
            except json.JSONDecodeError:
                events.append({'event': 'invalid_json_line'})
    summary = summarize_events(events, args)
    output = Path(output)
    output.parent.mkdir(parents=True, exist_ok=True)
    if output.exists() and not getattr(args, 'force', False):
        raise RuntimeError('refusing to overwrite existing summary: %s' % output)
    output.write_text(json.dumps(summary, ensure_ascii=False, indent=2) + '\n',
                      encoding='utf-8')
    if segments_output:
        path = Path(segments_output)
        path.parent.mkdir(parents=True, exist_ok=True)
        if path.exists() and not getattr(args, 'force', False):
            raise RuntimeError('refusing to overwrite existing segments: %s' % path)
        with path.open('w', encoding='utf-8') as stream:
            written = 0
            for row in summary['segments']:
                stream.write(json.dumps(row, ensure_ascii=False,
                                        separators=(',', ':')) + '\n')
                written += 1
                if written >= args.max_segment_lines:
                    break
    return summary


def make_args(**overrides):
    values = dict(capture=None, output=None, segments_output=None, force=False,
                  max_tick_gap_ms=DEFAULT_MAX_TICK_GAP_MS,
                  max_native_step_px=DEFAULT_MAX_NATIVE_STEP_PX,
                  min_native_move_px=DEFAULT_MIN_NATIVE_MOVE_PX,
                  large_display_step_px=DEFAULT_LARGE_DISPLAY_STEP_PX,
                  min_duration_ms=DEFAULT_MIN_DURATION_MS,
                  max_summary_segments=50, max_segment_lines=20000,
                  context_match_ms=250, max_context_events=20000)
    values.update(overrides)
    return argparse.Namespace(**values)


def self_test():
    args = make_args(min_duration_ms=0, max_tick_gap_ms=100,
                     max_native_step_px=16, min_native_move_px=0.5,
                     large_display_step_px=16)

    def record(seq, kind, identity, tick, native, display, reason=3, serial=1,
               scene=0, npc=30300, moving=1, finder=0):
        return {'event': 'record', 'sequence': seq, 'kind': kind,
                'identity': identity, 'scene_generation': scene, 'id': npc,
                'serial': serial, 'tick': tick,
                'native_x': int(native[0] * Q), 'native_y': int(native[1] * Q),
                'x': int(display[0] * Q), 'y': int(display[1] * Q),
                'reason': reason, 'moving': moving, 'finder_calls': finder}

    events = [
        {'event': 'start', 'schema': 'qqt-peer-autonomy-v1', 'role': 'guest'},
        record(1, 1, 'a', 0, (100, 100), (100, 100), serial=1),
        record(2, 0, 'a', 2, (102, 100), (100, 100), serial=1),
        record(3, 1, 'a', 4, (104, 100), (100, 100), serial=2),
        record(4, 1, 'a', 8, (108, 100), (100, 100), serial=3),
        record(5, 1, 'a', 12, (112, 100), (100, 100), serial=4),
        # A native jump must not be reported as gradual movement.
        record(6, 1, 'b', 0, (100, 100), (100, 100)),
        record(7, 1, 'b', 4, (200, 100), (100, 100)),
        # A display step is reported separately.
        record(8, 1, 'c', 0, (100, 100), (100, 100)),
        record(9, 1, 'c', 4, (100, 100), (120, 100)),
        # Tick gap splits the run.
        record(10, 1, 'd', 0, (100, 100), (100, 100)),
        record(11, 1, 'd', 500, (104, 100), (100, 100)),
        # Serial rollback splits the run.
        record(12, 1, 'e', 0, (100, 100), (100, 100), serial=5),
        record(13, 1, 'e', 4, (104, 100), (100, 100), serial=3),
        # kind0 only must not create a freeze.
        record(14, 0, 'f', 0, (100, 100), (100, 100)),
        record(15, 0, 'f', 4, (104, 100), (100, 100)),
        # display and native both frozen; NoPath dwell is separate.
        record(16, 1, 'g', 0, (100, 100), (100, 100), reason=3),
        record(17, 1, 'g', 4, (100, 100), (100, 100), reason=3),
        record(18, 1, 'g', 8, (100, 100), (100, 100), reason=3),
        # Reader gap between two otherwise continuous draws.
        record(20, 1, 'h', 0, (100, 100), (100, 100)),
        {'event': 'gap', 'reason': 'overwritten', 'first_sequence': 21,
         'last_sequence': 21, 'count': 1},
        record(22, 1, 'h', 4, (104, 100), (100, 100)),
        # Two draws where display and native move together: the changed draw
        # must not be added to the previous frozen display run.
        record(30, 1, 'i', 0, (100, 100), (100, 100)),
        record(31, 1, 'i', 4, (110, 100), (110, 100)),
        # A frozen span with a real native stop interval: span is not
        # continuous native motion.
        record(32, 1, 'j', 0, (100, 100), (100, 100)),
        record(33, 1, 'j', 4, (104, 100), (100, 100)),
        record(34, 1, 'j', 8, (104, 100), (100, 100)),
        record(35, 1, 'j', 12, (108, 100), (100, 100)),
        {'event': 'header', 'non_atomic_counters': {'draws': 100}},
        {'event': 'header', 'non_atomic_counters': {'draws': 112}},
        {'event': 'end', 'reader': {'overwritten': 1, 'invalid_records': 0,
                                     'incomplete_records': 0,
                                     'uncollected_at_end': 0,
                                     'baseline_omitted': 0}},
    ]
    summary = summarize_events(events, args)
    assert summary['records_total'] == 26, summary['records_total']
    assert summary['kind1_records'] == 23, summary['kind1_records']
    assert summary['kind0_records'] == 3, summary['kind0_records']
    segments = summary['segments']
    assert len(segments) == 2, [(row['identity'], row['duration_ms']) for row in segments]
    by_identity = {row['identity']: row for row in segments}
    assert 'a' in by_identity and 'j' in by_identity, sorted(by_identity)
    freeze = by_identity['a']
    stopped = by_identity['j']
    assert freeze['identity'] == 'a', freeze
    assert freeze['duration_ms'] == 12, freeze
    assert freeze['samples'] == 4, freeze
    assert freeze['native_travel_px'] == 12.0, freeze
    assert freeze['native_max_step_px'] == 4.0, freeze
    assert freeze['native_advancing_ms'] == 12.0, freeze
    assert freeze['native_zero_delta_ms'] == 0.0, freeze
    assert freeze['native_advancing_intervals'] == 3, freeze
    assert stopped['native_zero_delta_ms'] == 4.0, stopped
    assert stopped['native_advancing_ms'] == 8.0, stopped
    assert stopped['native_zero_delta_intervals'] == 1, stopped
    assert stopped['native_advancing_intervals'] == 2, stopped
    assert stopped['native_advancing_ratio'] == 0.6667, stopped
    assert summary['freeze_summary']['native_zero_delta_ms_total'] == 4.0, summary['freeze_summary']
    assert summary['freeze_summary']['native_advancing_ms_total'] == 20.0, summary['freeze_summary']
    assert freeze['kind0_interleaved'] == 1, freeze
    assert freeze['npc_id'] == 30300, freeze
    assert summary['frozen_native_jump_total_ms'] == 4.0, summary[
        'frozen_native_jump_total_ms']
    assert summary['large_display_steps']['count'] == 1, summary['large_display_steps']
    assert summary['display_changes_total'] == 2, summary['display_changes_total']
    assert all(row['identity'] != 'i' for row in segments), segments
    assert summary['split_counts'].get('tick_gap') == 1, summary['split_counts']
    assert summary['split_counts'].get('serial_rollback') == 1, summary['split_counts']
    assert summary['split_counts'].get('reader_gap') == 1, summary['split_counts']
    assert summary['no_path_summary']['dwell_ms_previous_sample_to_next'] >= 8.0, summary[
        'no_path_summary']
    assert summary['no_path_summary']['dwell_ms_previous_sample_to_next'] < 60.0, summary[
        'no_path_summary']
    assert summary['no_path_summary']['draw_records_with_no_path'] == 23, summary['no_path_summary']
    assert summary['no_path_summary']['rising_edges'] == 9, summary['no_path_summary']
    assert summary['no_path_summary']['dwell_ms_previous_sample_to_next'] < 70.0, summary['no_path_summary']
    assert summary['coverage']['header_draws_delta'] == 12, summary['coverage']
    assert summary['coverage']['captured_kind1'] == 23, summary['coverage']
    assert summary['coverage']['ratio_capped'] == 1.0, summary['coverage']
    events_ctx = events + [
        {'event': 'target_context', 'identity': 'g', 'scene_generation': 0,
         'record_sequence': 16, 'record_tick': 0, 'status': 'sampled_async',
         'relation': 'asynchronous_after_diagnostic_record',
         'target_region_contains': False, 'target_health': 100,
         'target_hp_positive': True, 'region_classification': 'axis_aligned_rectangle'},
        {'event': 'target_context', 'identity': 'a', 'scene_generation': 0,
         'record_sequence': 3, 'record_tick': 4, 'status': 'sampled_async',
         'relation': 'asynchronous_after_diagnostic_record',
         'target_region_contains': True, 'target_health': 100,
         'target_hp_positive': True, 'region_classification': 'axis_aligned_rectangle'},
    ]
    summary_ctx = summarize_events(events_ctx, args)
    assert summary_ctx['context_summary']['events']['target_context'] == 2, summary_ctx['context_summary']
    assert summary_ctx['context_summary']['no_path_association'].get('outside', 0) >= 1, summary_ctx['context_summary']
    assert summary_ctx['context_summary']['no_path_association'].get('inside', 0) >= 1, summary_ctx['context_summary']
    assert summary_ctx['segments'][0].get('target_region', {}).get('start') == 'inside', summary_ctx['segments'][0]
    ctx_groups = {row['identity']: row for row in summary_ctx['top_groups']}
    assert ctx_groups['g']['target_region']['no_path'].get('outside', 0) >= 1, ctx_groups['g']
    assert ctx_groups['a']['target_region']['no_path'].get('inside', 0) >= 1, ctx_groups['a']
    # Same npc_id in two scene generations must stay two groups.
    events2 = [
        record(1, 1, 'g0-a1', 0, (100, 100), (100, 100), scene=0),
        record(2, 1, 'g1-a1', 0, (100, 100), (100, 100), scene=1),
    ]
    summary2 = summarize_events(events2, args)
    assert summary2['groups_count'] == 2, summary2['groups_count']
    assert summary2['scene_generations'] == [0, 1], summary2['scene_generations']
    # Empty capture (for example host has no secondary display records) must
    # produce a valid zero/N/A summary, not KeyError('group_rows').
    empty = summarize_events([{'event': 'start', 'schema': 'qqt-peer-nopath-capture-v1',
                               'role': 'host'}], args)
    assert empty['kind1_records'] == 0 and empty['kind0_records'] == 0, empty
    assert empty['groups_count'] == 0 and empty['top_groups'] == [], empty
    assert empty['segments'] == [] and empty['freeze_segments_total'] == 0, empty
    assert empty['freeze_summary']['segments'] == 0, empty['freeze_summary']
    # Pure header/end events, no records at all.
    header_only = summarize_events([
        {'event': 'start', 'schema': 'qqt-peer-nopath-capture-v1', 'role': 'host'},
        {'event': 'header', 'non_atomic_counters': {'draws': 0}},
        {'event': 'end', 'reader': {'overwritten': 0, 'invalid_records': 0,
                                     'incomplete_records': 0,
                                     'uncollected_at_end': 0}},
    ], args)
    assert header_only['records_total'] == 0 and header_only['groups_count'] == 0, header_only
    assert header_only['coverage']['header_draws_delta'] == 0, header_only['coverage']
    assert header_only['no_path_summary']['draw_records_with_no_path'] == 0, header_only
    assert header_only['context_summary']['events'] == {}, header_only
    # Empty file readback in summarize_file is tested by the separate static
    # file regression; this in-memory path covers the host capture shape.
    print('peer-nopath analyze empty/host regression: passed (0 records, 0 groups)')
    print('peer-nopath analyze self-test: passed (26 records, 2 freeze segments, '
          'kind0 excluded, gaps/serial splits and no_path dwell separated)')
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--capture', type=Path)
    parser.add_argument('--output', type=Path)
    parser.add_argument('--segments-output', type=Path)
    parser.add_argument('--force', action='store_true')
    parser.add_argument('--self-test', action='store_true')
    parser.add_argument('--max-tick-gap-ms', type=float, default=DEFAULT_MAX_TICK_GAP_MS)
    parser.add_argument('--max-native-step-px', type=float,
                        default=DEFAULT_MAX_NATIVE_STEP_PX)
    parser.add_argument('--min-native-move-px', type=float,
                        default=DEFAULT_MIN_NATIVE_MOVE_PX)
    parser.add_argument('--large-display-step-px', type=float,
                        default=DEFAULT_LARGE_DISPLAY_STEP_PX)
    parser.add_argument('--min-duration-ms', type=float, default=DEFAULT_MIN_DURATION_MS)
    parser.add_argument('--max-summary-segments', type=int, default=50)
    parser.add_argument('--max-segment-lines', type=int, default=20000)
    parser.add_argument('--context-match-ms', type=float, default=250)
    parser.add_argument('--max-context-events', type=int, default=20000)
    args = parser.parse_args()
    if args.self_test:
        return self_test()
    if args.capture is None or args.output is None:
        parser.error('--capture and --output are required (use --self-test for the fixture)')
    if not (0 < args.max_tick_gap_ms <= 5000):
        parser.error('--max-tick-gap-ms must be in (0, 5000]')
    if not (0 < args.max_native_step_px <= 200):
        parser.error('--max-native-step-px must be in (0, 200]')
    if not (0 <= args.min_native_move_px <= 100):
        parser.error('--min-native-move-px must be in [0, 100]')
    if not (0 < args.large_display_step_px <= 500):
        parser.error('--large-display-step-px must be in (0, 500]')
    if not (0 <= args.min_duration_ms <= 600000):
        parser.error('--min-duration-ms must be in [0, 600000]')
    if not (1 <= args.max_summary_segments <= 5000):
        parser.error('--max-summary-segments must be in [1, 5000]')
    if not (1 <= args.max_segment_lines <= 200000):
        parser.error('--max-segment-lines must be in [1, 200000]')
    if not (0 < args.context_match_ms <= 2000):
        parser.error('--context-match-ms must be in (0, 2000]')
    if not (0 <= args.max_context_events <= 200000):
        parser.error('--max-context-events must be in [0, 200000]')
    if not args.capture.is_file():
        parser.error('capture does not exist: %s' % args.capture)
    try:
        summary = summarize_file(args.capture, args.output, args,
                                 getattr(args, 'segments_output', None))
    except Exception as error:
        print('peer-nopath analyze failed: %s' % error, file=sys.stderr)
        return 1
    print(json.dumps({'status': 'analyzed',
                      'output': str(args.output),
                      'kind1': summary['kind1_records'],
                      'freeze_segments': summary['freeze_summary']['segments'],
                      'freeze_total_ms': summary['freeze_summary']['total_ms'],
                      'coverage': summary['coverage']['ratio_capped']},
                     ensure_ascii=False))
    return 0


if __name__ == '__main__':
    sys.exit(main())
