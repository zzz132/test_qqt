"""Synthetic metadata tests; no installed client, accounts or network involved."""
import json
import unittest
from timeline import Timeline

TARGET = '987654321'
ARM = '2026-11-24T00:00:00Z'


def row(event, second=1, **fields):
    value = {'event': event, 'time': '2026-11-24T00:00:%02dZ' % second}
    value.update(fields)
    return value


def start(t, second=2, **fields):
    data = dict(account_id=TARGET, room_id='7', game_id=100)
    data.update(fields)
    t.feed(row('match_start_scene_confirmed', second, **data))


class TimelineTests(unittest.TestCase):
    def test_next_match_only_and_release_count(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('match_start_scene_confirmed', 1, account_id='555555555', room_id=7, game_id=99))
        t.feed(row('match_start_released', 1, room_id=7, game_id=99, result='confirmed_players_8'))
        self.assertEqual(t.snapshot()['phase'], 'waiting')
        start(t)
        t.feed(row('match_start_released', 3, room_id=8, game_id=100, result='confirmed_players_8'))
        t.feed(row('match_start_released', 3, room_id=7, game_id=101, result='confirmed_players_6'))
        self.assertIsNone(t.snapshot()['participant_count'])
        t.feed(row('match_start_released', 3, room_id=7, game_id=100, result='confirmed_players_4'))
        t.feed(row('match_start_released', 4, room_id=7, game_id=100, result='confirmed_players_9'))
        self.assertEqual(t.snapshot()['participant_count'], 4)
        start(t, 5, game_id=101)
        snap = t.snapshot()
        self.assertEqual(snap['game_id'], 100)
        self.assertEqual(snap['phase'], 'partial')
        self.assertTrue(snap['terminal'])
        self.assertFalse(snap['completed'])

    def test_mid_match_does_not_anchor_from_replies_or_old_confirmation(self):
        t = Timeline(TARGET, '2026-11-24T00:00:02Z')
        start(t, 1)
        t.feed(row('match_start_released', 3, room_id=7, game_id=100, result='confirmed_players_4'))
        start(t, 4)  # Replayed pre-existing match is still not a new one.
        self.assertEqual(t.snapshot()['phase'], 'waiting')
        start(t, 5, game_id=101)
        self.assertEqual(t.snapshot()['game_id'], 101)

    def test_recent_map_hints_and_expiry(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('competitive_match_participants', 1, room_id=7,
                   result='map_450_rule_13_teams_2_player_13_team_1'))
        start(t)
        self.assertEqual(t.snapshot()['map_ids'], [450])
        self.assertEqual(t.snapshot()['mode'], 'competitive')
        t2 = Timeline(TARGET, ARM)
        t2.feed(row('competitive_match_participants', 1, room_id=7, result='map_999_rule_1'))
        start(t2, 20)
        self.assertEqual(t2.snapshot()['map_ids'], [])

    def test_adventure_stage_does_not_complete_whole_match(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('request', 1, account_id=TARGET, connection_id='private-connection', room_id=7))
        t.feed(row('message_sent', 1, connection_id='private-connection', result='qqt_adventure_game_begin_map_1801'))
        start(t)
        t.feed(row('adventure_stage_player_settled', 3, account_id=TARGET, room_id=7,
                   result='game_100_player_9_reason_2', stage_game_id=800))
        t.feed(row('adventure_stage_scene_close_scheduled', 4, account_id=TARGET, room_id=7,
                   result='player_9_grace_5s'))
        t.feed(row('message_sent', 5, connection_id='private-connection', result='qqt_adventure_next_map_1802'))
        t.feed(row('technical', 6, room_id=7, game_id=100, stage_game_id=801))
        t.feed(row('technical', 6, room_id=8, game_id=100, stage_game_id=802, map_id=999))
        t.feed(row('technical', 6, room_id=7, game_id=101, stage_game_id=803, map_id=999))
        snap = t.snapshot()
        self.assertEqual(snap['phase'], 'recording')
        self.assertFalse(snap['completed'])
        self.assertFalse(snap['terminal'])
        self.assertEqual(snap['map_ids'], [1801, 1802])
        self.assertEqual(snap['stage_ids'], [800, 801])
        self.assertIn('stage_scene_close_scheduled', [e['kind'] for e in snap['events']])
        t.feed(row('adventure_room_match_completed', 7, room_id=7,
                   result='game_100_players_4_room_preparing_persistence_failed'))
        snap = t.snapshot()
        self.assertTrue(snap['completed'])
        self.assertTrue(snap['terminal'])
        self.assertEqual(snap['phase'], 'settling')
        self.assertIsNone(snap['database_settlement_confirmed'])
        self.assertTrue(snap['events'][-1]['persistence_failed'])

    def test_single_disconnect_waits_for_inflight_settlement(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('target_context', 1, account_id=TARGET, room_id=7, connection_id='private-connection'))
        start(t)
        t.feed(row('connection_closed', 50, connection_id='private-connection',
                   remote_address='sensitive:18000'))  # Long match; bound route still known.
        snap = t.snapshot()
        self.assertEqual(snap['phase'], 'settling')
        self.assertFalse(snap['terminal'])
        self.assertFalse(snap['completed'])
        t.feed(row('competitive_room_match_completed', 51, room_id=7, result='game_100_players_2_room_preparing'))
        self.assertTrue(t.snapshot()['completed'])

    def test_other_connection_close_and_wrong_room_completion_ignored(self):
        t = Timeline(TARGET, ARM)
        start(t)
        t.feed(row('connection_closed', 3, connection_id='someone-else'))
        t.feed(row('adventure_room_match_completed', 4, room_id=8, result='game_100_players_4_room_preparing'))
        self.assertEqual(t.snapshot()['phase'], 'recording')

    def test_target_udp_report_scope_dedup_and_privacy(self):
        t = Timeline(TARGET, ARM)
        start(t)
        good = row('room_peer_udp_multicast_routed_summary', 3, account_id=TARGET,
                   room_id=7, result='target_player_88_packets_5_bytes_400',
                   remote_address='192.0.2.1:18000', connection_id='secret', secret='PRIVATE')
        t.feed(good)
        t.feed(good)
        t.feed(dict(good, account_id='111111111', time='2026-11-24T00:00:04Z'))
        t.feed(dict(good, room_id=8, time='2026-11-24T00:00:04Z'))
        t.feed(dict(good, game_id=101, time='2026-11-24T00:00:04Z'))
        snap = t.snapshot()
        self.assertEqual(snap['target_udp_reported']['windows'], 1)
        self.assertEqual(snap['target_udp_reported']['reported_packets'], 5)
        self.assertEqual(snap['target_udp_reported']['reported_bytes'], 400)
        encoded = json.dumps(snap)
        for private in (TARGET, '111111111', 'target_player_88', '192.0.2.1', '18000', 'PRIVATE', 'secret'):
            self.assertNotIn(private, encoded)
        self.assertIsNone(snap['unmeasured']['target_udp_packets'])

    def test_global_udp_windows_are_separate_and_bounded(self):
        t = Timeline(TARGET, ARM)
        start(t)
        for second in range(3, 22):
            t.feed(row('udp_ingress_summary', second, udp_ingress={
                'window_ms': 10000, 'socket_read_datagrams': 900, 'received_bytes': 1000,
                'remote_address': 'PRIVATE', 'received_datagrams': 'not-numeric'}))
        samples = t.snapshot()['server_udp_windows']
        self.assertEqual(len(samples), 12)
        self.assertIsNone(samples[0]['received_datagrams'])
        self.assertNotIn('PRIVATE', json.dumps(samples))

    def test_prearm_target_connection_hint_but_shared_udp_is_not_owned(self):
        t = Timeline(TARGET, '2026-11-24T00:00:02Z')
        t.feed(row('target_context', 1, account_id=TARGET, room_id=7, connection_id='tcp-owned'))
        t.feed(row('message_sent', 3, connection_id='tcp-owned', result='qqt_adventure_game_begin_map_1801'))
        start(t, 4)
        self.assertEqual(t.snapshot()['map_ids'], [1801])
        t.feed(row('room_peer_udp_multicast_routed_summary', 5, account_id=TARGET, room_id=7,
                   connection_id='shared-udp', network='udp', result='target_player_8_packets_1_bytes_80'))
        t.feed(row('message_sent', 6, connection_id='shared-udp', result='qqt_adventure_next_map_999'))
        self.assertEqual(t.snapshot()['map_ids'], [1801])
        self.assertIsNone(Timeline(TARGET, ARM).snapshot()['target_udp_reported']['reported_packets'])

    def test_settlement_timing_only_real_fields_and_exact_pair(self):
        t = Timeline(TARGET, ARM)
        start(t)
        valid = row('competitive_settlement_timing', 3, room_id=7, game_id=100,
                    result='prepare_ms_12_persist_ms_30_total_ms_50_attempt_2', secret='PRIVATE')
        t.feed(dict(valid, room_id=8))
        t.feed(dict(valid, game_id=101))
        t.feed(dict(valid, game_id=None, account_id=TARGET))
        t.feed(dict(valid, result=valid['result'] + '_PRIVATE'))
        t.feed(valid)
        events = [e for e in t.snapshot()['events'] if e['kind'] == 'competitive_settlement_timing']
        self.assertEqual(len(events), 1)
        self.assertEqual([events[0][k] for k in ('prepare_ms','persist_ms','total_ms','attempt')], [12,30,50,2])
        self.assertFalse(t.snapshot()['completed'])

    def test_game_over_send_requires_exact_pair_not_connection_guess(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('target_context', 1, account_id=TARGET, room_id=7, connection_id='owned'))
        start(t)
        actual_native = row('game_over_send_started', 3, connection_id='owned', result='queue_ms_8_bytes_320')
        t.feed(actual_native)  # Native source lacks match fields: intentionally unmeasurable.
        t.feed(dict(actual_native, room_id=7, game_id=101))
        t.feed(dict(actual_native, room_id=8, game_id=100))
        t.feed(dict(actual_native, room_id=7, game_id=100, connection_id='other'))
        self.assertFalse(any(e['kind'] == 'game_over_send_started' for e in t.snapshot()['events']))
        t.feed(dict(actual_native, room_id=7, game_id=100))
        event = t.snapshot()['events'][-1]
        self.assertEqual((event['queue_ms'], event['bytes']), (8, 320))

    def test_next_stage_known_target_connection_and_global_queue_fields(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('target_context', 1, account_id=TARGET, room_id=7, connection_id='owned'))
        start(t)
        t.feed(row('message_sent', 30, connection_id='owned', result='qqt_adventure_next_map_1803'))
        t.feed(row('message_sent', 31, connection_id='owned', result='qqt_adventure_next_map_1803'))
        t.feed(row('message_sent', 32, connection_id='other', result='qqt_adventure_next_map_999'))
        self.assertEqual(t.snapshot()['map_ids'], [1803])
        self.assertEqual(len([e for e in t.snapshot()['events'] if e['kind'] == 'adventure_next_map']), 2)
        self.assertFalse(t.snapshot()['completed'])
        t.feed(row('udp_ingress_summary', 33, udp_ingress={
            'window_ms': 10000, 'queue_p95_upper_ms': 2, 'queue_p99_upper_ms': 5,
            'backpressure_events': 1, 'backpressure_ms': 3.5, 'remote_address':'PRIVATE'}))
        window = t.snapshot()['server_udp_windows'][0]
        self.assertEqual(window['scope'], 'server_global_window')
        self.assertEqual((window['queue_p95_upper_ms'],window['queue_p99_upper_ms'],window['backpressure_ms']), (2,5,3.5))
        self.assertNotIn('PRIVATE',json.dumps(t.snapshot()))

    def test_no_unsafe_legacy_fallback_and_competitive_map_hint(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('target_context', 1, account_id=TARGET, room_id=7, connection_id='owned'))
        t.feed(row('message_sent', 2, connection_id='owned', result='qqt_competitive_game_begin_map_77_family_brawl'))
        t.feed(row('competitive_match_participants', 2, room_id=7, result='map_77_rule_1_teams_2'))
        self.assertEqual(t.snapshot()['phase'], 'waiting')
        self.assertIn('no_new_target_scene', t.snapshot()['waiting_reason'])
        start(t, 3)
        self.assertEqual(t.snapshot()['map_ids'], [77])
        self.assertEqual(t.snapshot()['mode'], 'competitive')

    def test_initial_begin_without_new_game_never_crosses_match_boundary(self):
        t = Timeline(TARGET, ARM)
        t.feed(row('target_context', 1, account_id=TARGET, room_id=7, connection_id='owned'))
        start(t)
        t.feed(row('message_sent', 3, connection_id='owned', result='qqt_adventure_next_map_1802'))
        t.feed(row('message_sent', 4, connection_id='owned', result='qqt_adventure_game_begin_map_999'))
        snap = t.snapshot()
        self.assertEqual(snap['map_ids'], [1802])
        self.assertTrue(snap['unbound_next_match_candidate'])
        self.assertFalse(snap['terminal'])
        self.assertFalse(snap['completed'])
        start(t, 5, game_id=101)
        self.assertEqual(t.snapshot()['phase'], 'partial')
        self.assertEqual(t.snapshot()['game_id'], 100)

    def legacy_rows(self, game=100, room=7, account=TARGET):
        return [row('adventure_courage_policy_frozen', 1, room_id=room,
                    result='game_%d_day_2026-11-24_route_8_today_8_permanent_1_daily_2'%game),
                dict(row('adventure_timeout_scheduled',1,room_id=room,
                    result='game_%d_limit_10m0s'%game),time='2026-11-24T00:00:01.004599Z'),
                row('spectator_source_authorized',2,account_id=account,room_id=room,game_id=game,
                    connection_id='target-private',result='source_ready')]

    def test_ordered_legacy_triplet_has_interval_not_scene_and_end_count_source(self):
        t=Timeline(TARGET,ARM)
        for item in self.legacy_rows():t.feed(item)
        snap=t.snapshot()
        self.assertEqual(snap['phase'],'recording')
        self.assertEqual(snap['start_basis'],'adventure_room_start_event_interval')
        self.assertEqual(snap['route_id'],8)
        self.assertIn('01.000000Z',snap['start_earliest_utc'])
        self.assertIn('01.004599Z',snap['start_latest_utc'])
        self.assertNotIn('target_scene_confirmed',[e['kind'] for e in snap['events']])
        t.feed(row('adventure_timeout_scheduled',3,room_id=7,result='game_100_limit_10m0s'))
        self.assertEqual(t.snapshot()['start_latest_utc'],snap['start_latest_utc'])
        t.feed(row('adventure_room_match_completed',4,room_id=7,result='game_100_players_4_room_preparing'))
        snap=t.snapshot()
        self.assertEqual(snap['participant_count'],4)
        self.assertEqual(snap['settlement_recipient_count'],4)
        self.assertEqual(snap['participant_count_source'],'settlement_recipients_not_start_confirmation')
        self.assertTrue(snap['completed'])

    def test_legacy_missing_reordered_expired_or_wrong_identity_does_not_anchor(self):
        valid=self.legacy_rows()
        bad_cases=[valid[1:], [valid[0],valid[2]], [valid[1],valid[0],valid[2]],
                   self.legacy_rows(account='111111111'),
                   [valid[0],dict(valid[1],room_id=8),valid[2]],
                   [valid[0],dict(valid[1],result='game_101_limit_10m0s'),valid[2]],
                   [valid[0],dict(valid[1],time='2026-11-24T00:00:10Z'),dict(valid[2],time='2026-11-24T00:00:11Z')],
                   [valid[0],valid[1],dict(valid[2],time='2026-11-24T00:00:40Z')]]
        for rows in bad_cases:
            t=Timeline(TARGET,ARM)
            for item in rows:t.feed(item)
            self.assertEqual(t.snapshot()['phase'],'waiting',rows)
        t=Timeline(TARGET,'2026-11-24T00:00:01.001Z')
        for item in valid:t.feed(item)
        self.assertEqual(t.snapshot()['phase'],'waiting')

    def test_next_legacy_triplet_closes_old_without_rearming(self):
        t=Timeline(TARGET,ARM)
        start(t)
        for item in self.legacy_rows(game=101):
            item=dict(item,time=item['time'].replace('00:00:01','00:00:03').replace('00:00:02','00:00:04'))
            t.feed(item)
        self.assertEqual(t.snapshot()['game_id'],100)
        self.assertEqual(t.snapshot()['terminal_reason'],'different_match')

    def test_release_and_settlement_counts_are_not_conflated(self):
        t=Timeline(TARGET,ARM);start(t)
        t.feed(row('match_start_released',3,room_id=7,game_id=100,result='confirmed_players_4'))
        t.feed(row('competitive_room_match_completed',4,room_id=7,result='game_100_players_3_room_preparing'))
        snap=t.snapshot()
        self.assertEqual(snap['participant_count'],4)
        self.assertEqual(snap['participant_count_source'],'confirmed_players_release')
        self.assertEqual(snap['settlement_recipient_count'],3)

    def test_validation_and_snapshot_copy(self):
        with self.assertRaises(ValueError):
            Timeline(TARGET, '2026-11-24T00:00:00')
        t = Timeline(TARGET, ARM)
        for malformed in (None, 'raw', {}, {'time': 'invalid', 'event': 'x'}):
            t.feed(malformed)
        start(t)
        snap = t.snapshot()
        snap['map_ids'].append(999)
        self.assertEqual(t.snapshot()['map_ids'], [])
        t.feed(row('match_start_released', 3, room_id=7, game_id=100,
                   result='confirmed_players_4 PRIVATE'))
        self.assertIsNone(t.snapshot()['participant_count'])


if __name__ == '__main__':
    unittest.main()
