"""Gold bubble atlas and transaction checks; native DIMG acceptance uses the real client separately."""
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('gold', Path(__file__).with_name('stage-native-gold-bubble-hd.py'))
gold = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gold)


class GoldAtlasTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.root = self.base/'release'
        self.client = self.root/'runtime/client-patched'
        self.hd = self.client/'res/qqt-hd'
        self.hd.mkdir(parents=True)
        self.row = b'u'*32 + struct.pack('<4I', 2, 3, 4, 6) + b'p'*32
        raw = gold.encode({self.row[:32]: self.row})
        for group in ('', 'masters', 'stretch'):
            directory = self.hd/group
            directory.mkdir(exist_ok=True)
            (directory/'index.bin').write_bytes(raw)
            if group:
                (directory/'base.sha256').write_bytes(hashlib.sha256(raw).digest())
        patches = self.root/'runtime/patches'
        patches.mkdir()
        for name in ('dot-hd-assets.json', 'client-clear-scale.json'):
            (patches/name).write_text(json.dumps({'index_sha256': 'pinned-ui-hash',
                'unrelated': 'keep', 'stretch_high_resolution': {'old': True}}), encoding='utf-8')
        (self.root/'release-manifest.json').write_text(json.dumps({'source_revision': 'original-local',
            'files': [{'path':'unrelated', 'size':1, 'sha256':'keep'}]}), encoding='utf-8')
        self.native = patch.object(gold, 'verify_native', return_value=gold.NATIVE_SHA256)
        self.native.start()
        self.addCleanup(self.native.stop)

    def snapshot(self):
        return {str(p.relative_to(self.root)): p.read_bytes() for p in self.root.rglob('*') if p.is_file()}

    def test_merge_preserves_existing_rows_and_ui_evidence(self):
        _, _, files, receipt = gold.plan(self.client, update_manifest=True)
        for group in ('', 'masters/', 'stretch/'):
            records = gold.decode(files[gold.PREFIX+group+'index.bin'])
            self.assertEqual(records[self.row[:32]], self.row)
            self.assertEqual(len(records), 4)
            for key in gold.SOURCE_KEYS:
                _, w, h, W, H, _ = gold.RECORD.unpack(records[key])
                self.assertEqual((W,H), ((3*w+1)//2,(3*h+1)//2) if group=='masters/' else (4*w,4*h))
        for name in ('dot-hd-assets.json', 'client-clear-scale.json'):
            data=json.loads(files['runtime/patches/'+name])
            self.assertEqual(data['index_sha256'], 'pinned-ui-hash')
            self.assertEqual(data['unrelated'], 'keep')
            self.assertEqual(data['stretch_high_resolution']['index_records'], 4)
        manifest=json.loads(files['release-manifest.json'])
        self.assertEqual(manifest['source_revision'], 'original-local')
        self.assertEqual(manifest['files'][0]['sha256'], 'keep')
        self.assertEqual(receipt['frame_aliases'], [0,1,0,3])

    def test_install_is_idempotent_and_backup_is_exact(self):
        before=self.snapshot()
        result=gold.install(self.client,self.base/'backup',True)
        self.assertGreater(result['changed_files'],0)
        for name, original in before.items():
            saved=self.base/'backup'/name
            if saved.is_file():
                self.assertEqual(saved.read_bytes(),original)
        after=self.snapshot()
        result=gold.install(self.client,self.base/'backup-2',True)
        self.assertEqual(result['changed_files'],0)
        self.assertEqual(self.snapshot(),after)

    def test_failed_publication_rolls_back_only_our_files(self):
        before=self.snapshot()
        atomic=gold.atomic_write
        def fail_once(path,data):
            if path==self.hd/'masters/index.bin':
                raise OSError('fixture publication failure')
            atomic(path,data)
        with patch.object(gold,'atomic_write',side_effect=fail_once):
            with self.assertRaisesRegex(OSError,'fixture publication'):
                gold.install(self.client,self.base/'backup')
        self.assertEqual(self.snapshot(),before)

    def test_stale_binding_or_unknown_gold_row_cannot_be_overwritten(self):
        stamp=self.hd/'stretch/base.sha256'
        original=stamp.read_bytes()
        stamp.write_bytes(b'x'*32)
        with self.assertRaisesRegex(ValueError,'Stretch atlas'):
            gold.plan(self.client)
        stamp.write_bytes(original)
        key=next(iter(gold.SOURCE_KEYS))
        (self.hd/'index.bin').write_bytes(gold.encode({key:key+self.row[32:]}))
        (self.hd/'masters/base.sha256').write_bytes(hashlib.sha256((self.hd/'index.bin').read_bytes()).digest())
        with self.assertRaisesRegex(ValueError,'Unreviewed existing'):
            gold.plan(self.client)

    def test_concurrent_snapshot_change_is_rejected(self):
        root,before,_,_=gold.plan(self.client)
        (self.hd/'index.bin').write_bytes(b'concurrent')
        with self.assertRaisesRegex(ValueError,'Concurrent resource'):
            gold.assert_snapshot(root,before)

    def test_png_tampering_is_rejected(self):
        art=self.base/'art'
        art.mkdir()
        (art/'frame-0.png').write_bytes(b'unknown')
        with self.assertRaisesRegex(ValueError,'Unreviewed gold bubble PNG'):
            gold.art_records(art=art)


if __name__ == '__main__':
    unittest.main()
