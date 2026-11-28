"""Guard the opt-in selected-payload updater without game/native execution."""
import copy
import importlib.util
import json
from pathlib import Path
import struct
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'build-assets/pytools'))


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


update = load('formal12_ui_update_test', ROOT / 'scripts/patch-python23-formal12-ui.py')
patcher = load('formal12_ui_fixture_builder', ROOT / 'scripts/patch-python23-feature-ui.py')


class SelectedUIUpdate(unittest.TestCase):
    def setUp(self):
        own = tempfile.TemporaryDirectory(prefix='qqt-formal12-ui-test-')
        self.addCleanup(own.cleanup)
        self.root = Path(own.name)
        source = self.root / 'feature-ui/uiLogo.py'
        source.parent.mkdir()
        source.write_text("marker = 'QQT_FEATURE_UI_V1'\nselected = 1\n", encoding='utf-8')
        source.with_name('feature_commands_fragment.py').write_text('# own fixture\n', encoding='utf-8')
        pyc = self.root / 'uiLogo.pyc'
        pyc.write_bytes(bytes.fromhex('3bf20d0a00000000'))
        patcher.patch(pyc, source)
        self.before = pyc.read_bytes()
        old, serialized = update.source_payload(self.before)
        new = old.replace(b'selected = 1', b'selected = 2')
        self.after = self.before.replace(serialized, b's'+struct.pack('<i',len(new))+new, 1)
        def pin(raw, payload):
            return {'size': len(raw), 'sha256': update.digest(raw),
                    'payload_size': len(payload), 'payload_sha256': update.digest(payload)}
        self.entry = {'module':'uiLogo', 'before':pin(self.before,old), 'after':pin(self.after,new),
                      'edits':[{'before_ascii':'selected = 1', 'after_ascii':'selected = 2',
                                'before_sha256':update.digest(b'selected = 1'),
                                'after_sha256':update.digest(b'selected = 2')}]}

    def test_exact_forward_inverse_and_idempotence(self):
        self.assertEqual(update.apply_entry(self.before,self.entry),self.after)
        self.assertEqual(update.apply_entry(self.after,self.entry),self.after)
        old, a = update.source_payload(self.before)
        new, b = update.source_payload(self.after)
        self.assertEqual(self.before.replace(a,b,1),self.after)
        self.assertEqual(self.after.replace(b,a,1),self.before)

    def test_unknown_parent_or_changed_nonpayload_byte_is_rejected(self):
        for raw in (self.before+b'unknown', self.before[:4]+b'\x01'+self.before[5:]):
            with self.subTest(raw_size=len(raw)),self.assertRaisesRegex(ValueError,'identity'):
                update.apply_entry(raw,self.entry)

    def test_changed_block_hash_or_unknown_payload_cannot_be_applied(self):
        entry = copy.deepcopy(self.entry)
        entry['edits'][0]['after_ascii'] = 'selected = 3'
        with self.assertRaisesRegex(ValueError,'hash mismatch'):
            update.apply_entry(self.before,entry)
        entry = copy.deepcopy(self.entry)
        entry['before']['payload_sha256'] = '0'*64
        with self.assertRaisesRegex(ValueError,'payload identity'):
            update.apply_entry(self.before,entry)

    def test_ambiguous_or_missing_context_is_rejected(self):
        entry = copy.deepcopy(self.entry)
        entry['edits'][0].update(before_ascii=' ',before_sha256=update.digest(b' '))
        with self.assertRaisesRegex(ValueError,'not unique'):
            update.apply_entry(self.before,entry)
        entry['edits'][0].update(before_ascii='missing context',before_sha256=update.digest(b'missing context'))
        with self.assertRaisesRegex(ValueError,'not unique'):
            update.apply_entry(self.before,entry)

    def test_ambiguous_serialization_and_non_pyc_are_rejected(self):
        _, block = update.source_payload(self.before)
        with self.assertRaisesRegex(ValueError,'ambiguous serialized'):
            update.source_payload(self.before+block)
        with self.assertRaises(Exception):
            update.source_payload(b'not a PYC')

    def test_corrupted_expected_final_is_rejected(self):
        entry = copy.deepcopy(self.entry)
        entry['after']['sha256'] = '0'*64
        with self.assertRaisesRegex(ValueError,'final PYC identity'):
            update.apply_entry(self.before,entry)
        entry = copy.deepcopy(self.entry)
        entry['after']['payload_size'] += 1
        with self.assertRaisesRegex(ValueError,'final payload'):
            update.apply_entry(self.before,entry)

    def synthetic_batch(self):
        value = json.loads(update.PROFILE.read_text(encoding='utf-8'))
        value['modules'] = [dict(copy.deepcopy(self.entry),module=name) for name in update.MODULES]
        path = self.root/'own-batch-profile.json'
        path.write_text(json.dumps(value),encoding='utf-8')
        source = self.root/'input'
        source.mkdir()
        for name in update.MODULES:
            (source/(name+'.pyc')).write_bytes(self.before)
        return source,path

    def test_batch_unknown_last_input_creates_no_partial_output(self):
        source,profile = self.synthetic_batch()
        (source/(update.MODULES[-1]+'.pyc')).write_bytes(self.before+b'unknown')
        output = self.root/'not-created'
        with self.assertRaisesRegex(ValueError,'identity'):
            update.project(source,output,profile=profile)
        self.assertFalse(output.exists())
        self.assertEqual((source/(update.MODULES[0]+'.pyc')).read_bytes(),self.before)

    def test_batch_output_is_independent_and_final_check_is_read_only(self):
        source,profile = self.synthetic_batch()
        output = self.root/'output'
        self.assertEqual(len(update.project(source,output,profile=profile)),8)
        self.assertEqual(len(update.project(output,check=True,profile=profile)),8)
        for name in update.MODULES:
            original,target = source/(name+'.pyc'),output/(name+'.pyc')
            self.assertEqual(original.read_bytes(),self.before)
            self.assertEqual(target.read_bytes(),self.after)
            self.assertNotEqual(original.stat().st_ino,target.stat().st_ino)

    def test_shipped_profile_names_exactly_eight_modules_and_no_f6_wrapper(self):
        rows = update.load_profile()
        self.assertEqual(set(rows),set(update.MODULES))
        self.assertEqual(sum(len(row['edits']) for row in rows.values()),33)
        text = update.PROFILE.read_text(encoding='utf-8')
        self.assertNotIn('qqtOriginalCourageProfileOpen',text)
        self.assertNotIn('def go2playerInfo(',text)

    def test_unknown_profile_and_duplicate_module_rejected(self):
        p = self.root/'profile.json'
        value = json.loads(update.PROFILE.read_text(encoding='utf-8'))
        value['modules'][1] = value['modules'][0]
        p.write_text(json.dumps(value),encoding='utf-8')
        with self.assertRaisesRegex(ValueError,'eight modules'):
            update.load_profile(p)
        value['composition_sha256'] = '0'*64
        p.write_text(json.dumps(value),encoding='utf-8')
        with self.assertRaisesRegex(ValueError,'unknown selected UI profile'):
            update.load_profile(p)


if __name__ == '__main__':
    unittest.main()
