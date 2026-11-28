"""Execute trap hooks together with the native 0x10F7 receiver and ID dedup."""
import importlib.util
from pathlib import Path
import struct
import unittest
import contextlib
import io
import tempfile

from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EBX,
    UC_X86_REG_ECX, UC_X86_REG_ESI, UC_X86_REG_ESP, UC_X86_REG_EIP)

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('trap', ROOT /
    'deployment/9yue15/runtime/patches/client-trap-selfauthority.py')
patch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(patch)
BASELINE = (ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes()


class TrapRuntime:
    GAME, CONTEXT, ELEMENT, HANDLER = 0x2000000, 0x2006000, 0x2007000, 0x2007200
    LOCAL, REMOTE, VECTOR, RULE = 0x2008000, 0x2009000, 0x200A000, 0x200B000
    STACK, PACKET, STOP = 0x200F000, 0x200C000, 0x630000
    MANAGER = GAME + 0x1310
    VTABLE, IMMUNE = 0x200D000, 0x630100

    def __init__(self, host=False, mode=12, data=None, install_hooks=True):
        self.uc = Uc(UC_ARCH_X86, UC_MODE_32)
        self.uc.mem_map(0x400000, 0x240000)
        self.uc.mem_map(0x2000000, 0x10000)
        data = BASELINE if data is None else data
        self.uc.mem_write(0x400000, data[:0x240000])
        # An isolated release candidate can be executed as installed, without
        # replacing any hook under test with freshly generated instructions.
        if install_hooks:
            self.uc.mem_write(patch.CAVE_VA, patch.CAVE_BYTES)
            self.uc.mem_write(patch.GATE_SITE_VA, patch.GATE_PATCH)
            self.uc.mem_write(patch.MERGE_SITE_VA, patch.MERGE_PATCH)
            self.uc.mem_write(patch.RECORD_SITE_VA, patch.RECORD_PATCH)
        self.put(self.GAME + 0x4EA4, self.RULE)
        self.put(self.RULE + 8, mode)
        self.put(self.MANAGER + 0x3824, self.LOCAL)
        self.put(self.MANAGER + 0x3830, self.LOCAL if host else self.REMOTE)
        self.put(self.ELEMENT + 4, self.CONTEXT)
        self.put(self.CONTEXT + 0x60, self.MANAGER)
        self.put(self.CONTEXT + 0x6C, self.VECTOR)
        self.put(self.CONTEXT + 0x70, self.VECTOR)
        self.put(self.HANDLER + 4, self.GAME)
        self.put(self.VTABLE + 0x9C, self.IMMUNE)
        for actor, player_id in ((self.LOCAL, 7), (self.REMOTE, 8)):
            self.put(actor, self.VTABLE)
            self.uc.mem_write(actor + 0x328, struct.pack('<H', player_id))
            self.uc.mem_write(actor + 0x338, struct.pack('<ff', 300, 320))
            self.uc.mem_write(actor + 0x3B4, b'\x03')
        for address, pop in ((0x5DBF05, 4), (0x5A287F, 4), (self.IMMUNE, 4),
                             (0x40B8B1, 4), (0x5BDE88, 8), (0x5AD322, 8),
                             (0x5F9CA7, 0), (0x5F9DC9, 0)):
            self.uc.mem_write(address, b'\xC2' + struct.pack('<H', pop))
        self.selected, self.moves, self.clears = [], [], 0
        self.uc.hook_add(UC_HOOK_CODE, self.intercept)

    def put(self, address, value):
        self.uc.mem_write(address, struct.pack('<I', value))

    def get(self, address):
        return struct.unpack('<I', self.uc.mem_read(address, 4))[0]

    def set_targets(self, ids):
        for index, player_id in enumerate(ids):
            self.put(self.VECTOR + index * 4, player_id)
        self.put(self.CONTEXT + 0x70, self.VECTOR + len(ids) * 4)

    def targets(self):
        return [self.get(at) for at in range(self.VECTOR, self.get(self.CONTEXT + 0x70), 4)]

    def intercept(self, uc, address, size, _):
        stack = uc.reg_read(UC_X86_REG_ESP)
        if address == 0x5DBF05:
            uc.reg_write(UC_X86_REG_EAX, self.CONTEXT)
        elif address == 0x5A287F:
            uc.reg_write(UC_X86_REG_EAX, {7: self.LOCAL, 8: self.REMOTE}.get(self.get(stack + 4) & 0xFFFF, 0))
        elif address == self.IMMUNE:
            uc.reg_write(UC_X86_REG_EAX, 0)
        elif address == 0x40B8B1:
            end = self.get(self.CONTEXT + 0x70)
            self.put(end, self.get(self.get(stack + 4)))
            self.put(self.CONTEXT + 0x70, end + 4)
        elif address == 0x5BDE88:
            self.set_targets([])
            self.clears += 1
        elif address == 0x5AD322:
            actor = uc.reg_read(UC_X86_REG_ECX)
            self.uc.mem_write(actor + 0x338, bytes(uc.mem_read(stack + 4, 8)))
            self.moves.append(actor)
        elif address == 0x5F9DC9:
            self.set_targets(self.selected)
        elif address in (0x5F9759, 0x5F98BD):
            uc.emu_stop()

    def choose_local(self, ids):
        self.selected = ids
        self.uc.reg_write(UC_X86_REG_EBP, self.STACK)
        self.uc.reg_write(UC_X86_REG_ESP, self.STACK - 0x100)
        self.uc.reg_write(UC_X86_REG_EAX, self.MANAGER)
        self.uc.reg_write(UC_X86_REG_ECX, self.get(self.MANAGER + 0x3824))
        self.uc.reg_write(UC_X86_REG_ESI, self.ELEMENT)
        self.uc.emu_start(patch.CAVE_VA, self.STOP, count=1000)
        return self.uc.reg_read(UC_X86_REG_EIP)

    def receive(self, ids):
        packet = bytearray(0x90)
        packet[0x13] = len(ids)
        for index, player_id in enumerate(ids):
            struct.pack_into('<HiiBB', packet, 0x14 + index * 11, player_id, 100, 120, 1, 0)
        self.uc.mem_write(self.PACKET, bytes(packet))
        self.uc.mem_write(self.STACK, struct.pack('<III', self.STOP, 0x10F7, self.PACKET))
        self.uc.reg_write(UC_X86_REG_ESP, self.STACK)
        self.uc.reg_write(UC_X86_REG_ECX, self.HANDLER)
        self.uc.emu_start(0x601C7B, self.STOP, count=10000)
        assert self.uc.reg_read(UC_X86_REG_EIP) == self.STOP
        assert self.uc.reg_read(UC_X86_REG_ESP) == self.STACK + 12


class TrapTests(unittest.TestCase):
    def test_v1_and_v2_upgrade_revert_and_idempotence(self):
        for body, old_state in ((patch.CAVE_BYTES_V1, 'patched_v1_crashing'),
                                (patch.CAVE_BYTES_V2, 'patched_v2_host_overrides_local')):
            with self.subTest(old_state=old_state), tempfile.TemporaryDirectory() as directory, contextlib.redirect_stdout(io.StringIO()):
                data = bytearray(BASELINE)
                for va, code in ((patch.GATE_SITE_VA, patch.GATE_PATCH),
                                 (patch.MERGE_SITE_VA, patch.MERGE_PATCH),
                                 (patch.CAVE_VA, body)):
                    data[va - patch.IMAGE_BASE:va - patch.IMAGE_BASE + len(code)] = code
                self.assertEqual(patch.classify(data), old_state)
                path = Path(directory) / 'Client.exe'
                path.write_bytes(data)
                patch.apply(path)
                fixed = path.read_bytes()
                self.assertEqual(patch.classify(fixed), 'patched')
                restored = bytearray(fixed)
                for va, size in ((patch.CAVE_VA, patch.CAVE_SIZE),
                                 (patch.RECORD_SITE_VA, len(patch.RECORD_SITE_SIG))):
                    at = va - patch.IMAGE_BASE
                    restored[at:at + size] = data[at:at + size]
                self.assertEqual(restored, data)
                patch.apply(path)
                self.assertEqual(path.read_bytes(), fixed)
                patch.revert(path)
                self.assertEqual(path.read_bytes(), BASELINE)

    def test_occupied_extension_or_unknown_record_hook_is_rejected_without_write(self):
        for va in (patch.RECORD_SITE_VA, patch.RECORD_CAVE_VA):
            with self.subTest(va=hex(va)), tempfile.TemporaryDirectory() as directory:
                data = bytearray(BASELINE)
                data[va - patch.IMAGE_BASE] ^= 1
                path = Path(directory) / 'Client.exe'
                path.write_bytes(data)
                with self.assertRaises(SystemExit):
                    patch.apply(path)
                self.assertEqual(path.read_bytes(), data)

    def test_local_hit_selects_only_self(self):
        runtime = TrapRuntime()
        runtime.choose_local([8, 7, 8])
        self.assertEqual(runtime.targets(), [7])
        self.assertEqual(runtime.uc.mem_read(runtime.CONTEXT + 0x8A, 1), b'\x01')

    def test_local_miss_is_not_overridden_by_late_host_hit(self):
        runtime = TrapRuntime()
        runtime.choose_local([8])
        runtime.receive([7, 8])
        self.assertEqual(runtime.targets(), [8])
        self.assertNotIn(runtime.LOCAL, runtime.moves)

    def test_late_and_repeated_host_packets_do_not_reposition_self_or_duplicate(self):
        runtime = TrapRuntime()
        runtime.choose_local([7])
        for ids in ([7, 8], [7, 8], [8]):
            runtime.receive(ids)
            self.assertEqual(runtime.targets(), [7, 8])
        self.assertNotIn(runtime.LOCAL, runtime.moves)
        self.assertIn(runtime.REMOTE, runtime.moves)
        self.assertEqual(runtime.uc.mem_read(runtime.LOCAL + 0x3B4, 1), b'\x03')
        self.assertEqual(runtime.get(runtime.LOCAL + 0x478), 0)
        self.assertEqual(runtime.clears, 0)

    def test_host_and_first_packet_without_local_decision_keep_native_fallback(self):
        for host in (False, True):
            runtime = TrapRuntime(host=host)
            runtime.set_targets([8])
            runtime.receive([7])
            self.assertEqual(runtime.targets(), [7])
            self.assertEqual(runtime.moves, [runtime.LOCAL])
            self.assertEqual(runtime.clears, 1)

    def test_host_does_not_run_secondary_target_selection(self):
        runtime = TrapRuntime(host=True)
        self.assertEqual(runtime.choose_local([7]), 0x5F9759)

    def test_non_adventure_retains_native_received_local_position(self):
        runtime = TrapRuntime(mode=8)
        runtime.choose_local([7])
        runtime.receive([7])
        self.assertEqual(runtime.moves, [runtime.LOCAL])


if __name__ == '__main__':
    unittest.main()
