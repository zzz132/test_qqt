"""Exercise real exported DIMG resources and isolated HD-index installation."""
from pathlib import Path
import hashlib
import importlib.util
import json
import shutil
import struct
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('events_assets', ROOT / 'scripts/install-events-assets.py')
assets = importlib.util.module_from_spec(spec)
spec.loader.exec_module(assets)


def snapshot(root):
    return {path.relative_to(root).as_posix(): hashlib.sha256(path.read_bytes()).hexdigest()
            for path in root.rglob('*') if path.is_file()}


def unrelated_index(label=b'existing-ui'):
    key = hashlib.sha256(label).digest()
    row = key + struct.pack('<4I', 3, 5, 6, 10) + hashlib.sha256(label + b'pixels').digest()
    return b'QQTHDIM1' + struct.pack('<I', 1) + row


class NativeEventAssets(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.manifest, cls.resources, cls.digest = assets.resource_plan()

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='qqt-event-assets-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.client = self.root / 'candidate'
        self.client.mkdir()

    def write(self, root, relative, data):
        path = root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)

    def test_handdrawn_entry_uses_original_pet_frame_and_reproducible_strokes(self):
        art=ROOT/'assets/art/events-ui'
        spec=importlib.util.spec_from_file_location('entry_design',ROOT/'scripts/design-events-svg.py')
        design=importlib.util.module_from_spec(spec);spec.loader.exec_module(design)
        self.assertEqual((art/'entry.svg').read_text(encoding='utf-8'),design.svg(84,156,design.entry_art()))
        data=self.resources['object/ui/events/entry.img']
        self.assertEqual(struct.unpack_from('<8I',data,8),(0x10000,24,4,1,0,0,84,39))
        reference=np.asarray(Image.open(art/'entry-pet-reference.png').convert('RGBA'))
        mask=np.ones((39,84),dtype=bool);mask[8:32,8:77]=False;mask[5:8,8:49]=False
        offset=40
        for original_number in (2,0,1,2):
            offset+=28
            pixels=np.frombuffer(data,dtype='<u2',count=84*39,offset=offset).reshape(39,84)
            offset+=84*39*2
            alpha=np.frombuffer(data,dtype=np.uint8,count=84*39,offset=offset).reshape(39,84)
            offset+=84*39
            actual=np.stack(((pixels>>11)*255//31,((pixels>>5)&63)*255//63,(pixels&31)*255//31,np.minimum(alpha.astype('uint16')*255//32,255)),axis=2).astype('uint8')
            original=reference[original_number*39:(original_number+1)*39]
            np.testing.assert_array_equal(actual[mask],original[mask])
            self.assertTrue(np.any(actual[~mask]!=original[~mask]))
        self.assertEqual(offset,len(data))

    def test_full_candidate_keeps_other_ui_and_pet_keys_and_is_idempotent(self):
        original = assets.merge_indices(unrelated_index(), unrelated_index(b'existing-pet'))
        self.write(self.client, assets.INDEX, original)
        self.write(self.client, 'object/ui/old/keep.img', b'original-art')
        self.write(self.client, 'object/pet/keep.img', b'original-pet')
        report = assets.install(self.client)
        self.assertGreater(report['changed_files'], 0)
        merged = assets.parse_index((self.client / assets.INDEX).read_bytes())
        for key, row in assets.parse_index(original).items():
            self.assertEqual(row, merged[key])
        self.assertEqual((self.client / 'object/ui/old/keep.img').read_bytes(), b'original-art')
        self.assertEqual((self.client / 'object/pet/keep.img').read_bytes(), b'original-pet')
        before = snapshot(self.client)
        self.assertEqual(assets.install(self.client)['changed_files'], 0)
        self.assertEqual(before, snapshot(self.client))
        assets.verify(self.client)

    def test_incremental_source_is_read_only_and_keeps_hd_preference(self):
        source = self.root / 'source'
        source.mkdir()
        self.write(source, assets.INDEX, unrelated_index())
        preference = b'[HDUI]\r\nenabled=0\r\n'
        self.write(source, 'config/HDUI.ini', preference)
        self.write(source, 'Client.exe', b'not-an-executed-client')
        before = snapshot(source)
        assets.install(self.client, source_client=source)
        self.assertEqual(before, snapshot(source))
        self.assertEqual((self.client / 'config/HDUI.ini').read_bytes(), preference)
        self.assertFalse((self.client / 'Client.exe').exists())
        merged = assets.parse_index((self.client / assets.INDEX).read_bytes())
        for key, row in assets.parse_index((source / assets.INDEX).read_bytes()).items():
            self.assertEqual(merged[key], row)
        self.assertEqual(assets.install(self.client, source_client=source)['changed_files'], 0)

    def test_invalid_existing_index_fails_before_any_install(self):
        self.write(self.client, assets.INDEX, b'QQTHDIM1' + struct.pack('<I', 999))
        before = snapshot(self.client)
        with self.assertRaisesRegex(ValueError, 'index size'):
            assets.install(self.client)
        self.assertEqual(before, snapshot(self.client))

    def test_conflicting_key_does_not_replace_existing_hd_mapping(self):
        rows = list(assets.parse_index(self.resources[assets.INDEX]).values())
        row = rows[0]
        altered = row[:48] + b'\xff' * 32
        self.write(self.client, assets.INDEX, b'QQTHDIM1' + struct.pack('<I', 1) + altered)
        before = snapshot(self.client)
        with self.assertRaisesRegex(ValueError, 'conflicting pixel'):
            assets.install(self.client)
        self.assertEqual(before, snapshot(self.client))

    def test_missing_or_corrupt_export_is_diagnosed_and_writes_nothing(self):
        art = self.root / 'art'
        shutil.copytree(assets.ASSETS, art)
        relative = next(row['path'] for row in self.manifest['files'] if row['path'].endswith('.img'))
        (art / 'resources' / relative).write_bytes(b'corrupt-native-image')
        with self.assertRaisesRegex(ValueError, 'checksum differs'):
            assets.install(self.client, asset_root=art)
        self.assertEqual(snapshot(self.client), {})
        (art / 'resources' / relative).unlink()
        with self.assertRaises(FileNotFoundError):
            assets.install(self.client, asset_root=art)
        self.assertEqual(snapshot(self.client), {})

    def test_failed_post_write_verification_restores_previous_candidate(self):
        self.write(self.client, assets.INDEX, unrelated_index())
        self.write(self.client, 'config/HDUI.ini', b'[HDUI]\nenabled=1\n')
        before = snapshot(self.client)
        with patch.object(assets, 'verify', side_effect=ValueError('injected post-write failure')):
            with self.assertRaisesRegex(ValueError, 'post-write failure'):
                assets.install(self.client)
        self.assertEqual(before, snapshot(self.client))

    def test_content_addressed_pixels_must_match_their_native_index_digest(self):
        art = self.root / 'wrong-pixel-address'
        shutil.copytree(assets.ASSETS, art)
        manifest_path = art / 'manifest.json'
        manifest = json.loads(manifest_path.read_bytes())
        row = next(row for row in manifest['files'] if row['path'].startswith('res/qqt-hd/pixels/'))
        pixel_path = art / 'resources' / row['path']
        pixel = bytearray(pixel_path.read_bytes())
        pixel[-1] ^= 1
        pixel_path.write_bytes(pixel)
        row['sha256'] = hashlib.sha256(pixel).hexdigest()
        manifest_path.write_text(json.dumps(manifest), encoding='utf-8')
        with self.assertRaisesRegex(ValueError, 'pixel plane is missing or malformed'):
            assets.install(self.client, asset_root=art)
        self.assertEqual(snapshot(self.client), {})

    def test_client_cannot_be_used_as_its_own_incremental_source(self):
        with self.assertRaisesRegex(ValueError, 'read-only source'):
            assets.install(self.client, source_client=self.client)
        self.assertEqual(snapshot(self.client), {})

    def test_rebuild_from_tracked_exports_has_exact_manifest_and_file_hashes(self):
        rebuilt = self.root / 'rebuilt'
        subprocess.run([sys.executable, str(ROOT / 'scripts/build-events-assets.py'), '--output', str(rebuilt)], check=True)
        actual, resources, digest = assets.resource_plan(rebuilt)
        self.assertEqual(digest, self.digest)
        self.assertEqual({path: hashlib.sha256(data).hexdigest() for path, data in resources.items()},
                         {path: hashlib.sha256(data).hexdigest() for path, data in self.resources.items()})
        self.assertEqual(actual['frames'], self.manifest['frames'])

    def test_final_package_verifier_checks_event_union_and_manifest_omissions(self):
        spec = importlib.util.spec_from_file_location('events_package_verifier', ROOT / 'scripts/verify-player-client.py')
        verifier = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(verifier)
        assets.install(self.client)
        task_spec = importlib.util.spec_from_file_location('task_test_assets', ROOT / 'scripts/install-task-ui-assets.py')
        task_assets = importlib.util.module_from_spec(task_spec)
        task_spec.loader.exec_module(task_assets)
        task_assets.stage(self.client)
        lucky_spec = importlib.util.spec_from_file_location('lucky_test_assets', ROOT / 'scripts/install-lucky-ui-assets.py')
        lucky = importlib.util.module_from_spec(lucky_spec)
        lucky_spec.loader.exec_module(lucky)
        lucky.stage(self.client)
        lucky_records = verifier.hd_index_records(lucky.plan()[1])
        names = {'runtime/client-patched/' + name: {} for name in snapshot(self.client)}
        task_name = 'runtime/client-patched/object/ui/task/qqt_tab.img'
        without_task = dict(names)
        del without_task[task_name]
        with self.assertRaisesRegex(ValueError, 'omitted from release manifest'):
            verifier.verify_events_runtime(self.client, without_task)
        report = verifier.verify_events_runtime(self.client, names)
        self.assertEqual(report['event_frames'], len(self.manifest['frames']))
        task_path = self.client / 'object/ui/task/qqt_tab.img'
        original_task = task_path.read_bytes()
        task_path.write_bytes(original_task[:-1])
        with self.assertRaisesRegex(ValueError, 'Task UI resource missing or outdated'):
            verifier.verify_events_runtime(self.client)
        task_path.write_bytes(original_task)
        index = b'QQTHDIM1' + struct.pack('<I', 0)
        digest = hashlib.sha256(index).hexdigest()
        reviewed = {'frames': [], 'index_sha256': digest}
        evidence = {'index_sha256': digest, 'files': {assets.INDEX: digest}, 'index_records': 0}
        merged = verifier.verify_merged_hd(self.client, evidence, reviewed,
            builtin=verifier.hd_index_records(self.resources[assets.INDEX]) | lucky_records)
        self.assertEqual(merged['combined_index_records'], len(assets.parse_index(self.resources[assets.INDEX])) + len(lucky_records))
        self.assertIn('assets/events-ui/resources/res/qqt-hd/index.bin', verifier.BUILTIN_HD_INDEXES)
        native = next(name for name in names if '/object/ui/events/' in name and name.endswith('.img'))
        del names[native]
        with self.assertRaisesRegex(ValueError, 'omitted from release manifest'):
            verifier.verify_events_runtime(self.client, names)
        (self.client / native.removeprefix('runtime/client-patched/')).unlink()
        with self.assertRaisesRegex(ValueError, 'missing or changed events artwork'):
            verifier.verify_events_runtime(self.client)

    def test_source_builders_keep_full_and_incremental_installation_in_order(self):
        release = (ROOT / 'scripts/build-release.ps1').read_text(encoding='utf-8')
        self.assertLess(release.index('scripts\\stage-hd-ui.py'), release.index('scripts\\install-events-assets.py'))
        self.assertLess(release.index("& $petTools['qqt-custom-pets'] -client-root $targetClient", release.index('scripts\\stage-hd-ui.py')),
                        release.index('scripts\\install-events-assets.py'))
        incremental = (ROOT / 'scripts/build-installed-client-patch.ps1').read_text(encoding='utf-8')
        self.assertIn('--client-root $payload --source-client $client', incremental)
        self.assertIn('scripts\\install-events-assets.py', incremental)


if __name__ == '__main__':
    unittest.main(verbosity=2)
