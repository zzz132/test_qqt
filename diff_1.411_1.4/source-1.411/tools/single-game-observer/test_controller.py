"""Local synthetic integration only; never invokes the real transport runner."""
import copy
import datetime as dt
import json
from pathlib import Path
import sys
import tempfile
import unittest
import uuid

import controller
import store
import test_store as store_fixture
from timeline import Timeline
import watch


class ControllerTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='qqt-controller-synthetic-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.run_id = str(uuid.uuid4())

    def actual_summary(self):
        fixture = store_fixture.StoreTests()
        fixture.setUp()
        self.addCleanup(fixture.tearDown)
        fixture.event(game=7)
        fixture.competitive(game=7)
        ledger = store.ledger(fixture.path, 10, 7, store_fixture.ARM, fixture.open, 'competitive')
        self.assertEqual(ledger['status'], 'final')
        armed = store_fixture.ARM
        def row(event, second, **fields):
            return dict(time=(armed+dt.timedelta(seconds=second)).isoformat(), event=event, **fields)
        timeline = Timeline(10, armed)
        timeline.feed(row('competitive_match_participants', 1, room_id='3', result='map_450_rule_13_teams_2_player_13_team_1'))
        timeline.feed(row('match_start_scene_confirmed', 2, account_id='10', room_id='3', game_id=7))
        timeline.feed(row('match_start_released', 4, room_id='3', game_id=7, result='confirmed_players_2'))
        timeline.feed(row('competitive_room_match_completed', 22, room_id='3', result='game_7_completed'))
        snap = timeline.snapshot()
        phase, reason = watch.disposition(snap, ledger, 1, 1, False)
        self.assertEqual(phase, 'finished')
        return dict(schema='qqt-one-game-v1', run_id=self.run_id, phase=phase, reason=reason,
            armed_utc=armed.isoformat(), updated_utc=(armed+dt.timedelta(seconds=23)).isoformat(),
            timeline=snap, ledger=ledger, coverage={'gaps': 0, 'bytes': 1000},
            server_metrics={'samples': 2, 'mean_cpu_cores': .2, 'peak_cpu_cores': .3},
            account_baseline_status=fixture.open['status'])

    def test_actual_watch_timeline_store_shape_and_chinese_report(self):
        summary = self.actual_summary()
        self.assertEqual(controller.validate(summary, self.run_id), summary)
        destination = controller.report({'reports_dir': self.root}, summary)
        text = destination.read_text(encoding='utf-8')
        self.assertIn('地图编号：450', text)
        self.assertIn('23.000 秒', text)
        self.assertIn('20.000 秒', text)
        self.assertIn('整局完成，且目标账号结算已核实', text)
        self.assertIn('竞技经验：奖励 8，净额 8', text)
        self.assertIn('结算证据：已核实落库', text)
        raw = destination.with_name('report.json').read_text(encoding='utf-8')
        self.assertEqual(json.loads(raw), summary)
        for private in ('SECRET_CREDENTIAL', 'MUST_NOT_RETURN', 'account_id', 'connection_id', 'remote_address'):
            self.assertNotIn(private, raw)

    def test_strict_schema_reason_baseline_identity_and_privacy(self):
        valid = dict(schema='qqt-one-game-v1', run_id=self.run_id, phase='partial',
                     reason='collector_OperationalError', account_baseline_status='unknown')
        self.assertEqual(controller.validate(valid, self.run_id), valid)
        for fields in ({'schema': 'other'}, {'run_id': str(uuid.uuid4())}, {'reason': ['not-text']},
                       {'reason': 'private text\n'}, {'account_baseline_status': {'uin': 10}},
                       {'ledger': {'uin': 10}}, {'timeline': {'connection_id': 'private'}}):
            with self.subTest(fields=tuple(fields)):
                candidate = copy.deepcopy(valid)
                candidate.update(fields)
                with self.assertRaises(ValueError):
                    controller.validate(candidate, self.run_id)

    def test_fake_runner_failed_transport_resume_and_final_report(self):
        summary = self.actual_summary()
        summary_file = self.root/'summary.json'
        summary_file.write_text(json.dumps(summary), encoding='utf-8')
        runner = self.root/'synthetic-runner.py'
        runner.write_text('''import json,pathlib,sys
script=pathlib.Path(sys.argv[1]);out=pathlib.Path(sys.argv[3]);kind,rid=script.read_text(encoding="utf-8-sig").split();root=script.parent
if kind=="START":
 p=root/"starts";p.write_text(str(int(p.read_text())+1) if p.exists() else "1");sys.exit(1)
p=root/"reads";n=int(p.read_text())+1 if p.exists() else 1;p.write_text(str(n))
if n==3:sys.exit(1)
phase={1:"arming",2:"waiting",4:"recording",5:"settling"}.get(n,"finished")
value=json.loads((pathlib.Path(__file__).parent/"summary.json").read_text(encoding="utf-8"));value.update(run_id=rid,phase=phase)
if phase!="finished":value["reason"]=None
out.write_text(json.dumps(value),encoding="utf-8")
''', encoding='utf-8')
        config = {'transport_python': Path(sys.executable), 'pinned_runner': runner}
        for key in ('operator_home', 'reports_dir', 'transport_workdir'):
            config[key] = self.root/key
            config[key].mkdir()
        config['state_file'] = config['operator_home']/'state.json'
        for key, kind in [('start_template', 'START'), ('read_template', 'READ')]:
            config[key] = self.root/key
            config[key].write_text(kind+' __RUN_ID__', encoding='utf-8')
        config_path = self.root/'config.json'
        config_path.write_text(json.dumps({k:str(v) for k,v in config.items()}), encoding='utf-8')
        config = controller.config_read(config_path)
        observed = []
        class Interrupted(Exception):
            pass
        def interrupt(_):
            state = controller.read_json(config['state_file'])
            observed.append(state['phase'])
            if state['phase'] == 'waiting':
                raise Interrupted()
        with self.assertRaises(Interrupted):
            controller.coordinate(config, sleep=interrupt)
        def observe(_):
            observed.append(controller.read_json(config['state_file'])['phase'])
        result = controller.coordinate(config, sleep=observe)
        self.assertEqual(result['phase'], 'finished')
        self.assertTrue(Path(result['report']).is_file())
        self.assertIn('整局完成，且目标账号结算已核实', result['status'])
        work = next(config['transport_workdir'].iterdir())
        self.assertEqual((work/'starts').read_text(), '1')
        self.assertTrue({'arming', 'waiting', 'recording', 'settling'} <= set(observed))
        with controller.lock(config['operator_home']):
            with self.assertRaises(ValueError):
                with controller.lock(config['operator_home']):
                    pass


if __name__ == '__main__':
    unittest.main(verbosity=2)
