"""Execute the real successful keyboard path and native bubble accounting.

Run with: uv run --no-project --with unicorn --with capstone python
scripts/test-bubble-keyboard-capacity.py

The fixture does not start Client.exe. It executes its x86 placement success
path, FA4 bomb loop, capacity getter and encrypted-counter add/subtract code.
Rendering, sound, scene-container storage and the imported MSVC EH prologue
have deterministic stand-ins; no network or account database is contacted.
"""
import importlib.util
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
import unittest

from unicorn import UC_PROT_READ, UC_PROT_WRITE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EBX
from unicorn.x86_const import UC_X86_REG_ECX, UC_X86_REG_EDI, UC_X86_REG_ESI
from unicorn.x86_const import UC_X86_REG_ESP

SOURCE = Path(__file__).with_name('test-bubble-selfexplode.py')
spec = importlib.util.spec_from_file_location('bubble_keyboard_source', SOURCE)
base = importlib.util.module_from_spec(spec)
spec.loader.exec_module(base)


class KeyboardRuntime(base.HookRuntime):
    STATS = base.HookRuntime.HEAP + 0x3000
    ACTOR_VTABLE = base.HookRuntime.HEAP + 0x4000
    MODE = base.HookRuntime.HEAP + 0x5000
    ACTORS = base.HookRuntime.HEAP + 0x6000
    RECEIVER = base.HookRuntime.HEAP + 0x7000
    LIMIT = 8

    def __init__(self, data=base.FIXED, host=False):
        super().__init__(data, host)
        self.uc.mem_map(0, 0x1000, UC_PROT_READ | UC_PROT_WRITE)
        # The imported _EH_prolog is outside Client.exe. Reproduce its stack
        # contract so the *unmodified* FA4 body/epilogue run as shipped.
        self.uc.mem_write(0x620504, bytes.fromhex(
            '6aff5064a100000000508b44240c64892500000000896c240c8d6c240c50c3'))
        self.uc.mem_write(0x606f32, data[0x206f32:0x2075d0])
        for address, code in (
            (0x5bdf40, b'\xc2\x08\x00'),  # Protected-value access wrapper.
            (0x5bdbc4, b'\xc2\x08\x00'),
            (0x5d33ab, b'\xc3'),
            (0x5a96fb, b'\x31\xc0\xc3'),  # No extra avatar capacity bonus.
            (0x5d3d74, b'\x31\xc0\xc2\x10\x00'),
            (0x5d3a9d, b'\xc2\x08\x00'),
            (0x5cb087, b'\x31\xc0\xc3'),
            (0x5cc605, b'\x31\xc0\xc2\x04\x00'),
            (0x6075d0, b'\xc2\x04\x00'),
            (0x607760, b'\xc2\x04\x00'),
            (0x607899, b'\xc2\x04\x00'),
            (0x5a0ce5, b'\x31\xc0\xc3'),
            (0x5a0dba, b'\xc2\x04\x00'),
            (0x5cc8f3, b'\x31\xc0\xc3'),
            (0x5a1de1, b'\xb8' + struct.pack('<I', self.SESSION) + b'\xc3'),
        ):
            self.uc.mem_write(address, code)
        self.write32(self.PLAYER, self.ACTOR_VTABLE)
        self.write32(self.ACTOR_VTABLE + 0x1c, 0x5ae031)
        self.write32(self.PLAYER + 0x400, self.STATS)
        self.write32(self.STATS, 0x7a1b7c)
        for offset, value in ((4, self.LIMIT), (0x90, 0), (0x18, self.LIMIT)):
            self.write32(self.STATS + offset, value ^ 0x1234)
        self.uc.mem_write(self.STATS + 0x27c, struct.pack('<H', 0x1234))
        self.write32(self.STATS + 0x28c, 0)
        self.write32(self.SESSION + 0x4ea4, self.MODE)
        self.write32(self.MODE + 8, 1)  # Competitive rule 1, including mine 11 Boss.
        self.write32(self.RECEIVER + 4, self.SESSION)
        self.write32(self.SESSION + 0x1310 + 0x133c, self.ACTORS)
        self.write32(self.SESSION + 0x1310 + 0x1340, self.ACTORS + 4)
        self.write32(self.ACTORS, self.PLAYER)
        self.live_bombs = []
        self.removed_bombs = []

    def sync_bombs(self):
        self.write32(self.LIST + 8, self.LIST + 0x100 + 4 * len(self.live_bombs))
        for index, bomb in enumerate(self.live_bombs):
            self.write32(self.LIST + 0x100 + index * 4, bomb)

    def callback(self, uc, address, size, _):
        if address == 0x5d3a9d:
            bomb = self.read32(uc.reg_read(UC_X86_REG_ESP) + 4)
            if bomb in self.live_bombs:
                self.live_bombs.remove(bomb)
                self.removed_bombs.append(bomb)
                self.sync_bombs()
        elif address == 0x606f32:
            frame = uc.reg_read(UC_X86_REG_EBP)
            event, packet = self.read32(frame + 8), self.read32(frame + 12)
            self.exploded.append((event, packet, bytes(uc.mem_read(packet, 20))))
        else:
            super().callback(uc, address, size, _)

    def keyboard_success(self, client_time=123456, style=1):
        # This is the already-created object at the real success point.
        # Registration/storage already occurred at 0x610D7B, outside the hook.
        bomb = self.BOMB + 0x80 * (len(self.live_bombs) + len(self.removed_bombs))
        self.write32(bomb + 4, style)
        self.uc.mem_write(bomb + 0x1c, struct.pack('<HH', self.PLAYER_ID, 2))
        self.write32(bomb + 0x24, client_time)
        self.uc.mem_write(bomb + 0x28, struct.pack('<HH', 4, 5))
        self.live_bombs.append(bomb)
        self.sync_bombs()
        stack, frame = self.STACK + 0x8000, self.STACK + 0x9000
        self.uc.reg_write(UC_X86_REG_ESP, stack)
        self.uc.reg_write(UC_X86_REG_EBP, frame)
        self.uc.reg_write(UC_X86_REG_ESI, bomb)
        self.uc.reg_write(UC_X86_REG_EDI, self.PLAYER)
        self.uc.reg_write(UC_X86_REG_EBX, self.SESSION + 0x1310)
        self.write32(frame + 8, self.PLAYER + 0x3ec)
        self.write32(frame - 0x14, self.RECEIVER)
        # This packet field is NOT initialized by the real keyboard producer.
        # Type 13 would incorrectly skip capacity release if a hook copied it.
        self.write32(frame - 0x22, 13)
        self.uc.emu_start(0x610d80, 0x610f05, count=10000)
        if self.uc.reg_read(UC_X86_REG_ESP) != stack:
            raise AssertionError('Real keyboard placement corrupted the caller stack')
        return bomb

    def capacity(self):
        stack = self.STACK + 0x8000
        self.uc.reg_write(UC_X86_REG_ESP, stack)
        self.uc.reg_write(UC_X86_REG_ECX, self.STATS)
        self.write32(stack, self.STOP)
        self.uc.emu_start(0x5aab3b, self.STOP, count=10000)
        return self.uc.reg_read(UC_X86_REG_EAX)

    def authoritative_explosion(self, client_time=123456):
        packet = bytearray(0x48c)
        packet[6] = 1
        struct.pack_into('<HI', packet, 7, self.PLAYER_ID, client_time)
        packet[13:20] = bytes((1, 4, 5, 4, 4, 5, 5))
        self.uc.mem_write(self.PACKET, bytes(packet))
        # Actual FA4 receiver expects this+4 to hold the game session.
        stack = self.STACK + 0x8000
        self.uc.reg_write(UC_X86_REG_ESP, stack)
        self.uc.reg_write(UC_X86_REG_ECX, self.RECEIVER)
        self.uc.mem_write(stack, struct.pack('<III', self.STOP, 0xfa4, self.PACKET))
        self.uc.emu_start(0x606f28, self.STOP, count=50000)
        if self.uc.reg_read(UC_X86_REG_ESP) != stack + 12:
            raise AssertionError('Native FA4 receiver corrupted the caller stack')


class KeyboardCapacityTests(unittest.TestCase):
    def test_full_keyboard_capacity_returns_when_host_explosion_is_missing(self):
        runtime = KeyboardRuntime()
        self.assertEqual(runtime.capacity(), runtime.LIMIT)
        for index in range(runtime.LIMIT):
            runtime.keyboard_success(123456 + index)
        self.assertEqual(runtime.capacity(), 0)
        self.assertEqual(len(runtime.sent), runtime.LIMIT)
        runtime.frame(4999)
        self.assertEqual(runtime.capacity(), 0)
        runtime.frame(5000)
        self.assertEqual(runtime.capacity(), runtime.LIMIT)
        self.assertEqual(len(runtime.removed_bombs), runtime.LIMIT)
        self.assertEqual(len(runtime.sent), runtime.LIMIT, 'Local fallback must not send to peers')
        self.assertFalse(runtime.local, 'Successful keyboard placement must not create a second bubble')

    def test_keyboard_tracks_object_style_not_uninitialized_packet_style(self):
        runtime = KeyboardRuntime()
        runtime.keyboard_success(style=1)
        self.assertEqual(struct.unpack_from('<I', runtime.sent[0][2], 6)[0], 13)
        runtime.frame(5000)
        self.assertEqual(runtime.exploded[0][2][13], 1)
        self.assertEqual(runtime.capacity(), runtime.LIMIT)

    def test_authoritative_explosion_cancels_keyboard_fallback(self):
        runtime = KeyboardRuntime()
        runtime.keyboard_success()
        runtime.authoritative_explosion()
        self.assertEqual(runtime.capacity(), runtime.LIMIT)
        self.assertEqual(len(runtime.removed_bombs), 1)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)
        self.assertEqual(runtime.capacity(), runtime.LIMIT)

    def test_late_single_authoritative_duplicate_releases_capacity_once(self):
        runtime = KeyboardRuntime()
        runtime.keyboard_success()
        runtime.frame(5000)
        runtime.keyboard_success(123457)
        runtime.authoritative_explosion(123456)
        self.assertEqual(runtime.capacity(), runtime.LIMIT - 1)
        self.assertEqual(len(runtime.removed_bombs), 1)

    def test_arbitrator_keeps_native_explosion_authority(self):
        runtime = KeyboardRuntime(host=True)
        runtime.keyboard_success()
        runtime.frame(5000)
        self.assertEqual(runtime.capacity(), runtime.LIMIT - 1)
        self.assertFalse(runtime.exploded)
        runtime.authoritative_explosion()
        self.assertEqual(runtime.capacity(), runtime.LIMIT)

    def test_nonlocal_actor_does_not_arm_keyboard_fallback(self):
        runtime = KeyboardRuntime()
        runtime.write32(runtime.SESSION + 0x1310 + 0x3824, runtime.HOST)
        runtime.keyboard_success()
        runtime.frame(5000)
        self.assertEqual(runtime.capacity(), runtime.LIMIT - 1)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)
        self.assertFalse(runtime.exploded)
        self.assertEqual(len(runtime.sent), 1)

    def test_missing_scene_does_not_arm_keyboard_fallback_or_change_send(self):
        runtime = KeyboardRuntime()
        runtime.write32(runtime.PLAYER + 0x3fc, 0)
        runtime.keyboard_success()
        runtime.frame(5000)
        self.assertEqual(runtime.capacity(), runtime.LIMIT - 1)
        self.assertEqual(runtime.read32(runtime.SLOT), 0)
        self.assertFalse(runtime.exploded)
        self.assertEqual(len(runtime.sent), 1)

    def test_prior_four_site_patch_upgrades_without_other_byte_changes(self):
        bubble = base.bubble
        old = bytearray(base.FIXED)
        old[0x222900:0x223100] = bubble.cave_bytes(bubble.previous_hook_bytes())
        start = bubble.KEYBOARD_SITE - bubble.IMAGE_BASE
        old[start:start + len(bubble.KEYBOARD_SIG)] = bubble.KEYBOARD_SIG
        self.assertEqual(bubble.classify(old), 'legacy-no-keyboard')
        fixed = bubble.transform(old)
        self.assertEqual(fixed, base.FIXED)
        spec = importlib.util.spec_from_file_location('keyboard_recovery_builder',
            SOURCE.with_name('build-adventure-six.py'))
        builder = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(builder)
        self.assertGreater(builder.verify_recovery_delta(bytes(old), fixed), 0)
        unrelated = bytearray(fixed)
        unrelated[0x1000] ^= 1
        with self.assertRaisesRegex(ValueError, 'outside the approved patch ranges'):
            builder.verify_recovery_delta(bytes(old), bytes(unrelated))
        self.assertEqual(fixed, bubble.transform(fixed))
        self.assertEqual(bubble.classify(bubble.transform(fixed, False)), 'original')

    def test_actual_input_buffer_install_then_old_bubble_upgrade_preserves_both(self):
        bubble = base.bubble
        buffer_script = base.PATCHES / 'client-bubble-input-buffer.py'
        with tempfile.TemporaryDirectory(prefix='qqt-bubble-keyboard-') as directory:
            executable = Path(directory) / 'Client.exe'
            executable.write_bytes(base.BASELINE)
            installed = subprocess.run(
                [sys.executable, str(buffer_script), 'apply', '--exe', str(executable)],
                capture_output=True, text=True, check=False)
            self.assertEqual(installed.returncode, 0, installed.stdout + installed.stderr)
            buffered = executable.read_bytes()
        fixed = bubble.transform(buffered)
        previous = bytearray(fixed)
        previous[0x222900:0x223100] = bubble.cave_bytes(bubble.previous_hook_bytes())
        start = bubble.KEYBOARD_SITE - bubble.IMAGE_BASE
        previous[start:start + len(bubble.KEYBOARD_SIG)] = bubble.KEYBOARD_SIG
        self.assertEqual(bubble.classify(previous), 'legacy-no-keyboard')
        self.assertEqual(bubble.transform(previous), fixed)
        self.assertEqual(bubble.transform(fixed), fixed)
        for start, size in ((0x210c3e, 5), (0x210d80, 6), (0x223600, 0x200)):
            self.assertEqual(fixed[start:start + size], buffered[start:start + size])
        runtime = KeyboardRuntime(fixed)
        runtime.write32(0x860100, runtime.PLAYER)
        runtime.write32(0x86010c, 1)
        runtime.keyboard_success()
        self.assertEqual(runtime.read32(0x86010c), 0, 'Input buffer success was not consumed')
        self.assertEqual(runtime.read32(0x860120), 1, 'Input buffer success did not run exactly once')
        self.assertEqual(runtime.capacity(), runtime.LIMIT - 1)
        runtime.frame(5000)
        self.assertEqual(runtime.capacity(), runtime.LIMIT)
        self.assertEqual(len(runtime.sent), 1)


if __name__ == '__main__':
    unittest.main(verbosity=2)
