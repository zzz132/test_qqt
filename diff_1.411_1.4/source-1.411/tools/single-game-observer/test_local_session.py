"""Synthetic local-only integration: mock controller/ETW; real report analyzer."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock
import uuid

import controller
import local_session as session
import test_compare_traffic as traffic_fixture


class LocalSessionTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='qqt-local-session-synthetic-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.run_id = str(uuid.uuid4())
        raw = dict(server_ip='192.0.2.99', server_port=18000, display_account='12345')
        for key in ('operator_home', 'reports_dir', 'transport_workdir'):
            path = self.root/key
            path.mkdir()
            raw[key] = str(path)
        raw['state_file'] = str(self.root/'server-state.json')
        raw['login_status_path'] = str(self.root/'login.json')
        raw['transport_python'] = sys.executable
        for key in ('client_exe', 'client_traffic_exe', 'pinned_runner', 'start_template', 'read_template', 'operator_end_template'):
            path = self.root/key
            path.write_text('__RUN_ID__', encoding='utf-8')
            raw[key] = str(path)
        self.config_path = self.root/'config.json'
        self.config_path.write_text(json.dumps(raw), encoding='utf-8')
        self.config = session.config_read(self.config_path)
        self.ready = dict(authenticated=True, authenticated_uin=12345, pid=77)
        controller.atomic(self.config['login_status_path'], self.ready)
        self.controller_starts = self.capture_starts = self.end_signals = 0
        self.real_popen = subprocess.Popen

    def state(self, phase='waiting'):
        summary = traffic_fixture.summary()
        summary.pop('account')
        summary.update(run_id=self.run_id, phase='finished' if phase=='finished' else 'recording')
        controller.atomic(self.config['state_file'], dict(run_id=self.run_id, phase=phase, last_good=summary))
        controller.atomic(self.config['operator_home']/'active-run.json', dict(run_id=self.run_id, phase=phase))

    def info(self, pid):
        if pid == 77:
            return dict(pid=77, exe=str(self.config['client_exe']).lower(), birth=100)
        if pid == 88 and not (self.config['reports_dir']/self.run_id/'stop.flag').exists():
            return dict(pid=88, exe=str(self.config['client_traffic_exe']).lower(), birth=200)
        return None

    def popen(self, args, **kwargs):
        if len(args)>2 and Path(args[2]).name=='controller.py':
            self.controller_starts += 1
            self.state()
            return SimpleNamespace(pid=99)
        if str(args[0]) == str(self.config['client_traffic_exe']):
            self.capture_starts += 1
            self.assertEqual(kwargs['stdout'], subprocess.DEVNULL)
            self.assertNotEqual(kwargs['stderr'], subprocess.STDOUT)
            path = Path(args[args.index('--out')+1])
            rows = traffic_fixture.sample()
            rows[0].update(ready=True, pid=77)
            path.write_text(''.join(json.dumps(row)+'\n' for row in rows), encoding='utf-8')
            return SimpleNamespace(pid=88)
        if len(args)>2 and str(args[2])==str(self.config['pinned_runner']):
            self.end_signals += 1
            Path(args[args.index('--output')+1]).write_text('{}')
            return SimpleNamespace(pid=100)
        if len(args)>2 and Path(args[2]).name=='compare_traffic.py':
            return self.real_popen(args, **kwargs)
        raise AssertionError('unexpected process launch')

    def mark_end(self):
        folder = self.config['operator_home']/'manual-markers'
        folder.mkdir(exist_ok=True)
        controller.atomic(folder/(self.run_id+'.json'), dict(schema='qqt-one-game-local-markers-v1',
            run_id=self.run_id, scope='local_manual_clock_only_not_remote_settlement',
            manual_started_utc=traffic_fixture.ts(1), manual_settled_utc=traffic_fixture.ts(4)))

    def patches(self):
        return (mock.patch.object(session, 'process_info', side_effect=self.info),
                mock.patch.object(session, 'established', return_value=True),
                mock.patch.object(session.subprocess, 'Popen', side_effect=self.popen))

    def test_authenticated_target_gate(self):
        with mock.patch.object(session, 'process_info', side_effect=self.info), mock.patch.object(session, 'established', return_value=True):
            self.assertEqual(session.eligible(self.config)['pid'], 77)
            controller.atomic(self.config['login_status_path'], dict(self.ready, authenticated_uin=999))
            self.assertIsNone(session.eligible(self.config))
            controller.atomic(self.config['login_status_path'], dict(self.ready, authenticated=False))
            self.assertIsNone(session.eligible(self.config))
        controller.atomic(self.config['login_status_path'], self.ready)
        with mock.patch.object(session, 'process_info', return_value=dict(pid=77, exe='wrong', birth=100)):
            self.assertIsNone(session.eligible(self.config))
        with mock.patch.object(session, 'process_info', side_effect=self.info), mock.patch.object(session, 'established', return_value=False):
            self.assertIsNone(session.eligible(self.config))

    def test_resume_ready_collector_once_manual_end_and_real_single_side_report(self):
        class Interrupted(Exception):
            pass
        patches = self.patches()
        with patches[0], patches[1], patches[2]:
            def interrupt(_):
                raise Interrupted()
            with self.assertRaises(Interrupted):
                session.run(self.config_path, sleep=interrupt)
            self.assertEqual(self.capture_starts, 1)
            self.mark_end()
            folder = self.config['reports_dir']/self.run_id
            def stopped_interrupt(_):
                self.assertTrue((folder/'stop.flag').exists())
                self.assertFalse((folder/'session-report.md').exists())
                self.assertFalse(controller.read_json(self.config['operator_home']/'local-session-active.json')['complete'])
                raise Interrupted()
            with self.assertRaises(Interrupted):
                session.run(self.config_path, sleep=stopped_interrupt)
            pauses = []
            expected_server = []
            def finish(_):
                pauses.append(1)
                self.assertFalse((folder/'session-report.md').exists())
                self.assertEqual(self.capture_starts, 1)
                if len(pauses) == 1:
                    self.config['state_file'].write_text('temporarily unavailable')
                elif len(pauses) == 3:
                    # A different run's terminal receipt must not finish this run.
                    controller.atomic(self.config['state_file'], dict(run_id=str(uuid.uuid4()), phase='finished'))
                elif len(pauses) == 5:
                    self.state('waiting')
                elif len(pauses) == 12:
                    self.state('finished')
                    expected_server.append(self.config['state_file'].read_bytes())
            result = session.run(self.config_path, sleep=finish)
            self.assertEqual(self.capture_starts, 1)
            self.assertEqual(self.end_signals, 1)
            self.assertEqual(self.config['state_file'].read_bytes(), expected_server[0])
            self.assertEqual(result['phase'], 'finished')
            self.assertEqual(len(pauses), 12)
            folder = self.config['reports_dir']/self.run_id
            self.assertTrue((folder/'stop.flag').is_file())
            report = controller.read_json(folder/'traffic-report.json')
            self.assertEqual(set(report['sides']), {'180'})
            self.assertEqual(report['sides']['180']['status'], 'complete_interval')
            self.assertTrue(Path(result['report']).is_file())
            self.assertTrue(result['server_state_unchanged'])

    def test_confirmed_automatic_boundaries_precede_manual_fallback(self):
        self.state('finished')
        folder = self.config['reports_dir']/self.run_id
        folder.mkdir()
        rows = traffic_fixture.sample()
        rows[0].update(ready=True, pid=77)
        (folder/'traffic.jsonl').write_text(''.join(json.dumps(row)+'\n' for row in rows))
        clock = self.root/'clock.json'
        controller.atomic(clock, dict(server_minus_client_ms=0, uncertainty_ms=0,
            sampled_utc=controller.now(), run_id=self.run_id))
        self.config['clock_file'] = clock
        state = controller.read_json(self.config['state_file'])
        capture = dict(status='stopped', client_pid=77)
        session.finish_reports(self.config, folder, self.run_id, state,
            dict(start_utc=traffic_fixture.ts(1), end_utc=traffic_fixture.ts(5)), capture)
        report = controller.read_json(folder/'traffic-report.json')
        window = report['sides']['180']['window']
        self.assertTrue(window['whole_match_confirmed'])
        self.assertEqual(window['nominal_seconds'], 2)
        self.assertEqual(capture['boundary_source'], 'server_automatic')

    def test_ready_update_must_not_predate_process_birth(self):
        created = session.instant('2026-11-24T00:00:10Z')
        birth = int((created.timestamp()+11644473600)*10000000)
        info = dict(pid=77, exe=str(self.config['client_exe']).lower(), birth=birth)
        with mock.patch.object(session, 'process_info', return_value=info), mock.patch.object(session, 'established', return_value=True):
            controller.atomic(self.config['login_status_path'], dict(self.ready, updated_utc='2026-11-24T00:00:09Z'))
            self.assertIsNone(session.eligible(self.config))
            controller.atomic(self.config['login_status_path'], dict(self.ready, updated_utc='2026-11-24T00:00:11Z'))
            self.assertIsNotNone(session.eligible(self.config))

    def test_independent_clock_requires_recent_timestamp_and_run_identity(self):
        for index, fields in enumerate(({}, {'sampled_utc':'2020-01-01T00:00:00Z'},
                {'sampled_utc':controller.now(), 'run_id':str(uuid.uuid4())},
                {'sampled_utc':controller.now()})):
            folder = self.root/('clock-case-'+str(index))
            folder.mkdir()
            source = self.root/('input-clock-'+str(index)+'.json')
            controller.atomic(source, dict(server_minus_client_ms=20, uncertainty_ms=5, **fields))
            config = dict(self.config, clock_file=source)
            session.prepare_clock(config, folder, self.run_id)
            result = controller.read_json(folder/'clock.json')
            self.assertEqual(result['status'], 'known' if index==3 else 'unknown')
            if index==3:
                self.assertEqual(result['sampled_utc'], fields['sampled_utc'])
                self.assertEqual(result['run_id'], self.run_id)

    def test_roundtrip_clock_and_local_clock_jump_rejection(self):
        template = self.root/'clock-template.ps1'
        template.write_text('fixed read only clock __RUN_ID__')
        config = dict(self.config, clock_template=template)
        folder = self.root/'clock-probe'
        folder.mkdir()
        (config['transport_workdir']/self.run_id).mkdir()
        invalid = session.threading.Event()
        times = [traffic_fixture.ts(x) for x in (0,1,3,4,6,7,9)]
        answers = iter([traffic_fixture.ts(x) for x in (2,5,8)])
        def launch(config, script, output):
            controller.atomic(output, {'utc':next(answers)})
            return SimpleNamespace(wait=lambda timeout:0)
        with mock.patch.object(controller, 'launch', side_effect=launch), \
             mock.patch.object(controller, 'now', side_effect=times), \
             mock.patch.object(session.time, 'monotonic', side_effect=[0,1,3,4,6,7,9]):
            session.sample_clock(config, folder, self.run_id, invalid)
        value = controller.read_json(folder/'clock.json')
        self.assertEqual(value['status'], 'known')
        self.assertEqual(value['samples'], 3)
        self.assertEqual(value['server_minus_client_ms'], 0)
        self.assertEqual(value['uncertainty_ms'], 1005)
        with mock.patch.object(controller, 'launch', side_effect=lambda c,s,o:(controller.atomic(o, {'utc':traffic_fixture.ts(2)}) or SimpleNamespace(wait=lambda timeout:0))), \
             mock.patch.object(controller, 'now', side_effect=[traffic_fixture.ts(x) for x in (0,1,20,21)]), \
             mock.patch.object(session.time, 'monotonic', side_effect=[0,1,2]):
            session.sample_clock(config, folder, self.run_id, invalid)
        self.assertEqual(controller.read_json(folder/'clock.json')['status'], 'unknown')

    def test_same_pid_account_switch_stops_capture_and_excludes_traffic(self):
        patches = self.patches()
        pauses = []
        with patches[0], patches[1], patches[2]:
            def finish(_):
                pauses.append(1)
                if len(pauses)==1:
                    controller.atomic(self.config['login_status_path'], dict(self.ready, authenticated_uin=999))
                else:
                    folder = self.config['reports_dir']/self.run_id
                    self.assertTrue((folder/'stop.flag').exists())
                    self.assertTrue(controller.read_json(folder/'capture-status.json')['account_switched'])
                    self.assertFalse((folder/'session-report.md').exists())
                    self.state('finished')
            result = session.run(self.config_path, sleep=finish)
        self.assertEqual(self.capture_starts, 1)
        self.assertEqual(result['capture_status'], 'capture_failed')
        report = controller.read_json(self.config['reports_dir']/self.run_id/'traffic-report.json')
        self.assertIsNone(report['sides']['180']['metrics'])

    def test_no_verified_login_creates_separate_unavailable_report(self):
        controller.atomic(self.config['login_status_path'], dict(self.ready, authenticated=False))
        patches = self.patches()
        with patches[0], patches[1], patches[2]:
            def finish(_):
                self.state('finished')
            result = session.run(self.config_path, sleep=finish)
        self.assertEqual(self.capture_starts, 0)
        self.assertEqual(result['capture_status'], 'capture_failed')
        folder = self.config['reports_dir']/self.run_id
        self.assertTrue((folder/'traffic-report.json').is_file())
        self.assertTrue((folder/'capture-status.json').is_file())
        self.assertEqual(controller.read_json(self.config['state_file'])['phase'], 'finished')

    def test_capture_launch_failure_never_retries_or_changes_server_result(self):
        normal = self.popen
        def fail_capture(args, **kwargs):
            if str(args[0]) == str(self.config['client_traffic_exe']):
                self.capture_starts += 1
                raise OSError('synthetic capture error')
            return normal(args, **kwargs)
        with mock.patch.object(session, 'process_info', side_effect=self.info), \
             mock.patch.object(session, 'established', return_value=True), \
             mock.patch.object(session.subprocess, 'Popen', side_effect=fail_capture):
            def finish(_):
                self.state('finished')
            result = session.run(self.config_path, sleep=finish)
        self.assertEqual(self.capture_starts, 1)
        self.assertEqual(result['capture_status'], 'capture_failed')
        folder = self.config['reports_dir']/self.run_id
        self.assertTrue((folder/'traffic-report.md').is_file())
        self.assertEqual(controller.read_json(folder/'capture-status.json')['reason'], 'capture_launch_failed')
        self.assertEqual(controller.read_json(self.config['state_file'])['phase'], 'finished')


if __name__ == '__main__':
    unittest.main(verbosity=2)
