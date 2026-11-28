"""Actual-artifact regressions for the mapElem digest integrity stage.

The 1.4 Golden Armor opacity stage changes mapElem.prop.  QQTSection compares
that prop's MD5 with a 32-byte constant at VA 0x1005ED00 and aborts startup on
mismatch.  These tests use the real reviewed DLL/prop from a local client tree;
they never modify the installed client and never start the game.
"""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
SCRIPTS = ROOT / 'scripts'
SCRIPT = SCRIPTS / 'stage-mapelem-integrity.py'
sys.path.insert(0, str(SCRIPTS))


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


integrity = load('stage_mapelem_integrity', SCRIPT)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def md5_upper(data):
    return hashlib.md5(data).hexdigest().upper()


def client_candidates():
    candidates = []
    configured = os.environ.get('QQT_MAPELEM_INTEGRITY_CLIENT')
    if configured:
        candidates.append(Path(configured))
    # The independent test client observed for this task.  It is read-only and
    # is only used to obtain the reviewed inputs.
    candidates.append(Path('E:/QQ堂/游戏/QQTang-Test-Client/runtime/client-patched'))
    candidates.extend(sorted(ROOT.glob('release/*/runtime/client-patched')))
    unique = []
    for candidate in candidates:
        resolved = candidate.resolve()
        if resolved not in unique:
            unique.append(resolved)
    return unique


def discover_artifacts():
    source_dll = fixed_dll = product_prop = legacy_prop = None
    for client in client_candidates():
        dll_path = client / 'QQTSection.dll'
        if dll_path.is_file():
            data = dll_path.read_bytes()
            if sha256(data) == integrity.SOURCE_DLL_SHA256:
                source_dll = data
            elif sha256(data) == integrity.PRODUCT_DLL_SHA256:
                fixed_dll = data
        prop_path = client / 'object/mapElem/mapElem.prop'
        if prop_path.is_file():
            data = prop_path.read_bytes()
            identity = {'size': len(data), 'sha256': sha256(data), 'md5': md5_upper(data)}
            if identity == integrity.PRODUCT_PROP:
                product_prop = data
            elif identity == integrity.LEGACY_PROP:
                legacy_prop = data
    if product_prop is None:
        raise unittest.SkipTest(
            'No reviewed product mapElem.prop found; set QQT_MAPELEM_INTEGRITY_CLIENT '
            'to a runtime/client-patched tree')
    if source_dll is None:
        if fixed_dll is None:
            raise unittest.SkipTest('No reviewed QQTSection.dll found')
        # The product output differs from the source only in the 32-byte
        # constant; restore it in memory and require the exact source pin.
        source = bytearray(fixed_dll)
        layout = integrity.verify_layout(fixed_dll)
        start = layout['digest_offset']
        source[start:start + integrity.DIGEST_LENGTH] = integrity.LEGACY_PROP['md5'].encode('ascii')
        source_dll = bytes(source)
        if sha256(source_dll) != integrity.SOURCE_DLL_SHA256:
            raise unittest.SkipTest('The local QQTSection.dll is not a reviewed derivative')
    if fixed_dll is None:
        with tempfile.TemporaryDirectory(prefix='mapelem-integrity-fixed-') as directory:
            client = Path(directory)
            (client / 'object/mapElem').mkdir(parents=True)
            (client / 'QQTSection.dll').write_bytes(source_dll)
            (client / 'object/mapElem/mapElem.prop').write_bytes(product_prop)
            integrity.stage(client)
            fixed_dll = (client / 'QQTSection.dll').read_bytes()
        if sha256(fixed_dll) != integrity.PRODUCT_DLL_SHA256:
            raise unittest.SkipTest('The local product DLL does not match the reviewed pin')
    if legacy_prop is None:
        legacy_prop = legacy_from_product(product_prop)
    return source_dll, fixed_dll, product_prop, legacy_prop


def legacy_from_product(product):
    """Rebuild the original prop for negative tests; pins verify the result."""
    version, count = struct.unpack_from('<2I', product)
    if version != 2:
        raise unittest.SkipTest('Unexpected product prop version')
    records = []
    cursor = 8
    for _ in range(count):
        element, width, height = struct.unpack_from('<I2h', product, cursor)
        size = 24 + 4 * width * height
        records.append((element, cursor, size))
        cursor += size
    if cursor != len(product) or len(records) != count:
        raise unittest.SkipTest('Unexpected product prop layout')
    tail = records[-4:]
    if [item[0] for item in tail] != [3123, 3124, 3125, 3126] or any(item[2] != 28 for item in tail):
        raise unittest.SkipTest('The product prop lacks the reviewed opacity records')
    legacy = product[:4] + struct.pack('<I', count - 4) + product[8:tail[0][1]]
    identity = {'size': len(legacy), 'sha256': sha256(legacy), 'md5': md5_upper(legacy)}
    if identity != integrity.LEGACY_PROP:
        raise unittest.SkipTest('The derived original prop does not match the reviewed pin')
    return legacy


class MapElemIntegrityTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        (cls.source_dll, cls.fixed_dll, cls.product_prop,
         cls.legacy_prop) = discover_artifacts()

    def make_client(self, dll, prop):
        directory = tempfile.TemporaryDirectory(prefix='mapelem-integrity-')
        self.addCleanup(directory.cleanup)
        client = Path(directory.name)
        (client / 'object/mapElem').mkdir(parents=True)
        (client / 'QQTSection.dll').write_bytes(dll)
        (client / 'object/mapElem/mapElem.prop').write_bytes(prop)
        return client

    @staticmethod
    def snapshot(client):
        return {path.relative_to(client).as_posix(): (path.read_bytes(), path.stat().st_mtime_ns)
                for path in client.rglob('*') if path.is_file()}

    @staticmethod
    def run_cli(*arguments):
        # The child must print UTF-8 even when the local console code page is
        # GBK; otherwise the parent reader thread cannot decode the traceback.
        environment = dict(os.environ, PYTHONUTF8='1', PYTHONIOENCODING='utf-8')
        return subprocess.run([sys.executable, '-B', '-X', 'utf8', str(SCRIPT),
                               *map(str, arguments)],
                              capture_output=True, text=True, encoding='utf-8',
                              env=environment)

    def test_installed_broken_pairing_fails_and_check_writes_nothing(self):
        client = self.make_client(self.source_dll, self.product_prop)
        before = self.snapshot(client)
        with self.assertRaisesRegex(ValueError, 'not synchronised'):
            integrity.verify(client)
        result = self.run_cli('--client-root', client, '--check')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('not synchronised', result.stderr)
        self.assertEqual(before, self.snapshot(client))

    def test_stage_rewrites_only_the_32_byte_constant_and_check_passes(self):
        client = self.make_client(self.source_dll, self.product_prop)
        prop_before = (client / 'object/mapElem/mapElem.prop').read_bytes()
        receipt_path = client / 'runtime/patches/mapelem-integrity.json'
        receipt = integrity.stage(client, receipt_path)
        self.assertTrue(receipt['dll_written'])
        after = (client / 'QQTSection.dll').read_bytes()
        self.assertEqual(sha256(after), integrity.PRODUCT_DLL_SHA256)
        self.assertEqual((client / 'object/mapElem/mapElem.prop').read_bytes(), prop_before)
        layout = integrity.verify_layout(after)
        start = layout['digest_offset']
        changed = [offset for offset in range(len(self.source_dll))
                   if self.source_dll[offset] != after[offset]]
        self.assertTrue(changed)
        self.assertGreaterEqual(min(changed), start)
        self.assertLess(max(changed), start + integrity.DIGEST_LENGTH)
        self.assertLessEqual(len(changed), integrity.DIGEST_LENGTH)
        self.assertEqual(layout['digest'], integrity.PRODUCT_PROP['md5'])
        self.assertEqual(integrity.verify(client)['pairing'], 'product')
        saved = json.loads(receipt_path.read_text(encoding='utf-8'))
        self.assertEqual(saved['product_dll_sha256'], integrity.PRODUCT_DLL_SHA256)
        self.assertEqual(saved['prop_sha256'], integrity.PRODUCT_PROP['sha256'])
        self.assertEqual(saved['digest_bytes'], 32)
        self.assertTrue(saved['dll_written'])

    def test_check_is_read_only_and_staging_is_idempotent(self):
        client = self.make_client(self.source_dll, self.product_prop)
        integrity.stage(client)
        before = self.snapshot(client)
        self.assertEqual(integrity.verify(client)['writes'], 0)
        self.assertEqual(before, self.snapshot(client))
        receipt = integrity.stage(client)
        self.assertFalse(receipt['dll_written'])
        self.assertEqual(before, self.snapshot(client))

    def test_tampered_or_truncated_prop_is_rejected_without_writing(self):
        for name, prop in (
            ('flipped', self.product_prop[:-1] + bytes([self.product_prop[-1] ^ 1])),
            ('truncated', self.product_prop[:-1]),
            ('extended', self.product_prop + b'\0'),
        ):
            with self.subTest(name=name):
                client = self.make_client(self.fixed_dll, prop)
                before = self.snapshot(client)
                with self.assertRaisesRegex(ValueError, 'mapElem.prop'):
                    integrity.verify(client)
                with self.assertRaisesRegex(ValueError, 'mapElem.prop'):
                    integrity.stage(client)
                self.assertEqual(before, self.snapshot(client))

    def test_arbitrary_dll_code_byte_and_unknown_dll_are_rejected(self):
        tampered = bytearray(self.fixed_dll)
        code_offset = integrity.va_offset(
            self.fixed_dll, integrity.pe_layout(self.fixed_dll), 0x1000C300, 1, 'code')
        tampered[code_offset] ^= 1  # ordinary .text byte, away from pinned signatures
        for name, dll in (('code-byte', bytes(tampered)), ('short', b'MZ' + b'\0' * 62),
                          ('zeroes', bytes(integrity.PRODUCT_DLL_SIZE))):
            with self.subTest(name=name):
                client = self.make_client(dll, self.product_prop)
                before = self.snapshot(client)
                with self.assertRaises(ValueError):
                    integrity.verify(client)
                with self.assertRaises(ValueError):
                    integrity.stage(client)
                self.assertEqual(before, self.snapshot(client))

    def test_layout_rejects_pointer_nul_call_thunk_message_truncation_and_bounds(self):
        layout = integrity.verify_layout(self.fixed_dll)
        digest = layout['digest_offset']
        pointer = layout['pointer_offset']
        call = integrity.va_offset(self.fixed_dll, layout, integrity.CALL_VA,
                                   len(integrity.CALL_SIGNATURE), 'call')
        thunk = integrity.va_offset(self.fixed_dll, layout, integrity.MD5_THUNK_VA,
                                    len(integrity.MD5_THUNK_SIGNATURE), 'thunk')
        message = integrity.va_offset(self.fixed_dll, layout, integrity.FAILURE_MESSAGE_VA,
                                      len(integrity.FAILURE_MESSAGE) + 1, 'message')
        cases = []
        data = bytearray(self.fixed_dll)
        struct.pack_into('<I', data, pointer, integrity.DIGEST_VA + 0x20)
        cases.append(('pointer', bytes(data), 'digest pointer'))
        data = bytearray(self.fixed_dll)
        data[digest + integrity.DIGEST_LENGTH] = ord('X')
        cases.append(('constant-nul', bytes(data), 'NUL'))
        data = bytearray(self.fixed_dll)
        data[call] ^= 1
        cases.append(('call', bytes(data), 'startup digest'))
        data = bytearray(self.fixed_dll)
        data[thunk + 1] ^= 1
        cases.append(('thunk', bytes(data), 'MD5 thunk'))
        data = bytearray(self.fixed_dll)
        data[message] ^= 1
        cases.append(('message', bytes(data), 'failure message'))
        for name, data, text in cases:
            with self.subTest(name=name):
                with self.assertRaisesRegex(ValueError, text):
                    integrity.verify_layout(data)
        with self.assertRaises(ValueError):
            integrity.verify_layout(self.fixed_dll[:digest + 16])
        with self.assertRaises(ValueError):
            integrity.verify_layout(self.fixed_dll[:0x100])
        with self.assertRaisesRegex(ValueError, 'outside all PE sections'):
            integrity.va_offset(self.fixed_dll, layout, 0x10800000, 4, 'out of bounds')
        section = next(item for item in layout['sections']
                       if item['virtual_address'] <= integrity.DIGEST_VA - integrity.IMAGE_BASE <
                       item['virtual_address'] + max(item['virtual_size'], item['raw_size']))
        data = bytearray(self.fixed_dll)
        struct.pack_into('<I', data, section['header_offset'] + 16, 0x10)
        with self.assertRaisesRegex(ValueError, 'not backed|exceeds'):
            integrity.verify_layout(bytes(data))

    def test_original_pairing_requires_the_explicit_legacy_baseline(self):
        legacy_client = self.make_client(self.source_dll, self.legacy_prop)
        with self.assertRaisesRegex(ValueError, 'mapElem.prop'):
            integrity.verify(legacy_client)
        self.assertEqual(integrity.verify(legacy_client, legacy_baseline=True)['pairing'],
                         'legacy_baseline')
        self.assertEqual(self.run_cli('--client-root', legacy_client, '--check',
                                      '--legacy-baseline').returncode, 0)
        # Staging must never accept the original prop, and the default check
        # must never accept the original pairing.
        before = self.snapshot(legacy_client)
        with self.assertRaisesRegex(ValueError, 'mapElem.prop'):
            integrity.stage(legacy_client)
        self.assertEqual(before, self.snapshot(legacy_client))
        # New product prop with the unsynchronised source DLL is exactly the
        # current 1.4 failure; legacy mode must not hide it either.
        broken = self.make_client(self.source_dll, self.product_prop)
        with self.assertRaisesRegex(ValueError, 'mapElem.prop'):
            integrity.verify(broken, legacy_baseline=True)
        # A synchronised DLL must not be accepted with the original prop.
        fixed_legacy = self.make_client(self.fixed_dll, self.legacy_prop)
        with self.assertRaisesRegex(ValueError, 'source QQTSection.dll'):
            integrity.verify(fixed_legacy, legacy_baseline=True)

    def test_receipt_and_legacy_flags_are_stage_only(self):
        client = self.make_client(self.source_dll, self.product_prop)
        receipt = client / 'receipt.json'
        with self.assertRaises(SystemExit):
            integrity.main(['--client-root', str(client), '--check', '--receipt', str(receipt)])
        with self.assertRaises(SystemExit):
            integrity.main(['--client-root', str(client), '--legacy-baseline'])
        self.assertFalse(receipt.exists())
        self.assertEqual(integrity.main(['--client-root', str(client), '--receipt', str(receipt)]), 0)
        self.assertTrue(receipt.is_file())
        self.assertTrue(json.loads(receipt.read_text(encoding='utf-8'))['dll_written'])

    def test_player_client_gate_uses_the_actual_pairing(self):
        verifier = load('mapelem_verify_player_client', SCRIPTS / 'verify-player-client.py')
        fixed = self.make_client(self.fixed_dll, self.product_prop)
        result = verifier.verify_mapelem_integrity(fixed)
        self.assertEqual(result['pairing'], 'product')
        self.assertEqual(result['dll_sha256'], integrity.PRODUCT_DLL_SHA256)
        broken = self.make_client(self.source_dll, self.product_prop)
        with self.assertRaisesRegex(ValueError, 'not synchronised'):
            verifier.verify_mapelem_integrity(broken)


if __name__ == '__main__':
    unittest.main()
