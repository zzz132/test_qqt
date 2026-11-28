"""Regression checks for native map art, archive scope, upgrades and restoration."""
import importlib.util
from pathlib import Path
import re
import struct
import tempfile
import unittest
import zlib

from PIL import Image
from golden_map_resources import ASSETS, ROOT, load_assets, planes, sha, verify_envelope

spec=importlib.util.spec_from_file_location('golden_stage',Path(__file__).with_name('stage-golden-map-clarity.py'))
stage=importlib.util.module_from_spec(spec);spec.loader.exec_module(stage)
builder_spec = importlib.util.spec_from_file_location(
    'golden_builder', Path(__file__).with_name('build-golden-map-clarity-assets.py'))
builder = importlib.util.module_from_spec(builder_spec)
builder_spec.loader.exec_module(builder)


def write_archive(root,resources):
    (root/'data').mkdir()
    idx,pkg=bytearray(),bytearray()
    for name,data in resources.items():
        path=name.replace('/','\\').encode('ascii');compressed=zlib.compress(data)
        idx+=struct.pack('<H',len(path))+path+struct.pack('<4I',0,len(pkg),len(data),len(compressed))
        pkg+=compressed
    (root/'data/object.idx').write_bytes(struct.pack('<4I',100,len(resources),16,len(idx))+idx)
    (root/'data/object.pkg').write_bytes(pkg)


class GoldenMapAssets(unittest.TestCase):
    def test_native_palette_matches_review_and_preserves_alpha_envelopes(self):
        manifest,assets=load_assets()
        text=(ROOT/'native/qqt-scale/map_pixel_pins.h').read_text()
        pins=[bytes(int(v,16) for v in re.findall(r'0x([0-9a-f]{2})',line)).hex()
              for line in text.splitlines() if line.strip().startswith('{0x')]
        self.assertEqual(pins,sorted(set(pins)))
        for row,original,modified in assets:
            verify_envelope(original,modified)
            self.assertNotEqual(original,modified)
            self.assertTrue(set(row['source_keys'])<=set(pins))
            for frame,approved in zip(planes(modified),row['reviewed_frames']):
                start,n=frame['offset'],frame['pixels']
                if row['id'] == 3058:
                    # Two figures are painted into the palace background itself.
                    for y in range(55, 142):
                        for left, right in ((204, 264), (334, 396)):
                            base = start + y * frame['width'] * 2
                            pixels = slice(base + left * 2, base + right * 2)
                            self.assertEqual(modified[pixels], original[pixels])
                colors=struct.unpack_from('<%dH'%n,modified,start)
                alpha=modified[start+n*2:start+n*3]
                with Image.open(ASSETS/approved['png']) as image:
                    image=image.convert('RGBA')
                    rgb=image.tobytes()
                    for index,(color,a) in enumerate(zip(colors,alpha)):
                        self.assertEqual(min(255,(a*255+16)//32),rgb[index*4+3])
                        if not a:continue
                        decoded=((color>>11)*255//31,((color>>5)&63)*255//63,(color&31)*255//31)
                        for channel,tolerance in enumerate((5,3,5)):
                            self.assertLessEqual(abs(decoded[channel]-rgb[index*4+channel]),tolerance)

    def test_indexed_upgrade_idempotency_and_exact_restoration(self):
        _, assets = load_assets()
        protected = {'object/cloth/cloth20201_stand.img': b'unchanged Boss',
                     'object/player/player0.ini': b'unchanged player',
                     'object/bomb/bomb1_stand.img': b'unchanged bubble',
                     'object/mapElem/mapElem.prop': b'unchanged collision',
                     'object/mapElem/town/elem60_stand.img': b'unchanged gold figure'}
        originals = {row['resource']: original for row, original, _ in assets}
        previous = dict(originals)
        review = ROOT / 'docs/qa/golden-map-clarity-20261105'
        for row, original, _ in assets:
            if 'previous_sha256' not in row:
                continue
            elem = row['id']
            frames = []
            for frame in planes(original):
                index = frame['frame']
                image = (review / 'box-edges-v2' / f'{elem}-v2.png' if elem in (3054, 3055)
                         else review / 'clarity-png' / str(elem) / f'frame-{index:02d}.png')
                frames.append(dict(frame=index, png=str(image), sha256=sha(image.read_bytes())))
            native = builder.encode(original, {'reviewed_frames': frames})
            self.assertEqual(sha(native), row['previous_sha256'])
            previous[row['resource']] = native
        self.assertNotEqual(originals, previous)
        for label, installed in (('original', originals), ('v2', previous)):
            with self.subTest(installed=label), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                write_archive(root, {**installed, **protected})
                path = assets[0][0]['resource']
                loose = root / path
                loose.parent.mkdir(parents=True)
                loose.write_bytes(installed[path])
                stage.stage(root)
                stage.stage(root, check=True)
                archive_files = [root / 'data' / name for name in ('object.idx', 'object.pkg')]
                snapshot = [path.read_bytes() for path in archive_files]
                stage.stage(root)
                self.assertEqual(snapshot, [path.read_bytes() for path in archive_files])
                for row, _, modified in assets:
                    self.assertEqual(stage.archive.read_archive_resource(root, row['resource']), modified)
                self.assertEqual(loose.read_bytes(), assets[0][2])
                for name, raw in protected.items():
                    self.assertEqual(stage.archive.read_archive_resource(root, name), raw)
                stage.stage(root, restore=True)
                stage.stage(root, check=True, restore=True)
                for name, raw in {**originals, **protected}.items():
                    self.assertEqual(stage.archive.read_archive_resource(root, name), raw)
                self.assertEqual(loose.read_bytes(), originals[path])

    def test_conflicting_last_entry_rejects_before_any_write(self):
        _,assets=load_assets()
        for loose_conflict in (False,True):
            with self.subTest(loose=loose_conflict),tempfile.TemporaryDirectory() as directory:
                root=Path(directory)
                resources={r['resource']:original for r,original,_ in assets}
                if not loose_conflict:resources[assets[-1][0]['resource']]=b'unreviewed artwork'
                write_archive(root,resources)
                if loose_conflict:
                    path=root/assets[-1][0]['resource'];path.parent.mkdir(parents=True);path.write_bytes(b'unreviewed loose artwork')
                before={p.relative_to(root):p.read_bytes() for p in root.rglob('*') if p.is_file()}
                with self.assertRaisesRegex(ValueError,'Unexpected existing'):stage.stage(root)
                self.assertEqual(before,{p.relative_to(root):p.read_bytes() for p in root.rglob('*') if p.is_file()})


if __name__=='__main__':unittest.main()
