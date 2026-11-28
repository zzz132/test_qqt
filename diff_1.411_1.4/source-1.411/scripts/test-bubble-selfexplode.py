"""Run with: uv run --no-project --with unicorn --with capstone python scripts/test-bubble-selfexplode.py.

Execute the actual x86 hook with RX code and RW state. Native game callbacks
are intercepted; this checks memory permissions and the hook's calling ABI.
"""
import importlib.util
from pathlib import Path
import struct
import unittest

from capstone import Cs, CS_ARCH_X86, CS_MODE_32
from capstone.x86 import X86_OP_IMM, X86_OP_MEM
from unicorn import Uc, UcError, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn import UC_PROT_READ, UC_PROT_WRITE, UC_PROT_EXEC
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_ECX
from unicorn.x86_const import UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_ESP
from unicorn.x86_const import UC_X86_REG_EDI

ROOT = Path(__file__).resolve().parents[1]
PATCHES = ROOT / 'deployment/9yue15/runtime/patches'


def module(name):
    spec = importlib.util.spec_from_file_location(name, PATCHES / (name + '.py'))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


bubble = module('client-bubble-selfexplode')
BASELINE = (ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes()
FIXED = bubble.transform(BASELINE)
LEGACY = bytearray(FIXED)
LEGACY[0x222900:0x223100] = bubble.cave_bytes(bubble.legacy_hook_bytes())
LEGACY[bubble.ORDINARY_SITE - bubble.IMAGE_BASE:bubble.ORDINARY_SITE - bubble.IMAGE_BASE + 5] = bubble.ORDINARY_SIG
LEGACY[bubble.KEYBOARD_SITE - bubble.IMAGE_BASE:bubble.KEYBOARD_SITE - bubble.IMAGE_BASE + len(bubble.KEYBOARD_SIG)] = bubble.KEYBOARD_SIG
header, required = bubble.data_layout(LEGACY)
struct.pack_into('<I', LEGACY, header + 8, 0x870FC)
LEGACY = bytes(LEGACY)


class HookRuntime:
    STACK = 0x2000000
    HEAP = 0x3000000
    STOP = 0x5000000
    TICK = STOP + 0x100
    PLAYER = HEAP + 0x1000
    MANAGER = HEAP + 0x2000
    SESSION = HEAP + 0x10000
    HOST = HEAP + 0x20000
    LIST = HEAP + 0x21000
    BOMB = HEAP + 0x22000
    PACKET = HEAP + 0x23000
    SLOT = bubble.STATE_VA + 12
    PLAYER_ID = 7
    CLIENT_TIME = 123456

    def __init__(self, data=FIXED, host=False):
        self.uc = Uc(UC_ARCH_X86, UC_MODE_32)
        self.uc.mem_map(bubble.IMAGE_BASE, 0x1000000)
        self.uc.mem_write(bubble.IMAGE_BASE, data)
        self.uc.mem_protect(bubble.IMAGE_BASE, 0x1000000, UC_PROT_READ)
        pe = struct.unpack_from('<I', data, 0x3C)[0]
        table = pe + 24 + struct.unpack_from('<H', data, pe + 20)[0]
        for index in range(struct.unpack_from('<H', data, pe + 6)[0]):
            at = table + index * 40
            virtual, rva, raw_size = struct.unpack_from('<III', data, at + 8)
            flags = struct.unpack_from('<I', data, at + 36)[0]
            protect = (UC_PROT_READ if flags & 0x40000000 else 0)
            protect |= UC_PROT_WRITE if flags & 0x80000000 else 0
            protect |= UC_PROT_EXEC if flags & 0x20000000 else 0
            length = (max(virtual, raw_size) + 0xFFF) & ~0xFFF
            self.uc.mem_protect(bubble.IMAGE_BASE + rva, length, protect)
        self.uc.mem_map(self.STACK, 0x10000, UC_PROT_READ | UC_PROT_WRITE)
        self.uc.mem_map(self.HEAP, 0x40000, UC_PROT_READ | UC_PROT_WRITE)
        self.uc.mem_map(self.STOP, 0x1000, UC_PROT_READ | UC_PROT_EXEC)
        self.uc.mem_write(self.TICK, b'\xC3')
        self.write32(0x861F04, self.TICK)
        for address, instruction in [(0x4070C2, b'\xC3'), (0x620504, b'\xC3'),
                                     (0x6084BF, b'\xC2\x08\x00'),
                                     (0x87960B, b'\xC2\x08\x00'),
                                     (bubble.ORDINARY_TARGET, b'\xC2\x08\x00'),
                                     (0x5D3BD3, b'\xC2\x08\x00'),
                                     (0x606F32, b'\xC2\x08\x00')]:
            self.uc.mem_write(address, instruction)
        self.write32(self.PLAYER + 0x3FC, self.MANAGER)
        self.write32(self.MANAGER + 0x37F8, self.SESSION)
        self.write32(bubble.CURRENT_GAME_VA, self.SESSION)
        self.write32(bubble.CURRENT_MAP_VA, 1601)
        self.write32(self.SESSION + bubble.SCENE_TICK_OFFSET, 1000)
        self.write32(self.SESSION + bubble.GRID_HEAD_OFFSET, self.HEAP + 0x25000)
        self.write32(self.SESSION + 0x4B34, self.PLAYER)
        self.write32(self.SESSION + 0x1310 + 0x3824, self.PLAYER)
        self.write32(self.SESSION + 0x1310 + 0x3830, self.PLAYER if host else self.HOST)
        self.uc.mem_write(self.PLAYER + 0x328, struct.pack('<H', self.PLAYER_ID))
        self.write32(self.LIST + 4, self.LIST + 0x100)
        self.write32(self.LIST + 8, self.LIST + 0x104)
        self.write32(self.LIST + 0x100, self.BOMB)
        self.write32(self.BOMB + 0x24, self.CLIENT_TIME)
        self.now = 1000
        self.local = []
        self.sent = []
        self.exploded = []
        self.uc.hook_add(UC_HOOK_CODE, self.callback)

    def read32(self, address):
        return struct.unpack('<I', self.uc.mem_read(address, 4))[0]

    def write32(self, address, value):
        self.uc.mem_write(address, struct.pack('<I', value))

    def callback(self, uc, address, size, _):
        if address == self.TICK:
            uc.reg_write(UC_X86_REG_EAX, self.now)
        elif address == 0x5D3BD3:
            uc.reg_write(UC_X86_REG_EAX, self.LIST)
        elif address in (0x6084BF, 0x87960B, bubble.ORDINARY_TARGET, 0x606F32):
            stack = uc.reg_read(UC_X86_REG_ESP)
            event, packet = self.read32(stack + 4), self.read32(stack + 8)
            record = (event, packet, bytes(uc.mem_read(packet, 20)))
            if address == 0x6084BF:
                self.local.append(record)
            elif address in (0x87960B, bubble.ORDINARY_TARGET):
                self.sent.append(record)
            else:
                self.exploded.append(record)

    def run(self, entry, arguments=(), ordinary=False):
        stack = self.STACK + 0x8000
        frame = self.STACK + 0x9000
        self.uc.reg_write(UC_X86_REG_ESP, stack)
        self.uc.reg_write(UC_X86_REG_EBP, frame)
        self.uc.reg_write(UC_X86_REG_ESI, self.BOMB if ordinary else self.PLAYER)
        self.uc.reg_write(UC_X86_REG_EDI, self.PLAYER)
        self.uc.reg_write(UC_X86_REG_ECX, self.SESSION)
        self.uc.mem_write(stack, struct.pack('<' + 'I' * (len(arguments) + 1), self.STOP, *arguments))
        self.uc.emu_start(entry, self.STOP, count=10000)
        if self.uc.reg_read(UC_X86_REG_EIP) != self.STOP:
            raise AssertionError('Hook did not return to its original caller')
        expected = stack + 4 + 4 * len(arguments)
        if self.uc.reg_read(UC_X86_REG_ESP) != expected:
            raise AssertionError('Hook corrupted the caller stack')

    def arm(self):
        packet = self.STACK + 0x9000 - 16
        payload = struct.pack('<HIIBB', self.PLAYER_ID, self.CLIENT_TIME, 9, 4, 5)
        self.uc.mem_write(packet, payload + bytes(4))
        self.run(bubble.hook_labels()['arm'], (0xFA3, packet))
        return packet

    def frame(self, now):
        self.now = now
        self.run(bubble.hook_labels()['every-frame'])

    def ordinary(self, event=0xFA3, owner=None, legacy=False):
        owner = self.PLAYER_ID if owner is None else owner
        self.uc.mem_write(self.PACKET, struct.pack('<HIIBB', owner, self.CLIENT_TIME, 9, 4, 5) + bytes(8))
        entry = bubble.ORDINARY_TARGET if legacy else bubble.ORDINARY_CAVE
        self.run(entry, (event, self.PACKET), ordinary=True)

    def cancel(self, count=1):
        packet = bytearray(40)
        packet[6] = count
        struct.pack_into('<HI', packet, 7, self.PLAYER_ID, self.CLIENT_TIME)
        packet[14:16] = bytes((4, 5))
        self.uc.mem_write(self.PACKET, bytes(packet))
        self.run(bubble.hook_labels()['cancel'], (0xFA4, self.PACKET))
        return self.uc.mem_read(self.PACKET + 6, 1)[0]


class BubblePatchTests(unittest.TestCase):
    def test_old_ordinary_placement_never_armed_fallback(self):
        runtime = HookRuntime()
        runtime.ordinary(legacy=True)
        runtime.frame(5000)
        self.assertEqual(len(runtime.sent), 1)
        self.assertFalse(runtime.exploded)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)

    def test_ordinary_placement_falls_back_at_four_seconds_without_creating_again(self):
        runtime = HookRuntime()
        runtime.ordinary()
        self.assertFalse(runtime.local)
        self.assertEqual(len(runtime.sent), 1)
        self.assertEqual(runtime.sent[0][:2], (0xFA3, runtime.PACKET))
        self.assertEqual(runtime.uc.reg_read(UC_X86_REG_EDI), runtime.PLAYER)
        self.assertEqual(runtime.uc.reg_read(UC_X86_REG_ESI), runtime.BOMB)
        self.assertEqual(runtime.uc.reg_read(UC_X86_REG_ECX), runtime.SESSION)
        runtime.frame(4999)
        self.assertFalse(runtime.exploded)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)
        self.assertEqual(runtime.cancel(), 0)

    def test_ordinary_host_other_player_wrong_schema_and_missing_scene_are_exempt(self):
        for host, owner, event, missing in ((True, 7, 0xFA3, False),
                (False, 8, 0xFA3, False), (False, 7, 0xFA4, False), (False, 7, 0xFA3, True)):
            with self.subTest(host=host, owner=owner, event=event, missing=missing):
                runtime = HookRuntime(host=host)
                if missing:
                    runtime.write32(runtime.PLAYER + 0x3FC, 0)
                runtime.ordinary(owner=owner, event=event)
                self.assertEqual(len(runtime.sent), 1)
                self.assertEqual(runtime.read32(runtime.SLOT), 0)

    def test_ordinary_host_explosion_cancels_fallback(self):
        runtime = HookRuntime()
        runtime.ordinary()
        self.assertEqual(runtime.cancel(), 1)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)

    def test_original_fault_is_reproduced_with_rx_code(self):
        runtime = HookRuntime(LEGACY)
        with self.assertRaises(UcError):
            runtime.arm()
        self.assertEqual(runtime.uc.reg_read(UC_X86_REG_EIP), 0x622A56)

    def test_arm_preserves_send_arguments_and_registers(self):
        runtime = HookRuntime()
        packet = runtime.arm()
        self.assertEqual(runtime.local[0][:2], (0xFA3, packet))
        self.assertEqual(runtime.sent[0][:2], (0xFA3, packet))
        self.assertEqual(len(runtime.local), 1)
        self.assertEqual(len(runtime.sent), 1)
        self.assertEqual(runtime.read32(bubble.STATE_VA + 4), runtime.SESSION)
        self.assertEqual(runtime.read32(runtime.SLOT), 1)
        self.assertEqual(runtime.read32(runtime.SLOT + 4), runtime.CLIENT_TIME)
        self.assertEqual(runtime.uc.reg_read(UC_X86_REG_ESI), runtime.PLAYER)
        self.assertEqual(runtime.uc.reg_read(UC_X86_REG_EBP), runtime.STACK + 0x9000)

    def test_host_generates_locally_without_fallback_slots(self):
        runtime = HookRuntime(host=True)
        runtime.arm()
        self.assertEqual(len(runtime.local), 1)
        self.assertEqual(len(runtime.sent), 1)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)

    def test_missing_scene_still_sends_original_event(self):
        runtime = HookRuntime()
        runtime.write32(runtime.PLAYER + 0x3FC, 0)
        runtime.arm()
        self.assertFalse(runtime.local)
        self.assertEqual(len(runtime.sent), 1)

    def test_bounded_rotating_slots(self):
        runtime = HookRuntime()
        for _ in range(bubble.SLOT_CAPACITY + 3):
            runtime.arm()
        self.assertEqual(runtime.read32(bubble.STATE_VA), bubble.SLOT_CAPACITY + 3)
        self.assertEqual([runtime.read32(runtime.SLOT + i * 20) for i in range(bubble.SLOT_CAPACITY)], [1] * bubble.SLOT_CAPACITY)

    def test_twenty_pending_bubbles_do_not_overwrite_the_first_four_timers(self):
        runtime = HookRuntime()
        for index in range(20):
            runtime.CLIENT_TIME = 123456 + index
            bomb = runtime.HEAP + 0x24000 + 0x80 * index
            runtime.write32(bomb + 0x24, runtime.CLIENT_TIME)
            runtime.write32(runtime.LIST + 0x100 + index * 4, bomb)
            if index % 2:
                runtime.ordinary()
            else:
                runtime.arm()
        runtime.write32(runtime.LIST + 8, runtime.LIST + 0x100 + 20 * 4)
        runtime.frame(4999)
        self.assertFalse(runtime.exploded)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 20)
        self.assertEqual({struct.unpack_from('<I', record[2], 9)[0] for record in runtime.exploded},
                         set(range(123456, 123476)))

    def test_four_second_fallback_and_late_duplicate(self):
        runtime = HookRuntime()
        runtime.arm()
        runtime.frame(4999)
        self.assertFalse(runtime.exploded)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)
        event, packet, payload = runtime.exploded[0]
        self.assertEqual((event, packet), (0xFA4, bubble.STATE_VA + bubble.PACKET_OFFSET))
        self.assertEqual(payload[6], 1)
        self.assertEqual(struct.unpack_from('<HI', payload, 7), (runtime.PLAYER_ID, runtime.CLIENT_TIME))
        self.assertEqual(runtime.read32(runtime.SLOT), 2)
        self.assertEqual(runtime.read32(bubble.STATE_VA + 8), 0)
        self.assertEqual(runtime.cancel(), 0)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)

    def test_host_explosion_cancels_fallback(self):
        runtime = HookRuntime()
        runtime.arm()
        self.assertEqual(runtime.cancel(), 1)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)  # Only the host event.

    def test_missing_bubble_clears_slot_without_explosion(self):
        runtime = HookRuntime()
        runtime.arm()
        runtime.write32(runtime.LIST + 8, runtime.LIST + 0x100)
        runtime.frame(5000)
        self.assertFalse(runtime.exploded)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)

    def test_duplicate_guard_expires_after_five_seconds(self):
        runtime = HookRuntime()
        runtime.arm()
        runtime.frame(5000)
        runtime.frame(9999)
        self.assertEqual(runtime.read32(runtime.SLOT), 2)
        runtime.frame(10000)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)
        self.assertEqual(len(runtime.exploded), 1)

    def test_multi_bubble_packet_is_preserved(self):
        runtime = HookRuntime()
        runtime.arm()
        runtime.frame(5000)
        self.assertEqual(runtime.cancel(count=2), 2)

    def test_no_instruction_references_rx_scratch(self):
        disassembler = Cs(CS_ARCH_X86, CS_MODE_32)
        disassembler.detail = True
        for instruction in disassembler.disasm(bubble.hook_bytes()[:0x2A8], bubble.CAVE_VA):
            for operand in instruction.operands:
                if operand.type == X86_OP_IMM and (instruction.mnemonic.startswith('j') or instruction.mnemonic == 'call'):
                    continue  # Direct branches to the new RX guard are code references.
                value = operand.imm if operand.type == X86_OP_IMM else operand.mem.disp if operand.type == X86_OP_MEM else 0
                self.assertFalse(bubble.LEGACY_STATE_VA <= value < bubble.CAVE_VA + bubble.CAVE_SPAN,
                                 instruction.mnemonic + ' ' + instruction.op_str)

    def test_migration_is_idempotent_and_preserves_unrelated_bytes(self):
        after = bubble.transform(LEGACY)
        self.assertEqual(after, bubble.transform(after))
        self.assertTrue(bubble.inspect(after)['ready'])
        allowed = [(header + 8, 4), (0x222900, 0x800), (bubble.ORDINARY_SITE - bubble.IMAGE_BASE, 5),
                   (bubble.KEYBOARD_SITE - bubble.IMAGE_BASE, len(bubble.KEYBOARD_SIG))]
        restored = bytearray(after)
        for offset, length in allowed:
            restored[offset:offset + length] = LEGACY[offset:offset + length]
        self.assertEqual(bytes(restored), LEGACY)
        self.assertEqual(bubble.classify(bubble.transform(after, False)), 'original')

    def test_old_tail_variant_is_migrated(self):
        before = bytearray(LEGACY)
        before[0x222900:0x223100] = bubble.cave_bytes(bubble.tail_jump_variant(bubble.legacy_hook_bytes()))
        self.assertEqual(bubble.transform(before), FIXED)

    def test_guard_rejects_occupied_state_or_unknown_hook(self):
        occupied = bytearray(BASELINE)
        occupied[bubble.STATE_VA - bubble.IMAGE_BASE] = 1
        with self.assertRaisesRegex(ValueError, 'occupied'):
            bubble.transform(occupied)
        unknown = bytearray(LEGACY)
        unknown[0x222a56] = 0x90
        with self.assertRaisesRegex(ValueError, 'Unknown'):
            bubble.transform(unknown)

    def test_wrong_call_jump_or_changed_padding_is_not_ready(self):
        for va, sig, _, _, _ in bubble.sites():
            for relative in ([0, 5] if len(sig) > 5 else [0]):
                with self.subTest(site=hex(va), relative=relative):
                    data = bytearray(FIXED)
                    data[va - bubble.IMAGE_BASE + relative] ^= 1
                    self.assertFalse(bubble.inspect(data)['ready'])
                    with self.assertRaisesRegex(ValueError, 'Unknown'):
                        bubble.transform(data)

    def test_guard_rejects_read_only_state_and_unmapped_status(self):
        readonly = bytearray(FIXED)
        flags = struct.unpack_from('<I', readonly, header + 36)[0]
        struct.pack_into('<I', readonly, header + 36, flags & ~0x80000000)
        with self.assertRaisesRegex(ValueError, 'writable'):
            bubble.transform(readonly)
        unmapped = bytearray(FIXED)
        struct.pack_into('<I', unmapped, header + 8, 0x870FC)
        self.assertFalse(bubble.inspect(unmapped)['ready'])
        self.assertEqual(bubble.transform(unmapped), FIXED)

    def test_monster_scratch_reservation_preserves_bubble_extent(self):
        smooth = module('client-monster-smooth')
        after, _ = smooth.transform(FIXED, True)
        self.assertTrue(bubble.inspect(after)['ready'])
        repeat, state = smooth.transform(after, True)
        self.assertEqual(state, 'applied')
        self.assertEqual(repeat, after)
        self.assertEqual(struct.unpack_from('<I', after, header + 8)[0], required)


if __name__ == '__main__':
    unittest.main(verbosity=2)
