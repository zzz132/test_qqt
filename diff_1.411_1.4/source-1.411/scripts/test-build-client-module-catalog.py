import importlib.util
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('catalog_builder', Path(__file__).with_name('build-client-module-catalog.py'))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class CatalogTests(unittest.TestCase):
    def test_pinned_and_compiled_identities_remain_required(self):
        with tempfile.TemporaryDirectory() as folder:
            client = Path(folder)
            records, proof = [], {}
            for name in sorted(m.GENERATED | {'Core.dll'}):
                path = client / name
                path.write_bytes(b'original')
                row = dict(path=name, size=path.stat().st_size, sha256=m.digest(path), optional_archive=False)
                records.append(row)
                if name in m.GENERATED:
                    path.write_bytes(b'new reviewed compile')
                    proof[name] = dict(size=path.stat().st_size, sha256=m.digest(path))
            bound = m.bind(client, records, proof)
            for row in bound:
                if row['path'] in m.GENERATED:
                    self.assertEqual(row['sha256'], proof[row['path']]['sha256'])
            (client / 'd3d8.dll').write_bytes(b'tampered after compile')
            with self.assertRaisesRegex(ValueError, 'Compiled module changed'):
                m.bind(client, records, proof)
            (client / 'd3d8.dll').write_bytes(b'new reviewed compile')
            (client / 'Core.dll').write_bytes(b'replaced pinned module')
            with self.assertRaisesRegex(ValueError, 'Pinned module changed'):
                m.bind(client, records, proof)

    def test_cannot_enroll_an_extra_module(self):
        with self.assertRaisesRegex(ValueError, 'exactly the four'):
            m.bind(Path('.'), [], {'injected.dll': {'size': 1, 'sha256': '00'}})


if __name__ == '__main__':
    unittest.main()
