"""Execute the legacy 30-pixel receive hook, including native container layout."""
import importlib.util
from pathlib import Path
import struct
import unittest

from unicorn import Uc, UcError, UC_ARCH_X86, UC_MODE_32
from unicorn.x86_const import (UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EBX,
                              UC_X86_REG_EDI, UC_X86_REG_ESI, UC_X86_REG_ESP)

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('smooth', ROOT /
    'deployment/9yue15/runtime/patches/client-monster-smooth.py')
patch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(patch)
BASELINE = (ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes()


def execute(payload, position=(229, 260), cell=(6, 5), host=False, actor=True,
            receiver=True, session=True):
    uc = Uc(UC_ARCH_X86, UC_MODE_32)
    uc.mem_map(0x600000, 0x24000)
    uc.mem_map(0x860000, 0x1000)
    uc.mem_map(0x2000000, 0x10000)
    game, monster, message, bubble = 0x2000000, 0x2006000, 0x2007000, 0x2007100
    handler, stack = 0x2007200, 0x200F000
    def put(address, value):
        uc.mem_write(address, struct.pack('<I', value))
    # The native object manager is embedded at game+0x1310. Its first word
    # is an object header, not another manager pointer (the old MOV crashes).
    put(game + 0x1310, 0xA82906C9)
    put(game + 0x1310 + 0x3824, 0x2008000)
    put(game + 0x1310 + 0x3830, 0x2008000 if host else 0x2008100)
    put(handler + 4, game if session else 0)
    put(stack - 8, handler if receiver else 0)
    put(stack - 4, monster if actor else 0)
    uc.mem_write(monster + 0x338, struct.pack('<ff', *position))
    uc.mem_write(message, struct.pack('<H', 20001) + bytes(10) + bytes(cell))
    uc.mem_write(0x623200, payload)
    # Native _ftol import stand-in: consume ST(0), return the integer in EAX.
    uc.mem_write(0x6200CE, bytes.fromhex('83ec08df3c248b04248b54240483c408c3'))
    uc.reg_write(UC_X86_REG_EBP, stack)
    uc.reg_write(UC_X86_REG_ESP, stack - 0x100)
    uc.reg_write(UC_X86_REG_EBX, message)
    uc.reg_write(UC_X86_REG_ESI, message + 7)
    uc.reg_write(UC_X86_REG_EDI, bubble)
    uc.emu_start(0x623200, 0x6001B2, count=500)
    assert uc.reg_read(UC_X86_REG_ESP) == stack - 0x100
    assert uc.reg_read(UC_X86_REG_EBX) == message
    assert uc.reg_read(UC_X86_REG_ESI) == message + 7
    assert uc.reg_read(UC_X86_REG_EDI) == bubble
    assert struct.unpack('<H', uc.mem_read(bubble + 0x1C, 2))[0] == 20001
    return tuple(uc.mem_read(message + 12, 2)), uc.reg_read(UC_X86_REG_EAX) & 0xFF


class MonsterSmoothTests(unittest.TestCase):
    def test_old_pointer_dereference_crash_is_reproduced(self):
        for host in (False, True):
            with self.subTest(host=host), self.assertRaises(UcError):
                execute(patch.LEGACY_RW_PAYLOAD, host=host)

    def test_secondary_uses_embedded_manager_without_reading_object_header(self):
        self.assertEqual(execute(patch.PAYLOAD), ((6, 5), 6))

    def test_thirty_pixel_boundary_recenters_to_current_cell(self):
        # Host says column 6; a locally predicted monster is still in cell 5.
        self.assertEqual(execute(patch.PAYLOAD, (230, 260), (6, 6))[0], (6, 5))
        self.assertEqual(execute(patch.PAYLOAD, (229, 260), (6, 6))[0], (6, 6))

    def test_legacy_transposed_cell_order_is_preserved(self):
        self.assertEqual(execute(patch.PAYLOAD, (230, 300), (6, 7))[0], (5, 7))

    def test_host_missing_scene_and_missing_actor_keep_original_packet(self):
        for conditions in ({'host': True}, {'receiver': False}, {'session': False}, {'actor': False}):
            with self.subTest(conditions=conditions):
                self.assertEqual(execute(patch.PAYLOAD, (230, 260), (6, 6), **conditions)[0], (6, 6))

    def test_large_mismatch_retains_host_coordinates(self):
        self.assertEqual(execute(patch.PAYLOAD, (100, 100), (6, 5))[0], (6, 5))

    def test_old_rw_payload_migrates_by_one_byte_and_is_idempotent(self):
        fixed, _ = patch.transform(BASELINE, True)
        legacy = bytearray(fixed)
        start = 0x623200 - 0x400000
        legacy[start:start + len(patch.LEGACY_RW_PAYLOAD)] = patch.LEGACY_RW_PAYLOAD
        updated, state = patch.transform(bytes(legacy), True)
        self.assertEqual(state, 'applied-legacy-rw')
        self.assertEqual(updated, fixed)
        self.assertEqual(sum(a != b for a, b in zip(updated, legacy)), 1)
        self.assertEqual(patch.transform(updated, True), (updated, 'applied'))

    def test_unknown_cave_and_occupied_scratch_are_rejected(self):
        data, _ = patch.transform(BASELINE, True)
        unknown = bytearray(data)
        unknown[0x223210] ^= 1
        with self.assertRaisesRegex(ValueError, 'Unknown'):
            patch.transform(unknown, True)
        occupied = bytearray(data)
        occupied[0x460100] = 1
        with self.assertRaisesRegex(AssertionError, 'Scratch'):
            patch.transform(occupied, True)


if __name__ == '__main__':
    unittest.main()
