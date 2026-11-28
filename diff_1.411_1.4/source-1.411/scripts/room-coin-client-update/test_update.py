"""Synthetic Windows updater QA; never selects a real installed client."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
REL = 'runtime/client-patched/res/uiRes/uiMain.pyc'
OLD = b'old synthetic Python UI'
NEW = b'new synthetic Python UI'
sha = lambda b: hashlib.sha256(b).hexdigest()


@unittest.skipUnless(os.name == 'nt', 'Windows .NET Framework helper QA')
class UpdateTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix='.qa-', dir=HERE)
        cls.base = Path(cls.temp.name).resolve()
        assert cls.base.is_relative_to(HERE)
        cls.csc = Path(os.environ['WINDIR']) / 'Microsoft.NET/Framework64/v4.0.30319/csc.exe'
        if not cls.csc.is_file():
            cls.temp.cleanup()
            raise unittest.SkipTest('Windows .NET Framework csc unavailable')
        pins = cls.base / 'Pins.cs'
        pins.write_text('internal static class ProductPins { internal const string OldUiHash="%s"; internal const string NewUiHash="%s"; internal const int NewUiSize=%d; }' % (sha(OLD), sha(NEW), len(NEW)), encoding='utf-8')
        cls.exe = cls.base / 'UpdateUi.exe'
        subprocess.run([str(cls.csc), '/nologo', '/define:ROOMCOIN_TESTS', '/reference:System.Web.Extensions.dll', '/out:'+str(cls.exe), str(HERE/'UpdateUi.cs'), str(pins)], check=True, capture_output=True)
        cls.payload = cls.base / 'new.pyc'
        cls.payload.write_bytes(NEW)

    @classmethod
    def tearDownClass(cls):
        assert cls.base.is_relative_to(HERE)
        cls.temp.cleanup()

    def client(self):
        root = Path(tempfile.mkdtemp(prefix='client-', dir=self.base))
        ui = root / REL
        ui.parent.mkdir(parents=True)
        ui.write_bytes(OLD)
        (root/'QQTang-Client.exe').write_bytes(b'not executed fixture')
        (root/'native-unchanged.bin').write_bytes(b'untouched binary fixture')
        record = {'path': REL, 'size': len(OLD), 'sha256': sha(OLD), 'extra': 'preserve'}
        manifest = {'client_build': 4, 'product_version': '1.4.0.0', 'files': [{'path': 'other', 'size': 1, 'sha256': 'untouched'}, record], 'unknown': {'big': 2**60, 'text': '中文'}, 'local_repairs': [{'path': REL, 'sha256': 'history-unchanged'}]}
        raw = ('\ufeff'+json.dumps(manifest, ensure_ascii=False, indent=2)+'\n').encode('utf-8')
        (root/'release-manifest.json').write_bytes(raw)
        return root

    def run_helper(self, root, mode='--apply', extra=()):
        return subprocess.run([str(self.exe), mode, str(root), str(self.payload), *extra], capture_output=True, timeout=20)

    def snapshot(self, root):
        return {p.relative_to(root).as_posix(): p.read_bytes() for p in root.rglob('*') if p.is_file()}

    def test_install_check_is_read_only_and_idempotent(self):
        root = self.client(); before = self.snapshot(root)
        self.assertEqual(self.run_helper(root, '--check').returncode, 0)
        self.assertEqual(before, self.snapshot(root))
        result = self.run_helper(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        after = self.snapshot(root)
        self.assertEqual({p for p in before if before[p] != after[p]}, {REL, 'release-manifest.json'})
        m = json.loads(after['release-manifest.json'].decode('utf-8-sig'))
        b = json.loads(before['release-manifest.json'].decode('utf-8-sig'))
        b['files'][1].update(size=len(NEW), sha256=sha(NEW))
        self.assertEqual(m, b)
        self.assertTrue(after['release-manifest.json'].startswith(b'\xef\xbb\xbf'))
        text = before['release-manifest.json'].decode('utf-8-sig')
        path_at = text.index('"path": "'+REL+'"')
        begin, end = text.rfind('{', 0, path_at), text.index('}', path_at)+1
        updated = after['release-manifest.json'].decode('utf-8-sig')
        self.assertTrue(updated.startswith(text[:begin]))
        self.assertTrue(updated.endswith(text[end:]))
        mtimes = {p: (root/p).stat().st_mtime_ns for p in after}
        self.assertEqual(self.run_helper(root).returncode, 0)
        self.assertEqual(after, self.snapshot(root))
        self.assertEqual(mtimes, {p: (root/p).stat().st_mtime_ns for p in after})

    def test_unknown_source_and_manifest_mismatch_never_change_files(self):
        for kind in ('unknown', 'manifest', 'new_ui_old_manifest', 'wrong_product', 'duplicate'):
            root = self.client()
            if kind == 'unknown': (root/REL).write_bytes(b'foreign composition')
            elif kind == 'new_ui_old_manifest': (root/REL).write_bytes(NEW)
            else:
                m = json.loads((root/'release-manifest.json').read_text(encoding='utf-8-sig'))
                if kind == 'manifest': m['files'][1]['sha256'] = '0'*64
                elif kind == 'wrong_product': m['client_build'] = 3
                else: m['files'].append(m['files'][1].copy())
                (root/'release-manifest.json').write_text(json.dumps(m), encoding='utf-8')
            before = self.snapshot(root)
            self.assertNotEqual(self.run_helper(root).returncode, 0, kind)
            self.assertEqual(before, self.snapshot(root), kind)

    def test_large_manifest_with_117200_entries(self):
        root = self.client()
        manifest_path = root/'release-manifest.json'
        manifest = json.loads(manifest_path.read_text(encoding='utf-8-sig'))
        ui_record = manifest['files'][1]
        manifest['files'] = [{'path': 'asset/%d' % i} for i in range(117199)] + [ui_record]
        manifest_path.write_text(json.dumps(manifest, ensure_ascii=False), encoding='utf-8')
        before = manifest_path.read_bytes()
        check = self.run_helper(root, '--check')
        self.assertEqual(check.returncode, 0, check.stdout)
        self.assertEqual(manifest_path.read_bytes(), before)
        result = self.run_helper(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        updated = json.loads(manifest_path.read_text(encoding='utf-8'))
        self.assertEqual(len(updated['files']), 117200)
        self.assertEqual(updated['files'][:-1], manifest['files'][:-1])
        self.assertEqual(updated['files'][-1]['sha256'], sha(NEW))

    def test_failure_after_first_atomic_replace_rolls_back_both(self):
        root = self.client(); before = self.snapshot(root)
        result = self.run_helper(root, extra=('--test-fail-after-ui',))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(before, self.snapshot(root))
        self.assertFalse((root/'.qqt-room-coin-ui-transaction').exists())

    def journal(self, root):
        old_manifest = (root/'release-manifest.json').read_bytes()
        self.assertEqual(self.run_helper(root).returncode, 0)
        new_manifest = (root/'release-manifest.json').read_bytes()
        (root/'release-manifest.json').write_bytes(old_manifest)
        txn = root/'.qqt-room-coin-ui-transaction'; txn.mkdir()
        (txn/'ui.old').write_bytes(OLD); (txn/'manifest.old').write_bytes(old_manifest)
        (txn/'journal.json').write_text(json.dumps({'root': str(root), 'old_ui': sha(OLD), 'new_ui': sha(NEW), 'old_manifest': sha(old_manifest), 'new_manifest': sha(new_manifest)}), encoding='utf-8')
        return txn

    def test_interrupted_transaction_recovers_without_touching_other_files(self):
        root = self.client(); txn = self.journal(root)
        before = self.snapshot(root)
        self.assertEqual(self.run_helper(root, '--check').returncode, 0)
        self.assertEqual(before, self.snapshot(root))
        result = self.run_helper(root)
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertFalse(txn.exists())
        self.assertEqual((root/REL).read_bytes(), NEW)
        self.assertEqual((root/'native-unchanged.bin').read_bytes(), b'untouched binary fixture')

    def test_interrupted_transaction_rejects_concurrent_foreign_change(self):
        root = self.client(); self.journal(root)
        (root/'release-manifest.json').write_bytes(b'foreign update after interruption')
        before = self.snapshot(root)
        self.assertNotEqual(self.run_helper(root).returncode, 0)
        self.assertEqual(before, self.snapshot(root))

    def test_transaction_never_deletes_unknown_files(self):
        root = self.client(); txn = self.journal(root)
        (txn/'unrelated.txt').write_bytes(b'preserve unknown file')
        before = self.snapshot(root)
        self.assertNotEqual(self.run_helper(root).returncode, 0)
        self.assertEqual(before, self.snapshot(root))

    def test_prejournal_interruptions_are_reentrant_and_precheck_stays_read_only(self):
        for point in range(6):
            with self.subTest(point=point):
                root = self.client()
                old_manifest = (root/'release-manifest.json').read_bytes()
                self.assertEqual(self.run_helper(root).returncode, 0)
                new_manifest = (root/'release-manifest.json').read_bytes()
                (root/REL).write_bytes(OLD)
                (root/'release-manifest.json').write_bytes(old_manifest)
                txn = root/'.qqt-room-coin-ui-transaction'; txn.mkdir()
                journal = json.dumps({'root': str(root), 'old_ui': sha(OLD), 'new_ui': sha(NEW), 'old_manifest': sha(old_manifest), 'new_manifest': sha(new_manifest)}, ensure_ascii=False, separators=(',', ':')).encode('utf-8')
                preparations = [
                    {},
                    {'ui.old': OLD[:3]},
                    {'ui.old': OLD, 'manifest.old': old_manifest[:11]},
                    {'ui.old': OLD, 'manifest.old': old_manifest, 'ui.new': NEW[:4]},
                    {'ui.old': OLD, 'manifest.old': old_manifest, 'ui.new': NEW, 'manifest.new': new_manifest, 'journal.pending': journal[:17]},
                    {'ui.old': OLD, 'manifest.old': old_manifest, 'ui.new': NEW, 'manifest.new': new_manifest, 'journal.pending': journal},
                ]
                for name, data in preparations[point].items():
                    (txn/name).write_bytes(data)
                before = self.snapshot(root)
                check = self.run_helper(root, '--check')
                self.assertEqual(check.returncode, 0, check.stdout)
                self.assertEqual(before, self.snapshot(root))
                result = self.run_helper(root)
                self.assertEqual(result.returncode, 0, result.stdout)
                self.assertEqual((root/REL).read_bytes(), NEW)
                self.assertEqual((root/'release-manifest.json').read_bytes(), new_manifest)
                self.assertFalse(txn.exists())

    def test_prejournal_foreign_bytes_or_target_change_are_not_deleted(self):
        for kind in ('foreign_prefix', 'foreign_target'):
            root = self.client()
            txn = root/'.qqt-room-coin-ui-transaction'; txn.mkdir()
            (txn/'ui.old').write_bytes(b'unrelated bytes' if kind == 'foreign_prefix' else OLD)
            if kind == 'foreign_target': (root/REL).write_bytes(NEW)
            before = self.snapshot(root)
            self.assertNotEqual(self.run_helper(root).returncode, 0)
            self.assertEqual(before, self.snapshot(root))

    def test_running_fixture_client_is_not_stopped(self):
        root = self.client()
        src = self.base/'Sleep.cs'; src.write_text('class Sleep { static void Main() { System.Threading.Thread.Sleep(60000); } }')
        exe = root/'runtime/client-patched/Client.exe'
        subprocess.run([str(self.csc), '/nologo', '/out:'+str(exe), str(src)], check=True, capture_output=True)
        process = subprocess.Popen([str(exe)], creationflags=subprocess.CREATE_NO_WINDOW)
        try:
            before = self.snapshot(root)
            self.assertNotEqual(self.run_helper(root).returncode, 0)
            self.assertIsNone(process.poll())
            self.assertEqual(before, self.snapshot(root))
        finally:
            process.terminate(); process.wait(timeout=10)


if __name__ == '__main__':
    unittest.main()
