"""Reject revival of retired login art at each resource boundary."""
from pathlib import Path
import struct
import tempfile
import unittest
import retired_login_art as retired


class RetirementTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)

    def write(self, relative, data):
        path = self.root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        return path

    def test_each_legacy_path_retargets_to_current_art(self):
        for path in retired.RETIRED:
            for value in (path, path.upper().replace('/', '\\')):
                result = retired.replace_resource(value.encode()).decode().replace('\\', '/')
                expected = 'background' if '/bg/' in path else 'brand'
                self.assertEqual(result, 'object/ui/login/qqt_native_' + expected + '.img')
        for value in (b'other.img', b'non-ascii-\xff', b'object/ui/login/qqt_native_brand.img'):
            self.assertEqual(retired.replace_resource(value), value)

    def test_all_three_copies_rejected_in_each_storage(self):
        for relative, (key, digest) in retired.RETIRED.items():
            cases = [
                (relative, b'old'),
                ('res/qqt-hd/pixels/' + digest + '.bin', b'orphan'),
                ('res/qqt-hd/index.bin', b'QQTHDIM1' + struct.pack('<I', 1) +
                 bytes.fromhex(key) + struct.pack('<4I', 1, 1, 2, 2) + bytes.fromhex(digest)),
            ]
            name = relative.upper().replace('/', '\\').encode()
            row = struct.pack('<H', len(name)) + name + struct.pack('<4I', 0, 0, 0, 0)
            cases.append(('data/object.idx', struct.pack('<4I', 100, 1, 16, len(row)) + row))
            for target, data in cases:
                with self.subTest(resource=relative, storage=target):
                    file = self.write(target, data)
                    with self.assertRaisesRegex(ValueError, 'Retired login'):
                        retired.check_absent(self.root)
                    file.unlink()
                    retired.check_absent(self.root)

    def test_current_login_art_allowed(self):
        for name in ('background', 'brand', 'transparent'):
            self.write('object/ui/login/qqt_native_' + name + '.img', b'current')
        retired.check_absent(self.root)


if __name__ == '__main__':
    unittest.main()
