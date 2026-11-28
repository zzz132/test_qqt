"""Synthetic local marker / withdrawn Tk checks; no transport is dispatched."""
import datetime as dt
import json
from pathlib import Path
import runpy
import tempfile
import tkinter as tk
import unittest
import uuid

PANEL = runpy.run_path(str(Path(__file__).with_name('panel.pyw')), run_name='synthetic_import')


class MarkerTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='qqt-panel-marker-synthetic-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.run_id = str(uuid.uuid4())
        self.config = self.make_config('合成服甲', 'a')
        self.state(self.config, self.run_id)

    def make_config(self, label, name):
        home = self.root/name
        home.mkdir()
        operator = home/'adapter.py'
        operator.write_text('raise AssertionError("must not dispatch")', encoding='utf-8')
        return dict(operator_home=home, operator_py=operator, state_file=home/'state.json',
                    reports_dir=home, display_server=label, display_account='合成账号')

    @staticmethod
    def state(config, run_id):
        config['state_file'].write_text(json.dumps({'run_id':run_id,'phase':'waiting'}), encoding='utf-8')

    def test_utc_idempotence_start_end_and_new_run_isolation(self):
        path, created = PANEL['mark_local'](self.config, self.run_id, 'started')
        self.assertTrue(created)
        before = path.read_bytes()
        self.assertFalse(PANEL['mark_local'](self.config, self.run_id, 'started')[1])
        self.assertEqual(before, path.read_bytes())
        value = json.loads(before)
        self.assertEqual(value['run_id'], self.run_id)
        self.assertIsNotNone(dt.datetime.fromisoformat(value['manual_started_utc']).tzinfo)
        PANEL['mark_local'](self.config, self.run_id, 'settled')
        finished = json.loads(path.read_text(encoding='utf-8'))
        self.assertEqual(finished['manual_started_utc'], value['manual_started_utc'])
        self.assertEqual(finished['scope'], 'local_manual_clock_only_not_remote_settlement')
        frozen = path.read_bytes()
        self.assertFalse(PANEL['mark_local'](self.config, self.run_id, 'settled')[1])
        self.assertEqual(frozen, path.read_bytes())
        next_run = str(uuid.uuid4())
        self.state(self.config, next_run)
        with self.assertRaises(ValueError):
            PANEL['mark_local'](self.config, self.run_id, 'started')
        new_path, _ = PANEL['mark_local'](self.config, next_run, 'started')
        self.assertNotEqual(path, new_path)
        self.assertEqual(path.read_bytes(), frozen)
        self.assertNotIn('manual_settled_utc', json.loads(new_path.read_text()))

    def test_withdrawn_single_server_title_and_manual_buttons_no_auto_start(self):
        root = tk.Tk()
        root.withdraw()
        self.addCleanup(root.destroy)
        panel = PANEL['Panel'](root, self.config)
        self.assertIn('合成服甲', root.title())
        self.assertIsNone(panel.child)
        self.assertFalse(hasattr(panel, 'open_second'))
        before = self.config['state_file'].read_bytes()
        panel.mark('started')
        panel.mark('settled')
        self.assertEqual(self.config['state_file'].read_bytes(), before)
        self.assertIsNone(panel.child)
        self.assertIn('仅作本机计时证据', panel.marker_status.get())
        self.assertEqual(len(list(self.config['operator_home'].glob('manual-markers/*.json'))), 1)
        server_report = self.root/'server-report.md'
        server_report.write_text('synthetic server report')
        self.config['state_file'].write_text(json.dumps({'run_id':self.run_id,'phase':'waiting','report':str(server_report)}))
        folder = self.config['reports_dir']/self.run_id
        folder.mkdir()
        session_report = folder/'session-report.md'
        session_report.write_text('synthetic combined traffic report')
        manifest = folder/'local-capture.json'
        manifest.write_text(json.dumps({'run_id':self.run_id,'status':'capturing'}))
        panel.poll()
        self.assertEqual(panel.report, server_report)
        manifest.write_text(json.dumps({'run_id':self.run_id,'status':'complete'}))
        panel.poll()
        self.assertEqual(panel.report, session_report)
        manifest.write_text(json.dumps({'run_id':str(uuid.uuid4()),'status':'complete'}))
        panel.poll()
        self.assertEqual(panel.report, server_report)
        saved_home = self.config.pop('operator_home')
        panel.poll()  # optional operator_home: report viewing still works
        self.assertEqual(str(panel.start_mark['state']), 'disabled')
        self.config['operator_home'] = saved_home


if __name__ == '__main__':
    unittest.main(verbosity=2)
