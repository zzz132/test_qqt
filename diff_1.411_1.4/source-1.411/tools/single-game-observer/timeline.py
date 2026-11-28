"""Bounded, metadata-only observation of the next target-confirmed match.

No IO, database access, network access or clock reads. A caller must supply rows
from before arming through completion; absent history cannot prove a match was
not already running. UTC timestamps come from the server, not client rendering.
"""
from collections import deque
from copy import deepcopy
from datetime import datetime, timezone
import math
import re


def _utc(value):
    if isinstance(value, datetime):
        dt = value
    elif isinstance(value, str):
        try:
            dt = datetime.fromisoformat(value.replace('Z', '+00:00'))
        except ValueError:
            return None
    else:
        return None
    if dt.tzinfo is None:
        return None
    return dt.astimezone(timezone.utc)


def _stamp(dt):
    return dt.isoformat(timespec='microseconds').replace('+00:00', 'Z')


def _number(value):
    if isinstance(value, bool):
        return None
    try:
        n = int(value)
    except (ValueError, TypeError, OverflowError):
        return None
    if isinstance(value, float) and value != n:
        return None
    return n if 0 < n <= 0xffffffff else None


def _metric(value):
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        return None
    return value if 0 <= value <= 0xffffffffffffffff and math.isfinite(value) else None


_COMPLETE = {'competitive_room_match_completed', 'adventure_room_match_completed',
             'adventure_match_completed_room_retained'}
_STAGE = {'adventure_stage_player_settled': 'stage_player_settled',
          'adventure_stage_scene_close_scheduled': 'stage_scene_close_scheduled',
          'adventure_profile_reward_committed': 'reward_committed_log_only'}
_MAP_BEGIN = re.compile(r'^qqt_adventure_(?:game_begin_map_|next_map_)(\d+)(?:_|$)')
_COMPETITIVE_BEGIN = re.compile(r'^qqt_competitive_game_begin_map_(\d+)_family_')
_RESULT_GAME = re.compile(r'^game_(\d+)(?:_|$)')
_ROSTER = re.compile(r'^map_(\d+)_rule_')
_COUNT = re.compile(r'^confirmed_players_(\d+)$')


class Timeline:
    """One match only. snapshot() never includes account/connection/address data.

    phase=settling means a whole-match completion was logged, not that database
    settlement is proven. A stage settlement or reward schedule never completes
    the match. phase=partial preserves observations after departure/cancellation.
    """
    def __init__(self, uin, armed_utc):
        target = _number(uin)
        armed = _utc(armed_utc)
        if target is None or armed is None:
            raise ValueError('positive target and timezone-aware armed_utc required')
        self._uin, self._armed = str(target), armed
        self._phase = 'waiting'
        self._game = self._room = self._mode = None
        self._start = self._release = self._completion = None
        self._participants = None
        self._participant_source = None
        self._settlement_recipients = None
        self._start_basis = None
        self._start_earliest = self._start_latest = None
        self._route_id = None
        self._legacy_pending = {}
        self._maps, self._stages, self._events = [], [], []
        self._recent = deque(maxlen=128)
        self._preexisting = set()
        self._connections = {}  # private target-only routing hints, never emitted
        self._udp = deque(maxlen=12)
        self._udp_seen = set()
        self._seen = set()
        self._dropped = 0
        self._terminal_reason = None
        self._target_udp = {'windows': 0, 'reported_packets': 0, 'reported_bytes': 0}
        self._target_udp_seen = set()
        self._unbound_next_match = False

    def _event(self, kind, timestamp, **values):
        # The caller never supplies arbitrary descriptions or result strings.
        key = (kind, _stamp(timestamp), values.get('map_id'), values.get('stage_id'))
        if key in self._seen:
            return
        if len(self._events) >= 512:
            self._dropped += 1
            return
        self._seen.add(key)
        item = {'server_utc': _stamp(timestamp), 'kind': kind}
        item.update(values)
        self._events.append(item)

    def _map(self, map_id, timestamp, mode=None, inferred=False):
        if mode and self._mode is None:
            self._mode = mode
        if map_id is not None and map_id not in self._maps and len(self._maps) < 64:
            self._maps.append(map_id)
            self._event('map_observed', timestamp, map_id=map_id,
                        evidence='recent_room_or_target_connection' if inferred else 'exact_game_and_room')

    def _legacy_start(self, event, t, target, pair, result):
        game, room = pair
        for old, value in list(self._legacy_pending.items()):
            if (t-value['policy']).total_seconds() > 30:
                del self._legacy_pending[old]
        if not game or not room or pair in self._preexisting:
            return None
        policy = re.fullmatch(r'game_(\d+)_day_\d{4}-\d{2}-\d{2}_route_(\d+)_today_\d+_permanent_[0-9.eE+\-]+_daily_\d+', result)
        if event == 'adventure_courage_policy_frozen' and policy and int(policy[1]) == game and int(policy[2]) <= 0xffffffff:
            if pair not in self._legacy_pending and len(self._legacy_pending) < 128:
                self._legacy_pending[pair] = {'policy': t, 'timeout': None, 'route_id': int(policy[2])}
            return None
        pending = self._legacy_pending.get(pair)
        if event == 'adventure_timeout_scheduled' and pending:
            if (re.fullmatch(r'game_\d+_limit_[0-9a-z.µμ+\-]+', result)
                    and 0 <= (t-pending['policy']).total_seconds() <= 5 and pending['timeout'] is None):
                pending['timeout'] = t
            return None
        if (event == 'spectator_source_authorized' and target and result == 'source_ready'
                and pending and pending['timeout'] is not None
                and pending['policy'] <= pending['timeout'] <= t
                and 0 <= (t-pending['policy']).total_seconds() <= 30):
            return pending
        return None

    def feed(self, row):
        if not isinstance(row, dict):
            return
        t = _utc(row.get('time'))
        event = row.get('event')
        if t is None or not isinstance(event, str):
            return
        account = str(row.get('account_id', ''))
        target = account == self._uin
        room = _number(row.get('room_id'))
        game = _number(row.get('game_id'))
        result = row.get('result') if isinstance(row.get('result'), str) else ''
        parsed_game = _RESULT_GAME.match(result)
        if game is None and parsed_game:
            game = _number(parsed_game[1])
        if game is not None and parsed_game and _number(parsed_game[1]) != game:
            return
        pair = (game, room)
        connection = row.get('connection_id')
        if not isinstance(connection, str) or not connection or len(connection) > 256:
            connection = None
        # Never learn ownership from shared UDP listener identifiers.
        if (target and connection and room and row.get('network') != 'udp'
                and event != 'room_peer_udp_multicast_routed_summary'
                and (t >= self._armed or (self._armed - t).total_seconds() <= 30)):
            prior = self._connections.get(connection)
            if (prior is None or t >= prior[1]) and (prior or len(self._connections) < 16):
                self._connections[connection] = (room, t)
        # Retain only bounded pre-arm match identifiers, not raw historical rows.
        if t < self._armed:
            if (target and event == 'match_start_scene_confirmed' or event == 'adventure_courage_policy_frozen') and game and room:
                if len(self._preexisting) < 256:
                    self._preexisting.add(pair)
            return
        hint = self._connections.get(connection)
        # Only use current, target-owned connection hints; never other accounts.
        hint_room = hint[0] if hint and (0 <= (t - hint[1]).total_seconds() <= 30
                     or (self._game is not None and hint[0] == self._room and t >= self._start)) else None
        target_connection = connection is not None and hint_room is not None and hint_room == self._room
        adventure_begin = _MAP_BEGIN.match(result) if event == 'message_sent' else None
        competitive_begin = _COMPETITIVE_BEGIN.match(result) if event == 'message_sent' else None
        mapped = adventure_begin or competitive_begin
        roster = _ROSTER.match(result) if event == 'competitive_match_participants' else None
        map_id = _number(row.get('map_id'))
        inferred_room = room if room else hint_room
        mode = None
        if mapped:
            map_id = _number(mapped[1])
            mode = 'adventure' if adventure_begin else 'competitive'
        elif roster:
            map_id, mode = _number(roster[1]), 'competitive'
        legacy_ready = self._legacy_start(event, t, target, pair, result)
        if legacy_ready and self._game is not None and pair != (self._game, self._room):
            if self._completion is None:
                self._phase, self._terminal_reason = 'partial', 'different_match'
                self._event('different_match_seen_observation_closed', t)
            return
        if self._game is None:
            # Minimal pre-start hints; no raw roster, player or connection in output.
            if (mapped or roster) and inferred_room and map_id:
                self._recent.append((t, inferred_room, game, map_id, mode))
            pending = legacy_ready
            legacy = pending is not None
            scene = event == 'match_start_scene_confirmed' and target and game and room
            if not scene and not legacy:
                return
            if pair in self._preexisting:
                return
            self._game, self._room = game, room
            self._phase = 'recording'
            if legacy:
                self._start_basis = 'adventure_room_start_event_interval'
                self._start_earliest, self._start_latest = pending['policy'], pending['timeout']
                self._start = self._start_latest
                self._route_id, self._mode = pending['route_id'], 'adventure'
                self._event('adventure_room_start_interval', self._start,
                            evidence='ordered_policy_first_timeout_target_source_not_scene_confirmation')
                self._event('target_in_match_source_authorized', t)
            else:
                self._start = self._start_earliest = self._start_latest = t
                self._start_basis = 'target_scene_confirmed'
                self._event('target_scene_confirmed', t)
            matching = [h for h in self._recent if h[1] == room and h[2] in (None, game)
                        and 0 <= (t - h[0]).total_seconds() <= 10]
            if matching:
                h = max(matching, key=lambda h: h[0])
                self._map(h[3], h[0], h[4], inferred=h[2] is None)
            if map_id:
                self._map(map_id, t, mode)
            return
        if t < self._start:
            return
        exact = game == self._game and room == self._room
        # A later target game never re-arms this one-shot observer.
        if event == 'match_start_scene_confirmed' and target and game and room:
            if not exact:
                if self._completion is None:
                    self._phase = 'partial'
                    self._terminal_reason = 'different_match'
                    self._event('different_match_seen_observation_closed', t)
                return
        if self._phase == 'partial':
            return
        if (event == 'room_peer_udp_multicast_routed_summary' and target
                and room == self._room and game in (None, self._game)
                and self._phase == 'recording'):
            match = re.fullmatch(r'target_player_\d+_packets_(\d{1,20})_bytes_(\d{1,20})', result)
            key = (t, result)
            if match and key not in self._target_udp_seen and len(self._target_udp_seen) < 2048:
                packets, size = int(match[1]), int(match[2])
                if packets <= 0xffffffffffffffff and size <= 0xffffffffffffffff:
                    self._target_udp_seen.add(key)
                    self._target_udp['windows'] += 1
                    self._target_udp['reported_packets'] += packets
                    self._target_udp['reported_bytes'] += size
            return
        if event == 'udp_ingress_summary' and self._completion is None:
            # Global representative windows; never claim target packet attribution.
            report = row.get('udp_ingress')
            if isinstance(report, dict) and t not in self._udp_seen:
                sample = {'server_utc': _stamp(t), 'scope': 'server_global_window'}
                for key in ('window_ms', 'socket_read_datagrams', 'socket_read_bytes',
                            'received_datagrams', 'received_bytes', 'processed_datagrams',
                            'backpressure_events', 'backpressure_ms', 'max_queue_wait_ms',
                            'queue_p95_upper_ms', 'queue_p99_upper_ms',
                            'handler_p95_upper_ms', 'handler_p99_upper_ms',
                            'max_handler_ms'):
                    sample[key] = _metric(report.get(key))
                if sample['window_ms'] is not None and sample['window_ms'] > 0:
                    if len(self._udp_seen) < 2048:
                        self._udp_seen.add(t)
                        self._udp.append(sample)
            return
        if event == 'connection_closed' and target_connection:
            self._phase = 'settling' if self._completion is None else self._phase
            self._event('target_connection_closed', t, evidence='target_connection_room_hint')
            return
        returned = event == 'match_player_returned_to_lobby'
        if returned and exact and target_connection:
            self._phase = 'settling' if self._completion is None else self._phase
            self._event('target_returned_to_lobby', t)
            return
        if (mapped and 'game_begin_map_' in result and target_connection
                and (not account or target) and room in (None, self._room)
                and game is None):
            # Unlike next_map, an initial GAME_BEGIN may be a later match (or a
            # late initial write). Missing stable ID must never append to ours.
            self._unbound_next_match = True
            self._event('unbound_initial_begin_candidate', t,
                        evidence='cannot_prove_current_or_next_match')
            return
        target_stage_hint = event in _STAGE and target and room == self._room and game is None
        if not exact and not target_stage_hint:
            # Native map-begin sends may lack game/room fields; require target route.
            if (mapped and target_connection and (not account or target)
                    and room in (None, self._room) and game in (None, self._game)
                    and self._phase == 'recording'):
                self._map(map_id, t, mode, inferred=True)
                if result.startswith('qqt_adventure_next_map_'):
                    self._event('adventure_next_map', t, map_id=map_id,
                                evidence='target_connection_bound_to_observed_match')
            return
        if map_id:
            self._map(map_id, t, mode)
        if (mapped and result.startswith('qqt_adventure_next_map_')
                and target_connection and (not account or target)):
            self._event('adventure_next_map', t, map_id=map_id,
                        evidence='exact_game_and_room_target_connection')
        if event == 'competitive_settlement_timing' and exact:
            timing = re.fullmatch(r'prepare_ms_(\d{1,20})_persist_ms_(\d{1,20})_total_ms_(\d{1,20})_attempt_(\d{1,20})', result)
            if timing:
                values = dict(zip(('prepare_ms', 'persist_ms', 'total_ms', 'attempt'),
                                  (int(v) for v in timing.groups())))
                if all(v <= 0xffffffffffffffff for v in values.values()) and values['attempt'] > 0:
                    self._event('competitive_settlement_timing', t, **values,
                                evidence='log_only_not_database_confirmation')
            return
        if event == 'game_over_send_started' and exact and target_connection:
            # 8b7823d3 normally omits game/room on this event. Do not guess from
            # a connection alone: a queued write can belong to an older match.
            timing = re.fullmatch(r'queue_ms_(\d{1,20})_bytes_(\d{1,20})', result)
            if timing and all(int(v) <= 0xffffffffffffffff for v in timing.groups()):
                self._event('game_over_send_started', t, queue_ms=int(timing[1]),
                            bytes=int(timing[2]), evidence='exact_game_and_room_target_connection')
            return
        # Only explicit stage fields are wire identifiers; do not reinterpret
        # a different GameID as another stage of our stable match.
        stage = _number(row.get('stage_game_id'))
        if stage and stage not in self._stages and len(self._stages) < 64:
            self._stages.append(stage)
            self._event('stage_identifier_observed', t, stage_id=stage)
        if event == 'match_start_released' and self._release is None:
            count = _COUNT.fullmatch(result)
            if count and 1 <= int(count[1]) <= 65535:
                self._release, self._participants = t, int(count[1])
                self._participant_source = 'confirmed_players_release'
                self._event('all_players_confirmed_and_released', t,
                            participant_count=self._participants)
        elif event == 'match_start_cancelled':
            self._phase = 'partial'
            self._terminal_reason = 'match_start_cancelled'
            self._event('match_start_cancelled', t)
        elif event in _STAGE and (not account or target):
            self._event(_STAGE[event], t,
                        evidence='log_only_not_whole_match_completion')
        elif event in _COMPLETE and self._completion is None:
            recipients = re.fullmatch(r'game_\d+_players_(\d+)_room_preparing(?:_persistence_failed)?', result)
            if recipients and 1 <= int(recipients[1]) <= 65535:
                self._settlement_recipients = int(recipients[1])
                if self._participants is None:
                    self._participants = self._settlement_recipients
                    self._participant_source = 'settlement_recipients_not_start_confirmation'
            self._completion = t
            self._phase = 'settling'
            self._terminal_reason = 'whole_match_completion'
            if event.startswith('adventure_'):
                self._mode = 'adventure'
            elif event.startswith('competitive_'):
                self._mode = 'competitive'
            self._event('whole_match_completion_logged', t,
                        persistence_failed='persistence_failed' in result,
                        evidence='database_settlement_not_independently_verified')

    def snapshot(self):
        return deepcopy({'phase': self._phase, 'game_id': self._game,
                         'room_id': self._room, 'mode': self._mode,
                         'completed': self._completion is not None,
                         'terminal': self._terminal_reason is not None,
                         'terminal_reason': self._terminal_reason,
                         'start_anchor_coverage': 'target_scene_or_ordered_adventure_room_start_triplet',
                         'waiting_reason': 'no_new_target_scene_confirmation_or_complete_room_start_triplet' if self._game is None else None,
                         'unbound_next_match_candidate': self._unbound_next_match,
                         'map_ids': self._maps, 'stage_ids': self._stages,
                         'participant_count': self._participants,
                         'participant_count_source': self._participant_source,
                         'settlement_recipient_count': self._settlement_recipients,
                         'start_basis': self._start_basis,
                         'start_earliest_utc': _stamp(self._start_earliest) if self._start_earliest else None,
                         'start_latest_utc': _stamp(self._start_latest) if self._start_latest else None,
                         'route_id': self._route_id,
                         'armed_utc': _stamp(self._armed),
                         'started_utc': _stamp(self._start) if self._start else None,
                         'released_utc': _stamp(self._release) if self._release else None,
                         'whole_match_completed_utc': _stamp(self._completion) if self._completion else None,
                         'database_settlement_confirmed': None,
                         'events': sorted(self._events, key=lambda e: e['server_utc']),
                         'server_udp_windows': list(self._udp),
                         'target_udp_reported': dict(self._target_udp,
                             reported_packets=self._target_udp['reported_packets'] if self._target_udp['windows'] else None,
                             reported_bytes=self._target_udp['reported_bytes'] if self._target_udp['windows'] else None,
                             scope='target_sender_same_room_reported_forward_copies',
                             limitations=['sampled_route_windows_not_unique_source_datagrams',
                                          'route_windows_can_overlap_and_cross_match_edges',
                                          'no_game_id_in_native_summary']),
                         'dropped_event_count': self._dropped,
                         'unmeasured': {'client_render_ms': None, 'target_udp_packets': None,
                                        'network_rtt_ms': None},
                         'limitations': ['server_log_observations_only',
                                         'arming_requires_scene_confirmation_or_ordered_room_start_triplet',
                                         'legacy_or_mixed_capability_rooms_may_have_no_start_anchor',
                                         'pre_start_maps_may_use_bounded_routing_hints',
                                         'udp_windows_global_sampled_not_match_totals',
                                         'stage_or_reward_log_does_not_prove_whole_match_settlement']})
