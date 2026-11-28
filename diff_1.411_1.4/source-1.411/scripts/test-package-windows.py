"""Offline tests for the permanent Windows packaging entry point."""
import importlib.util
import hashlib
import json
from pathlib import Path
import subprocess
import shutil
import stat
import uuid
import unittest

spec = importlib.util.spec_from_file_location('package_windows', Path(__file__).with_name('package-windows.py'))
entry = importlib.util.module_from_spec(spec)
spec.loader.exec_module(entry)


class Backend:
    checked_activity_content_url = staticmethod(entry.load_backend(entry.ROOT).checked_activity_content_url)
    def __init__(self, source):
        self.source = source
        self.calls = []
        self.fail = False
        self.validation_runs = 0

    def assert_remote(self, repo, source, config):
        entry.require(source == self.source, 'Pinned source is not current team branch')

    def assert_source(self, repo, source):
        entry.require(entry.git(repo, 'rev-parse', 'HEAD') == source, 'Wrong source')
        entry.require(not entry.git(repo, 'status', '--porcelain'), 'Dirty source')

    def checked_purple_exclusions(self, config):
        return None

    def no_reparse(self, path):
        entry.require(not path.is_symlink(), 'Reparse source rejected')

    @staticmethod
    def read(path):
        return json.loads(path.read_text('utf-8'))

    @staticmethod
    def write(path, value):
        path.write_text(json.dumps(value), encoding='utf-8')

    def run(self, argv, cwd, log, env=None):
        self.validation_runs += 1
        log.write_text("existing validation executed", encoding="utf-8")

    def pack(self, config, source, publish):
        self.calls.append((config, source, publish))
        self.assert_source(Path(config['source_path']), source)
        self.run(['fixture-validator'], cwd=Path(config['source_path']), log=Path(config['latest']) / 'fixture-phase.log', env={})
        if self.fail:
            raise RuntimeError('fixture build failure')
        return {'status': 'fixture_pack_verified', 'source': source, 'installed': False, 'deployed': False}


class PackagingEntryTests(unittest.TestCase):
    def setUp(self):
        scratch = Path.cwd() / '.cache/qqt-packaging-entry-tests'
        scratch.mkdir(parents=True, exist_ok=True)
        self.root = scratch / ('fixture-' + uuid.uuid4().hex)
        self.root.mkdir()
        self.repo = self.root / 'repo with spaces'
        self.repo.mkdir()
        entry.git(self.repo, 'init')
        entry.git(self.repo, 'config', 'user.name', 'Packaging Fixture')
        entry.git(self.repo, 'config', 'user.email', 'fixture@example.invalid')
        files = {'VERSION': '1.3.0.0\n', 'CLIENT_BUILD': '2\n',
                 'internal/launchercompat/version.go': 'package launchercompat\nconst CurrentVersion uint32 = 8\n',
                 'build-assets/hd-inputs/res/qqt-hd/index.bin': 'approved hd fixture',
                 entry.BACKEND.as_posix(): '# fixture backend source\n'}
        for name in ('server-directory-local-ui', 'server-directory-local-ui-linux-amd64', 'server-directory-local-ui-linux-arm64'):
            files['configs/' + name + '.json'] = json.dumps({'client_compatibility': {'minimum_launcher_version': 8}})
        for name, text in files.items():
            path = self.repo / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text, encoding='utf-8')
        entry.git(self.repo, 'add', '.')
        entry.git(self.repo, 'commit', '-m', 'fixture')
        self.source = entry.git(self.repo, 'rev-parse', 'HEAD')
        self.backend = Backend(self.source)
        self.config = {'source_path': str(self.repo), 'source_branch': 'dev/dev_1.3',
                       'latest': str(self.root / 'delivery'), 'source_cache': str(self.root / 'sources'),
                       'server_ip': '152.136.174.65', 'release_channel': 'test',
                       'powershell': entry.sys.executable, 'hd_root': str(self.repo / 'build-assets/hd-inputs'),
                       'hd_index_sha256': hashlib.sha256(b'approved hd fixture').hexdigest(), 'expected_version': '1.3.0.0',
                       'expected_compatibility': 8, 'expected_client_build': 2}
        for name in entry.TOOLS:
            self.config[name] = entry.sys.executable

    def tearDown(self):
        # Remove only worktrees registered in this throwaway fixture repository.
        cache = self.root / 'sources'
        if cache.exists():
            for path in cache.iterdir():
                if path.is_dir() and (path / '.git').is_file():
                    entry.git(self.repo, 'worktree', 'remove', '--force', str(path))
        def retry(function, path, error):
            Path(path).chmod(stat.S_IWRITE)
            function(path)
        assert self.root.resolve().is_relative_to((Path.cwd() / '.cache/qqt-packaging-entry-tests').resolve())
        shutil.rmtree(self.root, onerror=retry)

    def dirty(self):
        (self.repo / 'VERSION').write_text('uncommitted change\n', encoding='utf-8')

    def test_read_only_plan_reads_committed_versions_and_creates_nothing(self):
        self.dirty()
        plan = entry.execute(self.config, check_only=True, backend=self.backend)
        self.assertTrue(plan['isolated_source_needed'])
        self.assertEqual(plan['version'], '1.3.0.0')
        self.assertEqual(plan['compatibility'], 8)
        self.assertFalse(Path(self.config['latest']).exists())
        self.assertFalse(Path(self.config['source_cache']).exists())
        self.assertEqual(self.backend.calls, [])

    def test_isolated_build_preserves_dirty_working_tree_and_reuses_owned_source(self):
        self.dirty()
        result = entry.execute(self.config, backend=self.backend)
        frozen, source, publish = self.backend.calls[0]
        self.assertEqual((self.repo / 'VERSION').read_text('utf-8'), 'uncommitted change\n')
        self.assertEqual((Path(frozen['source_path']) / 'VERSION').read_text('utf-8'), '1.3.0.0\n')
        self.assertFalse(publish)
        self.assertEqual(source, self.source)
        self.assertFalse(result['deployed'])
        self.assertEqual(frozen['hd_index_sha256'], self.config['hd_index_sha256'])
        entry.execute(self.config, backend=self.backend)
        self.assertEqual(len(self.backend.calls), 2)
        self.assertEqual(self.backend.validation_runs, 2)

    def test_refuses_unowned_or_dirty_cached_source(self):
        self.dirty()
        target = Path(self.config['source_cache']) / self.source[:12]
        target.mkdir(parents=True)
        with self.assertRaisesRegex(ValueError, 'not owned'):
            entry.execute(self.config, backend=self.backend)
        target.rmdir()
        entry.execute(self.config, backend=self.backend)
        (target / 'CLIENT_BUILD').write_text('99\n', encoding='utf-8')
        with self.assertRaisesRegex(ValueError, 'Dirty source'):
            entry.execute(self.config, backend=self.backend)

    def test_version_expectation_and_remote_pin_stop_before_build(self):
        self.config['expected_compatibility'] = 7
        with self.assertRaisesRegex(ValueError, 'compatibility'):
            entry.plan(self.config, backend=self.backend)
        self.config['expected_compatibility'] = 8
        self.backend.source = 'f' * 40
        with self.assertRaisesRegex(ValueError, 'Pinned source'):
            entry.plan(self.config, backend=self.backend)
        self.assertEqual(self.backend.calls, [])

    def test_resource_pin_and_backend_edits_cannot_be_approved_implicitly(self):
        self.config['hd_index_sha256'] = '0' * 64
        with self.assertRaisesRegex(ValueError, 'HD index'):
            entry.plan(self.config, backend=self.backend)
        (self.repo / entry.BACKEND).write_text('# unreviewed backend change', encoding='utf-8')
        with self.assertRaisesRegex(ValueError, 'Release backend differs'):
            entry.plan(self.config, backend=self.backend)

    def test_client_server_version_mismatch_is_rejected(self):
        p = self.repo / 'configs/server-directory-local-ui.json'
        p.write_text(json.dumps({'client_compatibility': {'minimum_launcher_version': 7}}), encoding='utf-8')
        entry.git(self.repo, 'add', '.')
        entry.git(self.repo, 'commit', '-m', 'mismatch fixture')
        source = entry.git(self.repo, 'rev-parse', 'HEAD')
        with self.assertRaisesRegex(ValueError, 'compatibility mismatch'):
            entry.inspect_versions(self.repo, source, self.config)

    def test_failure_retains_logs_and_source_but_releases_its_lock(self):
        self.dirty()
        self.backend.fail = True
        with self.assertRaisesRegex(ValueError, 'retained source'):
            entry.execute(self.config, backend=self.backend)
        self.assertTrue((Path(self.config['source_cache']) / self.source[:12] / '.git').is_file())
        self.assertFalse((Path(self.config['source_cache']) / (self.source + '.lock')).exists())
        results = list(Path(self.config['latest']).glob('packaging-runs/*/result.json'))
        self.assertEqual(len(results), 1)
        self.assertEqual(json.loads(results[0].read_text('utf-8'))['status'], 'failed')

    def test_configuration_rebases_only_public_source_inputs(self):
        snapshot = self.root / 'frozen'
        self.config['iscc'] = str(self.repo / 'build-assets/inno/ISCC.exe')
        self.config['reviewed_purple_exclusions'] = str(self.root / 'review.json')
        value = entry.frozen_config(self.config, self.repo, snapshot)
        self.assertEqual(Path(value['hd_root']), snapshot / 'build-assets/hd-inputs')
        self.assertEqual(Path(value['iscc']), snapshot / 'build-assets/inno/ISCC.exe')
        self.assertEqual(value['reviewed_purple_exclusions'], self.config['reviewed_purple_exclusions'])
        self.assertEqual(value['hd_index_sha256'], self.config['hd_index_sha256'])


if __name__ == '__main__':
    unittest.main()
