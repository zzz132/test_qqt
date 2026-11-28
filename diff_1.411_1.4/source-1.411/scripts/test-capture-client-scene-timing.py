"""Adversarial offline reader tests; no Windows process or UI is opened."""
import ctypes as C
import importlib.util
from pathlib import Path
import struct
import tempfile
import types
import unittest
from unittest.mock import Mock, patch

spec = importlib.util.spec_from_file_location('scene_timing',
    Path(__file__).with_name('capture-client-scene-timing.py'))
M = importlib.util.module_from_spec(spec)
spec.loader.exec_module(M)


class Memory:
    def __init__(self):
        self.data = {}

    def put(self, at, data):
        self.data.update({at + i: value for i, value in enumerate(data)})

    def read(self, at, length):
        try:
            return bytes(self.data[at + i] for i in range(length))
        except KeyError:
            return None


class TimingTests(unittest.TestCase):
    def test_reused_pid_is_rejected_before_module_reads_and_handle_is_closed(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            client = root / 'Client.exe'
            client.write_bytes(b'owned fixture, not executed')
            process = types.SimpleNamespace(path=client.resolve(), created_filetime=100,
                                            modules=Mock(), close=Mock())
            diagnostics = types.SimpleNamespace(WindowsProcess=Mock(return_value=process))
            reader = types.SimpleNamespace(load_diagnostics=Mock(return_value=diagnostics))
            args = types.SimpleNamespace(pid=7, client_root=root, created_filetime=101)
            with self.assertRaisesRegex(ValueError, 'creation identity'):
                M.capture(args, reader, {})
            process.modules.assert_not_called()
            process.close.assert_called_once_with()

    def test_frame_layout_and_invalid_versions(self):
        data = bytearray(64)
        data[0] = 1
        for at, fmt, value in ((4, '<I', 123), (12, '<I', 0xfffffff0),
                               (24, '<q', 10000000), (40, '<I', 256)):
            struct.pack_into(fmt, data, at, value)
        self.assertEqual(M.decode_frame(data)['frame_ms'], 0xfffffff0)
        for at, fmt, value in ((0, '<B', 0), (4, '<I', 0), (24, '<q', -1), (40, '<I', 300)):
            broken = bytearray(data)
            struct.pack_into(fmt, broken, at, value)
            with self.assertRaises(ValueError):
                M.decode_frame(broken)

    def test_symbol_identity_duplicates_and_bounds(self):
        lines = [f'{0x10000000 + i * 8192:08x} D {name}'
                 for i, (name, _) in enumerate(M.SYMBOLS.values())]
        found = M.resolve_symbols('\n'.join(lines), 0x10000000, 0x100000)
        self.assertEqual(found['frame'], 0)
        for text in ('\n'.join(lines[:-1]), '\n'.join(lines + [lines[0]])):
            with self.assertRaises(ValueError):
                M.resolve_symbols(text, 0x10000000, 0x100000)
        with self.assertRaises(ValueError):
            M.resolve_symbols('\n'.join(lines), 0x10000000, 16)

    def test_relocated_frame_call_end_and_iat(self):
        mem, base = Memory(), 0xf0000000
        symbols = dict(frame_start=0x1000, frame_end=0x2000, client_tick=0x3000)
        for at, opcode, tail, name in ((0x4321ff, 0xe8, b'\x90', 'frame_start'),
                                      (0x432625, 0xe9, b'\x90\x90', 'frame_end')):
            mem.put(at, bytes([opcode]) + struct.pack('<I', (base + symbols[name] - at - 5) & 0xffffffff) + tail)
        mem.put(0x861f04, struct.pack('<I', base + symbols['client_tick']))
        self.assertEqual(len(M.verify_frame_hooks(mem.read, base, symbols)), 2)
        mem.put(0x861f04, struct.pack('<I', base + symbols['client_tick'] + 1))
        with self.assertRaises(ValueError):
            M.verify_frame_hooks(mem.read, base, symbols)
        mem.put(0x4321ff, b'\xe9')
        with self.assertRaises(ValueError):
            M.verify_frame_hooks(mem.read, base, symbols)

    def test_scene_and_host_change_are_not_a_clock_stall(self):
        mem = Memory()
        game, player, host, slot = 0x100000, 0x200000, 0x300000, 0x80724c
        for at, fmt, values in ((slot, '<I', (game,)), (game + 0x14, '<II', (99, 1650)),
                (game + 0x4b48, '<I', (500,)), (game + 8, '<I', (1,)),
                (game + 0x4b34, '<I', (player,)), (player + 0x338, '<ff', (220, 100)),
                (game + 0x4b3c, '<H', (7,)), (game + 0x4b40, '<I', (host,)),
                (host + 0x338, '<ff', (100, 220))):
            mem.put(at, struct.pack(fmt, *values))
        self.assertEqual(M.scene_sample(mem.read, slot)['host_xy'], [100, 220])
        reads = 0

        def transition(at, length):
            nonlocal reads
            if at == game + 0x4b40:
                reads += 1
                if reads == 2:
                    return struct.pack('<I', host + 4)
            return mem.read(at, length)

        self.assertEqual(M.scene_sample(transition, slot)['status'], 'changed_or_unreadable')
        mem.put(slot, struct.pack('<I', 0))
        self.assertEqual(M.scene_sample(mem.read, slot), dict(status='no_scene'))

    def test_pending_age_wrap_and_future_observation(self):
        mem, table, count = Memory(), 0x100000, 0x200000
        addresses = dict(pending=table, pending_count=count)
        data = bytearray(4096)
        struct.pack_into('<IB', data, 8, 0xfffffff0, 1)
        mem.put(table, data)
        mem.put(count, struct.pack('<I', 1))
        result = M.pending_sample(mem.read, addresses, 25)
        self.assertEqual(result['oldest_wall_age_ms'], 41)
        self.assertEqual(result['aged_at_least_4000_ms'], 0)
        struct.pack_into('<I', data, 8, 100)
        mem.put(table, data)
        self.assertEqual(M.pending_sample(mem.read, addresses, 99)['status'], 'changed_or_unreadable')
        self.assertEqual(M.pending_sample(mem.read, addresses, 4100)['aged_at_least_4000_ms'], 1)

    def test_pending_changed_body_and_count_fail_closed(self):
        mem, table, count = Memory(), 0x100000, 0x200000
        mem.put(table, bytes(4096))
        mem.put(count, struct.pack('<I', 1))
        addresses = dict(pending=table, pending_count=count)
        self.assertEqual(M.pending_sample(mem.read, addresses, 100)['status'], 'changed_or_unreadable')
        mem.put(count, struct.pack('<I', 0))
        calls = 0

        def torn(at, length):
            nonlocal calls
            result = mem.read(at, length)
            if at == table:
                calls += 1
                if calls == 2:
                    return b'\x01' + result[1:]
            return result

        self.assertEqual(M.pending_sample(torn, addresses, 100)['status'], 'changed_or_unreadable')

    def test_ui_thread_query_owner_exit_and_close(self):
        def times(handle, *fields):
            for pointer, value in zip(fields, (100, 200, 30000, 40000)):
                field = C.cast(pointer, C.POINTER(M.W.FILETIME)).contents
                field.dwLowDateTime, field.dwHighDateTime = value, 0
            return 1

        kernel = types.SimpleNamespace(OpenThread=Mock(return_value=10),
            GetProcessIdOfThread=Mock(return_value=42), GetThreadTimes=Mock(side_effect=times),
            GetProcessTimes=Mock(side_effect=times), GetTickCount=Mock(), CloseHandle=Mock())
        process = types.SimpleNamespace(k=kernel, handle=20)
        query = M.CpuTimes(process, 42, 123)
        kernel.OpenThread.assert_called_once_with(0x0800, False, 123)
        result = query.sample(process)
        self.assertEqual(result['ui_thread_cpu_ms'], 7.0)
        self.assertEqual(result['ui_thread_exit_filetime'], 200)
        query.close()
        query.close()
        kernel.CloseHandle.assert_called_once_with(10)
        kernel.GetProcessIdOfThread.return_value = 99
        with self.assertRaises(ValueError):
            M.CpuTimes(process, 42, 123)
        self.assertEqual(kernel.CloseHandle.call_count, 2)


if __name__ == '__main__':
    unittest.main()
