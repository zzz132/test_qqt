"""A08 semantic contract tests, using only explicit temporary synthetic JSONL.

Root runs this SAME assertion set against the pinned ecb baseline and candidate.
No expectedFailure, skip, native call or platform/import failure is a red case.
The actual channel header verifies Name(Code::Ok) == 'Ok' and Result.ok().
ACTUAL_CASES is optional in-memory evidence for Root's execution wrapper; this
module creates only its own temporary fixtures and never writes report files.
"""
import contextlib
import copy
import hashlib
import io
import json
from pathlib import Path
import tempfile
import unittest

import offline_rx as tool
import test_offline_rx as fixture

RX, REG, RCP = fixture.CHANNELS
BUCKETS = {RX: (RX,), REG: (REG,), RCP: ('progress', 'progress_totals')}
ACTUAL_CASES = []


def normal_inputs(count=2):
    data = {ch: [fixture.read(ch, tick=1000*n, sequence=n, observation=n,
                              count=n+1) for n in range(1, count+1)]
            for ch in fixture.CHANNELS}
    for rows in data.values():
        for row in rows:
            row['status'] = 'Ok'
    return data


def add_second(data, channel):
    generation = 2 if channel == RX else 8
    constructor = fixture.receive_socket if channel == RX else fixture.registration_socket
    for row in data[channel]:
        row['lastSlotGeneration'] = generation
        row['sockets'].append(constructor(count=2, generation=generation,
                                          socket='4097', slot=1))


def conflict_inputs(channel, count=2, conflict_at=1):
    data = normal_inputs(count)
    if channel == RCP:
        data[channel] = [fixture.read(channel, tick=1000*n, sequence=n,
                                     observation=n, phase='WrapperExitReached')
                         for n in range(1, count+1)]
        for n, row in enumerate(data[channel]):
            row['status'] = 'Ok'
            if n >= conflict_at:
                row['calls'][0]['finalResult'] = 33
    else:
        add_second(data, channel)
        for n, row in enumerate(data[channel]):
            if n >= conflict_at:
                row['sockets'][1]['slot'] = 2
    return data


def lower_bound(row, channel):
    row['incomplete'] = True
    if channel == RCP:
        row.update(lossBits=1, droppedContentionLowerBound=1)
        return
    row.update(reportedIncomplete=True, droppedContention=1)
    if channel != REG:
        return
    for socket in row['sockets']:
        socket.update(lifetimeKnown=False, observedLifetimeStartedAt=None)
        for key in ('lastAttempt', 'lastObservedSuccessfulRegistration'):
            call = socket[key]
            call.update(known=False, completionKnown=False,
                        historyRetainedButUnusable=True)
            for field in ('serial', 'window', 'message', 'mask', 'threadId',
                          'source', 'enteredAt', 'completedAt', 'result',
                          'wsaError', 'win32Error', 'successfulCancellationCall'):
                call[field] = None
            owner = call['windowOwner']
            owner['known'] = False
            for field in ('threadId', 'processId', 'callerMatchesSampledOwnerThread',
                          'sampledAt', 'queryError'):
                owner[field] = None


class A08Contract(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='a08-synthetic-')
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.ordinal = 0

    def execute(self, data, label, reader_exits=None):
        self.ordinal += 1
        args, pins = [], []
        for channel, flag in zip(fixture.CHANNELS,
                                 ('--receive', '--registration', '--progress')):
            records = fixture.capture(channel, data[channel],
                                      exit_code=(reader_exits or {}).get(channel))
            records[-1]['processAlive'] = data[channel][-1]['processAlive']
            raw = b''.join((json.dumps(row, separators=(',', ':'))+'\n').encode('utf-8')
                           for row in records)
            path = self.base / ('%d-%s.jsonl' % (self.ordinal, channel))
            with path.open('xb') as stream:
                stream.write(raw)
            pins.append((channel, path, raw))
            args.extend((flag, str(path)))
        stdout, stderr = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            code = tool.main(args)
        self.assertEqual(stderr.getvalue(), '', 'not a CLI/platform/import red case')
        report = json.loads(stdout.getvalue())
        self.assertIn(code, (0, 2))
        for key in ('root_cause', 'game_application', 'os_pending'):
            self.assertEqual(report[key], 'Unknown')
        self.assertEqual(len(report['files']), 3)
        for received, (channel, path, raw) in zip(report['files'], pins):
            self.assertEqual(path.read_bytes(), raw, 'input changed')
            self.assertEqual(received['channel'], channel)
            self.assertEqual(received['bytes'], len(raw))
            self.assertEqual(received['sha256'], hashlib.sha256(raw).hexdigest())
        ACTUAL_CASES.append(dict(label=label, cli_exit=code, status=report['status'],
            issue_codes=[item['code'] for item in report['issues']],
            files=[{k: row[k] for k in ('channel', 'bytes', 'sha256', 'valid_records',
                                       'invalid_records', 'usable_samples', 'unusable_samples')}
                   for row in report['files']],
            series=copy.deepcopy(report['series']), inputs_unchanged=True))
        return code, report

    def file(self, report, channel):
        return next(row for row in report['files'] if row['channel'] == channel)

    def issue(self, report, code):
        self.assertIn(code, [row['code'] for row in report['issues']])

    def clean_pair(self, report, channel):
        for bucket in BUCKETS[channel]:
            self.assertEqual(report['series'][bucket], [],
                             'a conflicting pair retained '+bucket)

    def unaffected(self, report, channel):
        for other in fixture.CHANNELS:
            if other != channel:
                for bucket in BUCKETS[other]:
                    self.assertTrue(report['series'][bucket],
                                    'an independent channel lost '+bucket)

    def conflict_case(self, channel, label):
        code, report = self.execute(conflict_inputs(channel), label)
        self.assertEqual(code, 2)
        self.assertEqual(report['status'], 'UNKNOWN')
        self.issue(report, 'TERMINAL_MUTATION' if channel == RCP else 'DUPLICATE_IDENTITY')
        self.assertTrue(all(row['invalid_records'] == 0 for row in report['files']),
                        'semantic pair conflict must not be a malformed fixture')
        self.assertTrue(all(row['usable_samples'] == 2 for row in report['files']))
        self.clean_pair(report, channel)
        self.unaffected(report, channel)

    def test_00_verified_ok_control(self):
        code, report = self.execute(normal_inputs(), 'A08-OK-control')
        self.assertEqual(code, 0)
        self.assertEqual(report['status'], 'OBSERVATIONS_ONLY')
        self.assertEqual(report['issues'], [])
        self.assertTrue(all(row['invalid_records'] == 0 and row['usable_samples'] == 2
                            for row in report['files']))
        self.assertIn('COUNTERS_ADVANCED', [row['kind'] for row in report['series'][RX]])
        self.assertTrue(all(report['series'][bucket] for bucket in report['series']))

    def test_01_busy_presented_cannot_exit_zero(self):
        data = normal_inputs()
        data[RCP][1]['status'] = 'Busy'
        code, report = self.execute(data, 'A08-red1-Busy-presented')
        self.assertEqual(code, 2, 'Busy+countersPresented=true was accepted as CLI 0')
        self.assertEqual(report['status'], 'UNKNOWN')
        self.issue(report, 'BAD_PRESENTATION_GATE')
        self.assertGreater(self.file(report, RCP)['invalid_records'], 0)
        self.clean_pair(report, RCP)
        self.unaffected(report, RCP)

    def test_02_terminal_conflict_has_no_totals(self):
        self.conflict_case(RCP, 'A08-red2-terminal-partial-totals')

    def test_03_receive_later_identity_has_no_first_window(self):
        self.conflict_case(RX, 'A08-red3-receive-later-identity')

    def test_04_registration_later_identity_has_no_first_window(self):
        self.conflict_case(REG, 'A08-red4-registration-later-identity')

    def test_05_non_ok_presentation_matrix(self):
        for channel in fixture.CHANNELS:
            for status in ('Stopped', 'ProducerExited', 'Stale', 'Win32Failure',
                           'Disabled', 'NotReady', 'ok', 'SyntheticOpaqueStatus'):
                with self.subTest(channel=channel, status=status):
                    data = normal_inputs()
                    data[channel][1]['status'] = status
                    code, report = self.execute(data, channel+'-presented-'+status)
                    self.assertEqual(code, 2)
                    self.issue(report, 'BAD_PRESENTATION_GATE')
                    self.assertGreater(self.file(report, channel)['invalid_records'], 0)
                    self.clean_pair(report, channel)

    def test_06_unpresented_diagnostics_are_retained(self):
        for channel in fixture.CHANNELS:
            for status in ('Busy', 'Stopped', 'ProducerExited', 'Stale', 'Win32Failure'):
                with self.subTest(channel=channel, status=status):
                    data = normal_inputs()
                    row = fixture.unavailable(data[channel][1], status=status,
                                              stale=(status == 'Stale'))
                    row['stopped'] = True if status == 'Stopped' else (
                        None if status == 'Win32Failure' else False)
                    row['processAlive'] = status != 'ProducerExited'
                    if status == 'Win32Failure':
                        row['win32Error'] = 5
                    data[channel][1] = row
                    reader_exit = 5 if status in ('Stopped', 'ProducerExited') else (
                        4 if status == 'Win32Failure' else 0)
                    code, report = self.execute(data, channel+'-diagnostic-'+status,
                                                {channel: reader_exit})
                    observed = self.file(report, channel)
                    self.assertEqual(code, 2)
                    self.assertEqual(observed['invalid_records'], 0)
                    self.assertEqual(observed['valid_records'], 4)
                    self.assertEqual(observed['usable_samples'], 1)
                    self.assertEqual(observed['unusable_samples'], 1)
                    self.issue(report, 'UNUSABLE_SAMPLE')
                    self.assertNotIn('BAD_PRESENTATION_GATE',
                                     [item['code'] for item in report['issues']])
                    self.clean_pair(report, channel)

    def test_07_third_sample_cannot_extend_failed_pair(self):
        for channel in fixture.CHANNELS:
            with self.subTest(channel=channel):
                code, report = self.execute(conflict_inputs(channel, 3),
                                            channel+'-conflict-then-third')
                self.assertEqual(code, 2)
                self.assertEqual(self.file(report, channel)['invalid_records'], 0)
                self.clean_pair(report, channel)

    def test_08_prior_window_survives_without_merge_leak(self):
        for channel in fixture.CHANNELS:
            with self.subTest(channel=channel):
                data = conflict_inputs(channel, 4, conflict_at=2)
                if channel == RX:
                    for row in data[channel][2:]:
                        row['sockets'][0]['metadataAgeMsAtSourceSample'] = 123
                prefix = {ch: copy.deepcopy(rows[:2]) for ch, rows in data.items()}
                good_code, good = self.execute(prefix, channel+'-qualified-prefix')
                self.assertEqual(good_code, 0)
                code, report = self.execute(data, channel+'-prior-window-rollback')
                self.assertEqual(code, 2)
                self.assertEqual(self.file(report, channel)['invalid_records'], 0)
                for bucket in BUCKETS[channel]:
                    self.assertTrue(good['series'][bucket])
                    self.assertEqual(report['series'][bucket], good['series'][bucket],
                        'failed pair mutated an existing window, deltas or end metadata')
                self.unaffected(report, channel)

    def test_09_lower_bound_observations_survive(self):
        data = normal_inputs()
        for channel, rows in data.items():
            for row in rows:
                lower_bound(row, channel)
        _, report = self.execute(data, 'A08-lower-bound-preserved')
        self.assertTrue(all(row['invalid_records'] == 0 for row in report['files']))
        for channel in (RX, REG):
            entries = report['series'][channel]
            self.assertEqual(len(entries), 1)
            self.assertEqual(entries[0]['kind'], 'COUNTERS_ADVANCED')
            self.assertFalse(entries[0]['complete'])
        self.assertTrue(report['series']['progress'])
        self.assertTrue(report['series']['progress_totals'])
        self.assertTrue(all(not row['complete'] for bucket in ('progress', 'progress_totals')
                            for row in report['series'][bucket]))

    def test_10_end_details_lost_remains_unknown_terminal(self):
        data = normal_inputs()
        second = fixture.read(RCP, tick=2000, sequence=2, observation=2,
                              phase='ExitResultUnknown')
        second.update(status='Ok', droppedContentionLowerBound=1, lossBits=513,
                      phaseUpdates=str(int(data[RCP][0]['phaseUpdates'])+1))
        data[RCP][1] = second
        _, report = self.execute(data, 'A08-EndDetailsLost-ReconcileAll-shape')
        self.assertEqual(self.file(report, RCP)['invalid_records'], 0)
        self.issue(report, 'TERMINAL_DETAILS_LOST')
        rows = report['series']['progress']
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0]['kind'], 'TERMINAL_ARRIVAL_DETAILS_UNKNOWN')
        self.assertFalse(rows[0]['complete'])
        for key in ('phase_tick', 'terminal_tick', 'final_result', 'last_native_result'):
            self.assertIsNone(rows[0][key])
        self.assertEqual(rows[0]['os_pending'], 'Unknown')
        self.assertTrue(report['series']['progress_totals'])
        self.assertTrue(all(not row['complete'] for row in report['series']['progress_totals']))

    def test_11_independent_generation_keeps_eligible_identity(self):
        for channel in (RX, REG):
            with self.subTest(channel=channel):
                data = normal_inputs()
                add_second(data, channel)
                field = 'generation' if channel == RX else 'observationGeneration'
                data[channel][1]['sockets'][1][field] += 1
                data[channel][1]['lastSlotGeneration'] += 1
                _, report = self.execute(data, channel+'-independent-generation')
                self.assertEqual(self.file(report, channel)['invalid_records'], 0)
                self.issue(report, 'GENERATION_CHANGE')
                entries = report['series'][channel]
                self.assertEqual(len(entries), 1)
                self.assertEqual(entries[0]['identity']['socket'], '4096')
                self.assertEqual(entries[0]['kind'], 'COUNTERS_ADVANCED')
                self.assertTrue(entries[0]['complete'])
                self.unaffected(report, channel)

    def test_12_hard_row_regression_precedes_tick_unknown(self):
        for tick_unknown in (False, True):
            for regression in ('phaseTick', 'nativeCounters'):
                with self.subTest(tick_unknown=tick_unknown, regression=regression):
                    data = normal_inputs(3)
                    for index, row in enumerate(data[RCP]):
                        second = copy.deepcopy(row['calls'][0])
                        second.update(slot=1, callId='2', socket='4097', threadId=8,
                                      enteredTick='110', phaseTick='170',
                                      nativeOrdinal=2, nativeStarted=2)
                        if index:
                            if regression == 'phaseTick':
                                second['phaseTick'] = '160'
                            else:
                                second.update(nativeOrdinal=1, nativeStarted=1)
                        row['calls'].append(second)
                        row.update(lastCallId='2', acceptedBegins='2', activeObserved=2,
                                   nativeStarted='3', nativeReturned='0', phaseUpdates='11',
                                   lossBits=64 if tick_unknown else 0,
                                   incomplete=tick_unknown)
                    code, report = self.execute(data, 'A08-hard-'+regression+
                                                ('-bit64' if tick_unknown else '-no-bit64'))
                    self.assertEqual(code, 2)
                    self.assertTrue(all(row['invalid_records'] == 0
                                        for row in report['files']),
                                    'each sample must remain structurally valid')
                    self.assertEqual(self.file(report, RCP)['usable_samples'], 3)
                    self.issue(report, 'TIME_REGRESSION' if regression == 'phaseTick'
                               else 'COUNTER_REGRESSION')
                    self.clean_pair(report, RCP)
                    self.unaffected(report, RCP)


if __name__ == '__main__':
    unittest.main(verbosity=2)
