"""Offline synthetic-only integration checks for exp180_accounting.py.

Run: python -B tools/test_exp180_accounting.py
Never opens a production database or contacts either server.
"""
import hashlib
import contextlib
import json
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest
import uuid


TOOL = Path(__file__).with_name('exp180_accounting.py')


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class AccountingFixture(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix='qqt-exp180-synthetic-')
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.source = self.root / 'source.sqlite'
        self.out = self.root / 'campaign'
        self.campaign = str(uuid.uuid4())
        with self.db() as c:
            c.executescript('''
                CREATE TABLE local_players(uin INTEGER PRIMARY KEY,profile_json TEXT NOT NULL);
                CREATE TABLE competitive_settlement_receipts(
                    run_nonce TEXT NOT NULL,game_id INTEGER NOT NULL,uin INTEGER NOT NULL,payload TEXT NOT NULL,
                    PRIMARY KEY(run_nonce,game_id,uin));
                CREATE TABLE adventure_reward_ledger(
                    run_nonce TEXT NOT NULL,game_id INTEGER NOT NULL,uin INTEGER NOT NULL,
                    remote_ip TEXT NOT NULL DEFAULT '',base_courage INTEGER NOT NULL DEFAULT 0,
                    won INTEGER NOT NULL DEFAULT 1,ready INTEGER NOT NULL DEFAULT 1,finalized INTEGER NOT NULL,
                    whole_elapsed_ms INTEGER NOT NULL DEFAULT 0,shortest_stage_ms INTEGER NOT NULL DEFAULT 0,
                    experience_multiplier INTEGER NOT NULL DEFAULT 1,courage_multiplier INTEGER NOT NULL DEFAULT 1,
                    deducted_experience INTEGER NOT NULL DEFAULT 0,deducted_courage INTEGER NOT NULL DEFAULT 0,
                    awarded_experience INTEGER NOT NULL,updated_unix INTEGER NOT NULL DEFAULT 0,
                    ranking_base_courage INTEGER,award_multiplier REAL NOT NULL DEFAULT 1,
                    clear_time_violated INTEGER NOT NULL DEFAULT 0,victory_money INTEGER NOT NULL DEFAULT 0,
                    route_id INTEGER NOT NULL DEFAULT 0,voided INTEGER NOT NULL DEFAULT 0,
                    item_use_rule_version INTEGER NOT NULL DEFAULT 0,item_use_count INTEGER NOT NULL DEFAULT 0,
                    item_use_percent INTEGER NOT NULL DEFAULT 0,contribution_rule_version INTEGER NOT NULL DEFAULT 0,
                    contribution_percent INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(run_nonce,game_id,uin));
            ''')
            for uin in (1001, 1002):
                c.execute('INSERT INTO local_players VALUES(?,?)', (uin, self.profile(uin, 1000)))
            self.competitive(c, 'old', 1, 1001, 999)
            # Historical receipts may predate the current payload / nonce format.
            c.execute("UPDATE competitive_settlement_receipts SET run_nonce='legacy',payload='{}'")
            self.adventure(c, 'old', 2, 1001, 999, finalized=1)
            # Existing but unfinished at baseline: later completion is historical.
            self.adventure(c, 'old-pending', 3, 1001, 80, finalized=0)
            self.adventure(c, 'old-pending-delete', 4, 1001, 90, finalized=0)

    @staticmethod
    def nonce(label):
        return hashlib.sha256(label.encode('ascii')).hexdigest()[:32]

    @contextlib.contextmanager
    def db(self):
        with contextlib.closing(sqlite3.connect(self.source)) as c:
            with c:
                yield c

    @staticmethod
    def profile(uin, total):
        return json.dumps({'uin': uin, 'nickname': 'synthetic',
                           'game_info': {'points': total, 'extended_points': 0,
                                         'money': total}})

    @staticmethod
    def competitive(c, nonce, game, uin, points):
        c.execute('INSERT INTO competitive_settlement_receipts VALUES(?,?,?,?)',
                  (AccountingFixture.nonce(nonce), game, uin, json.dumps({'CompletionKey': 'synthetic-' + nonce,
                   'Points': points, 'TotalPoints': 9000000 + points,
                   'Money': 0, 'TotalMoney': 8000000, 'DailyPointsCapped': False})))

    @staticmethod
    def adventure(c, nonce, game, uin, points, finalized, voided=0, penalty=0):
        c.execute('''INSERT INTO adventure_reward_ledger
            (run_nonce,game_id,uin,finalized,voided,awarded_experience,deducted_experience,deducted_courage)
            VALUES(?,?,?,?,?,?,?,?)''', (AccountingFixture.nonce(nonce), game, uin, finalized, voided, points, penalty, penalty))

    def command(self, name):
        before = digest(self.source)
        completed = subprocess.run([sys.executable, '-B', str(TOOL), name,
            '--source', self.source.resolve().as_uri() + '?mode=ro',
            '--dir', str(self.out), '--campaign-id', self.campaign],
            capture_output=True, text=True, encoding='utf-8')
        self.assertEqual(completed.returncode, 0, completed.stderr + completed.stdout)
        self.assertEqual(digest(self.source), before, 'CLI wrote source database')
        self.assertFalse(Path(str(self.source) + '-wal').exists())
        self.assertFalse(Path(str(self.source) + '-journal').exists())
        return json.loads(completed.stdout)

    def test_baseline_preview_close_readonly_and_fixed_membership(self):
        baseline = self.command('baseline')
        self.assertTrue((self.out / 'baseline.sqlite').is_file())
        baseline_hash = digest(self.out / 'baseline.sqlite')
        reused = self.command('baseline')
        self.assertEqual(reused['status'], 'baseline_reused')
        self.assertEqual(reused['baseline_sha256'], baseline['baseline_sha256'])
        with self.db() as c:
            c.execute('UPDATE adventure_reward_ledger SET finalized=1 WHERE run_nonce=?', (self.nonce('old-pending'),))
            # Old unfinished ledger rows may legitimately be removed by runtime cleanup.
            c.execute('DELETE FROM adventure_reward_ledger WHERE run_nonce=?', (self.nonce('old-pending-delete'),))
            # game_id deliberately repeats across process nonces for one UIN.
            self.competitive(c, 'restart-a', 7, 1001, 10)
            self.competitive(c, 'restart-b', 7, 1001, 20)
            self.adventure(c, 'new-final', 8, 1001, 40, finalized=1)
            self.adventure(c, 'new-pending', 9, 1001, 500, finalized=0)
            self.adventure(c, 'new-voided', 10, 1001, 600, finalized=1, voided=1)
            c.execute('INSERT INTO local_players VALUES(?,?)', (1003, self.profile(1003, 700000)))
            self.competitive(c, 'new-player', 11, 1003, 7)
        preview = self.command('preview')
        summary = preview['summary']
        self.assertEqual(summary['competitive_earned'], 37)
        self.assertEqual(summary['adventure_earned'], 40)
        self.assertEqual(summary['competitive_x2'], 74)
        self.assertEqual(summary['adventure_x2'], 80)
        self.assertEqual(summary['competitive_events'], 3)
        self.assertEqual(summary['adventure_final_events'], 1)
        self.assertEqual(summary['penalty_experience'], 0)
        self.assertEqual(summary['penalty_courage'], 0)
        self.assertEqual(summary['players_to_claim'], 2)
        self.assertEqual(summary['new_uins'], 1)
        self.assertTrue(list(self.out.glob('preview-*.sqlite')))
        # GM edits / transfers change balances, not receipt accounting.
        with self.db() as c:
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1001',
                      (self.profile(1001, 4294967000),))
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1002',
                      (self.profile(1002, 0),))
        again = self.command('preview')
        self.assertEqual(again['summary'], summary)
        closed = self.command('close')
        self.assertEqual(closed['summary'], summary)
        close_hash = digest(self.out / 'close.sqlite')
        with contextlib.closing(sqlite3.connect((self.out / 'close.sqlite').as_uri() + '?mode=ro', uri=True)) as c:
            claims = c.execute('SELECT uin,claim_id,competitive_earned,adventure_earned,new_uin,needs_identity_review FROM claims ORDER BY uin').fetchall()
            self.assertEqual([(r[0], r[2], r[3], r[4], r[5]) for r in claims],
                             [(1001, 30, 40, 0, 0), (1003, 7, 0, 1, 1)])
            self.assertEqual(len({r[1] for r in claims}), 2)
        with self.db() as c:
            self.competitive(c, 'after-close', 12, 1001, 10000)
            c.execute('UPDATE adventure_reward_ledger SET finalized=1 WHERE run_nonce=?', (self.nonce('new-pending'),))
        repeated = self.command('close')
        self.assertEqual(repeated['summary'], summary)
        self.assertEqual(digest(self.out / 'close.sqlite'), close_hash)
        self.assertEqual(digest(self.out / 'baseline.sqlite'), baseline_hash)

    def test_new_empty_receipt_payload_refused_without_source_write(self):
        self.command('baseline')
        with self.db() as c:
            c.execute('INSERT INTO competitive_settlement_receipts VALUES(?,?,?,?)',
                      (self.nonce('new-empty'), 91, 1001, '{}'))
        before = digest(self.source)
        completed = subprocess.run([sys.executable, '-B', str(TOOL), 'close',
            '--source', self.source.resolve().as_uri() + '?mode=ro',
            '--dir', str(self.out), '--campaign-id', self.campaign],
            capture_output=True, text=True, encoding='utf-8')
        self.assertNotEqual(completed.returncode, 0)
        self.assertEqual(json.loads(completed.stdout)['status'], 'error')
        self.assertFalse((self.out / 'close.sqlite').exists())
        self.assertEqual(digest(self.source), before)


if __name__ == '__main__':
    unittest.main(verbosity=2)
