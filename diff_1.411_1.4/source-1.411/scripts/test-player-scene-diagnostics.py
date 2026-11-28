"""Portable entry fixtures; never open or launch a game process."""
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import types
import unittest
from unittest.mock import patch

ENTRY = Path(__file__).with_name('player-scene-diagnostics.py')
spec = importlib.util.spec_from_file_location('player_entry', ENTRY)
p = importlib.util.module_from_spec(spec)
spec.loader.exec_module(p)


class Fixture(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='qqt-player-')
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name) / '中文 安装目录'
        self.install = self.root / 'support' / 'scene-diagnostics'
        self.bundle = self.install / '_internal'
        self.readers = self.bundle / 'readers'
        self.readers.mkdir(parents=True)
        self.executable = self.install / '玩家诊断.exe'
        self.executable.touch()
        for name in p.COMPANIONS:
            (self.readers / name).write_text('def main():\n    return 0\n', encoding='utf-8')
        self.nm = self.bundle / 'tools' / 'llvm-nm.exe'
        self.nm.parent.mkdir()
        self.nm.touch()
        self.client = self.root / 'runtime' / 'client-patched'
        self.client.mkdir(parents=True)
        (self.client / 'Client.exe').write_bytes(b'owned Client fixture')
        (self.client / 'qqtfeatures.pyd').write_bytes(b'owned module fixture')
        self.paths = dict(frozen=True, executable=self.executable, bundle=self.bundle,
                          readers=self.readers, game_root=self.root,
                          captures=self.install / 'captures', nm=self.nm, deps=self.bundle)
        self.config = dict(sha256=next(iter(p.SUPPORTED)))

    @contextlib.contextmanager
    def frozen(self):
        with patch.object(p.sys, 'frozen', True, create=True), \
             patch.object(p.sys, '_MEIPASS', str(self.bundle), create=True), \
             patch.object(p.sys, 'executable', str(self.executable)):
            yield

    def config_for(self, sha=None, client_sha=None):
        def digest(path):
            return (client_sha or p.CLIENT_SHA) if path.name == 'Client.exe' else (sha or self.config['sha256'])
        with patch.object(p, 'file_sha', side_effect=digest), \
             patch.object(p.importlib, 'import_module', return_value=object()), \
             patch.object(p.sys, 'path', list(p.sys.path)):
            return p.make_config(self.paths)

    def test_frozen_paths_are_relative_to_executable_and_bundle(self):
        with self.frozen():
            paths = p.runtime_paths()
        self.assertEqual(paths, self.paths)
        self.assertIn('中文 安装目录', str(paths['captures']))
        self.assertEqual(paths['deps'], self.bundle)

    def test_frozen_cannot_override_tools_or_dependencies(self):
        with self.frozen():
            for key in ('nm', 'deps'):
                with self.subTest(key=key), self.assertRaises(ValueError):
                    p.runtime_paths(**{key: self.root})

    def test_source_mode_explicit_paths(self):
        with patch.object(p.sys, 'frozen', False, create=True):
            paths = p.runtime_paths(self.root, self.nm, self.bundle)
        self.assertEqual(paths['readers'], ENTRY.parent.resolve())
        self.assertEqual(paths['executable'], Path(sys.executable).resolve())
        self.assertFalse(paths['frozen'])
        self.assertEqual(paths['game_root'], self.root)

    def test_source_routing_does_not_require_pefile(self):
        with patch.object(p.sys, 'frozen', False, create=True), \
             patch.object(p.importlib.util, 'find_spec', return_value=None):
            paths = p.runtime_paths()
        self.assertEqual(paths['deps'], ENTRY.parent.resolve())

    def test_only_two_exact_reader_routes(self):
        for name in p.READERS:
            self.assertEqual(p.route_target(self.readers / name, self.paths), self.readers / name)
        for name in ('watch-client-scene-diagnostics.py', 'diagnose-client-sync.py', 'arbitrary.py'):
            target = self.readers / name
            target.touch(exist_ok=True)
            with self.subTest(name=name), self.assertRaises(ValueError):
                p.route_target(target, self.paths)
        same_name = self.root / p.READERS[0]
        same_name.touch()
        with self.assertRaises(ValueError):
            p.route_target(same_name, self.paths)

    def test_companion_symlink_escape_rejected(self):
        external = self.root / 'external.py'
        external.write_text('raise AssertionError("must not execute")', encoding='utf-8')
        target = self.readers / p.READERS[0]
        target.unlink()
        try:
            target.symlink_to(external)
        except OSError as error:
            self.skipTest('symlink unavailable: ' + str(error))
        with self.assertRaises(ValueError):
            p.route_target(target, self.paths)

    def test_route_rejection_never_loads_arbitrary_source(self):
        target = self.root / 'unreviewed.py'
        target.write_text('raise AssertionError("must not execute")', encoding='utf-8')
        with patch.object(p, 'runtime_paths', return_value=self.paths), \
             patch.object(p, 'load_script') as load, contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(p.main([str(target)]), 2)
        load.assert_not_called()

    def test_reader_route_uses_remaining_arguments_only(self):
        target = self.readers / p.READERS[1]
        with patch.object(p, 'runtime_paths', return_value=self.paths), \
             patch.object(p, 'invoke', return_value=7) as invoke:
            self.assertEqual(p.main([str(target), '--pid', '777']), 7)
        invoke.assert_called_once_with(target, ['--pid', '777'])

    def test_invoke_restores_sys_argv_on_success_and_failure(self):
        original = sys.argv
        values = []
        def run():
            values.append(sys.argv[:])
            return 6
        with patch.object(p, 'load_script', return_value=types.SimpleNamespace(main=run)):
            self.assertEqual(p.invoke(self.readers / p.READERS[0], ['--inspect']), 6)
        self.assertIs(sys.argv, original)
        self.assertEqual(values, [[str(self.readers / p.READERS[0]), '--inspect']])
        with patch.object(p, 'load_script', return_value=types.SimpleNamespace(main=lambda: 1/0)):
            with self.assertRaises(ZeroDivisionError):
                p.invoke(self.readers / p.READERS[0], [])
        self.assertIs(sys.argv, original)

    def test_config_keeps_only_reviewed_module_hashes(self):
        self.assertEqual(len(p.SUPPORTED), 2)
        for sha, policy in p.SUPPORTED.items():
            with self.subTest(policy=policy):
                config = self.config_for(sha=sha)
                self.assertEqual(config['sha256'], sha)
                self.assertEqual(config['python'], str(self.executable))
                self.assertEqual(config['nm'], str(self.nm))
                self.assertEqual(config['scripts_dir'], str(self.readers))
                self.assertEqual(config['deps'], str(self.bundle))
                self.assertEqual(config['output_root'], str(self.install / 'captures'))
                self.assertEqual(config['wait_seconds'], 1800)
                self.assertEqual(config['max_seconds'], 1800)
                self.assertEqual(config['max_total_bytes'], 256 * 1024 * 1024)

    def test_unsupported_module_and_modified_client_fail_closed(self):
        with self.assertRaisesRegex(ValueError, 'unsupported_module'):
            self.config_for(sha='0' * 64)
        with self.assertRaisesRegex(ValueError, 'integrity_rejected'):
            self.config_for(client_sha='0' * 64)

    def test_external_nm_is_rejected_in_frozen_mode(self):
        paths = dict(self.paths, nm=Path(sys.executable).resolve())
        with self.assertRaisesRegex(ValueError, 'escapes'):
            p.make_config(paths)

    def test_missing_reader_is_rejected_before_config(self):
        (self.readers / p.READERS[0]).unlink()
        with self.assertRaises(FileNotFoundError):
            self.config_for()

    def test_stop_only_signals_watcher(self):
        calls = []
        watcher = types.SimpleNamespace(request_stop=lambda root: calls.append(root))
        with patch.object(p, 'runtime_paths', return_value=self.paths), \
             patch.object(p, 'make_config') as config, \
             patch.object(p, 'load_script', return_value=watcher) as load, \
             patch.object(p, 'invoke') as invoke:
            self.assertEqual(p.main(['--stop']), 0)
        config.assert_not_called()
        invoke.assert_not_called()
        load.assert_called_once_with(self.readers / 'watch-client-scene-diagnostics.py')
        self.assertEqual(calls, [self.paths['captures']])

    def test_probe_writes_local_config_and_calls_reviewed_watcher(self):
        config = self.config_for()
        with patch.object(p, 'runtime_paths', return_value=self.paths), \
             patch.object(p, 'make_config', return_value=config), \
             patch.object(p, 'invoke', return_value=0) as invoke:
            self.assertEqual(p.main(['--probe']), 0)
        file = self.paths['captures'] / 'player-config.json'
        self.assertEqual(json.loads(file.read_text(encoding='utf-8')), config)
        invoke.assert_called_once_with(self.readers / 'watch-client-scene-diagnostics.py',
                                      ['--config', str(file), '--probe'])

    def test_default_starts_only_reviewed_watcher(self):
        with patch.object(p, 'runtime_paths', return_value=self.paths), \
             patch.object(p, 'make_config', return_value=self.config_for()), \
             patch.object(p, 'invoke', return_value=0) as invoke:
            self.assertEqual(p.main([]), 0)
        self.assertNotIn('--probe', invoke.call_args.args[1])

    def test_self_test_commands_have_no_process_request(self):
        for name in p.READERS:
            command = p.child_inspect(self.paths, self.config, name)
            self.assertEqual(command[:2], [str(self.executable), str(self.readers / name)])
            self.assertIn('--inspect', command)
            self.assertNotIn('--pid', command)
            self.assertNotIn('--output', command)
            self.assertEqual('--deps' in command, name == p.READERS[0])

    def test_self_test_requires_both_real_reader_layout_proofs(self):
        good = subprocess.CompletedProcess([], 0, json.dumps(self.config).encode(), b'')
        with patch.object(p.subprocess, 'run', return_value=good) as run:
            result = p.self_test(self.paths, self.config)
        self.assertEqual(run.call_count, 2)
        self.assertEqual(result['status'], 'self_test_pass')
        self.assertTrue(result['no_game_process_opened'])
        self.assertEqual(len(result['checks']), 2)
        for call in run.call_args_list:
            self.assertEqual(call.kwargs['timeout'], 45)
            self.assertTrue(call.kwargs['capture_output'])
            self.assertEqual(call.kwargs['env']['PYTHONPATH'], str(self.bundle))

    def test_self_test_failure_and_wrong_hash_do_not_pass(self):
        for completed in (subprocess.CompletedProcess([], 2, b'', b'validation rejected'),
                          subprocess.CompletedProcess([], 0, b'{}', b''),
                          subprocess.CompletedProcess([], 0, b'not JSON', b''),
                          subprocess.CompletedProcess([], 0, b' ' * (256*1024+1), b'')):
            with self.subTest(returncode=completed.returncode), \
                 patch.object(p.subprocess, 'run', return_value=completed), self.assertRaises(Exception):
                p.self_test(self.paths, self.config)

    def test_failure_is_reported_without_starting_watcher(self):
        with patch.object(p, 'runtime_paths', return_value=self.paths), \
             patch.object(p, 'make_config', side_effect=ValueError('unsupported_module')), \
             patch.object(p, 'invoke') as invoke, contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(p.main([]), 2)
        invoke.assert_not_called()
        result = json.loads((self.paths['captures'] / 'player-entry-error.json').read_text(encoding='utf-8'))
        self.assertEqual(result['status'], 'entry_rejected')
        self.assertIn('unsupported_module', result['detail'])

    def test_no_developer_drive_constants(self):
        source = ENTRY.read_text(encoding='utf-8')
        self.assertNotIn('E:\\', source)
        self.assertNotIn('python-deps', source)

    @unittest.skipUnless(os.name == 'nt', 'Windows existing pipe encoding fixture')
    def test_existing_cp936_standard_pipes_are_changed_to_utf8(self):
        helper = self.root / 'existing_cp936_pipe.py'
        helper.write_text('import importlib.util,json,sys\n'
                          f'spec=importlib.util.spec_from_file_location("entry",{str(ENTRY)!r})\n'
                          'entry=importlib.util.module_from_spec(spec);spec.loader.exec_module(entry)\n'
                          'sys.stdout.reconfigure(encoding="cp936")\n'
                          'sys.stderr.reconfigure(encoding="cp936")\n'
                          'assert sys.stdout.encoding=="cp936" and sys.stderr.encoding=="cp936"\n'
                          'entry.inherited_output()\n'
                          'print(json.dumps({"name":"QQ堂 中文管道"},ensure_ascii=False),flush=True)\n'
                          'print("错误管道",file=sys.stderr,flush=True)\n'
                          'assert sys.stdout.errors=="backslashreplace" and sys.stderr.errors=="backslashreplace"\n'
                          'assert sys.stdout.line_buffering and sys.stderr.line_buffering\n', encoding='utf-8')
        child = subprocess.run([sys.executable, '-I', '-B', str(helper)], capture_output=True,
                               stdin=subprocess.DEVNULL, creationflags=subprocess.CREATE_NO_WINDOW, timeout=10)
        self.assertEqual(json.loads(child.stdout.decode('utf-8')), {'name': 'QQ堂 中文管道'})
        self.assertEqual(child.stderr.decode('utf-8').strip(), '错误管道')
        self.assertEqual(child.returncode, 0, child.stderr)

    def test_external_stream_without_reconfigure_is_unchanged(self):
        output, error = io.StringIO(), io.StringIO()
        with patch.object(p.sys, 'stdout', output), patch.object(p.sys, 'stderr', error):
            p.inherited_output()
            self.assertIs(p.sys.stdout, output)
            self.assertIs(p.sys.stderr, error)

    @unittest.skipUnless(os.name == 'nt', 'Windows inherited pipe fixture')
    def test_windowed_stream_repair_uses_only_owned_inherited_pipes(self):
        helper = self.root / 'owned_pipe_fixture.py'
        helper.write_text('import importlib.util,sys\n'
                          f'spec=importlib.util.spec_from_file_location("entry",{str(ENTRY)!r})\n'
                          'entry=importlib.util.module_from_spec(spec);spec.loader.exec_module(entry)\n'
                          'sys.stdout=None;sys.stderr=None\n'
                          'entry.inherited_output()\n'
                          'print("OWNED_PIPE_OK",flush=True)\n'
                          'print("OWNED_ERROR_OK",file=sys.stderr,flush=True)\n', encoding='utf-8')
        child = subprocess.run([sys.executable, '-I', '-B', str(helper)], capture_output=True,
                               stdin=subprocess.DEVNULL, creationflags=subprocess.CREATE_NO_WINDOW, timeout=10)
        self.assertEqual(child.returncode, 0, child.stderr)
        self.assertEqual(child.stdout.strip(), b'OWNED_PIPE_OK')
        self.assertEqual(child.stderr.strip(), b'OWNED_ERROR_OK')


if __name__ == '__main__':
    unittest.main()
