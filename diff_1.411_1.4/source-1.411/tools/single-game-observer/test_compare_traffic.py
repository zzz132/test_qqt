"""Synthetic inputs only; no client, server, account or packet collection."""
from copy import deepcopy
from datetime import datetime, timedelta, timezone
import json
import unittest
import subprocess
import sys
import tempfile
from pathlib import Path
import compare_traffic
from compare_traffic import build_report, summarize, markdown

BASE = datetime(2026, 11, 24, tzinfo=timezone.utc)


def ts(seconds):
    return (BASE + timedelta(seconds=seconds)).isoformat().replace('+00:00', 'Z')


def count(size=100, kind='data', scope='server_game', direction='send'):
    return dict(scope=scope, protocol='tcp', ip_version=4, direction=direction,
                kind=kind, events=1, bytes=size)


def sample(size=100):
    rows = [dict(type='ready', start_utc=ts(0), server_ip='192.0.2.99',
                 server_port=18000, pid=12345)]
    for sec in range(6):
        rows.append(dict(type='bucket', bucket_start_utc=ts(sec), duration_seconds=1,
                         counts=[count(size), count(50, scope='peer_explicit'),
                                 count(20, direction='receive'), count(10, kind='retransmit')]))
    rows.append(dict(type='final', start_utc=ts(0), end_utc=ts(6), events_lost=0,
                     buffers_lost=0, unknown_size_target=0, unknown_endpoint_target=0,
                     pid_decode_failure_seen=False, consumer_status=0, close_status=0,
                     own_session_stopped=True, late_events=0, duplicate_candidates=0,
                     coverage={'complete': True}))
    return sequence(rows)


def sequence(rows):
    for i, row in enumerate(rows, 1):
        row.update(schema='qqt-client-traffic-v1', record_sequence=i)
    return rows


def summary(start=2, end=4):
    return dict(phase='finished', account='PRIVATE_ACCOUNT',
                timeline=dict(started_utc=ts(start), whole_match_completed_utc=ts(end),
                              completed=True, map_ids=[1801], participant_count=4, mode='adventure'),
                coverage=dict(gaps=0, json_errors=0, io_errors=0, truncations=0))


def case(size=100):
    return dict(summary=summary(), traffic=sample(size), clock=dict(server_minus_client_ms=0, uncertainty_ms=0),
                conditions={'role':'secondary'})


class CompareTrafficTests(unittest.TestCase):
    def test_single_side_counts_and_no_fake_45(self):
        report = build_report({'180': case()})
        side = report['sides']['180']
        self.assertEqual(side['status'], 'complete_interval')
        send = side['metrics']['direct_server']['send']
        self.assertEqual(send['bytes'], {'min':200,'max':200})
        self.assertEqual(send['events_per_s'], {'min':1,'max':1})
        self.assertEqual(send['tcp_retransmit_events'], {'min':2,'max':2})
        self.assertEqual(side['metrics']['other_endpoints']['send']['bytes']['min'], 100)
        self.assertIsNone(report['comparison']['differences'])
        self.assertNotIn('45', report['sides'])

    def test_complete_difference_ratio_and_normalized_rate(self):
        report = build_report({'180':case(), '45':case(200)})
        result = report['comparison']['differences']['direct_server']['send']
        self.assertEqual(result['bytes']['delta_45_minus_180'], {'min':200,'max':200})
        self.assertEqual(result['bytes']['ratio_45_over_180'], {'min':2,'max':2})
        self.assertEqual(result['B_per_s']['delta_45_minus_180'], {'min':100,'max':100})

    def test_edges_are_bounds_never_prorated(self):
        c = case()
        c['summary'] = summary(2.5,4.5)
        side = build_report({'180':c})['sides']['180']
        self.assertEqual(side['metrics']['direct_server']['send']['bytes'], {'min':100,'max':300})
        self.assertEqual(side['window']['edge_buckets'],2)

    def test_two_independent_clock_signs_and_uncertainty(self):
        a,b = case(),case()
        a['summary'] = summary(12,14)
        a['clock']['server_minus_client_ms']=10000
        b['summary'] = summary(1,3)
        b['clock']['server_minus_client_ms']=-1000
        report=build_report({'180':a,'45':b})
        self.assertEqual(report['sides']['180']['window']['start_client_utc'], report['sides']['45']['window']['start_client_utc'])
        a['clock']['uncertainty_ms']=200
        side=build_report({'180':a})['sides']['180']
        self.assertEqual(side['metrics']['direct_server']['send']['bytes'], {'min':0,'max':400})
        self.assertEqual(side['window']['boundary_uncertainty_ms'],200)

    def test_manual_is_labeled_and_does_not_require_clock(self):
        c={'traffic':sample(),'manual':dict(start_utc=ts(2),end_utc=ts(4))}
        side=build_report({'180':c})['sides']['180']
        self.assertEqual(side['status'],'complete_interval')
        self.assertFalse(side['window']['whole_match_confirmed'])
        self.assertIn('手动',side['window']['method'])

    def test_loss_gaps_unknowns_disable_complete_difference(self):
        for key in ('events_lost','buffers_lost','unknown_size_target','unknown_endpoint_target','pid_decode_failure_seen','duplicate_candidates'):
            b=case();b['traffic'][-1][key]=True if key == 'pid_decode_failure_seen' else 1
            report=build_report({'180':case(),'45':b})
            self.assertEqual(report['sides']['45']['status'],'partial_observation',key)
            self.assertIsNone(report['comparison']['differences'])
        b=case();b['traffic']=sequence([r for r in b['traffic'] if r.get('bucket_start_utc') != ts(3)])
        self.assertIsNone(build_report({'180':case(),'45':b})['comparison']['differences'])
        b=case();b['summary']['coverage']['gaps']=1
        self.assertIsNone(build_report({'180':case(),'45':b})['comparison']['differences'])

    def test_zero_bucket_is_valid_missing_final_is_not(self):
        c=case()
        for row in c['traffic']:
            if row['type']=='bucket': row['counts']=[]
        side=build_report({'180':c})['sides']['180']
        self.assertEqual(side['status'],'complete_interval')
        self.assertEqual(side['metrics']['all_client']['send']['bytes']['max'],0)
        c['traffic'].pop()
        self.assertNotEqual(build_report({'180':c})['sides']['180']['status'],'complete_interval')

    def test_late_delta_added_once_duplicate_sequence_blocks_comparison(self):
        c=case()
        delta=dict(type='late_bucket_delta',bucket_start_utc=ts(2),duration_seconds=1,counts=[count(7)])
        c['traffic'].insert(-1,delta);sequence(c['traffic'])
        side=build_report({'180':c})['sides']['180']
        self.assertEqual(side['metrics']['direct_server']['send']['bytes']['min'],207)
        self.assertEqual(side['health']['late_bucket_delta_records'],1)
        c['traffic'].insert(-1,deepcopy(delta))
        report=build_report({'180':case(),'45':c})
        self.assertIsNone(report['comparison']['differences'])
        self.assertTrue(any('重复' in s for s in report['sides']['45']['issues']))

    def test_missing_clock_or_capture_edges_not_full(self):
        c=case();c.pop('clock')
        self.assertEqual(build_report({'180':c})['sides']['180']['status'],'unavailable')
        c=case();c['traffic'][0]['start_utc']=ts(2.1)
        report=build_report({'180':c,'45':case()})
        self.assertIsNone(report['comparison']['differences'])
        self.assertIn('仅已观察',report['sides']['180']['metric_scope'])

    def test_map_person_role_limits_and_privacy(self):
        a,b=case(),case();b['summary']['timeline']['participant_count']=2;b['conditions']['role']='primary'
        report=build_report({'180':a,'45':b})
        self.assertIn('描述',report['comparison']['status'])
        self.assertTrue(any('人数' in s for s in report['comparison']['limitations']))
        text=json.dumps(report,ensure_ascii=False)+markdown(report)
        for private in ('PRIVATE_ACCOUNT','192.0.2.99','18000','12345'):
            self.assertNotIn(private,text)
        self.assertIn('180',text)
        self.assertIn('45',text)

    def test_native_final_bool_and_lifecycle_coverage(self):
        self.assertEqual(build_report({'180':case()})['sides']['180']['status'],'complete_interval')
        for key in ('consumer_status','close_status','own_session_stopped','coverage'):
            c=case();c['traffic'][-1].pop(key)
            self.assertNotEqual(build_report({'180':c})['sides']['180']['status'],'complete_interval',key)

    def test_cli_writes_single_side_chinese_json_and_markdown(self):
        with tempfile.TemporaryDirectory(prefix='qqt-traffic-synthetic-') as folder:
            folder=Path(folder)
            summary_path,traffic_path,clock_path=folder/'summary.json',folder/'traffic.jsonl',folder/'clock.json'
            summary_path.write_text(json.dumps(summary()),encoding='utf-8')
            traffic_path.write_text('\n'.join(json.dumps(r) for r in sample()),encoding='utf-8')
            clock_path.write_text(json.dumps(case()['clock']),encoding='utf-8')
            result=subprocess.run([sys.executable,'-B',compare_traffic.__file__,
                '--summary-180',str(summary_path),'--traffic-180',str(traffic_path),
                '--clock-180',str(clock_path),'--out',str(folder/'report')],capture_output=True)
            self.assertEqual(result.returncode,0,result.stderr.decode(errors='replace'))
            report=json.loads((folder/'report.json').read_text(encoding='utf-8'))
            md=(folder/'report.md').read_text(encoding='utf-8')
            self.assertEqual(report['sides']['180']['status'],'complete_interval')
            self.assertIn('直连服务器',md)
            self.assertNotIn('192.0.2.99',md)
            self.assertIsNone(report['comparison']['differences'])

    def test_room_start_interval_both_clock_corrected_not_scene_label(self):
        c=case()
        c['summary']['timeline'].update(start_basis='adventure_room_start_event_interval',
            started_utc=ts(2.004599),start_earliest_utc=ts(2),start_latest_utc=ts(2.004599),
            participant_count_source='settlement_recipients_not_start_confirmation')
        c['clock'].update(server_minus_client_ms=100,uncertainty_ms=10)
        report=build_report({'180':c,'45':case()})
        window=report['sides']['180']['window']
        self.assertEqual(report['sides']['180']['status'],'complete_interval')
        self.assertFalse(window['scene_confirmed'])
        self.assertIn('非客户端scene确认',window['method'])
        self.assertAlmostEqual(window['start_uncertainty_ms'],12.3,places=5)
        self.assertEqual(window['end_uncertainty_ms'],10)
        self.assertIn('01.902300Z',window['start_client_utc'])
        self.assertIn('03.900000Z',window['end_client_utc'])
        self.assertTrue(any('结算接收者' in x for x in report['comparison']['limitations']))

    def test_malformed_schema_is_not_silently_accepted(self):
        c=case();c['traffic'][2]['schema']='wrong'
        self.assertEqual(build_report({'180':c})['sides']['180']['status'],'unavailable')
        c=case();c['traffic'][2]['duration_seconds']=2
        self.assertEqual(build_report({'180':c})['sides']['180']['status'],'unavailable')


if __name__=='__main__':
    unittest.main()
