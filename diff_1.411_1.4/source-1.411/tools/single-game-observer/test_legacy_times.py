import json
import hashlib
from pathlib import Path
import sqlite3
import tempfile
import unittest
from legacy_times import derive_times,read_database,stage_traffic_bounds
from test_compare_traffic import sample


def proof(stage=100,account='987654321',room=7,game=100,sec=20):
    return dict(time='2026-11-24T00:00:%02dZ'%sec,event='minimum_victory_stage_evidence',
                account_id=account,room_id=room,game_id=game,
                result='stage_%d_map_1801_seed_88_elapsed_10000000000ns_min_11000ms_pending_final_winner'%stage)


class LegacyTests(unittest.TestCase):
    def test_proof_is_not_start_and_stage_is_generation(self):
        result=derive_times([proof(100),proof(999,sec=40)],987654321,100,7)
        self.assertFalse(result['scene_confirmed'])
        self.assertIsNone(result['whole_match_start_utc'])
        self.assertTrue(result['stages'][0]['is_first_generation'])
        self.assertFalse(result['stages'][1]['is_first_generation'])
        self.assertIsNone(result['stages'][0]['start_server_utc_range'])
        self.assertIsNone(result['stages'][0]['traffic'])
        self.assertEqual(result['stages'][0]['elapsed_seconds'],10)

    def test_strict_target_room_game_and_whole_end(self):
        rows=[proof(account='111'),proof(room=8),proof(game=101),proof(),
              dict(time='2026-11-24T00:00:50Z',event='adventure_room_match_completed',room_id=7,
                   result='game_100_players_4_room_preparing')]
        result=derive_times(rows,987654321,100,7)
        self.assertEqual(len(result['stages']),1)
        self.assertEqual(result['observed_comparison_window']['kind'],'observed_in_match_subset_not_full_match')
        self.assertNotIn('987654321',json.dumps(result))
        self.assertNotIn('seed',json.dumps(result))

    def test_spectator_source_only_proves_in_match(self):
        source=dict(time='2026-11-24T00:00:03Z',event='spectator_source_authorized',account_id='987654321',
                    room_id=7,game_id=100,result='source_ready',connection_id='PRIVATE')
        result=derive_times([source],987654321,100,7)
        self.assertIsNone(result['observed_comparison_window'])
        self.assertFalse(result['scene_confirmed'])
        self.assertNotIn('PRIVATE',json.dumps(result))

    def test_declared_delay_bounds_are_marked_assumptions(self):
        result=derive_times([proof()],987654321,100,7,max_evidence_delay_ms=1000,wall_clock_error_ms=0)
        stage=result['stages'][0]
        self.assertIn('00:00:09.',stage['start_server_utc_range']['earliest'])
        self.assertIn('00:00:10.',stage['start_server_utc_range']['latest'])
        self.assertFalse(result['assumptions']['verified_by_source'])

    def test_readonly_indexed_sql_omits_private_rows(self):
        with tempfile.TemporaryDirectory() as folder:
            path=Path(folder)/'synthetic.sqlite';c=sqlite3.connect(path)
            c.executescript('CREATE TABLE minimum_victory_stage_proofs(boot_nonce TEXT,game_id INT,stage_id INT,owner_uin INT,proof_json TEXT,created_utc TEXT,proof_sha256 TEXT,UNIQUE(boot_nonce,game_id,stage_id,owner_uin));'
                'CREATE TABLE adventure_reward_ledger(run_nonce TEXT,game_id INT,uin INT,finalized INT,won INT,ready INT,whole_elapsed_ms INT,shortest_stage_ms INT,updated_unix INT,voided INT,PRIMARY KEY(run_nonce,game_id,uin));'
                'CREATE TABLE room_settlement_batches(run_nonce TEXT,game_id INT,recipients INT,created_unix INT,PRIMARY KEY(run_nonce,game_id));')
            nonce='a'*32
            raw=json.dumps(dict(game_id=100,stage_id=100,map_id=1801,elapsed_ns=10,minimum_ms=11000,secret='PRIVATE'))
            c.execute('INSERT INTO minimum_victory_stage_proofs VALUES(?,?,?,?,?,?,?)',(nonce,100,100,987654321,raw,'2026-11-24T00:00:20Z',hashlib.sha256(raw.encode()).hexdigest()))
            c.commit();c.close();before=path.read_bytes()
            result=read_database(path,nonce,100,987654321)
            self.assertEqual(len(result['stage_proofs']),1)
            self.assertNotIn('PRIVATE',json.dumps(result))
            self.assertEqual(before,path.read_bytes())
            with self.assertRaises(ValueError):read_database(path,'',100,987654321)

    def test_assumed_stage_packet_window_still_uses_etw_coverage(self):
        p=proof(sec=5)
        p['result']='stage_100_map_1801_seed_88_elapsed_3000000000ns_min_11000ms_pending_final_winner'
        result=derive_times([p],987654321,100,7,max_evidence_delay_ms=0,wall_clock_error_ms=0)
        enriched=stage_traffic_bounds(result,sample(),dict(server_minus_client_ms=0,uncertainty_ms=0))
        traffic=enriched['stages'][0]['traffic']
        self.assertEqual(traffic['status'],'complete_interval')
        self.assertEqual(traffic['metrics']['direct_server']['send']['bytes']['min'],300)
        self.assertIn('推导',traffic['window']['method'])
        self.assertFalse(traffic['window']['whole_match_confirmed'])

    def test_no_stage_packet_claim_without_time_bounds(self):
        result=derive_times([proof()],987654321,100,7)
        with_traffic=stage_traffic_bounds(result,sample(),dict(server_minus_client_ms=0,uncertainty_ms=0))
        self.assertIsNone(with_traffic['stages'][0]['traffic'])


if __name__=='__main__':unittest.main()
