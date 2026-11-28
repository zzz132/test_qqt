"""Synthetic Windows CLI regression; no production DB or network access."""
import contextlib
import hashlib
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest
import uuid


TOOL = Path(__file__).with_name('balance_checkpoint.py')


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class BalanceCheckpointTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='qqt-balance-synthetic-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.source = self.root / 'source.sqlite'
        self.directory = self.root / 'artifacts'
        self.directory.mkdir()
        self.campaign = str(uuid.uuid4())
        self.checkpoint = str(uuid.uuid4())
        with self.db() as c:
            c.execute('CREATE TABLE local_players(uin INTEGER PRIMARY KEY,profile_json TEXT NOT NULL)')
            # No online-session table: capture must include offline accounts too.
            c.executemany('INSERT INTO local_players VALUES(?,?)', [
                (1001, self.profile(100, 20)),
                (1002, self.profile(200, -7)),
                (1003, '{}'),  # Fresh account, unknown balances, not zero.
                (1004, self.profile(0, 0)),
            ])
        baseline = self.directory / 'baseline.sqlite'
        with contextlib.closing(sqlite3.connect(baseline)) as c:
            c.execute('CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL)')
            st = self.source.stat()
            entries = {'schema': 'qqt-temp-play-xp-baseline-v1', 'state': 'ready',
                       'campaign_id': self.campaign, 'source_path': os.path.normcase(str(self.source.resolve())),
                       'source_identity': [st.st_dev, st.st_ino]}
            c.executemany('INSERT INTO meta VALUES(?,?)', ((k, json.dumps(v)) for k, v in entries.items()))
            c.commit()
        (self.directory / 'baseline-ready.json').write_text(json.dumps({
            'state': 'ready', 'schema': 'qqt-temp-play-xp-baseline-v1',
            'campaign_id': self.campaign, 'source_db': str(self.source),
            'baseline_sha256': sha(baseline)}), encoding='utf-8')

    @contextlib.contextmanager
    def db(self):
        with contextlib.closing(sqlite3.connect(self.source)) as c:
            with c:
                yield c

    @staticmethod
    def profile(points, courage):
        return json.dumps({'game_info': {'points': points, 'extended_points': courage}})

    def capture(self, checkpoint=None):
        before = sha(self.source)
        result = subprocess.run([sys.executable, '-B', str(TOOL),
            '--source', str(self.source), '--dir', str(self.directory),
            '--campaign-id', self.campaign,
            '--checkpoint-id', checkpoint or self.checkpoint],
            capture_output=True, text=True, encoding='utf-8')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(sha(self.source), before, 'capture changed source bytes')
        self.assertFalse(Path(str(self.source) + '-journal').exists())
        self.assertFalse(Path(str(self.source) + '-wal').exists())
        return json.loads(result.stdout)

    def test_all_players_null_negative_totals_and_named_snapshot_immutability(self):
        first = self.capture()
        self.assertEqual((first['players'], first['competitive_known'], first['adventure_known']), (4, 3, 3))
        self.assertEqual((first['competitive_total'], first['adventure_total']), (300, 13))
        artifact = self.directory / first['artifact']
        initial_bytes = artifact.read_bytes()
        self.assertEqual(first['sha256'], sha(artifact))
        with contextlib.closing(sqlite3.connect(artifact.as_uri() + '?mode=ro', uri=True)) as c:
            self.assertEqual(c.execute('PRAGMA quick_check').fetchall(), [('ok',)])
            self.assertEqual(c.execute('SELECT * FROM balances ORDER BY uin').fetchall(),
                             [(1001, 100, 20), (1002, 200, -7), (1003, None, None), (1004, 0, 0)])
        with self.db() as c:
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1001', (self.profile(900, -30),))
            c.execute('INSERT INTO local_players VALUES(?,?)', (1005, '{}'))
        repeated = self.capture()
        self.assertEqual(repeated, first)
        self.assertEqual(artifact.read_bytes(), initial_bytes)
        newer = self.capture(str(uuid.uuid4()))
        self.assertNotEqual(newer['artifact'], first['artifact'])
        self.assertEqual((newer['players'], newer['competitive_known'], newer['adventure_known']), (5, 3, 3))
        self.assertEqual((newer['competitive_total'], newer['adventure_total']), (1100, -37))
        self.assertEqual(artifact.read_bytes(), initial_bytes)
        self.assertEqual(len(list(self.directory.glob('all-player-balances-*.sqlite'))), 2)
        self.assertFalse(list(self.directory.glob('.building-balances-*')))

    def test_plain_baseline_and_frozen_period(self):
        (self.directory / 'baseline-ready.json').unlink()
        first = self.capture()
        (self.directory / 'close.sqlite').touch()
        self.assertEqual(self.capture(), first)
        result = subprocess.run([sys.executable, '-B', str(TOOL),
            '--source', str(self.source), '--dir', str(self.directory), '--campaign-id', self.campaign,
            '--checkpoint-id', str(uuid.uuid4())], capture_output=True, text=True)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stdout)['code'], 'CAMPAIGN_ALREADY_CLOSED')


if __name__ == '__main__':
    unittest.main(verbosity=2)
