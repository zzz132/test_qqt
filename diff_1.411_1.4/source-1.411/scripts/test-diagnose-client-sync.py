"""Offline snapshot validation and real Windows read-only API control.

No game process, DLL initializer, network, or production server is run.
"""
import ctypes
import importlib.util
import os
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('diagnostic', Path(__file__).with_name('diagnose-client-sync.py'))
d = importlib.util.module_from_spec(spec)
spec.loader.exec_module(d)


class Fixture:
    def __init__(self):
        self.address, self.base = 0x20000, 0x10000000
        self.data = bytearray(0x30000)
        self.put(0, self.base + 0xd214)
        self.put(4, self.base + 0xd1ec)
        for i in range(8):
            p = d.PEER_BASE + i * d.PEER_STRIDE
            self.put(p, self.base + 0xd4f0)
            self.put(p + 0x460, 5)
            self.put(p + 0x464, 1000 + i)
            self.put(p + 0x468, i + 1)
            self.put(p + d.PENDING_COUNT, i)

    def put(self, offset, value):
        struct.pack_into('<I', self.data, offset, value)

    def read(self, address, size):
        offset = address - self.address
        if 0 <= offset and offset + size <= len(self.data):
            return bytes(self.data[offset:offset + size])
        return None


class SnapshotTests(unittest.TestCase):
    def test_counts_and_high_address_controller(self):
        f = Fixture()
        for address in (0x20000, 0x90000000):
            f.address = address
            peers = d.peer_counts(f.read, address, f.base)
            self.assertEqual([p['pending_send_records'] for p in peers], list(range(8)))
            self.assertTrue(all(p['active'] for p in peers))
            self.assertNotIn('uin', peers[0])

    def test_wrong_interface_or_peer_vtable_not_treated_as_a_queue(self):
        for offset in (0, 4, d.PEER_BASE, d.PEER_BASE + d.PEER_STRIDE):
            f = Fixture()
            f.put(offset, 1)
            self.assertIsNone(d.peer_counts(f.read, f.address, f.base))

    def test_invalid_count_is_unknown_not_loss(self):
        f = Fixture()
        f.put(d.PEER_BASE + d.PENDING_COUNT, 4097)
        peers = d.peer_counts(f.read, f.address, f.base)
        self.assertIsNone(peers[0]['pending_send_records'])
        self.assertEqual(peers[0]['status'], 'invalid_count')
        f.put(d.PEER_BASE + d.PENDING_COUNT, 4096)
        self.assertEqual(d.peer_counts(f.read, f.address, f.base)[0]['pending_send_records'], 4096)

    def test_room_change_during_read_does_not_emit_stale_count(self):
        f, reads = Fixture(), 0
        def read(address, size):
            nonlocal reads
            result = f.read(address, size)
            if address == f.address + d.PEER_BASE + 0x460:
                reads += 1
                if reads == 2:
                    return bytes(12)
            return result
        peers = d.peer_counts(read, f.address, f.base)
        self.assertEqual(peers[0]['status'], 'unstable_or_unreadable')
        self.assertNotIn('pending_send_records', peers[0])

    def test_controller_disappears_before_end(self):
        f, reads = Fixture(), 0
        def read(address, size):
            nonlocal reads
            if address == f.address:
                reads += 1
                if reads == 2:
                    return None
            return f.read(address, size)
        self.assertIsNone(d.peer_counts(read, f.address, f.base))

    def test_scan_bounds_and_continuation(self):
        f = Fixture()
        region = lambda start: [(f.address, len(f.data), True)]
        found, cursor, scanned = d.scan_controller(f.read, region, f.base, f.address,
                                                  clock=lambda: 0, byte_budget=65536)
        self.assertEqual(found, f.address)
        self.assertLessEqual(scanned, 65536)
        f.put(0, 0)
        found, cursor, scanned = d.scan_controller(f.read, region, f.base, f.address,
                                                  clock=lambda: 0, byte_budget=65536)
        self.assertIsNone(found)
        self.assertEqual(scanned, 65536)
        self.assertEqual(cursor, f.address + 65536)

    def test_access_mask_has_no_mutation_rights(self):
        self.assertEqual(d.READ_ACCESS, 0x410)
        self.assertEqual(d.READ_ACCESS & (0x20 | 0x08 | 0x02 | 0x01 | 0x0800), 0)


@unittest.skipUnless(os.name == 'nt' and ctypes.sizeof(ctypes.c_void_p) == 8, 'Windows x64 API control')
class WindowsReadOnlyControl(unittest.TestCase):
    def test_reads_only_own_synthetic_buffer_and_metrics(self):
        sentinel = ctypes.create_string_buffer(b'qqt-read-only-control')
        process = d.WindowsProcess(os.getpid())
        try:
            self.assertEqual(process.read(ctypes.addressof(sentinel), len(sentinel)), sentinel.raw)
            metrics = process.metrics()
            self.assertGreater(metrics['private_bytes'], 0)
            self.assertGreater(metrics['handles'], 0)
            self.assertTrue(process.alive())
            self.assertTrue(process.modules())
            self.assertEqual(d.native_binding(process)[1]['status'], 'module_not_loaded')
            self.assertIsNone(process.read(0, 4))
        finally:
            process.close()
        self.assertIsNone(process.handle)
        self.assertEqual(sentinel.value, b'qqt-read-only-control')

    def test_real_virtual_memory_scan_of_synthetic_owner_only(self):
        process = d.WindowsProcess(os.getpid())
        process.k.VirtualAlloc.argtypes = [ctypes.c_void_p, ctypes.c_size_t, d.W.DWORD, d.W.DWORD]
        process.k.VirtualAlloc.restype = ctypes.c_void_p
        process.k.VirtualFree.argtypes = [ctypes.c_void_p, ctypes.c_size_t, d.W.DWORD]
        f, allocation = Fixture(), None
        try:
            for hint in (0x30000000, 0x40000000, 0x50000000):
                allocation = process.k.VirtualAlloc(hint, len(f.data), 0x3000, 0x04)
                if allocation:
                    break
            self.assertIsNotNone(allocation)
            self.assertLess(allocation, 0xfffd0000)
            ctypes.memmove(allocation, bytes(f.data), len(f.data))
            found, _, scanned = d.scan_controller(process.read, process.regions, f.base,
                                                  allocation, time_budget=1)
            self.assertEqual(found, allocation)
            self.assertLessEqual(scanned, d.SCAN_BYTES)
            self.assertEqual(d.peer_counts(process.read, found, f.base)[7]['pending_send_records'], 7)
        finally:
            if allocation:
                self.assertTrue(process.k.VirtualFree(allocation, 0, 0x8000))
            process.close()

    def test_cli_rejects_nonclient_without_creating_capture(self):
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / 'never-created.jsonl'
            result = subprocess.run([sys.executable, '-X', 'utf8', str(Path(d.__file__)), '--pid', str(os.getpid()),
                                     '--output', str(target), '--seconds', '1'],
                                    capture_output=True, text=True, encoding='utf-8', timeout=15)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('Only an explicitly selected Client.exe', result.stderr)
            self.assertFalse(target.exists())


if __name__ == '__main__':
    unittest.main(verbosity=2)
