"""Release-gate regressions; no installed client or full package is required."""
import importlib.util
import hashlib
import json
import struct
from pathlib import Path
import tempfile
import unittest
import contextlib
import io


ROOT = Path(__file__).resolve().parents[1]


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


verifier = load('verify_player_client', ROOT / 'scripts/verify-player-client.py')
patch = load('selfharm_fixture', ROOT / 'deployment/9yue15/runtime/patches/client-adventure-selfharm.py')


def client_fixture():
    # Only the inspected hooks and cave bytes are needed for this static gate.
    # This is deliberately not a copy of the proprietary Client.exe.
    data = bytearray(patch.CAVE_C_VA - patch.IMAGE_BASE + len(patch.cave_c()))
    for site, size, cave, body in (
        (patch.A_PATCH_VA, patch.A_LEN, patch.CAVE_VA, patch.cave_a()),
        (patch.B_PATCH_VA, patch.B_LEN, patch.CAVE_B_VA, patch.cave_b()),
        (patch.C_PATCH_VA, patch.C_LEN, patch.CAVE_C_VA, patch.cave_c()),
    ):
        offset = site - patch.IMAGE_BASE
        data[offset:offset + size] = patch.jmp32(site, cave) + b'\x90' * (size - 5)
        offset = cave - patch.IMAGE_BASE
        data[offset:offset + len(body)] = body
    return data


class NetdiagReleaseGateTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.directory = self.root / 'tools/netdiag'
        self.directory.mkdir(parents=True)
        self.source = 'a' * 40
        self.version = '1.3.0.0'
        self.reader = self.pe(b'reader')
        self.helper_hash = hashlib.sha256(self.reader).hexdigest()
        for name in verifier.NETDIAG_FILES:
            data = (self.reader if name == 'qqt-socket-observation-read.exe' else
                    self.pe((self.helper_hash + self.source).encode('ascii')) if name.endswith('.exe') else
                    ('public fixture: ' + name).encode('utf-8'))
            (self.directory / name).write_bytes(data)
        self.receipt = {'schema_version': 1, 'source_revision': self.source, 'version': self.version,
                        'helper_sha256': self.helper_hash}
        self.refresh_receipt()

    @staticmethod
    def pe(payload, machine=0x14c):
        data = bytearray(128)
        data[:2] = b'MZ'
        struct.pack_into('<I', data, 0x3c, 64)
        data[64:68] = b'PE\0\0'
        struct.pack_into('<H', data, 68, machine)
        return bytes(data) + payload

    def refresh_receipt(self):
        self.receipt['files'] = {name: {'size': (self.directory / name).stat().st_size,
            'sha256': hashlib.sha256((self.directory / name).read_bytes()).hexdigest()}
            for name in verifier.NETDIAG_FILES}
        self.save_receipt()

    def save_receipt(self):
        (self.directory / 'netdiag-build.json').write_text(json.dumps(self.receipt), encoding='utf-8')

    def verify(self):
        verifier.verify_required_files(self.root, verifier.NETDIAG_REQUIRED)
        return verifier.verify_netdiag(self.root, self.source, self.version)

    def test_complete_current_tools_pass_without_writes(self):
        before = {p.name: p.read_bytes() for p in self.directory.iterdir()}
        self.assertTrue(self.verify()['reader_bound'])
        self.assertEqual(before, {p.name: p.read_bytes() for p in self.directory.iterdir()})

    def test_every_required_file_is_enforced(self):
        for name in verifier.NETDIAG_REQUIRED:
            with self.subTest(name=name):
                path = self.root / name
                content = path.read_bytes()
                path.unlink()
                with self.assertRaisesRegex(ValueError, 'Missing required client file'):
                    self.verify()
                path.write_bytes(content)

    def test_stale_source_and_version_fail(self):
        for key, value in (('source_revision', 'b' * 40), ('version', '0.0.1')):
            with self.subTest(key=key):
                original = self.receipt[key]
                self.receipt[key] = value
                self.save_receipt()
                with self.assertRaisesRegex(ValueError, 'source/version differs'):
                    self.verify()
                self.receipt[key] = original

    def test_modified_file_fails(self):
        (self.directory / '启动诊断工具.cmd').write_bytes(b'modified')
        with self.assertRaisesRegex(ValueError, 'Diagnostic file mismatch'):
            self.verify()

    def test_rebuilt_receipt_cannot_hide_replaced_reader(self):
        (self.directory / 'qqt-socket-observation-read.exe').write_bytes(self.pe(b'other reader'))
        self.refresh_receipt()
        with self.assertRaisesRegex(ValueError, 'not bound'):
            self.verify()

    def test_unbound_executable_fails(self):
        for payload in (self.source.encode('ascii'), self.helper_hash.encode('ascii')):
            (self.directory / 'qqt-netdiag.exe').write_bytes(self.pe(payload))
            self.refresh_receipt()
            with self.assertRaisesRegex(ValueError, 'not bound'):
                self.verify()

    def test_wrong_architecture_and_truncated_executable_fail(self):
        for data in (self.pe(b'wrong architecture', 0x8664), b'MZ', b'MZ' + b'\xff' * 66):
            (self.directory / 'qqt-netdiag.exe').write_bytes(data)
            self.refresh_receipt()
            with self.assertRaisesRegex(ValueError, 'Windows x86'):
                self.verify()

    def test_unexpected_receipt_path_fails(self):
        self.receipt['files']['../../outside'] = {'size': 1, 'sha256': '0' * 64}
        self.save_receipt()
        with self.assertRaisesRegex(ValueError, 'missing or unexpected'):
            self.verify()


class StartupCGReleaseGateTests(unittest.TestCase):
    def test_empty_marker_is_accepted_but_other_empty_files_fail(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            name = 'runtime/client-patched/playCG'
            path = root / name
            path.parent.mkdir(parents=True)
            path.touch()
            verifier.verify_required_files(root, [name])
            for other in ('runtime/client-patched/Core.dll',
                          'runtime/client-patched/subdir/playCG'):
                target = root / other
                target.parent.mkdir(parents=True, exist_ok=True)
                target.touch()
                with self.assertRaisesRegex(ValueError, 'Empty required client file'):
                    verifier.verify_required_files(root, [name, other])

    def test_missing_marker_and_directory_are_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            name = 'runtime/client-patched/playCG'
            for create_directory in (False, True):
                if create_directory:
                    (root / name).mkdir(parents=True)
                with self.assertRaisesRegex(ValueError, 'Missing required client file'):
                    verifier.verify_required_files(root, [name])


class WindowTitleReleaseGateTests(unittest.TestCase):
    def test_old_title_rejected_even_with_current_installer_version(self):
        with tempfile.TemporaryDirectory() as directory:
            client = Path(directory)
            module = client / 'qqtfeatures.pyd'
            module.write_bytes(('堂屿旧梦v1.2' + '\0').encode('utf-16-le'))
            with self.assertRaisesRegex(ValueError, 'Native window title'):
                verifier.verify_window_title(client)
            version = (ROOT / 'VERSION').read_text('utf-8').strip()
            title = '堂屿旧梦v' + version.removesuffix('.0').removesuffix('.0')
            module.write_bytes((title + '\0').encode('utf-16-le'))
            self.assertEqual(verifier.verify_window_title(client)['window_title'], title)


class PracticeReleaseGateTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.client = Path(directory.name)
        self.features = b'QPR1\0' + 'qqt-practice-rules.exe'.encode('utf-16-le')
        (self.client / 'qqtfeatures.pyd').write_bytes(self.features)
        (self.client / 'qqt-practice-rules.exe').write_bytes(b'helper fixture')
        (self.client / 'Client.exe').write_bytes(client_fixture())

    def test_current_runtime_passes_without_writes(self):
        before = {path.name: path.read_bytes() for path in self.client.iterdir()}
        self.assertEqual(verifier.verify_practice_runtime(self.client),
                         {'recipe_protocol': 'QPR1', 'selfharm_caves_current': True})
        self.assertEqual(before, {path.name: path.read_bytes() for path in self.client.iterdir()})

    def test_missing_or_empty_recipe_helper_fails(self):
        helper = self.client / 'qqt-practice-rules.exe'
        for missing in (True, False):
            with self.subTest(missing=missing):
                if missing:
                    helper.unlink()
                else:
                    helper.write_bytes(b'')
                with self.assertRaisesRegex(ValueError, 'qqt-practice-rules.exe'):
                    verifier.verify_practice_runtime(self.client)

    def test_legacy_features_and_incomplete_interface_fail(self):
        for features in (b'legacy feature module', b'QPR1',
                         'qqt-practice-rules.exe'.encode('utf-16-le')):
            with self.subTest(features=features):
                (self.client / 'qqtfeatures.pyd').write_bytes(features)
                with self.assertRaisesRegex(ValueError, 'QPR1'):
                    verifier.verify_practice_runtime(self.client)

    def test_old_mov_cave_fails_even_with_all_hooks_installed(self):
        data = client_fixture()
        old_b = bytes.fromhex(
            '8bcee848aaf8ff84c00f8471c8fdff8b83f0ecffff8b80a44e00008b4008'
            '83f80c75153bb324380000750d3bb3303800007405e948c8fdffe90dc6fdff')
        offset = patch.CAVE_B_VA - patch.IMAGE_BASE
        data[offset:offset + len(patch.cave_b())] = old_b + b'\xCC' * (len(patch.cave_b()) - len(old_b))
        self.assertTrue(patch.is_patched(data) and patch.is_patched_b(data) and patch.is_patched_c(data))
        self.assertFalse(patch.has_current_caves(data))
        (self.client / 'Client.exe').write_bytes(data)
        with self.assertRaisesRegex(ValueError, 'cave B LEA fix'):
            verifier.verify_practice_runtime(self.client)

    def test_current_caves_with_missing_hook_fail(self):
        for site in (patch.A_PATCH_VA, patch.B_PATCH_VA, patch.C_PATCH_VA):
            with self.subTest(site=hex(site)):
                data = client_fixture()
                data[site - patch.IMAGE_BASE] = 0x90
                self.assertTrue(patch.has_current_caves(data))
                (self.client / 'Client.exe').write_bytes(data)
                with self.assertRaisesRegex(ValueError, 'hooks/caves'):
                    verifier.verify_practice_runtime(self.client)

    def test_truncated_client_has_actionable_failure(self):
        (self.client / 'Client.exe').write_bytes(b'MZ')
        with self.assertRaisesRegex(ValueError, 'hooks/caves'):
            verifier.verify_practice_runtime(self.client)


class AdventureReleaseGateTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.audit = load('adventure_gate_fixture', ROOT / 'scripts/audit-adventure-six.py')
        cls.baseline = (ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes()
        data = cls.audit.module('client-bubble-selfexplode').transform(cls.baseline)
        data = cls.audit.module('client-region-wall21').transform(data, True)
        with tempfile.TemporaryDirectory() as directory, contextlib.redirect_stdout(io.StringIO()):
            path = Path(directory) / 'Client.exe'
            path.write_bytes(data)
            cls.audit.module('client-trap-selfauthority').apply(path)
            patch.cmd_apply(str(path), create_backup=False)
            cls.patched, _ = cls.audit.module('client-monster-smooth').transform(path.read_bytes(), True)

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.client = Path(directory.name)
        (self.client / 'Client.exe').write_bytes(self.patched)
        digest = hashlib.sha256(self.patched[0x222900:0x223100]).hexdigest().encode('ascii')
        (self.client / 'qqtfeatures.pyd').write_bytes(b'fixture\0real_secondary_status\0' + digest + b'\0')

    def test_complete_payloads_and_compatible_native_routes_pass_read_only(self):
        before = (self.client / 'Client.exe').read_bytes()
        result = verifier.verify_adventure_runtime(self.client)
        self.assertTrue(all(result['client_patch_checks'].values()))
        self.assertTrue(result['route_hook_sites_compatible'])
        self.assertEqual((self.client / 'Client.exe').read_bytes(), before)

    def test_formal_release_omission_is_rejected(self):
        data, _ = self.audit.module('client-monster-smooth').transform(self.patched, False)
        (self.client / 'Client.exe').write_bytes(data)
        with self.assertRaisesRegex(ValueError, '6_legacy_monster_30px'):
            verifier.verify_adventure_runtime(self.client)

    def test_old_native_module_with_new_keyboard_timer_is_rejected(self):
        # The former release gate accepted this pair because both the bubble
        # patch and the route export existed, although the native plan failed.
        old_cave_hash = b'1433533355ef4856ca21678a8c1e3f6779a19882f16562dc13ba62a7ebea21d1'
        (self.client / 'qqtfeatures.pyd').write_bytes(b'real_secondary_status\0' + old_cave_hash + b'\0')
        with self.assertRaisesRegex(ValueError, 'bubble timer layout'):
            verifier.verify_adventure_runtime(self.client)

    def test_old_crashing_smooth_payload_is_rejected(self):
        smooth = self.audit.module('client-monster-smooth')
        data = bytearray(self.patched)
        data[0x223200:0x223200 + len(smooth.LEGACY_RW_PAYLOAD)] = smooth.LEGACY_RW_PAYLOAD
        (self.client / 'Client.exe').write_bytes(data)
        with self.assertRaisesRegex(ValueError, '6_legacy_monster_30px'):
            verifier.verify_adventure_runtime(self.client)

    def test_missing_or_corrupt_each_required_hook_is_rejected(self):
        for address in (0x43E461, 0x5CDD87, 0x5B0A7E, 0x610D89, 0x606F28, 0x5F39B0, 0x5F974D,
                        0x601CF7, 0x601D33, 0x602043, 0x5FED61, 0x606E6A, 0x6001A8):
            with self.subTest(address=hex(address)):
                data = bytearray(self.patched)
                data[address - 0x400000] ^= 1
                (self.client / 'Client.exe').write_bytes(data)
                with self.assertRaises(ValueError):
                    verifier.verify_adventure_runtime(self.client)

    def test_route_collision_or_non_predictor_module_is_rejected(self):
        for address in (0x5D0A54, 0x5ABFB7):
            with self.subTest(address=hex(address)):
                data = bytearray(self.patched)
                data[address - 0x400000 + 1] ^= 1
                (self.client / 'Client.exe').write_bytes(data)
                with self.assertRaisesRegex(ValueError, 'route hook'):
                    verifier.verify_adventure_runtime(self.client)
        (self.client / 'Client.exe').write_bytes(self.patched)
        (self.client / 'qqtfeatures.pyd').write_bytes(b'old default module')
        with self.assertRaisesRegex(ValueError, 'real-secondary'):
            verifier.verify_adventure_runtime(self.client)

    def test_evidence_cannot_hide_omitted_patches_or_stale_binary(self):
        def evidence():
            return {'client_sha256': 'f' * 64, 'patches': [
                {'name': name, 'status': 'applied_and_signature_verified'}
                for name in sorted(verifier.ADVENTURE_PATCH_NAMES)]}
        verifier.verify_gameplay_evidence(evidence(), 'f' * 64)
        for name in verifier.ADVENTURE_PATCH_NAMES:
            current = evidence()
            current['patches'] = [row for row in current['patches'] if row['name'] != name]
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, 'Missing required'):
                verifier.verify_gameplay_evidence(current, 'f' * 64)
        with self.assertRaisesRegex(ValueError, 'stale executable'):
            verifier.verify_gameplay_evidence(evidence(), 'e' * 64)
        current = evidence()
        current['patches'].append(current['patches'][0])
        with self.assertRaisesRegex(ValueError, 'Duplicate'):
            verifier.verify_gameplay_evidence(current, 'f' * 64)
        current = evidence()
        current['patches'][0]['status'] = 'not_applied'
        with self.assertRaisesRegex(ValueError, 'Unverified'):
            verifier.verify_gameplay_evidence(current, 'f' * 64)


class MergedHDReleaseGateTests(unittest.TestCase):
    def test_starfleece_planes_are_required(self):
        from original_pet_archives import read_resource

        planes = verifier.hd_index_records(read_resource('starfleece', 'feline-index-140.bin'))
        self.assertTrue(planes)
        self.assertTrue(planes <= verifier.builtin_hd_records())

    def test_authored_event_planes_are_required(self):
        # The installer merges these packs. The release gate must
        # require them as well as pets, badges and event controls.
        import json
        import zipfile
        packs = json.loads((ROOT / 'internal/game/authoreditemassets/manifest.json').read_text('utf-8'))
        self.assertEqual({p['item_id'] for p in packs}, set(range(32001, 32739)) |
                         set(range(31000, 31358)) | set(range(32990, 33000)) | set(range(34000, 34014)))
        builtin = verifier.builtin_hd_records()
        for pack in packs:
            with self.subTest(item=pack['item_id']):
                with zipfile.ZipFile(ROOT / 'build-assets/resource-cache/item-zips' / pack['archive']) as stream:
                    expected = verifier.hd_index_records(stream.read('payload/HDIndex.bin'))
                self.assertTrue(expected)
                self.assertTrue(expected <= builtin)

    def test_authored_archive_and_index_tampering_rejected(self):
        import json
        import zipfile
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            archive = root / 'build-assets/resource-cache/item-zips/test.zip'
            archive.parent.mkdir(parents=True)
            data = b'QQTHDIM1' + struct.pack('<I', 0)
            with zipfile.ZipFile(archive, 'w') as stream:
                stream.writestr('payload/HDIndex.bin', data)
            manifest = root / 'internal/game/authoreditemassets/manifest.json'
            manifest.parent.mkdir(parents=True)
            row = {'archive': 'test.zip', 'sha256': hashlib.sha256(archive.read_bytes()).hexdigest(),
                   'files': {'HDIndex.bin': hashlib.sha256(data).hexdigest()}}
            manifest.write_text(json.dumps([row]), encoding='utf-8')
            self.assertEqual(verifier.authored_hd_records(root), set())
            row['files']['HDIndex.bin'] = '0' * 64
            manifest.write_text(json.dumps([row]), encoding='utf-8')
            with self.assertRaisesRegex(ValueError, 'Authored HD index checksum'):
                verifier.authored_hd_records(root)
            row['sha256'] = '0' * 64
            manifest.write_text(json.dumps([row]), encoding='utf-8')
            with self.assertRaisesRegex(ValueError, 'Authored archive checksum'):
                verifier.authored_hd_records(root)
            row['archive'] = '../outside.zip'
            manifest.write_text(json.dumps([row]), encoding='utf-8')
            with self.assertRaisesRegex(ValueError, 'Unsafe authored archive'):
                verifier.authored_hd_records(root)

    def test_embedded_staff_badges_are_required_by_release_gate(self):
        staff = verifier.hd_index_records((ROOT /
            'internal/game/staffbadges/resources/res/qqt-hd/index.bin').read_bytes())
        manifest = json.loads((ROOT / 'internal/game/staffbadges/resources/manifest.json').read_text('utf-8'))
        self.assertEqual(set(manifest['roles']), {'admin', 'patrol', 'streamer', 'referee', 'captain'})
        self.assertEqual(len(staff), 5)
        self.assertTrue(staff <= verifier.builtin_hd_records())

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.client = Path(directory.name)
        self.pixels = self.client / 'res/qqt-hd/pixels'
        self.pixels.mkdir(parents=True)
        self.records = []
        for seed in (10, 20):
            blob = b'QTHDPIX1' + struct.pack('<2I', 4, 4) + bytes([seed]) * 64
            digest = hashlib.sha256(blob).hexdigest()
            (self.pixels / (digest + '.bin')).write_bytes(blob)
            self.records.append(bytes([seed]) * 32 + struct.pack('<4I', 2, 2, 4, 4) + bytes.fromhex(digest))
        ui = self.records[0]
        original = b'QQTHDIM1' + struct.pack('<I', 1) + ui
        digest = hashlib.sha256(original).hexdigest()
        self.reviewed = {'frames': [dict(source_key=ui[:32].hex(), logical_size=[2, 2],
                         physical_size=[4, 4], hd_file_sha256=ui[48:].hex())], 'index_sha256': digest}
        self.evidence = {'index_sha256': digest, 'index_records': 1,
                         'files': {'res/qqt-hd/index.bin': digest}}
        self.write_index(self.records)

    def write_index(self, records):
        (self.client / 'res/qqt-hd/index.bin').write_bytes(
            b'QQTHDIM1' + struct.pack('<I', len(records)) + b''.join(records))

    def verify(self):
        return verifier.verify_merged_hd(self.client, self.evidence, self.reviewed, {self.records[1]})

    def test_ui_and_builtin_union_passes_without_replacing_original_evidence(self):
        original = self.evidence['index_sha256']
        self.assertEqual(self.verify(), {'combined_index_records': 2, 'combined_pixel_files': 2})
        self.assertEqual(self.evidence['index_sha256'], original)

    def test_missing_unknown_or_changed_plane_fails(self):
        altered = bytearray(self.records[0])
        altered[-1] ^= 1
        for records in ([self.records[0]], [self.records[1]],
                        self.records + [b'x' * 80], [bytes(altered), self.records[1]]):
            with self.subTest(records=len(records)):
                self.write_index(records)
                with self.assertRaisesRegex(ValueError, 'Merged HD index differs'):
                    self.verify()

    def test_duplicate_source_key_fails(self):
        self.write_index(self.records + [self.records[0]])
        with self.assertRaisesRegex(ValueError, 'Duplicate HD'):
            self.verify()

    def test_corrupt_builtin_pixels_and_unreferenced_pixels_fail(self):
        path = self.pixels / (self.records[1][48:].hex() + '.bin')
        original = path.read_bytes()
        path.write_bytes(original[:-1])
        with self.assertRaisesRegex(ValueError, 'checksum/size'):
            self.verify()
        path.write_bytes(original)
        (self.pixels / 'unreferenced.bin').write_bytes(b'extra')
        with self.assertRaisesRegex(ValueError, 'Unexpected merged'):
            self.verify()

    def test_original_evidence_cannot_be_replaced_by_merged_hash(self):
        self.evidence['index_sha256'] = hashlib.sha256((self.client / 'res/qqt-hd/index.bin').read_bytes()).hexdigest()
        with self.assertRaisesRegex(ValueError, 'Original UI index'):
            self.verify()

    def test_retired_splash_has_no_optional_exception_in_reviewed_evidence(self):
        retired = (bytes.fromhex('7a16dcd1a9c55af61937ff52910851ece812bafa1ed3c92819a075d037ea9500') +
                   struct.pack('<4I', 800, 600, 1600, 1200) +
                   bytes.fromhex('a50df2cfe41553e0abfecaf7df5a4b19ad4f8057cae967644d20ff1f86e9b608'))
        self.reviewed['frames'].append(dict(source_key=retired[:32].hex(), logical_size=[800, 600],
            physical_size=[1600, 1200], hd_file_sha256=retired[48:].hex()))
        original = b'QQTHDIM1' + struct.pack('<I', 2) + b''.join(sorted([self.records[0], retired]))
        digest = hashlib.sha256(original).hexdigest()
        self.reviewed['index_sha256'] = digest
        self.evidence.update(index_sha256=digest, index_records=2)
        self.evidence['files']['res/qqt-hd/index.bin'] = digest
        with self.assertRaisesRegex(ValueError, 'Retired login art in reviewed'):
            self.verify()
        self.write_index(self.records + [retired])
        with self.assertRaisesRegex(ValueError, 'Retired login art remains in HD index'):
            self.verify()


class SettlementWalletReleaseGateTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.client = Path(directory.name)
        self.data = bytearray((ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes())
        import sys
        old_path = list(sys.path)
        sys.path.insert(0, str(ROOT / 'build-assets/pytools'))
        try:
            import pefile
            with pefile.PE(data=bytes(self.data), fast_load=True) as image:
                self.offsets = {rva: image.get_offset_from_rva(rva)
                                for rva in (0x1A2D53, 0x1A2D6D, 0x1A2D8A,
                                            0x1A2D98, 0x1A2D9B)}
        finally:
            sys.path[:] = old_path
        at = self.offsets[0x1A2D98]
        self.assertEqual(self.data[at:at+3], bytes.fromhex('ff504c'))
        self.data[at:at+3] = bytes.fromhex('83c404')
        self.write()

    def write(self):
        (self.client / 'Client.exe').write_bytes(self.data)
        digest = hashlib.sha256(self.data).hexdigest()
        self.evidence = dict(path='runtime/client-patched/Client.exe',
                             metadata_path='runtime/client-patched/Client.tp-free.json',
                             hook_rva='0x1A2D98', after_sha256=digest,
                             metadata_sha256=digest)
        import json
        (self.client / 'Client.tp-free.json').write_text(
            json.dumps({'sha256': digest}), encoding='utf-8')

    def test_final_payload_receipt_and_metadata_pass_read_only(self):
        before = {p.name: p.read_bytes() for p in self.client.iterdir()}
        self.assertEqual(verifier.verify_settlement_wallet(self.client, self.evidence)
                         ['final_client_sha256'], hashlib.sha256(self.data).hexdigest())
        self.assertEqual(before, {p.name: p.read_bytes() for p in self.client.iterdir()})

    def test_original_addition_fails_even_with_current_manifest_and_receipt(self):
        at = self.offsets[0x1A2D98]
        self.data[at:at+3] = bytes.fromhex('ff504c')
        self.write()
        with self.assertRaisesRegex(ValueError, 'dispatch/continuation'):
            verifier.verify_settlement_wallet(self.client, self.evidence)

    def test_changed_continuation_is_not_accepted_as_a_three_byte_patch(self):
        for rva in (0x1A2D53, 0x1A2D6D, 0x1A2D8A, 0x1A2D9B):
            with self.subTest(rva=hex(rva)):
                self.data[self.offsets[rva]] ^= 1
                self.write()
                with self.assertRaisesRegex(ValueError, 'dispatch/continuation'):
                    verifier.verify_settlement_wallet(self.client, self.evidence)
                self.data[self.offsets[rva]] ^= 1

    def test_intermediate_receipt_and_nonrelocatable_paths_fail(self):
        for key, value in (('after_sha256', 'f'*64), ('metadata_sha256', 'f'*64),
                           ('path', 'C:/builder/Client.exe'),
                           ('metadata_path', 'C:/builder/Client.tp-free.json'),
                           ('hook_rva', '0x1A2D99')):
            with self.subTest(key=key):
                evidence = dict(self.evidence, **{key: value})
                with self.assertRaisesRegex(ValueError, 'final Client.exe'):
                    verifier.verify_settlement_wallet(self.client, evidence)

    def test_stale_launcher_metadata_is_rejected(self):
        (self.client / 'Client.tp-free.json').write_text(
            '{"sha256":"' + 'f'*64 + '"}', encoding='utf-8')
        with self.assertRaisesRegex(ValueError, 'TP-free metadata'):
            verifier.verify_settlement_wallet(self.client, self.evidence)


if __name__ == '__main__':
    unittest.main()
