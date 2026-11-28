"""Offline read-only join between a 96-byte autonomy ring and 184-byte samples.

Only two local audit JSONL files are read.  Nothing starts a game/process, sends
input, or writes outside the fresh --output file.  The result is evidence for a
weak candidate association, never exact entity ownership.

Definitions used here:
  * ring kind==1 is a draw record.  kind==0 is counted but never a draw.
  * A continuous draw hold is consecutive kind1 records of one anonymous
    identity+epoch, one NPC short id, unchanged Q10 x/y, no reader gap and no
    time reversal.  Its native moving/stopped durations are sampled interval
    durations, not real-motion or display-motion claims.
  * An internal same-tok cursor hold is classified private_cursor_hold.  The
    concurrent ring kind1/kind0 counts for the same NPC short id are reported
    as weak candidate evidence only.
  * target_context is the local player's HP, not NPC liveness.  Only contexts
    with record_tick <= segment end_tick are attached.

Units: ring x/y/native_x/native_y are Q10 (divide by 1024); internal cursor and
published fields are Q10; internal native.x/native.y are already pixels.
"""
from __future__ import annotations

import argparse
from collections import Counter, defaultdict
from datetime import datetime, timezone
import json
import math
from pathlib import Path
import sys
import time

SCHEMA = 'qqt-peer-autonomy-draw-correlation-v1'
RING_NAME = 'autonomy-records.jsonl'
INTERNAL_NAME = 'samples.jsonl'
Q10 = 1024.0
NATIVE_STATIONARY_EPS_PX = 0.05
MAX_DRAW_GAP_MS = 100
MAX_INTERNAL_GAP_MS = 250
MIN_DRAW_HOLD_MS = 100
MIN_INTERNAL_HOLD_MS = 100
MAX_ITEMS = 20
MAX_OUTPUT_BYTES = 256 * 1024
DEFAULT_AUDIT_ROOT = Path(r'E:/QQ堂/工作区/辅机持续优化-20261114/audit')
DEFAULT_LIMITS = {
    'max_bytes': 64 * 1024 * 1024,
    'max_lines': 500000,
    'time_limit_s': 20.0,
    'max_items': MAX_ITEMS,
    'max_output_bytes': MAX_OUTPUT_BYTES,
}


class JoinError(Exception):
    exit_code = 2


class InputError(JoinError):
    pass


class OutputError(JoinError):
    pass


class AnalysisTimeout(JoinError):
    exit_code = 3


def utc():
    return datetime.now(timezone.utc).isoformat()


def as_int(value):
    return value if isinstance(value, int) and not isinstance(value, bool) else None


def as_float(value):
    return float(value) if isinstance(value, (int, float)) and not isinstance(value, bool) else None


def q10_px(value):
    return round(value / Q10, 6)


def dist_px(a, b):
    return math.hypot(a[0] - b[0], a[1] - b[1])


def _audit_root(audit_root=None, error_type=InputError):
    root_path = DEFAULT_AUDIT_ROOT if audit_root is None else Path(audit_root)
    try:
        root = root_path.expanduser().resolve(strict=True)
    except (OSError, RuntimeError) as error:
        raise error_type('cannot resolve fixed audit root: %s (%s)' % (root_path, error))
    if not root.is_dir():
        raise error_type('fixed audit root is not a directory: %s' % root)
    return root


def _resolve_input(path, expected_name, audit_root=None):
    root = _audit_root(audit_root)
    try:
        resolved = Path(path).expanduser().resolve(strict=True)
    except (OSError, RuntimeError) as error:
        raise InputError('cannot resolve input: %s (%s)' % (path, error))
    if not resolved.is_file():
        raise InputError('input is not a regular file: %s' % resolved)
    if resolved.name != expected_name:
        raise InputError('input name must be %s: %s' % (expected_name, resolved))
    if not (resolved == root or root in resolved.parents):
        raise InputError('input must be below the fixed audit root %s: %s' % (root, resolved))
    return resolved


def _resolve_output(path, inputs, audit_root=None):
    root = _audit_root(audit_root, OutputError)
    raw = Path(path).expanduser()
    try:
        parent = raw.parent.resolve(strict=True)
    except (OSError, RuntimeError) as error:
        raise OutputError('output parent does not exist: %s (%s)' % (raw.parent, error))
    if not parent.is_dir():
        raise OutputError('output parent is not a directory: %s' % parent)
    if not (parent == root or root in parent.parents):
        raise OutputError('output must be below the fixed audit root %s: %s' % (root, parent))
    target = parent / raw.name
    if target.exists():
        raise OutputError('refusing to overwrite existing output: %s' % target)
    for source in inputs:
        if target == source:
            raise OutputError('output must not replace an input: %s' % target)
    return target

def _iter_jsonl(path, limits, deadline):
    size = path.stat().st_size
    if size > limits['max_bytes']:
        raise InputError('input exceeds %d bytes: %s' % (limits['max_bytes'], path))
    total = 0
    lines = 0
    with path.open('rb') as stream:
        for raw in stream:
            total += len(raw)
            lines += 1
            if total > limits['max_bytes']:
                raise InputError('input exceeds %d bytes: %s' % (limits['max_bytes'], path))
            if lines > limits['max_lines']:
                raise InputError('input exceeds %d lines: %s' % (limits['max_lines'], path))
            if deadline is not None and lines % 256 == 0 and time.monotonic() > deadline:
                raise AnalysisTimeout('analysis deadline exceeded while reading %s' % path)
            try:
                text = raw.decode('utf-8').strip()
            except UnicodeDecodeError as error:
                raise InputError('%s:%d invalid UTF-8: %s' % (path, lines, error))
            if not text:
                continue
            try:
                value = json.loads(text)
            except ValueError as error:
                raise InputError('%s:%d invalid JSON: %s' % (path, lines, error))
            if not isinstance(value, dict):
                raise InputError('%s:%d JSONL line is not an object' % (path, lines))
            yield value


def _check_deadline(deadline):
    if deadline is not None and time.monotonic() > deadline:
        raise AnalysisTimeout('analysis deadline exceeded')


def _ring_epoch(row):
    values = []
    for key in ('identity_epoch', 'scene_generation', 'generation'):
        value = as_int(row.get(key))
        if value is not None:
            values.append(str(value))
    if not values:
        return None
    if len(set(values)) == 1:
        return values[0]
    return None


def _read_ring(path, limits, deadline):
    counts = Counter()
    gaps = []
    barriers = []
    events_by_id = defaultdict(list)
    draws_by_group = defaultdict(list)
    contexts = []
    for index, row in enumerate(_iter_jsonl(path, limits, deadline)):
        event = row.get('event')
        if event == 'gap':
            first = as_int(row.get('first_sequence'))
            last = as_int(row.get('last_sequence'))
            if first is not None and last is not None and first <= last:
                gaps.append((first, last))
                counts['gaps'] += 1
            else:
                counts['unknown_records'] += 1
                barriers.append(index)
            continue
        if event == 'target_context':
            tick = as_int(row.get('record_tick'))
            identity = row.get('identity')
            epoch = _ring_epoch(row)
            npc_id = as_int(row.get('id'))
            health = as_int(row.get('target_health'))
            positive = row.get('target_hp_positive')
            if (tick is None or not isinstance(identity, str) or not identity
                    or epoch is None
                    or (health is None and not isinstance(positive, bool))):
                counts['target_context_unknown'] += 1
                continue
            contexts.append({
                'identity': identity,
                'epoch': epoch,
                'npc_id': npc_id,
                'record_tick': tick,
                'target_health': health,
                'target_hp_positive': positive if isinstance(positive, bool) else None,
                'index': index,
            })
            counts['target_context'] += 1
            continue
        if event != 'record':
            continue
        counts['records'] += 1
        kind = as_int(row.get('kind'))
        identity = row.get('identity')
        epoch = _ring_epoch(row)
        npc_id = as_int(row.get('id'))
        tick = as_int(row.get('tick'))
        if (kind not in (0, 1) or not isinstance(identity, str) or not identity
                or epoch is None or npc_id is None or tick is None):
            counts['unknown_records'] += 1
            barriers.append(index)
            continue
        counts['kind0' if kind == 0 else 'kind1'] += 1
        x = as_int(row.get('x'))
        y = as_int(row.get('y'))
        native_x = as_int(row.get('native_x'))
        native_y = as_int(row.get('native_y'))
        events_by_id[npc_id].append((tick, kind, identity, epoch, x, y))
        if kind != 1:
            continue
        sequence = as_int(row.get('sequence'))
        if (sequence is None or x is None or y is None
                or native_x is None or native_y is None):
            counts['unknown_records'] += 1
            barriers.append(index)
            continue
        serial = as_int(row.get('serial'))
        draws_by_group[(identity, epoch)].append(
            (index, sequence, tick, npc_id, x, y, native_x, native_y, serial))
    contexts.sort(key=lambda item: (item['record_tick'], item['index']))
    return {
        'counts': counts,
        'gaps': gaps,
        'barriers': sorted(barriers),
        'events_by_id': events_by_id,
        'draws_by_group': draws_by_group,
        'contexts': contexts,
    }


def _gap_between(gaps, first, last):
    for low, high in gaps:
        if not (last < low or first > high):
            return True
    return False


def _new_segment(draw):
    index, sequence, tick, npc_id, x, y, native_x, native_y, serial = draw
    return {
        'identity': None,
        'epoch': None,
        'npc_id': npc_id,
        'start_index': index,
        'end_index': index,
        'start_sequence': sequence,
        'end_sequence': sequence,
        'start_tick': tick,
        'end_tick': tick,
        'draw_records': 1,
        'position_q10': (x, y),
        'native_start_q10': (native_x, native_y),
        'native_end_q10': (native_x, native_y),
        'native_travel_px': 0.0,
        'native_max_step_px': 0.0,
        'native_moving_ms': 0,
        'native_moving_intervals': 0,
        'native_stopped_ms': 0,
        'native_stopped_intervals': 0,
        'last_serial': serial,
        'censored_end': True,
    }


def _extend_segment(segment, draw):
    index, sequence, tick, npc_id, x, y, native_x, native_y, serial = draw
    previous_tick = segment['end_tick']
    previous_native = segment['native_end_q10']
    dt = tick - previous_tick
    step = dist_px((native_x / Q10, native_y / Q10),
                   (previous_native[0] / Q10, previous_native[1] / Q10))
    segment['end_index'] = index
    segment['end_sequence'] = sequence
    segment['end_tick'] = tick
    segment['draw_records'] += 1
    segment['native_end_q10'] = (native_x, native_y)
    segment['native_travel_px'] += step
    segment['native_max_step_px'] = max(segment['native_max_step_px'], step)
    segment['last_serial'] = serial
    if dt > 0:
        if step <= NATIVE_STATIONARY_EPS_PX:
            segment['native_stopped_ms'] += dt
            segment['native_stopped_intervals'] += 1
        else:
            segment['native_moving_ms'] += dt
            segment['native_moving_intervals'] += 1


def _build_ring_segments(ring, deadline=None):
    _check_deadline(deadline)
    gaps = ring['gaps']
    barriers = ring.get('barriers', [])
    segments = []
    for group_number, ((identity, epoch), draws) in enumerate(ring['draws_by_group'].items()):
        if group_number % 32 == 0:
            _check_deadline(deadline)
        current = None
        previous = None
        for draw_number, draw in enumerate(draws):
            if draw_number % 1024 == 0:
                _check_deadline(deadline)
            if current is None:
                current = _new_segment(draw)
                current['identity'] = identity
                current['epoch'] = epoch
                previous = draw
                continue
            index, sequence, tick, npc_id, x, y, native_x, native_y, serial = draw
            previous_index, previous_sequence, previous_tick, previous_id,                 previous_x, previous_y, _, _, previous_serial = previous
            dt = tick - previous_tick
            barrier_between = any(previous_index < item < index for item in barriers)
            split = (
                sequence <= previous_sequence
                or dt < 0
                or dt > MAX_DRAW_GAP_MS
                or npc_id != previous_id
                or (x, y) != current['position_q10']
                or _gap_between(gaps, previous_sequence + 1, sequence - 1)
                or barrier_between
                or (serial is not None and previous_serial is not None
                    and serial < previous_serial)
            )
            if split:
                _finish_segment(current, segments, False)
                current = _new_segment(draw)
                current['identity'] = identity
                current['epoch'] = epoch
            else:
                current['censored_end'] = False
                _extend_segment(current, draw)
            previous = draw
        if current is not None:
            _finish_segment(current, segments, True)
    return segments


def _finish_segment(segment, segments, censored):
    segment['censored_end'] = censored
    duration = segment['end_tick'] - segment['start_tick']
    if segment['draw_records'] < 2 or duration < MIN_DRAW_HOLD_MS:
        return
    segment['duration_ms'] = duration
    segment['position_px'] = [q10_px(segment['position_q10'][0]),
                              q10_px(segment['position_q10'][1])]
    segment['native_start_px'] = [q10_px(segment['native_start_q10'][0]),
                                  q10_px(segment['native_start_q10'][1])]
    segment['native_end_px'] = [q10_px(segment['native_end_q10'][0]),
                                q10_px(segment['native_end_q10'][1])]
    segment['native_travel_px'] = round(segment['native_travel_px'], 6)
    segment['native_max_step_px'] = round(segment['native_max_step_px'], 6)
    segment['native_stopped_ratio'] = (
        round(segment['native_stopped_ms'] / float(duration), 6)
        if duration else None)
    segment['classification'] = 'continuous_draw_hold'
    segment['evidence'] = 'same identity+epoch, unchanged kind1 Q10 x/y'
    segments.append(segment)


def _attach_contexts(segments, contexts, deadline=None):
    _check_deadline(deadline)
    by_key = defaultdict(list)
    scan_count = 0
    for context in contexts:
        scan_count += 1
        if scan_count % 4096 == 0:
            _check_deadline(deadline)
        by_key[(context['identity'], context['epoch'], context['npc_id'])].append(context)
    for values in by_key.values():
        values.sort(key=lambda item: (item['record_tick'], item['index']))
    for number, segment in enumerate(segments):
        if number % 256 == 0:
            _check_deadline(deadline)
        keys = [(segment['identity'], segment['epoch'], segment['npc_id'])]
        if segment['npc_id'] is not None:
            keys.append((segment['identity'], segment['epoch'], None))
        candidates = []
        for key in keys:
            candidates.extend(by_key.get(key, []))
        eligible = []
        for item in candidates:
            scan_count += 1
            if scan_count % 4096 == 0:
                _check_deadline(deadline)
            if item['record_tick'] <= segment['end_tick']:
                eligible.append(item)
        if not eligible:
            segment['local_player_hp'] = None
            segment['local_player_hp_positive'] = None
            segment['target_context_tick'] = None
            segment['target_context_age_ms'] = None
            continue
        context = max(eligible, key=lambda item: (item['record_tick'], item['index']))
        segment['local_player_hp'] = context['target_health']
        segment['local_player_hp_positive'] = context['target_hp_positive']
        segment['target_context_tick'] = context['record_tick']
        segment['target_context_age_ms'] = segment['end_tick'] - context['record_tick']


def _internal_published(row):
    x = as_int(row.get('publishedX'))
    y = as_int(row.get('publishedY'))
    return (x, y) if x is not None and y is not None else None


def _internal_native(row):
    value = row.get('native')
    if not isinstance(value, dict):
        return None
    x = as_float(value.get('x'))
    y = as_float(value.get('y'))
    if x is None or y is None or not (0 <= x < 1600 and 0 <= y < 1600):
        return None
    return (x, y)


def _read_internal(path, limits, deadline):
    counts = Counter()
    groups = defaultdict(list)
    broken = set()
    break_all = False
    for row in _iter_jsonl(path, limits, deadline):
        counts['rows'] += 1
        tok = row.get('tok')
        npc_id = as_int(row.get('id'))
        clock = as_int(row.get('clock'))
        x = as_int(row.get('x'))
        y = as_int(row.get('y'))
        if (not isinstance(tok, str) or not tok or npc_id is None or clock is None
                or not (0 <= npc_id <= 65535) or x is None or y is None
                or not (0 <= x < 1600 * 1024 and 0 <= y < 1600 * 1024)):
            counts['unknown_samples'] += 1
            if isinstance(tok, str) and tok and npc_id is not None:
                broken.add((tok, npc_id))
            else:
                break_all = True
            continue
        published = _internal_published(row)
        native = _internal_native(row)
        moving = as_int(row.get('moving'))
        if moving not in (0, 1):
            moving = None
        authority_age = as_int(row.get('authorityAgeMs'))
        scene_clock = as_int(row.get('sceneClock'))
        seconds = as_float(row.get('s'))
        row_out = {
            'clock': clock,
            'x': x,
            'y': y,
            'published': published,
            'native': native,
            'moving': moving,
            'authority_age': authority_age,
            'scene_clock': scene_clock,
            'seconds': seconds,
        }
        if break_all or (tok, npc_id) in broken:
            row_out['break_before'] = True
            broken.discard((tok, npc_id))
            break_all = False
        groups[(tok, npc_id)].append(row_out)
        counts['samples'] += 1
    return {'counts': counts, 'groups': groups, 'broken': broken}


def _new_internal_hold(row):
    hold = {
        'tok': row['tok'],
        'npc_id': row['npc_id'],
        'start_clock': row['clock'],
        'end_clock': row['clock'],
        'samples': 1,
        'cursor_q10': (row['x'], row['y']),
        'cursor_px': [q10_px(row['x']), q10_px(row['y'])],
        'published_first': row['published'],
        'published_changed': False,
        'published_known': 0,
        'published_match': 0,
        'moving_known': 0,
        'moving_zero': 0,
        'authority_age_max': None,
        'native_first': row['native'],
        'native_last': row['native'],
        'native_step_max': None,
        'native_changed': 0,
    }
    _count_internal_sample(hold, row)
    return hold


def _count_internal_sample(hold, row):
    published = row['published']
    if published is not None:
        hold['published_known'] += 1
        if published == hold['cursor_q10']:
            hold['published_match'] += 1
        if hold['published_first'] is None:
            hold['published_first'] = published
        elif published != hold['published_first']:
            hold['published_changed'] = True
    if row['moving'] is not None:
        hold['moving_known'] += 1
        if row['moving'] == 0:
            hold['moving_zero'] += 1
    if row['authority_age'] is not None:
        hold['authority_age_max'] = max(hold['authority_age_max'] or 0,
                                        row['authority_age'])


def _extend_internal_hold(hold, previous, row):
    hold['end_clock'] = row['clock']
    hold['samples'] += 1
    _count_internal_sample(hold, row)
    if previous['native'] is not None and row['native'] is not None:
        step = dist_px(row['native'], previous['native'])
        hold['native_step_max'] = max(hold['native_step_max'] or 0.0, step)
        if step > NATIVE_STATIONARY_EPS_PX:
            hold['native_changed'] += 1
        hold['native_last'] = row['native']
    elif row['native'] is not None:
        hold['native_last'] = row['native']


def _finish_internal_hold(hold, holds, censored):
    duration = hold['end_clock'] - hold['start_clock']
    if hold['samples'] >= 2 and duration >= MIN_INTERNAL_HOLD_MS:
        published_ratio = (
            round(hold['published_match'] / float(hold['published_known']), 6)
            if hold['published_known'] else None)
        if published_ratio is None:
            published_state = 'unknown'
        elif published_ratio == 1.0 and not hold['published_changed']:
            published_state = 'equal'
        else:
            published_state = 'differs'
        hold.update({
            'duration_ms': duration,
            'censored_end': censored,
            'published_q10': hold['published_first'],
            'published_px': ([q10_px(hold['published_first'][0]),
                              q10_px(hold['published_first'][1])]
                             if hold['published_first'] is not None else None),
            'published_match_ratio': published_ratio,
            'published_state': published_state,
            'moving_zero_ratio': (
                round(hold['moving_zero'] / float(hold['moving_known']), 6)
                if hold['moving_known'] else None),
            'native_first_px': (list(hold['native_first'])
                                if hold['native_first'] is not None else None),
            'native_last_px': (list(hold['native_last'])
                               if hold['native_last'] is not None else None),
            'native_step_px_max': (round(hold['native_step_max'], 6)
                                   if hold['native_step_max'] is not None else None),
            'classification': 'private_cursor_hold',
            'evidence': 'same tok+id, unchanged Q10 cursor x/y',
        })
        holds.append(hold)


def _build_internal_holds(internal, deadline=None):
    _check_deadline(deadline)
    holds = []
    duplicates = 0
    for group_number, ((tok, npc_id), rows) in enumerate(internal['groups'].items()):
        if group_number % 32 == 0:
            _check_deadline(deadline)
        current = None
        previous = None
        for row_number, row in enumerate(rows):
            if row_number % 1024 == 0:
                _check_deadline(deadline)
            row['tok'] = tok
            row['npc_id'] = npc_id
            if current is None:
                current = _new_internal_hold(row)
                previous = row
                continue
            split = (
                row.get('break_before', False)
                or
                row['clock'] < previous['clock']
                or row['clock'] - previous['clock'] > MAX_INTERNAL_GAP_MS
                or (row['seconds'] is not None and previous['seconds'] is not None
                    and row['seconds'] < previous['seconds'])
                or (row['scene_clock'] is not None and previous['scene_clock'] is not None
                    and row['scene_clock'] < previous['scene_clock'])
                or (row['clock'] == previous['clock']
                    and (row['x'], row['y']) != (previous['x'], previous['y']))
            )
            if split:
                _finish_internal_hold(current, holds, False)
                current = _new_internal_hold(row)
            elif (row['x'], row['y']) != current['cursor_q10']:
                _finish_internal_hold(current, holds, False)
                current = _new_internal_hold(row)
            elif row['clock'] == previous['clock']:
                duplicates += 1
                continue
            else:
                _extend_internal_hold(current, previous, row)
            previous = row
        if current is not None:
            _finish_internal_hold(current, holds, True)
    internal['counts']['duplicate_samples'] = duplicates
    return holds


def _annotate_internal_holds(holds, ring, ring_segments, deadline=None):
    _check_deadline(deadline)
    counts = Counter()
    by_id = ring['events_by_id']
    event_count = 0
    for hold_number, hold in enumerate(holds):
        if hold_number % 128 == 0:
            _check_deadline(deadline)
        candidates = []
        kind1 = kind0 = same_position = 0
        for tick, kind, identity, epoch, x, y in by_id.get(hold['npc_id'], []):
            event_count += 1
            if event_count % 4096 == 0:
                _check_deadline(deadline)
            if not (hold['start_clock'] <= tick <= hold['end_clock']):
                continue
            candidate = (identity, epoch)
            if candidate not in candidates:
                candidates.append(candidate)
            if kind == 1:
                kind1 += 1
                if x == hold['cursor_q10'][0] and y == hold['cursor_q10'][1]:
                    same_position += 1
            else:
                kind0 += 1
        if len(candidates) > 1:
            association = 'ambiguous'
        elif len(candidates) == 1:
            association = 'weak_candidate'
        else:
            association = 'unknown'
        continuous = False
        if len(candidates) == 1:
            identity, epoch = candidates[0]
            for segment in ring_segments:
                if (segment['npc_id'] == hold['npc_id']
                        and segment['identity'] == identity
                        and segment['epoch'] == epoch
                        and segment['start_tick'] <= hold['start_clock']
                        and segment['end_tick'] >= hold['end_clock']):
                    continuous = True
                    break
        hold['association'] = association
        hold['ring_identity_candidates'] = [
            {'identity': identity, 'epoch': epoch} for identity, epoch in candidates[:MAX_ITEMS]]
        hold['ring_kind1_count'] = kind1
        hold['ring_kind0_count'] = kind0
        hold['ring_kind1_same_position_count'] = same_position
        hold['ring_continuous_draw_hold'] = continuous
        counts[association] += 1
    return counts


def _public_segment(segment):
    keys = (
        'identity', 'epoch', 'npc_id', 'start_tick', 'end_tick', 'duration_ms',
        'draw_records', 'position_q10', 'position_px', 'native_start_px',
        'native_end_px', 'native_travel_px', 'native_max_step_px',
        'native_moving_ms', 'native_moving_intervals', 'native_stopped_ms',
        'native_stopped_intervals', 'native_stopped_ratio', 'local_player_hp',
        'local_player_hp_positive', 'target_context_tick', 'target_context_age_ms',
        'censored_end', 'classification', 'evidence',
    )
    return {key: segment.get(key) for key in keys}


def _public_hold(hold):
    keys = (
        'tok', 'npc_id', 'start_clock', 'end_clock', 'duration_ms', 'samples',
        'cursor_q10', 'cursor_px', 'published_q10', 'published_px',
        'published_state', 'published_match_ratio', 'moving_zero_ratio',
        'native_first_px', 'native_last_px', 'native_step_px_max',
        'native_changed', 'authority_age_max', 'association',
        'ring_identity_candidates', 'ring_kind1_count', 'ring_kind0_count',
        'ring_kind1_same_position_count', 'ring_continuous_draw_hold',
        'censored_end', 'classification', 'evidence',
    )
    return {key: hold.get(key) for key in keys}


def analyze_resolved(ring_path, internal_path, limits=None, deadline=None):
    limits = dict(DEFAULT_LIMITS, **(limits or {}))
    if deadline is None:
        deadline = time.monotonic() + limits['time_limit_s']
    ring = _read_ring(ring_path, limits, deadline)
    _check_deadline(deadline)
    internal = _read_internal(internal_path, limits, deadline)
    _check_deadline(deadline)
    ring_segments = _build_ring_segments(ring, deadline)
    _check_deadline(deadline)
    _attach_contexts(ring_segments, ring['contexts'], deadline)
    _check_deadline(deadline)
    internal_holds = _build_internal_holds(internal, deadline)
    _check_deadline(deadline)
    association_counts = _annotate_internal_holds(
        internal_holds, ring, ring_segments, deadline)
    _check_deadline(deadline)
    ring_segments.sort(key=lambda item: (-item['duration_ms'], item['start_tick']))
    internal_holds.sort(key=lambda item: (-item['duration_ms'], item['start_clock']))
    ring_total = sum(item['duration_ms'] for item in ring_segments)
    _check_deadline(deadline)
    return {
        'schema': SCHEMA,
        'generated_utc': utc(),
        'relation': 'offline_read_only_weak_candidate',
        'inputs': {
            'ring': {'path': str(ring_path), 'bytes': ring_path.stat().st_size},
            'internal': {'path': str(internal_path),
                         'bytes': internal_path.stat().st_size},
        },
        'limits': {
            'max_bytes_per_input': limits['max_bytes'],
            'max_lines_per_input': limits['max_lines'],
            'time_limit_s': limits['time_limit_s'],
            'max_items_per_input': limits['max_items'],
        },
        'units': {
            'ring_xy_native': 'Q10; divide by 1024 for pixels',
            'internal_cursor_and_published': 'Q10; divide by 1024 for pixels',
            'internal_native': 'pixels',
        },
        'ring': {
            'records': ring['counts'].get('records', 0),
            'kind0_records': ring['counts'].get('kind0', 0),
            'kind1_records': ring['counts'].get('kind1', 0),
            'unknown_records': ring['counts'].get('unknown_records', 0),
            'unknown_barriers': len(ring['barriers']),
            'reader_gaps': ring['counts'].get('gaps', 0),
            'draw_hold_count': len(ring_segments),
            'draw_hold_total_ms': ring_total,
            'draw_holds': [_public_segment(item)
                           for item in ring_segments[:limits['max_items']]],
            'draw_holds_truncated': len(ring_segments) > limits['max_items'],
        },
        'internal': {
            'rows': internal['counts'].get('rows', 0),
            'samples': internal['counts'].get('samples', 0),
            'unknown_samples': internal['counts'].get('unknown_samples', 0),
            'duplicate_samples': internal['counts'].get('duplicate_samples', 0),
            'hold_count': len(internal_holds),
            'private_cursor_hold_count': len(internal_holds),
            'association_counts': dict(association_counts),
            'holds': [_public_hold(item)
                      for item in internal_holds[:limits['max_items']]],
            'holds_truncated': len(internal_holds) > limits['max_items'],
        },
        'target_context': {
            'used': 'past_only_same_identity_epoch_and_id_if_present',
            'local_player_hp_note': 'local player HP, not NPC liveness',
            'events': ring['counts'].get('target_context', 0),
            'unknown_events': ring['counts'].get('target_context_unknown', 0),
        },
        'claim': ('Offline weak-candidate correlation. Ring kind1 holds are '
                  'display-neutral draw evidence; internal cursor holds are '
                  'private_cursor_hold. No exact entity ownership is claimed.'),
        'limitations': [
            'kind0 records are never draw samples.',
            'Ring draws are processed in file order; sequence rollback, reader gaps, unknown-record barriers, time reversal, id changes and display changes split holds.',
            'Ring identity/epoch and internal tok are anonymous observation tokens, not real lifecycle identities.',
            'Same NPC short id with multiple ring identities/epochs is ambiguous.',
            'target_context requires the same identity and epoch (and id when present); only record_tick <= segment end_tick is used.',
            'internal native_moving/stopped durations are sampled interval durations between kind1 draws, not real-motion or display-motion claims; native step size is not classified as a jump.',
            'Missing or conflicting ring/internal fields are counted as unknown instead of guessed.',
        ],
    }


def analyze(ring_path, internal_path, audit_root=None, limits=None, deadline=None):
    ring = _resolve_input(ring_path, RING_NAME, audit_root)
    internal = _resolve_input(internal_path, INTERNAL_NAME, audit_root)
    return analyze_resolved(ring, internal, limits=limits, deadline=deadline)


def write_output(path, result, limits=None):
    limits = dict(DEFAULT_LIMITS, **(limits or {}))
    encoded = json.dumps(result, ensure_ascii=False, indent=2) + '\n'
    if len(encoded.encode('utf-8')) > limits['max_output_bytes']:
        raise OutputError('output exceeds %d bytes' % limits['max_output_bytes'])
    try:
        with Path(path).open('x', encoding='utf-8', newline='\n') as stream:
            stream.write(encoded)
    except FileExistsError:
        raise OutputError('refusing to overwrite existing output: %s' % path)
    return len(encoded.encode('utf-8'))


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--ring', required=True, type=Path)
    parser.add_argument('--internal', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args(argv)
    try:
        ring = _resolve_input(args.ring, RING_NAME)
        internal = _resolve_input(args.internal, INTERNAL_NAME)
        output = _resolve_output(args.output, (ring, internal))
        deadline = time.monotonic() + DEFAULT_LIMITS['time_limit_s']
        result = analyze_resolved(ring, internal, deadline=deadline)
        _check_deadline(deadline)
        size = write_output(output, result)
    except JoinError as error:
        print('error: %s' % error, file=sys.stderr)
        return error.exit_code
    summary = {
        'output': str(output),
        'bytes': size,
        'ring_draw_holds': result['ring']['draw_hold_count'],
        'internal_holds': result['internal']['hold_count'],
        'private_cursor_holds': result['internal']['private_cursor_hold_count'],
        'ambiguous_associations': result['internal']['association_counts'].get('ambiguous', 0),
    }
    print(json.dumps(summary, ensure_ascii=False))
    return 0


if __name__ == '__main__':
    sys.exit(main())
