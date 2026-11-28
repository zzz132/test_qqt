"""Exercise exact Python 2.3 suffix verification with pinned appended fragments."""
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'build-assets/pytools'))


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


verifier = load('composition_release_verifier', ROOT / 'scripts/verify-player-client.py')


class CompositionTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.scripts = self.root / 'inputs'
        (self.scripts / 'feature-ui').mkdir(parents=True)
        self.source = self.scripts / 'feature-ui/uiLogo.py'
        self.source.write_text("marker = 'QQT_FEATURE_UI_V1'\n", encoding='utf-8')
        (self.scripts / 'feature-ui/feature_commands_fragment.py').write_text('# commands\n', encoding='utf-8')
        shutil.copyfile(ROOT / 'scripts/patch-python23-feature-ui.py', self.scripts / 'patch-python23-feature-ui.py')
        shutil.copyfile(ROOT / 'scripts/patch-python23-item-registry.py', self.scripts / 'patch-python23-item-registry.py')
        self.patcher = load('composition_fixture', self.scripts / 'patch-python23-feature-ui.py')
        self.client = self.root / 'client'
        self.pyc = self.client / 'res/uiRes/uiLogo.pyc'
        self.pyc.parent.mkdir(parents=True)
        # Valid Python 2.3 magic; patch(uiLogo) builds a standalone execution suffix.
        self.pyc.write_bytes(bytes.fromhex('3bf20d0a00000000'))
        self.patcher.patch(self.pyc, self.source)
        self.base = self.pyc.read_bytes()
        self.fragment = self.scripts / 'feature-ui-appends/uiLogo/selected_fragment.py'
        self.fragment.parent.mkdir(parents=True)
        self.fragment.write_bytes(b'# coding: utf-8\r\nselected = 1\r\n')
        self.entry = {'input_path': self.fragment.relative_to(self.scripts).as_posix(),
                      'sha256': hashlib.sha256(self.fragment.read_bytes()).hexdigest()}
        self.manifest = self.scripts / 'feature-ui-appends.json'
        self.write_manifest({'uiLogo': [self.entry]})
        self.modules = patch.object(verifier, 'FEATURE_UI_MODULES', ('uiLogo',))
        self.modules.start()
        self.addCleanup(self.modules.stop)

    def write_manifest(self, value):
        self.manifest.write_text(json.dumps(value), encoding='utf-8')

    def write_appended_pyc(self):
        self.patcher.payload_for = verifier.composed_feature_payload(self.patcher, self.scripts)
        self.patcher.patch(self.pyc, self.source)

    def verify(self):
        return verifier.verify_feature_ui(self.client, self.scripts)

    def test_exact_appended_payload_passes_and_is_read_only(self):
        self.write_appended_pyc()
        before = self.pyc.read_bytes()
        self.assertEqual(self.verify()['modules'], ['uiLogo'])
        self.assertEqual(before, self.pyc.read_bytes())

    def test_old_payload_rejected_when_addition_is_required(self):
        with self.assertRaisesRegex(RuntimeError, 'does not match'):
            self.verify()

    def test_unreviewed_payload_byte_rejected(self):
        self.write_appended_pyc()
        self.pyc.write_bytes(self.pyc.read_bytes().replace(b'selected = 1', b'deferred = 1'))
        with self.assertRaisesRegex(RuntimeError, 'does not match'):
            self.verify()

    def test_unchanged_baseline_still_verified(self):
        self.manifest.unlink()
        self.verify()
        self.source.write_text("marker = 'QQT_FEATURE_UI_V1'; changed = 1\n", encoding='utf-8')
        with self.assertRaisesRegex(RuntimeError, 'does not match'):
            self.verify()

    def test_changed_fragment_hash_rejected(self):
        self.fragment.write_bytes(b'changed = 1\n')
        with self.assertRaisesRegex(ValueError, 'hash mismatch'):
            self.verify()

    def test_fragment_order_is_part_of_exact_payload(self):
        second = self.fragment.with_name('second_fragment.py')
        second.write_bytes(b'second = 2\n')
        entry = {'input_path': second.relative_to(self.scripts).as_posix(),
                 'sha256': hashlib.sha256(second.read_bytes()).hexdigest()}
        self.write_manifest({'uiLogo': [self.entry, entry]})
        self.write_appended_pyc()
        self.verify()
        self.write_manifest({'uiLogo': [entry, self.entry]})
        with self.assertRaisesRegex(RuntimeError, 'does not match'):
            self.verify()

    def test_unknown_module_duplicate_and_escaping_input_rejected(self):
        for manifest in ({'unknown': [self.entry]}, {'uiLogo': [self.entry, self.entry]},
                         {'uiLogo': [{**self.entry, 'input_path': '../outside.py'}]}, {'uiLogo': []}):
            with self.subTest(manifest=manifest), self.assertRaises(ValueError):
                self.write_manifest(manifest)
                self.verify()


if __name__ == '__main__':
    unittest.main()
