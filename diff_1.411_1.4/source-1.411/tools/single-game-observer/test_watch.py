import itertools
import json
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest import mock

import watch


class ObserverTests(unittest.TestCase):
    armed = "2026-01-02T12:00:00+00:00"
    event_time = "2026-01-02T12:00:04+00:00"
    run_id = "22b6f4c5-29de-4bb3-800c-52b8ab3fb1cd"

    def capture(self, with_scene):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            log, db_path = root / "active.jsonl", root / "ledger.sqlite"
            log.touch()
            db = sqlite3.connect(db_path)
            self.addCleanup(db.close)
            with db:
                db.executescript("""
                    CREATE TABLE local_players(uin INTEGER PRIMARY KEY,profile_json TEXT);
                    CREATE TABLE player_match_reward_events(uin INTEGER,run_nonce TEXT,
                        stage_game_id INTEGER,applied_utc TEXT,PRIMARY KEY(uin,run_nonce,stage_game_id));
                    CREATE TABLE competitive_settlement_receipts(run_nonce TEXT,game_id INTEGER,
                        uin INTEGER,payload TEXT,PRIMARY KEY(run_nonce,game_id,uin));
                    CREATE TABLE adventure_reward_ledger(run_nonce TEXT,game_id INTEGER,
                        uin INTEGER,PRIMARY KEY(run_nonce,game_id,uin));
                    INSERT INTO local_players VALUES (17,'{"game_info":{"points":1}}');
                """)
            run = root / self.run_id
            def simulate_game(_):
                if getattr(simulate_game, "sent", False):
                    return
                simulate_game.sent = True
                waiting = json.loads((run / "state.json").read_text(encoding="utf-8"))
                self.assertEqual(waiting["phase"], "waiting")
                self.assertTrue(waiting["coverage"]["started"])
                if with_scene:
                    def row(event, **fields):
                        return json.dumps(dict(time=self.event_time, event=event, game_id=4,
                                               room_id=6, **fields)) + "\n"
                    with log.open("a", encoding="utf-8") as stream:
                        stream.write(row("match_start_scene_confirmed", account_id="17"))
                        stream.write(row("match_start_released", result="confirmed_players_2"))
                        stream.write(row("competitive_room_match_completed"))
                with db:
                    db.execute("INSERT INTO player_match_reward_events VALUES (17,'test-run',4,?)",
                               (self.event_time,))
                    db.execute("""INSERT INTO competitive_settlement_receipts
                                  VALUES ('test-run',4,17,'{"Points":19}')""")
            ticks = itertools.count(start=1000, step=16)
            try:
                with mock.patch.object(watch, "utc", return_value=self.armed), \
                     mock.patch.object(watch.time, "sleep", side_effect=simulate_game), \
                     mock.patch.object(watch.time, "monotonic", side_effect=lambda: next(ticks)):
                    watch.observe(log, db_path, run, 17, self.run_id, 0)
                return json.loads((run / "state.json").read_text(encoding="utf-8"))
            finally:
                db.close()

    def test_start_through_competitive_settlement(self):
        state = self.capture(True)
        self.assertEqual(state["phase"], "finished")
        self.assertTrue(state["timeline"]["completed"])
        self.assertEqual(state["timeline"]["participant_count"], 2)
        self.assertEqual(state["ledger"]["net"]["competitive_points"], 19)
        self.assertEqual(state["reason"], "room_completed_and_target_settled")

    def test_legacy_settlement_without_scene_is_partial(self):
        state = self.capture(False)
        self.assertEqual(state["phase"], "partial")
        self.assertIsNone(state["timeline"]["started_utc"])
        self.assertEqual(state["ledger"]["game_id"], 4)
        self.assertEqual(state["ledger"]["net"]["competitive_points"], 19)
        self.assertEqual(state["reason"], "target_settled_without_observed_scene_start")

    def test_missing_input_publishes_a_readable_error(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            run = root / self.run_id
            with self.assertRaises(FileNotFoundError):
                watch.observe(root / "missing", root / "missing.sqlite", run, 17, self.run_id, 0)
            state = json.loads((run / "state.json").read_text(encoding="utf-8"))
            self.assertEqual(state["phase"], "error")


if __name__ == "__main__":
    unittest.main()
