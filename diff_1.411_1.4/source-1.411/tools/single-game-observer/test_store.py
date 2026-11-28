"""Synthetic databases only. Run with python -B test_store.py."""
import datetime as dt
import json
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest import mock

import store

N1, N2 = 'a' * 32, 'b' * 32
ARM = dt.datetime(2026, 11, 24, 1, 0, tzinfo=dt.timezone.utc)
STAMP = (ARM + dt.timedelta(seconds=20)).isoformat().replace('+00:00', 'Z')


class StoreTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.path = Path(self.tmp.name) / 'synthetic.sqlite'
        self.db = sqlite3.connect(self.path)
        self.db.executescript('''
            CREATE TABLE local_players(uin INTEGER PRIMARY KEY,profile_json TEXT);
            CREATE TABLE player_match_reward_events(uin INTEGER,run_nonce TEXT,
                stage_game_id INTEGER,applied_utc TEXT,PRIMARY KEY(uin,run_nonce,stage_game_id));
            CREATE TABLE competitive_settlement_receipts(run_nonce TEXT,game_id INTEGER,
                uin INTEGER,payload TEXT,PRIMARY KEY(run_nonce,game_id,uin));
            CREATE TABLE adventure_reward_ledger(run_nonce TEXT,game_id INTEGER,uin INTEGER,
                ready INTEGER,finalized INTEGER,voided INTEGER,won INTEGER,updated_unix INTEGER,
                awarded_experience INTEGER,deducted_experience INTEGER,deducted_courage INTEGER,
                whole_elapsed_ms INTEGER,shortest_stage_ms INTEGER,route_id INTEGER,
                base_courage INTEGER,clear_time_violated INTEGER,PRIMARY KEY(run_nonce,game_id,uin));
            CREATE TABLE room_settlement_batches(run_nonce TEXT,game_id INTEGER,
                recipients INTEGER,PRIMARY KEY(run_nonce,game_id));
        ''')
        self.db.execute('INSERT INTO local_players VALUES(?,?)',
                        (10, json.dumps({'game_info': {'points': 100, 'extended_points': -30},
                                         'secret': 'MUST_NOT_RETURN'})))
        self.db.execute('INSERT INTO local_players VALUES(?,?)',
                        (20, json.dumps({'game_info': {'points': 999, 'extended_points': 999}})))
        self.db.commit()
        self.open = store.opening(self.path, 10)
        self.assertEqual(self.open['status'], 'ok')

    def tearDown(self):
        self.db.close()
        self.tmp.cleanup()

    def event(self, nonce=N1, game=7, when=STAMP, uin=10):
        self.db.execute('INSERT INTO player_match_reward_events VALUES(?,?,?,?)',
                        (uin, nonce, game, when))
        self.db.commit()

    def competitive(self, nonce=N1, game=7, uin=10, points=8):
        self.db.execute('INSERT INTO competitive_settlement_receipts VALUES(?,?,?,?)',
            (nonce, game, uin, json.dumps({'Points': points, 'TotalPoints': 108,
                'Money': 3, 'TotalMoney': 20, 'CompletionKey': 'SECRET_CREDENTIAL'})))
        self.db.commit()

    def adventure(self, nonce=N1, game=7, final=1, voided=0, stamp=None):
        stamp = int((ARM + dt.timedelta(seconds=20)).timestamp()) if stamp is None else stamp
        self.db.execute('INSERT INTO adventure_reward_ledger VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)',
            (nonce, game, 10, 1, final, voided, 1, stamp, 30, 5, 2, 20_000, 4_000, 1601, 25, 0))
        self.db.commit()

    def read(self, mode=None, game=7):
        return store.ledger(self.path, 10, game, ARM.isoformat(), self.open, mode)

    def test_opening_only_target_fields(self):
        self.assertEqual(self.open['balances'], {'points': 100, 'extended_points': -30})
        self.assertNotIn('MUST_NOT_RETURN', json.dumps(self.open))
        self.assertEqual(self.open['_baseline_event_keys'], [])

    def test_pending_does_not_scan_ledger_tables(self):
        statements = []
        original = store._read
        from contextlib import contextmanager
        @contextmanager
        def traced(uri):
            with original(uri) as db:
                db.set_trace_callback(statements.append)
                yield db
        with mock.patch.object(store, '_read', traced):
            result = self.read()
        self.assertEqual(result['status'], 'pending')
        self.assertFalse(any('FROM adventure_reward_ledger' in s or
                             'FROM competitive_settlement_receipts' in s for s in statements))

    def test_competitive_actual_increment_and_no_credential(self):
        self.event(); self.competitive()
        result = self.read('competitive')
        self.assertEqual(result['status'], 'final')
        self.assertEqual(result['net']['competitive_points'], 8)
        self.assertNotEqual(result['net']['competitive_points'], 108)
        self.assertNotIn('SECRET_CREDENTIAL', json.dumps(result))

    def test_old_same_key_and_stale_timestamp_never_final(self):
        self.event(); self.competitive()
        self.open = store.opening(self.path, 10)
        self.assertEqual(self.read('competitive')['status'], 'pending')
        self.db.execute('DELETE FROM player_match_reward_events')
        self.db.execute('DELETE FROM competitive_settlement_receipts')
        self.db.commit()
        self.event(N2, when=(ARM-dt.timedelta(seconds=1)).isoformat())
        self.competitive(N2)
        self.assertEqual(self.read('competitive')['status'], 'pending')

    def test_cross_stage_uses_stable_adventure_key(self):
        self.event(game=9); self.adventure(game=7)
        result = self.read('adventure', game=7)
        self.assertEqual(result['status'], 'final')
        self.assertEqual(result['game_id'], 7)
        self.assertEqual(result['net']['adventure_points'], 23)
        self.assertEqual(result['route_id'], 1601)

    def test_multiple_nonces_are_ambiguous(self):
        for nonce in (N1, N2):
            self.event(nonce); self.competitive(nonce)
        self.assertEqual(self.read('competitive')['status'], 'ambiguous')

    def test_adventure_confirmed_nonce_pending_void_and_stale(self):
        self.open['confirmed_run_nonce'] = N1
        self.adventure(final=0)
        self.assertEqual(self.read('adventure')['status'], 'pending')
        self.db.execute('UPDATE adventure_reward_ledger SET voided=1')
        self.db.commit()
        self.assertEqual(self.read('adventure')['status'], 'voided')
        self.db.execute('UPDATE adventure_reward_ledger SET updated_unix=?',
                        (int(ARM.timestamp()) - 10,))
        self.db.commit()
        self.assertEqual(self.read('adventure')['status'], 'pending')

    def test_other_target_and_bad_payload(self):
        self.event(uin=20); self.competitive(uin=20)
        self.assertEqual(self.read('competitive')['status'], 'pending')
        self.event(); self.competitive(points=True)
        self.assertEqual(self.read('competitive')['status'], 'unknown')

    def test_source_binding_and_missing_path_never_create(self):
        result = store.ledger(self.path, 20, 7, ARM.isoformat(), self.open)
        self.assertEqual(result['status'], 'unknown')
        missing = self.path.parent / 'absent.sqlite'
        self.assertEqual(store.opening(missing, 10)['status'], 'unknown')
        self.assertFalse(missing.exists())

    def test_queries_have_existing_index_seek(self):
        queries = [
            ('SELECT profile_json FROM local_players WHERE uin=?', (10,)),
            ('SELECT run_nonce,stage_game_id,applied_utc FROM player_match_reward_events WHERE uin=?', (10,)),
            ('SELECT payload FROM competitive_settlement_receipts WHERE run_nonce=? AND game_id=? AND uin=?', (N1,7,10)),
            ('SELECT finalized FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND uin=?', (N1,7,10)),
        ]
        for sql, args in queries:
            plan = ' '.join(row[3] for row in self.db.execute('EXPLAIN QUERY PLAN ' + sql, args))
            self.assertIn('SEARCH', plan)
            self.assertNotIn('SCAN ', plan)

    def discover(self):
        before = self.path.read_bytes()
        result = store.discover_settlements(self.path, 10, ARM.isoformat(), self.open)
        self.assertEqual(self.path.read_bytes(), before)
        encoded = json.dumps(result, allow_nan=False)
        for private in ('SECRET_CREDENTIAL', 'MUST_NOT_RETURN', N1, N2, '"uin"', '_source_path'):
            self.assertNotIn(private, encoded)
        return result

    def test_discover_competitive_exact_fresh_and_other_account_excluded(self):
        self.event(); self.competitive()
        self.event(uin=20); self.competitive(uin=20)
        result = self.discover()
        self.assertEqual(result['status'], 'confirmed')
        self.assertEqual(result['fresh_events'], 1)
        candidate, = result['candidates']
        self.assertEqual((candidate['mode'], candidate['game_id']), ('competitive', 7))
        self.assertEqual(candidate['awarded']['competitive_points'], 8)
        self.assertFalse(candidate['start_time_proven'])
        self.assertEqual(result['fresh_event_min_utc'], STAMP.replace('Z', '+00:00'))

    def test_discover_adventure_requires_authoritative_first_stage_key(self):
        self.adventure(game=7)
        self.event(game=8)  # later stage cannot imply stable game 7
        result = self.discover()
        self.assertEqual(result['fresh_events'], 1)
        self.assertEqual(result['status'], 'pending')
        self.assertEqual(result['candidates'], [])
        self.event(game=7)
        result = self.discover()
        self.assertEqual(result['status'], 'confirmed')
        candidate, = result['candidates']
        self.assertEqual((candidate['mode'], candidate['game_id']), ('adventure', 7))
        self.assertEqual(candidate['net']['adventure_points'], 23)

    def test_discover_old_first_stage_late_finalization_not_new_round(self):
        self.event(game=7)
        self.adventure(game=7, final=0)
        self.open = store.opening(self.path, 10)
        self.event(game=8)
        self.db.execute('UPDATE adventure_reward_ledger SET finalized=1 WHERE game_id=7')
        self.db.commit()
        result = self.discover()
        self.assertEqual(result['fresh_events'], 1)
        self.assertEqual(result['candidates'], [])
        self.assertEqual(result['status'], 'pending')

    def test_discover_multiple_nonces_same_game_ambiguous_and_bounded(self):
        self.event(); self.competitive()
        self.event(N2); self.competitive(N2)
        result = self.discover()
        self.assertEqual(result['status'], 'ambiguous')
        self.assertEqual(len(result['candidates']), 2)
        for game in range(100, 133):
            self.event(game=game)
        result = self.discover()
        self.assertEqual(result['status'], 'limited')
        self.assertEqual(result['fresh_events'], 35)
        self.assertTrue(result['candidate_limit_reached'])
        self.assertLessEqual(len(result['candidates']), result['candidate_limit'])

    def test_discover_pending_voided_and_pre_arm_events_not_confirmation(self):
        self.event(game=7); self.adventure(game=7, final=0)
        self.event(game=8); self.adventure(game=8, final=0, voided=1)
        self.event(game=9, when=(ARM-dt.timedelta(seconds=1)).isoformat())
        self.competitive(game=9)
        result = self.discover()
        self.assertEqual(result['fresh_events'], 2)
        self.assertEqual(result['candidates'], [])

    def test_discover_queries_only_target_and_exact_receipt_keys(self):
        self.event(); self.competitive()
        statements = []
        original = store._read
        from contextlib import contextmanager
        @contextmanager
        def traced(uri):
            with original(uri) as db:
                db.set_trace_callback(statements.append)
                yield db
        with mock.patch.object(store, '_read', traced):
            self.assertEqual(self.discover()['status'], 'confirmed')
        for statement in statements:
            if 'FROM player_match_reward_events' in statement:
                self.assertIn('WHERE uin=10', statement)
            if 'FROM competitive_settlement_receipts' in statement or 'FROM adventure_reward_ledger' in statement:
                for part in ('WHERE run_nonce=', 'AND game_id=', 'AND uin=10'):
                    self.assertIn(part, statement)


if __name__ == '__main__':
    unittest.main()
