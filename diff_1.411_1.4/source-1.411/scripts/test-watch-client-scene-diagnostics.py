"""Owned fixtures for supervisor identity, quotas, lifecycle and safe stops."""
import ctypes
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('watcher', Path(__file__).with_name('watch-client-scene-diagnostics.py'))
w = importlib.util.module_from_spec(spec)
spec.loader.exec_module(w)
SHA = next(iter(w.SUPPORTED))
PIN = dict(pid=4321, created_filetime=123456, handle=99)


class Clock:
    now = 0
    def monotonic(self):
        return self.now
    def sleep(self, seconds):
        self.now += seconds


class Backend:
    def __init__(self, clock, clients=None, ready=True):
        self.clock, self.clients, self.ready = clock, clients, ready
        self.closed, self.pins = [], 0
        self.k = type('Kernel', (), {'CloseHandle': lambda _, handle: self.closed.append(handle)})()
    def discover(self, expected):
        return self.clients(self.clock.now) if self.clients else [dict(pid=4321, created_filetime=123456)]
    def pin(self, pid, expected):
        self.pins += 1
        return dict(PIN)
    def alive(self, pin):
        return True
    def module_ready(self, pin, expected):
        return self.ready(self.clock.now) if callable(self.ready) else self.ready


def metadata(kind, sha=SHA, **updates):
    value = dict(event='start', schema='qqt-client-scene-timing-v1' if kind == 'scene' else 'qqt-secondary-autonomy-v1',
                 pid=PIN['pid'], process_created_filetime=PIN['created_filetime'],
                 layout=dict(sha256=sha), policy=w.SUPPORTED[sha])
    value.update(updates)
    return value


class Fixture(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name) / 'game'
        self.root.mkdir()
        self.config = dict(game_root=self.root, client_root=self.root / 'runtime/client-patched',
            python=Path(sys.executable), nm=Path(sys.executable), deps=self.root,
            scripts_dir=self.root, output_root=self.root / 'support/scene-diagnostics/captures',
            sha256=SHA, wait_seconds=20, max_seconds=8, max_total_bytes=256*w.MIB)

    def output(self, name, rows):
        file = self.root / name
        file.write_text(''.join(json.dumps(row) + '\n' for row in rows), encoding='utf-8')
        return file

    def run_owned(self, *, ready=True, clients=None, progress=True, bad_end=False, quota=None):
        clock, jobs = Clock(), []
        backend = Backend(clock, clients, ready)
        fixture = self
        class Child:
            def __init__(self, config, pin, kind, output, stop, seconds):
                # A kind must never overlap its own previous live process.
                fixture.assertFalse(any(j.kind == kind and j.process.poll() is None for j in jobs))
                self.kind, self.output, self.log_written = kind, output, 0
                self.maximum, self.started = w.KINDS[kind][2], clock.now
                self.state = dict(verified=False, progress=False, end=None)
                self.tail = b'fixture validation rejected' if bad_end else b''
                self.thread = type('Thread', (), {'join': lambda _, **kw: None})()
                self.output.write_text(json.dumps(metadata(kind)) + '\n' +
                    (json.dumps(dict(event='sample' if kind == 'scene' else 'header')) + '\n' if progress else ''), encoding='utf-8')
                owner = self
                class Process:
                    pid = 9000 + len(jobs)
                    result = None
                    def poll(self):
                        if self.result is None and (clock.now-owner.started >= seconds or bad_end):
                            self.result = 2 if bad_end else 0
                            with output.open('a', encoding='utf-8') as out:
                                out.write(json.dumps(dict(event='end', reason='collector_error' if bad_end else 'duration_reached'))+'\n')
                        return self.result
                    def wait(self, timeout):
                        self.result = 0
                        with output.open('a', encoding='utf-8') as out:
                            out.write(json.dumps(dict(event='end', reason='stop_file'))+'\n')
                        return self.result
                self.process = Process()
                jobs.append(self)
            def reservation(self):
                return self.maximum - self.output.stat().st_size + w.LOG_LIMIT
        if quota is not None:
            self.config['max_total_bytes'] = quota
        with patch.object(w.time, 'monotonic', clock.monotonic), patch.object(w.time, 'sleep', clock.sleep), \
                patch.object(w, 'check_inputs'), patch.object(w, 'Child', Child):
            result = w.Watcher(self.config, backend).run()
        state = json.loads((self.config['output_root']/'status.json').read_text('utf-8'))
        return result, state, jobs, clock, backend

    def test_both_commands_pin_creation_and_have_bounded_policy(self):
        for sha, policy in w.SUPPORTED.items():
            self.config['sha256'] = sha
            for kind in w.KINDS:
                cmd = w.command(self.config, PIN, kind, self.root/'output.jsonl', self.root/'STOP', 60)
                self.assertEqual(cmd[cmd.index('--created-filetime')+1], '123456')
                self.assertIn('--stop-file', cmd)
                self.assertEqual(cmd[cmd.index('--interval')+1], '.025')
                if kind == 'npc':
                    self.assertEqual(cmd[cmd.index('--policy')+1], policy)
                    self.assertIn('--context', cmd)
                    self.assertIn('--target-context', cmd)
                    self.assertEqual(int(cmd[cmd.index('--max-bytes')+1]), 32*w.MIB)

    def test_children_are_hidden_below_normal_and_not_game_launches(self):
        with patch.object(w.subprocess, 'Popen') as popen, patch.object(w.threading, 'Thread'):
            w.Child(self.config, PIN, 'scene', self.root/'scene.jsonl', self.root/'STOP', 120)
        argv = popen.call_args.args[0]
        self.assertEqual(argv[:2], [str(self.config['python']), str(self.config['scripts_dir']/'capture-client-scene-timing.py')])
        flags = popen.call_args.kwargs['creationflags']
        self.assertTrue(flags & subprocess.CREATE_NO_WINDOW)
        self.assertTrue(flags & subprocess.BELOW_NORMAL_PRIORITY_CLASS)
        self.assertEqual(popen.call_args.kwargs['stdin'], subprocess.DEVNULL)

    def test_log_is_drained_after_its_file_cap(self):
        job = w.Child.__new__(w.Child)
        job.log, job.log_written, job.tail = self.root/'child.log', 0, b''
        pipe = io.BytesIO(b'x'*(2*w.LOG_LIMIT))
        job.process = type('Process', (), dict(stdout=pipe))()
        job.drain()
        self.assertEqual(job.log.stat().st_size, w.LOG_LIMIT)
        self.assertEqual(pipe.tell(), 2*w.LOG_LIMIT)
        self.assertEqual(len(job.tail), 4096)

    def test_stop_timeout_terminates_only_held_child(self):
        watcher = w.Watcher(self.config, Backend(Clock()))
        self.config['output_root'].mkdir(parents=True)
        calls = []
        class Process:
            attempts = 0
            def wait(self, timeout):
                self.attempts += 1
                if self.attempts == 1: raise subprocess.TimeoutExpired('owned diagnostic', timeout)
            def terminate(self): calls.append('owned diagnostic handle')
        watcher.children['npc'] = type('Job', (), dict(kind='npc', process=Process(),
            thread=type('Thread', (), {'join': lambda _, **kw: None})()))()
        self.assertEqual(watcher.stop_children(), [])
        self.assertEqual(calls, ['owned diagnostic handle'])

    def test_start_only_cannot_claim_capture(self):
        file = self.output('start.jsonl', [metadata('scene')])
        self.assertEqual(w.capture_state(file, PIN, SHA, 'scene'),
                         dict(verified=True, progress=False, end=None))
        with file.open('a') as out:
            out.write(json.dumps(dict(event='sample'))+'\n')
        self.assertTrue(w.capture_state(file, PIN, SHA, 'scene')['progress'])

    def test_rejects_wrong_pid_creation_hash_schema_and_policy(self):
        cases = [dict(pid=4322), dict(process_created_filetime=123457),
                 dict(layout=dict(sha256='0'*64)), dict(schema='other'), dict(policy='sample-driven')]
        for update in cases:
            file = self.output('bad.jsonl', [metadata('npc', **update), dict(event='header')])
            with self.subTest(update=update), self.assertRaises(ValueError):
                w.capture_state(file, PIN, SHA, 'npc')

    def test_live_partial_tail_is_not_a_completed_end(self):
        file = self.output('partial.jsonl', [metadata('npc'), dict(event='record')])
        with file.open('ab') as out:
            out.write(b'{"event":"end","reason":')
        state = w.capture_state(file, PIN, SHA, 'npc')
        self.assertTrue(state['progress'])
        self.assertIsNone(state['end'])

    def test_rounds_rotate_without_overlapping_kind(self):
        self.config['max_seconds'] = 126
        result, state, jobs, _, backend = self.run_owned()
        self.assertEqual((result, state['status']), (0, 'max_seconds_reached'))
        self.assertEqual(state['segments'], dict(scene=2, npc=3))
        self.assertEqual(len(jobs), 5)
        self.assertTrue(all(j.process.poll() is not None for j in jobs))
        self.assertEqual(backend.closed, [99])

    def test_module_absence_is_waited_not_rejected(self):
        result, state, jobs, _, _ = self.run_owned(ready=lambda now: now >= 5)
        self.assertEqual(result, 0)
        self.assertTrue(all(j.started >= 7 for j in jobs))
        self.assertEqual(state['status'], 'max_seconds_reached')

    def test_never_loaded_module_times_out_without_children(self):
        result, state, jobs, _, _ = self.run_owned(ready=False)
        self.assertEqual((result, state['status'], jobs), (0, 'module_wait_timeout', []))

    def test_multiple_clients_never_selected(self):
        result, state, jobs, _, backend = self.run_owned(clients=lambda now: [dict(pid=1), dict(pid=2)])
        self.assertEqual((result, state['status'], jobs, backend.pins), (2, 'multiple_clients', [], 0))

    def test_multiple_clients_during_capture_stops_only_owned_children(self):
        result, state, jobs, _, _ = self.run_owned(clients=lambda now:
            [dict(pid=4321, created_filetime=123456)] if now < 5 else [dict(pid=4321), dict(pid=4322)])
        self.assertEqual((result, state['status']), (2, 'multiple_clients'))
        self.assertEqual(len(jobs), 2)
        self.assertTrue(all(j.process.poll() == 0 for j in jobs))

    def test_explicit_identity_captures_selected_peer_among_two_clients(self):
        self.config['target_identity'] = {key: PIN[key] for key in ('pid', 'created_filetime')}
        result, state, jobs, _, backend = self.run_owned(clients=lambda now: [
            dict(pid=777, created_filetime=888),
            dict(pid=4321, created_filetime=123456)])
        self.assertEqual((result, state['status']), (0, 'max_seconds_reached'))
        self.assertEqual(state['binding']['pid'], 4321)
        self.assertEqual(state['requested_target'], self.config['target_identity'])
        self.assertEqual((backend.pins, len(jobs)), (1, 2))

    def test_explicit_identity_never_falls_back_to_the_other_window(self):
        self.config['target_identity'] = dict(pid=4321, created_filetime=123456)
        result, state, jobs, _, backend = self.run_owned(clients=lambda now: [
            dict(pid=777, created_filetime=888)])
        self.assertEqual((result, state['status'], jobs, backend.pins),
                         (0, 'wait_timeout', [], 0))

    def test_explicit_reused_pid_is_rejected_before_child_or_pin(self):
        self.config['target_identity'] = dict(pid=4321, created_filetime=123456)
        result, state, jobs, _, backend = self.run_owned(clients=lambda now: [
            dict(pid=4321, created_filetime=999), dict(pid=777, created_filetime=888)])
        self.assertEqual((result, state['status'], jobs, backend.pins),
                         (2, 'rejected', [], 0))
        self.assertIn('creation identity differs', state['detail'])

    def test_extra_window_during_explicit_capture_does_not_interrupt(self):
        self.config['target_identity'] = dict(pid=4321, created_filetime=123456)
        result, state, jobs, _, backend = self.run_owned(clients=lambda now:
            [dict(pid=4321, created_filetime=123456)] +
            ([dict(pid=777, created_filetime=888)] if now >= 5 else []))
        self.assertEqual((result, state['status']), (0, 'max_seconds_reached'))
        self.assertEqual((backend.pins, len(jobs)), (1, 2))

    def test_identity_configuration_requires_both_positive_bounded_integers(self):
        file = self.root / 'config.json'
        data = {key: str(value) if isinstance(value, Path) else value for key, value in self.config.items()}
        for target in ({'pid': 4321}, {'created_filetime': 123456},
                       {'pid': True, 'created_filetime': 123456},
                       {'pid': 1 << 32, 'created_filetime': 123456},
                       {'pid': 4321, 'created_filetime': 0},
                       {'pid': 4321, 'created_filetime': 1 << 64}):
            data['target_identity'] = target
            file.write_text(json.dumps(data), encoding='utf-8')
            with self.subTest(target=target), self.assertRaises(ValueError):
                w.configuration(file)
        data['target_identity'] = dict(pid=4321, created_filetime=123456)
        file.write_text(json.dumps(data), encoding='utf-8')
        self.assertEqual(w.configuration(file)['target_identity'], data['target_identity'])

    def test_integrity_failure_is_terminal_without_retry(self):
        result, state, jobs, _, _ = self.run_owned(bad_end=True)
        self.assertEqual((result, state['status']), (2, 'rejected'))
        self.assertIn('validation rejected', state['detail'])
        self.assertEqual(len(jobs), 2)

    def test_missing_progress_times_out_instead_of_claiming_capture(self):
        self.config['max_seconds'] = 55
        result, state, _, _, _ = self.run_owned(progress=False)
        self.assertEqual((result, state['status']), (2, 'rejected'))
        self.assertIn('verified data', state['detail'])

    def test_byte_budget_is_reserved_before_launch(self):
        result, state, jobs, _, _ = self.run_owned(quota=65536)
        self.assertEqual((result, state['status'], jobs), (0, 'byte_budget_reached', []))
        self.assertLessEqual(w.disk_bytes(self.config['output_root']), 65536)

    def test_pid_reuse_during_discovery_is_rejected_before_any_child(self):
        backend = Backend(Clock())
        backend.pin = lambda pid, path: dict(PIN, created_filetime=999)
        with patch.object(w, 'check_inputs'):
            self.assertEqual(w.Watcher(self.config, backend).run(), 2)
        state = json.loads((self.config['output_root']/'status.json').read_text('utf-8'))
        self.assertEqual(state['status'], 'rejected')
        self.assertIn('creation identity changed', state['detail'])
        self.assertEqual(state['segments'], dict(scene=0, npc=0))
        self.assertEqual(backend.closed, [99])

    def test_unsupported_module_is_recorded_in_status_not_retried(self):
        self.config['sha256'] = '0'*64
        self.assertEqual(w.Watcher(self.config, Backend(Clock())).run(), 2)
        state = json.loads((self.config['output_root']/'status.json').read_text('utf-8'))
        self.assertEqual(state['status'], 'rejected')
        self.assertIn('unsupported_module', state['detail'])

    def test_atomic_replace_only_retries_permission_errors_with_a_bound(self):
        source, target = self.root/'temp.json', self.root/'status.json'
        source.write_text('current')
        actual, count = w.os.replace, []
        def transient(a, b):
            count.append(1)
            if len(count) < 3: raise PermissionError('reader sharing')
            return actual(a, b)
        with patch.object(w.os, 'replace', transient), patch.object(w.time, 'sleep'):
            w.atomic_replace(source, target)
        self.assertEqual(target.read_text(), 'current')
        with patch.object(w.os, 'replace', side_effect=PermissionError('still locked')) as action, patch.object(w.time, 'sleep'):
            with self.assertRaises(PermissionError): w.atomic_replace(source, target)
            self.assertEqual(action.call_count, 4)

    def test_cleanup_continues_after_a_child_wait_error(self):
        watcher = w.Watcher(self.config, Backend(Clock()))
        self.config['output_root'].mkdir(parents=True)
        calls = []
        class Process:
            def __init__(self, broken): self.broken = broken
            def wait(self, timeout):
                calls.append(self.broken)
                if self.broken: raise OSError('owned wait denied')
        for name, broken in [('scene', True), ('npc', False)]:
            watcher.children[name] = type('Job', (), dict(kind=name, process=Process(broken),
                thread=type('Thread', (), {'join': lambda _, **kw: None})()))()
        errors = watcher.stop_children()
        self.assertEqual(calls, [True, False])
        self.assertEqual(len(errors), 1)
        self.assertIn('scene', errors[0])

    def test_old_stop_is_retired_after_mutex_and_restart_can_wait(self):
        root = self.config['output_root']
        w.request_stop(root)
        started = w.time.time_ns() + 1000000
        w.retire_previous_stop(root, started)
        self.assertFalse((root/'STOP').exists())
        result, state, jobs, _, _ = self.run_owned()
        self.assertEqual(result, 0)
        self.assertEqual(len(jobs), 2)

    def test_recent_stop_survives_startup(self):
        started = w.time.time_ns() - 1000000
        root = self.config['output_root']
        w.request_stop(root)
        w.retire_previous_stop(root, started)
        self.assertTrue((root/'STOP').exists())

    def test_new_stop_after_old_claim_is_never_unlinked(self):
        root = self.config['output_root']
        w.request_stop(root)
        started = w.time.time_ns() + 1000000
        original = w.os.replace
        def replace(source, target):
            original(source, target)
            if Path(source).name == 'STOP':
                w.request_stop(root)  # new atomic request after old file was claimed
        with patch.object(w.os, 'replace', replace):
            w.retire_previous_stop(root, started)
        self.assertTrue((root/'STOP').exists())

    def test_duplicate_start_neither_runs_nor_clears_stop(self):
        root = self.config['output_root']
        w.request_stop(root)
        fake = Backend(Clock())
        fake.mutex = lambda root: None
        with patch.object(w, 'configuration', return_value=self.config), patch.object(w, 'Windows', return_value=fake), \
                patch.object(w.Watcher, 'run', side_effect=AssertionError('duplicate ran')), \
                patch.object(sys, 'argv', ['watcher', '--config', str(root/'STOP')]):
            self.assertEqual(w.main(), 0)
        self.assertTrue((root/'STOP').exists())

    def test_stop_command_does_not_even_construct_windows(self):
        file = self.output('config.json', [])
        with patch.object(w, 'configuration', return_value=self.config), \
                patch.object(w, 'Windows', side_effect=AssertionError('stop queried processes')), \
                patch.object(sys, 'argv', ['watcher', '--config', str(file), '--stop']):
            self.assertEqual(w.main(), 0)
        self.assertTrue((self.config['output_root']/'STOP').exists())

    def test_output_escape_and_nonfinite_duration_are_rejected(self):
        encoded = {k: str(v) if isinstance(v, Path) else v for k,v in self.config.items() if k != 'client_root'}
        encoded['output_root'] = str(self.root.parent/'escaped')
        file = self.output('config.json', [encoded])
        with self.assertRaises(ValueError): w.configuration(file)
        encoded['output_root'] = str(self.config['output_root'])
        encoded['wait_seconds'] = float('nan')
        file = self.output('config.json', [encoded])
        with self.assertRaises(ValueError): w.configuration(file)

    @unittest.skipUnless(os.name == 'nt', 'ordinary Windows query-only integration')
    def test_real_mutex_and_own_python_creation_time_query_only(self):
        native = w.Windows()
        mutex = native.mutex(self.root)
        self.assertIsNotNone(mutex)
        try:
            self.assertIsNone(native.mutex(self.root))
            # A venv's redirector path can differ from the actual host image.
            # Query our own process image first; do not weaken exact matching.
            path, size = ctypes.create_unicode_buffer(32768), w.W.DWORD(32768)
            self.assertTrue(native.k.QueryFullProcessImageNameW(w.W.HANDLE(-1), 0, path, ctypes.byref(size)))
            pin = native.pin(os.getpid(), Path(path.value))
            self.assertEqual(pin['pid'], os.getpid())
            self.assertGreater(pin['created_filetime'], 0)
            self.assertTrue(native.alive(pin))
            native.k.CloseHandle(pin['handle'])
        finally:
            native.k.CloseHandle(mutex)


if __name__ == '__main__':
    unittest.main(verbosity=2)
