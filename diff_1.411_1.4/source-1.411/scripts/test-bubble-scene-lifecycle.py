"""Offline x86 regression for a timer calling a departed scene's container.

The cleared-container case executes the original native map lookup to the
reported 0x5D71BB / read-0x4 fault. Native frame, send and explosion callbacks
are stand-ins. No game, server, account or damage/death handler runs.
"""
import importlib.util
from pathlib import Path
import struct
import unittest

from unicorn import UcError, UC_HOOK_MEM_INVALID
from unicorn.x86_const import UC_X86_REG_EIP, UC_X86_REG_EFLAGS

spec = importlib.util.spec_from_file_location('bubble_lifecycle_base', Path(__file__).with_name('test-bubble-selfexplode.py'))
base = importlib.util.module_from_spec(spec)
spec.loader.exec_module(base)
bubble = base.bubble
unguarded = bytearray(base.FIXED)
start = bubble.CAVE_VA - bubble.IMAGE_BASE
unguarded[start:start + bubble.CAVE_SPAN] = bubble.cave_bytes(bubble.previous_keyboard_hook_bytes())
UNGUARDED = bytes(unguarded)


class SceneRuntime(base.HookRuntime):
    def __init__(self, data=base.FIXED, real_grid=False):
        super().__init__(data)
        self.real_grid = real_grid
        self.lookups = 0
        self.frames = 0
        self.invalid = []
        if real_grid:
            for address, size in ((0x5D3BD3, 0x4A), (0x5D51B0, 0x31), (0x5D71A6, 0x49)):
                at = address - bubble.IMAGE_BASE
                self.uc.mem_write(address, base.FIXED[at:at + size])
            # MSVC tree-lock helpers only; they do not change tree data.
            self.uc.mem_write(self.STOP + 0x180, b'\xc3')
            self.write32(0x86203C, self.STOP + 0x180)
            self.write32(0x862038, self.STOP + 0x180)
        self.uc.hook_add(UC_HOOK_MEM_INVALID, self.invalid_read)

    def callback(self, uc, address, size, context):
        if address == 0x4070C2:
            self.frames += 1
        if address == 0x5D3BD3:
            self.lookups += 1
            if self.real_grid:
                return
        super().callback(uc, address, size, context)

    def invalid_read(self, uc, access, address, size, value, context):
        self.invalid.append((uc.reg_read(UC_X86_REG_EIP), address))
        return False

    def pending(self):
        return [self.read32(self.SLOT + 20 * i) for i in range(bubble.SLOT_CAPACITY)]


class BubbleSceneLifecycleTests(unittest.TestCase):
    def test_previous_timer_reproduces_reported_pc_and_null_plus_four_read(self):
        runtime = SceneRuntime(UNGUARDED, real_grid=True)
        runtime.arm()
        runtime.write32(runtime.SESSION + bubble.GRID_HEAD_OFFSET, 0)
        with self.assertRaises(UcError):
            runtime.frame(5000)
        self.assertEqual(runtime.invalid, [(0x5D71BB, 4)])

    def test_cleared_native_grid_is_never_queried_by_expired_timer(self):
        runtime = SceneRuntime(real_grid=True)
        runtime.arm()
        runtime.write32(runtime.SESSION + bubble.GRID_HEAD_OFFSET, 0)
        runtime.frame(5000)
        self.assertEqual((runtime.lookups, runtime.frames), (0, 1))
        self.assertFalse(runtime.exploded)
        self.assertEqual(runtime.pending(), [0] * bubble.SLOT_CAPACITY)

    def test_departed_scene_is_not_dereferenced_even_when_its_memory_is_unmapped(self):
        for current in (0, SceneRuntime.HEAP + 0x30000):
            with self.subTest(current=current):
                runtime = SceneRuntime()
                runtime.arm()
                runtime.write32(bubble.CURRENT_GAME_VA, current)
                runtime.uc.mem_unmap(runtime.SESSION, 0x1000)
                runtime.uc.mem_unmap(runtime.SESSION + 0x2000, 0x1000)
                runtime.frame(5000)
                self.assertEqual((runtime.lookups, runtime.frames), (0, 1))
                self.assertFalse(runtime.invalid)
                self.assertFalse(any(runtime.pending()))

    def test_same_address_map_clock_or_container_change_clears_pending_bubbles(self):
        for change in ('map', 'clock', 'head', 'local-actor', 'arbitrator'):
            with self.subTest(change=change):
                runtime = SceneRuntime()
                runtime.arm()
                if change == 'map':
                    runtime.write32(bubble.CURRENT_MAP_VA, 1602)
                elif change == 'clock':
                    runtime.write32(runtime.SESSION + bubble.SCENE_TICK_OFFSET, 20)
                elif change == 'head':
                    runtime.write32(runtime.SESSION + bubble.GRID_HEAD_OFFSET, runtime.HEAP + 0x26000)
                elif change == 'local-actor':
                    runtime.write32(runtime.SESSION + 0x4B34, 0)
                else:
                    runtime.write32(runtime.SESSION + 0x1310 + 0x3830, runtime.PLAYER)
                runtime.frame(5000)
                self.assertEqual((runtime.lookups, runtime.frames), (0, 1))
                self.assertFalse(runtime.exploded)
                self.assertFalse(any(runtime.pending()))

    def test_new_stage_placement_clears_old_slots_before_the_next_frame(self):
        runtime = SceneRuntime()
        for value in range(12):
            runtime.CLIENT_TIME = 100 + value
            runtime.ordinary()
        runtime.write32(bubble.CURRENT_MAP_VA, 1602)
        runtime.write32(runtime.SESSION + bubble.SCENE_TICK_OFFSET, 20)
        runtime.CLIENT_TIME = 222
        runtime.write32(runtime.BOMB + 0x24, 222)
        runtime.ordinary()
        self.assertEqual(sum(flag == 1 for flag in runtime.pending()), 1)
        runtime.frame(4999)
        self.assertFalse(runtime.exploded)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)
        self.assertEqual(struct.unpack_from('<I', runtime.exploded[0][2], 9)[0], 222)
        self.assertEqual(len(runtime.sent), 13)

    def test_new_game_placement_clears_old_slots_before_the_next_frame(self):
        runtime = SceneRuntime()
        runtime.arm()
        new_game = runtime.HEAP + 0x30000
        runtime.uc.mem_write(new_game, bytes(runtime.uc.mem_read(runtime.SESSION, 0x5000)))
        runtime.write32(bubble.CURRENT_GAME_VA, new_game)
        runtime.write32(runtime.MANAGER + 0x37F8, new_game)
        runtime.CLIENT_TIME = 222
        runtime.write32(runtime.BOMB + 0x24, 222)
        runtime.ordinary()
        self.assertEqual(runtime.read32(bubble.STATE_VA + 4), new_game)
        self.assertEqual(sum(flag == 1 for flag in runtime.pending()), 1)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)
        self.assertEqual(struct.unpack_from('<I', runtime.exploded[0][2], 9)[0], 222)

    def test_normal_simulation_progress_keeps_four_second_wall_clock_deadline(self):
        runtime = SceneRuntime()
        runtime.arm()
        runtime.write32(runtime.SESSION + bubble.SCENE_TICK_OFFSET, 4000)
        runtime.frame(4999)
        self.assertFalse(runtime.exploded)
        runtime.write32(runtime.SESSION + bubble.SCENE_TICK_OFFSET, 4001)
        runtime.frame(5000)
        self.assertEqual(len(runtime.exploded), 1)
        self.assertEqual(runtime.frames, 2)

    def test_expired_duplicate_guard_does_not_survive_a_stage_change(self):
        runtime = SceneRuntime()
        runtime.arm()
        runtime.frame(5000)
        self.assertEqual(runtime.read32(runtime.SLOT), 2)
        runtime.write32(bubble.CURRENT_MAP_VA, 1602)
        runtime.frame(5001)
        self.assertFalse(any(runtime.pending()))
        # Host packets remain native packets; no blanket rejection is added.
        self.assertEqual(runtime.cancel(), 1)

    def test_scene_clear_preserves_flags_stack_and_surrounding_rw_data(self):
        runtime = SceneRuntime()
        runtime.arm()
        before, after = bubble.STATE_VA - 4, bubble.STATE_VA + bubble.STATE_SIZE
        runtime.write32(before, 0xA5A55A5A)
        runtime.write32(after, 0x5A5AA5A5)
        runtime.write32(bubble.CURRENT_GAME_VA, 0)
        runtime.uc.reg_write(UC_X86_REG_EFLAGS, 0x646)  # DF set; helper must clear forward safely.
        flags = runtime.uc.reg_read(UC_X86_REG_EFLAGS)
        runtime.frame(5000)
        self.assertEqual(runtime.uc.reg_read(UC_X86_REG_EFLAGS), flags)
        self.assertEqual(runtime.read32(before), 0xA5A55A5A)
        self.assertEqual(runtime.read32(after), 0x5A5AA5A5)
        self.assertFalse(any(runtime.pending()))

    def test_installed_unguarded_hook_migrates_idempotently_and_preserves_other_bytes(self):
        self.assertEqual(bubble.classify(UNGUARDED), 'legacy-scene-unguarded')
        after = bubble.transform(UNGUARDED)
        self.assertEqual(after, base.FIXED)
        self.assertEqual(bubble.transform(after), after)
        restored = bytearray(after)
        restored[start:start + bubble.CAVE_SPAN] = UNGUARDED[start:start + bubble.CAVE_SPAN]
        self.assertEqual(bytes(restored), UNGUARDED)


if __name__ == '__main__':
    unittest.main(verbosity=2)
