"""Release-boundary checks for corrupt HD input and retained native resources."""
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('hd_stage', Path(__file__).with_name('stage-hd-ui.py'))
hd = importlib.util.module_from_spec(spec)
spec.loader.exec_module(hd)


class HDReleaseTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        root = Path(self.temp.name)
        self.source, self.target = root / 'assets', root / 'client'
        self.manifest, self.report = root / 'manifest.json', root / 'report.json'
        relative = 'object/ui/common/test.img'
        raw = b'QQF\x1aDIMG' + struct.pack('<8I', 0x10000, 24, 1, 1, 0, 0, 3, 2)
        raw += struct.pack('<7I', 0, 1, 0, 3, 2, 2, 4) + bytes(range(12))
        key = hashlib.sha256(b'QQTHDS01' + struct.pack('<3I', 3, 2, 2) + bytes(range(12))).hexdigest()
        pixels = b'QTHDPIX1' + struct.pack('<2I', 4, 4) + bytes(range(64))
        pixel_sha = hashlib.sha256(pixels).hexdigest()
        index = b'QQTHDIM1' + struct.pack('<I', 1) + bytes.fromhex(key)
        index += struct.pack('<4I', 2, 2, 4, 4) + bytes.fromhex(pixel_sha)
        self.pixel = self.source / ('res/qqt-hd/pixels/' + pixel_sha + '.bin')
        for folder in (self.source, self.target):
            (folder / relative).parent.mkdir(parents=True)
            (folder / relative).write_bytes(raw)
            (folder / 'GFX.dll').write_bytes(b'test-gfx')
            (folder / 'config').mkdir()
        (self.target / 'data').mkdir()
        (self.target / 'data/object.idx').write_bytes(struct.pack('<4I', 100, 0, 16, 0))
        (self.target / 'data/object.pkg').write_bytes(b'')
        (self.target / 'd3d8.dll').write_bytes(b'new-production-renderer')
        self.retained = self.target / 'object/ui/common/retained.img'
        self.retained.write_bytes(b'current-native')
        (self.source / 'object/ui/common/retained.img').write_bytes(b'obsolete-native')
        self.pixel.parent.mkdir(parents=True)
        self.pixel.write_bytes(pixels)
        (self.source / 'res/qqt-hd/index.bin').write_bytes(index)
        self.manifest.write_text(json.dumps(dict(schema_version=1, patch_type='qqt-dot-hd',
            reviewed_frames=2, hd_frames=1, retained_frames=1, index_records=1,
            index_sha256=hd.sha(index), frames=[dict(resource=relative, frame=0,
                logical_size=[2, 2], physical_size=[4, 4], native_mode=3,
                native_offset=[1, 0], canvas=[0, 0, 3, 2], source_key=key,
                hd_file_sha256=pixel_sha), dict(resource='object/ui/common/retained.img',
                frame=0, hd_file_sha256=None)])), encoding='utf-8')
        self.gfx_patch = patch.object(hd, 'GFX_SHA256', hd.sha(b'test-gfx'))
        self.gfx_patch.start()
        self.addCleanup(self.gfx_patch.stop)

    def stage(self):
        return hd.stage(self.source, self.target, self.manifest, self.report)

    def test_corrupt_plane_rejected_before_any_output(self):
        self.pixel.write_bytes(self.pixel.read_bytes()[:-1])
        before = {str(p.relative_to(self.target)): hd.sha(p.read_bytes())
                  for p in self.target.rglob('*') if p.is_file()}
        with self.assertRaisesRegex(ValueError, 'pixel checksum/size'):
            self.stage()
        after = {str(p.relative_to(self.target)): hd.sha(p.read_bytes())
                 for p in self.target.rglob('*') if p.is_file()}
        self.assertEqual(before, after)
        self.assertFalse(self.report.exists())

    def test_retired_art_manifest_rejected_before_staging(self):
        data = json.loads(self.manifest.read_text())
        data['frames'][0]['resource'] = 'object/ui/login/img_logo.img'
        self.manifest.write_text(json.dumps(data))
        with self.assertRaisesRegex(ValueError, 'Retired login art remains in HD manifest'):
            self.stage()
        self.assertFalse((self.target / 'res').exists())

    def test_changed_native_canvas_rejected(self):
        image = self.source / 'object/ui/common/test.img'
        data = bytearray(image.read_bytes())
        struct.pack_into('<I', data, 32, 30)
        image.write_bytes(data)
        with self.assertRaisesRegex(ValueError, 'frame/canvas mismatch'):
            self.stage()
        self.assertFalse((self.target / 'res').exists())

    def test_retained_resource_and_new_renderer_preserved(self):
        result = self.stage()
        self.assertEqual(self.retained.read_bytes(), b'current-native')
        self.assertEqual((self.target / 'd3d8.dll').read_bytes(), b'new-production-renderer')
        self.assertEqual(result['index_records'], 1)
        self.assertFalse(result['full_gameplay_acceptance'])

    def test_approved_generated_login_is_not_replaced_by_historical_atlas(self):
        relative = 'object/ui/common/test.img'
        path = self.target / relative
        current = bytearray(path.read_bytes()); current[-1] ^= 1
        path.write_bytes(current)
        with patch.dict(hd.NATIVE_UI_OVERRIDES, {relative: hd.sha(current)}):
            result = self.stage()
        self.assertEqual(path.read_bytes(), current)
        self.assertEqual(result['native_ui_overrides'], {relative: hd.sha(current)})
        self.assertEqual(json.loads(self.report.read_text())['files'][relative], hd.sha(current))
        self.assertNotEqual((self.source / relative).read_bytes(), current)

    def test_override_hash_and_geometry_are_both_required_before_writes(self):
        relative = 'object/ui/common/test.img'
        path = self.target / relative
        original = path.read_bytes()
        with patch.dict(hd.NATIVE_UI_OVERRIDES, {relative: '0' * 64}):
            with self.assertRaisesRegex(ValueError, 'Unapproved generated login'):
                self.stage()
        changed = bytearray(original); struct.pack_into('<I', changed, 32, 30)
        path.write_bytes(changed)
        with patch.dict(hd.NATIVE_UI_OVERRIDES, {relative: hd.sha(changed)}):
            with self.assertRaisesRegex(ValueError, 'Generated login geometry differs'):
                self.stage()
        self.assertFalse((self.target / 'res').exists())

    def test_tracked_login_art_matches_the_two_approved_native_overrides(self):
        root = Path(__file__).resolve().parents[1]
        spec = importlib.util.spec_from_file_location('login_assets', root / 'scripts/build-native-login-assets.py')
        generator = importlib.util.module_from_spec(spec); spec.loader.exec_module(generator)
        for filename, size in (('background', (800, 600)), ('brand', (250, 187))):
            relative = 'object/ui/login/qqt_native_' + filename + '.img'
            output = self.target / (filename + '.img')
            generator.convert(root / 'cmd/qqt-launcher-wpf/Client/Assets' / ('client-' + filename + '.png'), output, size)
            self.assertEqual(hd.sha(output.read_bytes()), hd.NATIVE_UI_OVERRIDES[relative])


if __name__ == '__main__':
    unittest.main()
