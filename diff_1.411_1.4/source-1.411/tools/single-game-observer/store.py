"""Read-only, target-only settlement observations for the fixed 8b7823d3 schema.

Keep the same opening_state dictionary across polls. No query scans a reward
table by game_id alone: fresh target event nonces, or a caller's independently
confirmed_run_nonce, are required before exact composite-primary-key lookups.
No payload, completion credential, IP, or other player's identity is returned.
"""
import contextlib
import datetime as dt
import json
import math
import os
from pathlib import Path
import sqlite3
import time
import urllib.parse
import urllib.request

I64 = (1 << 63) - 1
EVENT_PK = ('uin', 'run_nonce', 'stage_game_id')
REWARD_PK = ('run_nonce', 'game_id', 'uin')


class UnsafeRead(Exception):
    pass


def _check(value, reason):
    if not value:
        raise UnsafeRead(reason)


def _integer(value, minimum=0):
    _check(type(value) is int and minimum <= value <= I64, 'invalid_numeric_field')
    return value


def _optional_number(value):
    return None if value is None else _integer(value)


def _optional_flag(value):
    if value is None:
        return None
    _check(type(value) is int and value in (0, 1), 'invalid_flag_field')
    return bool(value)


def _instant(value):
    if isinstance(value, str):
        value = dt.datetime.fromisoformat(value.replace('Z', '+00:00'))
    _check(isinstance(value, dt.datetime) and value.tzinfo is not None, 'invalid_utc_time')
    return value.astimezone(dt.timezone.utc)


def _location(db_path):
    value = os.fspath(db_path)
    if value.startswith('file:'):
        parts = urllib.parse.urlsplit(value)
        query = urllib.parse.parse_qs(parts.query)
        _check(parts.netloc in ('', 'localhost') and query == {'mode': ['ro']}
               and not parts.fragment, 'read_only_uri_required')
        value = urllib.request.url2pathname(parts.path)
    path = Path(value).resolve(strict=True)
    _check(path.is_file(), 'source_file_required')
    stat = path.stat()
    return path.as_uri() + '?mode=ro', os.path.normcase(str(path)), [stat.st_dev, stat.st_ino]


@contextlib.contextmanager
def _read(uri):
    db = sqlite3.connect(uri, uri=True, timeout=0.2)
    try:
        db.execute('PRAGMA query_only=ON')
        # A fixed instruction budget bounds even an unexpected query planner.
        instructions = 0
        def progress():
            nonlocal instructions
            instructions += 1000
            return instructions > 2_000_000
        db.set_progress_handler(progress, 1000)
        db.execute('BEGIN')
        yield db
    finally:
        db.rollback()
        db.close()


def _columns(db, table, pk):
    # table names are internal constants, never caller values.
    info = db.execute('PRAGMA table_info(' + table + ')').fetchall()
    columns = {r[1] for r in info}
    actual = tuple(r[1] for r in sorted(info, key=lambda r: r[5]) if r[5])
    _check(actual == pk, 'missing_or_incompatible_primary_key')
    return columns


def _event_rows(db, uin):
    cols = _columns(db, 'player_match_reward_events', EVENT_PK)
    _check('applied_utc' in cols, 'event_time_missing')
    # The leading UIN primary-key column seeks only this target's history.
    return db.execute('SELECT run_nonce,stage_game_id,applied_utc '
                      'FROM player_match_reward_events WHERE uin=?', (uin,)).fetchall()


def _balances(db, uin):
    _columns(db, 'local_players', ('uin',))
    fields = []
    for name in ('points', 'extended_points'):
        fields.append("CASE WHEN json_valid(profile_json) THEN CASE WHEN "
            "json_type(profile_json,'$.game_info." + name + "')='integer' THEN "
            "json_extract(profile_json,'$.game_info." + name + "') END END")
    row = db.execute('SELECT ' + ','.join(fields) + ' FROM local_players WHERE uin=?',
                     (uin,)).fetchone()
    _check(row is not None, 'target_player_missing')
    return {'points': row[0] if type(row[0]) is int and row[0] >= 0 else None,
            'extended_points': row[1] if type(row[1]) is int else None}


def opening(db_path, uin):
    """One consistent read: target balance + exact target receipt-key baseline."""
    try:
        _integer(uin, 1)
        uri, path, identity = _location(db_path)
        with _read(uri) as db:
            stamp = dt.datetime.now(dt.timezone.utc).isoformat()
            balances = _balances(db, uin)
            rows = _event_rows(db, uin)
            baseline = []
            for nonce, game, applied in rows:
                _check(type(nonce) is str and nonce, 'invalid_event_key')
                _integer(game, 1)
                baseline.append([nonce, game])
            latest = max((_instant(r[2]) for r in rows), default=None)
        return {'status': 'ok', 'uin': uin, 'opened_utc': stamp, 'balances': balances,
                'last_reward_utc': latest.isoformat() if latest else None,
                '_source_path': path, '_source_identity': identity,
                '_baseline_event_keys': baseline, '_games': {}}
    except UnsafeRead as exc:
        return {'status': 'unknown', 'reason': str(exc)}
    except (OSError, sqlite3.Error, ValueError, TypeError):
        return {'status': 'unknown', 'reason': 'opening_read_unavailable'}


def _exact(db, table, columns, nonce, game_id, uin):
    available = _columns(db, table, REWARD_PK)
    selection = ','.join(name if name in available else 'NULL AS ' + name for name in columns)
    row = db.execute('SELECT ' + selection + ' FROM ' + table +
        ' WHERE run_nonce=? AND game_id=? AND uin=?', (nonce, game_id, uin)).fetchone()
    return dict(zip(columns, row)) if row is not None else None


def _object(text):
    def pairs(items):
        result = {}
        for k, v in items:
            _check(k not in result, 'duplicate_receipt_field')
            result[k] = v
        return result
    value = json.loads(text, object_pairs_hook=pairs)
    _check(type(value) is dict, 'invalid_receipt_payload')
    return value


def _recipients(db, nonce, game_id):
    try:
        _columns(db, 'room_settlement_batches', ('run_nonce', 'game_id'))
        row = db.execute('SELECT recipients FROM room_settlement_batches '
                         'WHERE run_nonce=? AND game_id=?', (nonce, game_id)).fetchone()
        return _integer(row[0]) if row else None
    except UnsafeRead:
        return None


def _competitive(db, nonce, game_id, uin, committed):
    row = _exact(db, 'competitive_settlement_receipts', ('payload',), nonce, game_id, uin)
    if row is None:
        return None
    obj = _object(row['payload'])
    points = _integer(obj.get('Points'))
    money = _integer(obj['Money']) if 'Money' in obj else None
    total_points = _integer(obj['TotalPoints']) if 'TotalPoints' in obj else None
    total_money = _integer(obj['TotalMoney']) if 'TotalMoney' in obj else None
    return {'status': 'final', 'mode': 'competitive', 'game_id': game_id,
            'committed_utc': committed.isoformat(),
            'awarded': {'competitive_points': points, 'adventure_points': 0, 'money': money},
            'deducted': {'experience': 0, 'courage': 0},
            'net': {'competitive_points': points, 'adventure_points': 0},
            'total_points': total_points, 'total_money': total_money,
            'daily_points_capped': obj.get('DailyPointsCapped') if
                type(obj.get('DailyPointsCapped')) is bool else None,
            'settlement_recipients': _recipients(db, nonce, game_id)}


def _adventure(db, nonce, game_id, uin, armed):
    names = ('ready', 'finalized', 'voided', 'won', 'updated_unix', 'awarded_experience',
             'deducted_experience', 'deducted_courage', 'whole_elapsed_ms',
             'shortest_stage_ms', 'route_id', 'base_courage', 'clear_time_violated')
    row = _exact(db, 'adventure_reward_ledger', names, nonce, game_id, uin)
    if row is None:
        return None
    stamp = _integer(row['updated_unix'])
    # Seconds-resolution timestamps overlapping the arming instant do not prove
    # that this old game ID belongs to a new observation. Fail conservatively.
    if stamp < math.ceil(armed.timestamp()):
        return None
    final, voided = _integer(row['finalized']), _integer(row['voided'])
    _check(final in (0, 1) and voided in (0, 1) and not (final and voided),
           'conflicting_adventure_state')
    result = {'status': 'voided' if voided else ('final' if final else 'pending'),
              'mode': 'adventure', 'game_id': game_id, 'updated_unix': stamp,
              'committed_utc': dt.datetime.fromtimestamp(stamp, dt.timezone.utc).isoformat()
                  if final else None,
              'ready': _optional_flag(row['ready']), 'won': _optional_flag(row['won']),
              'whole_elapsed_ms': _optional_number(row['whole_elapsed_ms']),
              'shortest_stage_ms': _optional_number(row['shortest_stage_ms']),
              'route_id': _optional_number(row['route_id']),
              'base_courage': _optional_number(row['base_courage']),
              'clear_time_violated': _optional_flag(row['clear_time_violated'])}
    if final:
        award = _integer(row['awarded_experience'])
        dexp, dcourage = _integer(row['deducted_experience']), _integer(row['deducted_courage'])
        result.update(awarded={'competitive_points': 0, 'adventure_points': award},
                      deducted={'experience': dexp, 'courage': dcourage},
                      net={'competitive_points': 0, 'adventure_points': award - dexp - dcourage},
                      settlement_recipients=_recipients(db, nonce, game_id))
    return result


def ledger(db_path, uin, game_id, armed_utc, opening_state, mode=None):
    """Observe only this armed round; retain opening_state between calls.

    If trusted current-process evidence supplies its nonce, the caller may set
    opening_state['confirmed_run_nonce']. This never authorizes a broad scan.
    Without a fresh target event or a confirmed nonce, status stays pending.
    """
    started = time.perf_counter()
    base_result = {'status': 'pending', 'game_id': game_id,
                   'mode': mode if mode in ('adventure', 'competitive') else None}
    try:
        _integer(uin, 1); _integer(game_id, 1)
        _check(mode in (None, 'adventure', 'competitive'), 'invalid_mode')
        armed = _instant(armed_utc)
        _check(isinstance(opening_state, dict) and opening_state.get('status') == 'ok'
               and opening_state.get('uin') == uin, 'opening_target_mismatch')
        uri, path, identity = _location(db_path)
        _check(path == opening_state.get('_source_path') and
               identity == opening_state.get('_source_identity'), 'source_identity_changed')
        old_keys = {tuple(k) for k in opening_state['_baseline_event_keys']}
        confirmed = opening_state.get('confirmed_run_nonce')
        _check(confirmed is None or (type(confirmed) is str and bool(confirmed)),
               'invalid_confirmed_nonce')
        with _read(uri) as db:
            fresh = {}
            for nonce, stage, applied in _event_rows(db, uin):
                _check(type(nonce) is str and nonce, 'invalid_event_key')
                _integer(stage, 1)
                when = _instant(applied)
                if (nonce, stage) not in old_keys and when >= armed:
                    fresh[(nonce, stage)] = when
            candidates = []
            failures = []
            if mode in (None, 'competitive'):
                for (nonce, stage), when in fresh.items():
                    if stage != game_id:
                        continue
                    try:
                        result = _competitive(db, nonce, game_id, uin, when)
                        if result is not None:
                            candidates.append(result)
                    except (UnsafeRead, ValueError, TypeError, sqlite3.Error):
                        failures.append('competitive_receipt_unavailable')
            if mode in (None, 'adventure'):
                nonces = {nonce for nonce, _ in fresh}
                if confirmed:
                    nonces.add(confirmed)
                for nonce in nonces:
                    # A first-stage event already in the arming snapshot proves
                    # that this process/game combination predates observation.
                    if (nonce, game_id) in old_keys:
                        continue
                    try:
                        result = _adventure(db, nonce, game_id, uin, armed)
                        if result is not None:
                            candidates.append(result)
                    except (UnsafeRead, ValueError, TypeError, sqlite3.Error):
                        failures.append('adventure_receipt_unavailable')
            if len(candidates) > 1 or (candidates and failures):
                base_result.update(status='ambiguous', reason='multiple_or_conflicting_round_candidates')
            elif candidates:
                base_result = candidates[0]
            elif failures:
                base_result.update(status='unknown', reason=';'.join(sorted(set(failures))))
            else:
                base_result['reason'] = 'no_new_target_receipt_for_this_round'
    except UnsafeRead as exc:
        base_result.update(status='unknown', reason=str(exc))
    except (OSError, sqlite3.Error, ValueError, TypeError, KeyError, OverflowError):
        base_result.update(status='unknown', reason='ledger_read_unavailable')
    base_result['database_query_ms'] = round((time.perf_counter() - started) * 1000, 3)
    return base_result


def discover_settlements(db_path, uin, armed_utc, opening_state):
    """Discover exact finalized target receipts without a scene-confirmed ID.

    8b7823d3 match_start_dispatch.go:485-486 initializes adventure stable
    CurrentGameID and first CurrentStageGameID identically. Later stages change
    only RewardEventID (application/pet_growth.go:37). Therefore an event stage
    may identify an adventure ONLY when that exact key exists in the authority
    ledger. Never infer the stable ID from another stage, its minimum or order.
    No nonce, UIN, path, account JSON or raw receipt payload is returned.
    """
    started = time.perf_counter()
    limit = 32
    result = dict(status='pending', fresh_events=0, fresh_event_min_utc=None,
                  fresh_event_max_utc=None, candidates=[], candidate_limit=limit,
                  candidate_limit_reached=False,
                  limitations=['database_settlement_not_actual_start_or_client_render',
                               'adventure_requires_exact_first_stage_stable_ledger_key',
                               'multiple_or_limited_candidates_do_not_identify_one_observed_match'])
    try:
        _integer(uin, 1)
        armed = _instant(armed_utc)
        _check(isinstance(opening_state, dict) and opening_state.get('status') == 'ok'
               and opening_state.get('uin') == uin, 'opening_target_mismatch')
        uri, path, source_id = _location(db_path)
        _check(path == opening_state.get('_source_path') and
               source_id == opening_state.get('_source_identity'), 'source_identity_changed')
        baseline = {tuple(k) for k in opening_state['_baseline_event_keys']}
        selected = []
        earliest = latest = None
        failures = 0
        with _read(uri) as db:
            cols = _columns(db, 'player_match_reward_events', EVENT_PK)
            _check('applied_utc' in cols, 'event_time_missing')
            # Index prefix UIN bounds the history read to this account. Retain
            # only a bounded number of oldest fresh candidate events in memory.
            cursor = db.execute('SELECT run_nonce,stage_game_id,applied_utc '
                                'FROM player_match_reward_events WHERE uin=?', (uin,))
            for nonce, stage, applied in cursor:
                _check(type(nonce) is str and bool(nonce), 'invalid_event_key')
                _integer(stage, 1)
                when = _instant(applied)
                if (nonce, stage) in baseline or when < armed:
                    continue
                result['fresh_events'] += 1
                earliest = min(earliest, when) if earliest else when
                latest = max(latest, when) if latest else when
                selected.append((when, nonce, stage))
                selected.sort()
                if len(selected) > limit:
                    selected.pop()
            result['fresh_event_min_utc'] = earliest.isoformat() if earliest else None
            result['fresh_event_max_utc'] = latest.isoformat() if latest else None
            result['candidate_limit_reached'] = result['fresh_events'] > limit
            for when, nonce, stage in selected:
                for mode in ('competitive', 'adventure'):
                    try:
                        candidate = (_competitive(db, nonce, stage, uin, when) if mode == 'competitive'
                                     else _adventure(db, nonce, stage, uin, armed))
                        if candidate is None or candidate.get('status') != 'final':
                            continue
                        if len(result['candidates']) >= limit:
                            result['candidate_limit_reached'] = True
                            continue
                        result['candidates'].append(dict(candidate,
                            event_applied_utc=when.isoformat(),
                            evidence='fresh_target_event_and_exact_final_receipt',
                            start_time_proven=False))
                    except (UnsafeRead, ValueError, TypeError, sqlite3.Error, OverflowError):
                        failures += 1
            result['candidate_read_failures'] = failures
        candidates = result['candidates']
        if result['candidate_limit_reached']:
            result['status'] = 'limited'
        elif len(candidates) > 1 or (candidates and failures):
            result['status'] = 'ambiguous'
        elif candidates:
            result['status'] = 'confirmed'
        elif failures:
            result.update(status='unknown', reason='candidate_receipt_read_unavailable')
    except UnsafeRead as exc:
        result.update(status='unknown', reason=str(exc))
    except (OSError, sqlite3.Error, ValueError, TypeError, KeyError, OverflowError):
        result.update(status='unknown', reason='settlement_discovery_unavailable')
    result['database_query_ms'] = round((time.perf_counter() - started) * 1000, 3)
    return result
