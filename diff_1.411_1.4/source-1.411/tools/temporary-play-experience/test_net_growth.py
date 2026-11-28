"""Synthetic-only Windows CLI regression for separate positive balance growth."""
import contextlib
import json
from pathlib import Path
import sqlite3
import subprocess
import sys
import unittest
import uuid

import test_exp180_accounting as fixtures


TOOL = Path(__file__).with_name('exp180_accounting.py')


class NetGrowthTest(unittest.TestCase):
    def setUp(self):
        self.fixture = fixtures.AccountingFixture()
        self.fixture.setUp()
        self.addCleanup(self.fixture.doCleanups)
        self.source = self.fixture.source
        self.directory = self.fixture.out
        self.campaign = self.fixture.campaign
        with self.fixture.db() as c:
            c.execute('DELETE FROM local_players')
            for uin, points, courage in [(1001, 100, 100), (1002, 100, 100),
                                         (1003, 100, -100), (1004, 100, 100),
                                         (1006, 100, 100)]:
                c.execute('INSERT INTO local_players VALUES(?,?)', (uin, self.profile(points, courage)))
            c.execute("INSERT INTO local_players VALUES(1005,'{}')")

    @staticmethod
    def profile(points, courage):
        return json.dumps({'game_info': {'points': points, 'extended_points': courage}})

    def command(self, name, basis='net-growth', success=True):
        args = [sys.executable, '-B', str(TOOL), name,
                '--source', self.source.resolve().as_uri() + '?mode=ro',
                '--dir', str(self.directory), '--campaign-id', self.campaign]
        if basis and name != 'baseline':
            args += ['--basis', basis]
        if name == 'baseline':
            args += ['--include-balances']
        before = fixtures.digest(self.source)
        p = subprocess.run(args, capture_output=True, text=True, encoding='utf-8')
        self.assertEqual(fixtures.digest(self.source), before, 'CLI wrote source')
        self.assertFalse(Path(str(self.source) + '-journal').exists())
        self.assertFalse(Path(str(self.source) + '-wal').exists())
        if success:
            self.assertEqual(p.returncode, 0, p.stderr + p.stdout)
        else:
            self.assertNotEqual(p.returncode, 0, p.stderr + p.stdout)
        return json.loads(p.stdout)

    def test_net_growth_not_receipt_sum_and_immutable_close(self):
        self.command('baseline')
        baseline_hash = fixtures.digest(self.directory / 'baseline.sqlite')
        with self.fixture.db() as c:
            # Three completed games contribute 30; task/idle gains and spending
            # leave +60/+30 in the actual balances. Do not add receipts again.
            for game in (71, 72, 73):
                self.fixture.competitive(c, 'new-' + str(game), game, 1001, 10)
                self.fixture.adventure(c, 'new-' + str(game), game, 1001, 5, finalized=1)
            for uin, points, courage in [(1001, 160, 130), (1002, 80, 150),
                                         (1003, 100, -40), (1005, 200, 200)]:
                c.execute('UPDATE local_players SET profile_json=? WHERE uin=?',
                          (self.profile(points, courage), uin))
            c.execute('DELETE FROM local_players WHERE uin=1004')
            c.execute('INSERT INTO local_players VALUES(?,?)', (1007, self.profile(70, 80)))
        preview = self.command('preview')
        summary = preview['summary']
        # Includes new-account provisional 70/80; its identity-review flag is
        # mandatory. Existing unknown baselines must remain NULL, not zero.
        self.assertEqual((summary['competitive_earned'], summary['adventure_earned']), (130, 220))
        self.assertEqual((summary['competitive_x2'], summary['adventure_x2']), (260, 440))
        self.assertEqual((summary['new_uins'], summary['review_players']), (1, 3))
        closed = self.command('close')
        self.assertEqual(closed['summary'], summary)
        close_path = self.directory / 'close.sqlite'
        frozen_hash = fixtures.digest(close_path)
        with contextlib.closing(sqlite3.connect(close_path.as_uri() + '?mode=ro', uri=True)) as c:
            rows = {r[0]: r[1:] for r in c.execute('SELECT uin,competitive_earned,adventure_earned,needs_identity_review FROM claims')}
            self.assertEqual(rows[1001], (60, 30, 0))
            self.assertEqual(rows[1002], (0, 50, 0))
            self.assertEqual(rows[1003], (0, 60, 0))
            self.assertEqual(rows[1007], (70, 80, 1))
            self.assertNotIn(1004, rows)
            self.assertNotIn(1005, rows)
            audit = {r[0]: r[1:] for r in c.execute('SELECT uin,competitive_net_growth,adventure_net_growth,new_uin,missing_uin,needs_identity_review,review_reason FROM account_audit')}
            self.assertEqual(audit[1004][:5], (None, None, 0, 1, 1))
            self.assertEqual(audit[1005][:5], (None, None, 0, 0, 1))
            self.assertEqual(audit[1007][:5], (70, 80, 1, 0, 1))
            self.assertIn('new_uin_zero_opening_provisional', audit[1007][5])
            self.assertEqual(audit[1006][:5], (0, 0, 0, 0, 0))
        with self.fixture.db() as c:
            self.fixture.competitive(c, 'post-close', 74, 1001, 999)
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1001', (self.profile(9000, 9000),))
        repeated = self.command('close')
        self.assertEqual(repeated['summary'], summary)
        self.assertEqual(fixtures.digest(close_path), frozen_hash)
        self.assertEqual(fixtures.digest(self.directory / 'baseline.sqlite'), baseline_hash)

    def test_old_settlement_preview_is_not_net_growth_result(self):
        self.command('baseline', basis=None)
        with self.fixture.db() as c:
            self.fixture.competitive(c, 'one-game', 91, 1001, 10)
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1001', (self.profile(180, 190),))
        old = self.command('preview', basis=None)
        self.assertEqual(old['summary']['competitive_earned'], 10)
        newer = self.command('preview')
        self.assertEqual((newer['summary']['competitive_earned'], newer['summary']['adventure_earned']), (80, 90))
        self.assertNotEqual(old['artifact'], newer['artifact'])
        ready = self.directory / 'baseline-ready.json'
        envelope = {'schema': 'qqt-temp-play-xp-baseline-v1', 'state': 'ready',
                    'campaign_id': self.campaign, 'source_db': str(self.source),
                    'baseline_sha256': fixtures.digest(self.directory / 'baseline.sqlite'),
                    'settlement_basis': 'positive_net_balance_growth'}
        ready.write_text(json.dumps(envelope), encoding='utf-8')
        configured = self.command('preview', basis=None)
        self.assertEqual(configured['summary'], newer['summary'])

    def write_ready(self, **overrides):
        envelope = {'schema': 'qqt-temp-play-xp-baseline-v1', 'state': 'ready',
                    'campaign_id': self.campaign, 'source_db': str(self.source),
                    'baseline_sha256': fixtures.digest(self.directory / 'baseline.sqlite'),
                    'settlement_basis': 'positive_net_balance_growth'}
        envelope.update(overrides)
        (self.directory / 'baseline-ready.json').write_text(json.dumps(envelope), encoding='utf-8')

    def test_unknown_basis_and_mismatched_ready_campaign_refused(self):
        self.command('baseline')
        for override in ({'settlement_basis': 'unexpected_policy'},
                         {'campaign_id': str(uuid.uuid4())}):
            with self.subTest(override=next(iter(override))):
                self.write_ready(**override)
                result = self.command('close', basis=None, success=False)
                self.assertEqual(result['status'], 'error')
                self.assertFalse((self.directory / 'close.sqlite').exists())

    def test_empty_current_source_cannot_be_closed(self):
        self.command('baseline')
        with self.fixture.db() as c:
            c.execute('DELETE FROM local_players')
        result = self.command('close', success=False)
        self.assertEqual(result['status'], 'error')
        self.assertFalse((self.directory / 'close.sqlite').exists())
        self.assertFalse(list(self.directory.glob('.xp-building-*')))

    def test_courage_double_overflow_isolated_to_one_account_field(self):
        with self.fixture.db() as c:
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1003',
                      (self.profile(100, -(1 << 63)),))
        self.command('baseline')
        with self.fixture.db() as c:
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1003',
                      (self.profile(105, (1 << 63) - 1),))
            c.execute('UPDATE local_players SET profile_json=? WHERE uin=1001',
                      (self.profile(110, 120),))
        closed = self.command('close')
        summary = closed['summary']
        self.assertEqual((summary['competitive_earned'], summary['adventure_earned']), (15, 20))
        self.assertEqual((summary['competitive_x2'], summary['adventure_x2']), (30, 40))
        with contextlib.closing(sqlite3.connect((self.directory / 'close.sqlite').as_uri() + '?mode=ro', uri=True)) as c:
            row = c.execute('SELECT competitive_net_growth,adventure_net_growth,competitive_x2,adventure_x2,needs_identity_review,review_reason FROM account_audit WHERE uin=1003').fetchone()
            self.assertEqual(row[:5], (5, None, 10, None, 1))
            self.assertIn('overflow', row[5].lower())
            self.assertEqual(c.execute('SELECT competitive_earned,adventure_earned,competitive_x2,adventure_x2,needs_identity_review FROM claims WHERE uin=1001').fetchone(), (10, 20, 20, 40, 0))


if __name__ == '__main__':
    unittest.main(verbosity=2)
