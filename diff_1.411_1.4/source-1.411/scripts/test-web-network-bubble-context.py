"""Regression for placement callbacks after the active scene has changed.

Executes the genuine patched x86 hooks and the existing keyboard-success
fixture. Original sends, rendering and world storage remain offline doubles.
"""
import importlib.util
from pathlib import Path
import unittest

from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ESI
from unicorn.x86_const import UC_X86_REG_ESP, UC_X86_REG_EIP


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


base = load('web_network_context_base', 'test-bubble-selfexplode.py')
keyboard = load('web_network_context_keyboard', 'test-bubble-keyboard-capacity.py')


def flags(runtime):
    return [runtime.read32(runtime.SLOT + 20 * i) for i in range(base.bubble.SLOT_CAPACITY)]


class PlacementSceneContextTests(unittest.TestCase):
    def test_stale_special_callback_clears_old_slots_and_preserves_original_send(self):
        for current in (0, base.HookRuntime.HEAP + 0x30000):
            for pending in (False, True):
                with self.subTest(current=hex(current), pending=pending):
                    runtime = base.HookRuntime()
                    if pending:
                        runtime.arm()
                    before_sent, before_local = len(runtime.sent), len(runtime.local)
                    runtime.write32(base.bubble.CURRENT_GAME_VA, current)
                    packet = runtime.arm()
                    self.assertEqual(len(runtime.sent), before_sent + 1)
                    self.assertEqual(runtime.sent[-1][:2], (0xfa3, packet))
                    self.assertEqual(len(runtime.local), before_local)
                    self.assertEqual(flags(runtime), [0] * base.bubble.SLOT_CAPACITY)
                    self.assertEqual(runtime.read32(base.bubble.STATE_VA + 4), 0)

    def test_stale_ordinary_callback_does_not_register_a_timer_and_still_sends_once(self):
        for current in (0, base.HookRuntime.HEAP + 0x30000):
            with self.subTest(current=hex(current)):
                runtime = base.HookRuntime()
                runtime.arm()
                runtime.write32(base.bubble.CURRENT_GAME_VA, current)
                runtime.ordinary()
                self.assertEqual(len(runtime.sent), 2)
                self.assertEqual(runtime.sent[-1][:2], (0xfa3, runtime.PACKET))
                self.assertEqual(flags(runtime), [0] * base.bubble.SLOT_CAPACITY)

    def test_stale_keyboard_success_keeps_native_count_and_send_without_registering(self):
        for current in (0, keyboard.KeyboardRuntime.HEAP + 0x30000):
            with self.subTest(current=hex(current)):
                runtime = keyboard.KeyboardRuntime()
                runtime.write32(base.bubble.CURRENT_GAME_VA, current)
                runtime.keyboard_success()
                self.assertEqual(runtime.capacity(), runtime.LIMIT - 1)
                self.assertEqual(len(runtime.sent), 1)
                self.assertFalse(runtime.local)
                self.assertEqual(flags(runtime), [0] * base.bubble.SLOT_CAPACITY)
                runtime.frame(5000)
                self.assertFalse(runtime.exploded)

    def test_live_special_registration_and_host_native_authority_are_unchanged(self):
        for host in (False, True):
            with self.subTest(host=host):
                runtime = base.HookRuntime(host=host)
                runtime.arm()
                self.assertEqual(len(runtime.sent), 1)
                self.assertEqual(len(runtime.local), 1)
                self.assertEqual(sum(flag == 1 for flag in flags(runtime)), 0 if host else 1)
                runtime.frame(4999)
                self.assertFalse(runtime.exploded)
                runtime.frame(5000)
                self.assertEqual(len(runtime.exploded), 0 if host else 1)

    def test_native_keyboard_failure_gates_never_reach_success_registration(self):
        # Genuine native branches after input, capacity, occupancy and object
        # construction, respectively. Upstream conditions are fixture values;
        # the failure branches and success hook are original x86 instructions.
        for gate in (0x610c43, 0x610c52, 0x610cdd, 0x610d0e):
            with self.subTest(gate=hex(gate)):
                runtime = keyboard.KeyboardRuntime()
                stack = runtime.STACK + 0x8000
                runtime.uc.reg_write(UC_X86_REG_ESP, stack)
                runtime.uc.reg_write(UC_X86_REG_EAX, 0)
                runtime.uc.reg_write(UC_X86_REG_ESI, 0)
                runtime.uc.emu_start(gate, 0x610f05, count=10000)
                self.assertEqual(runtime.uc.reg_read(UC_X86_REG_EIP), 0x610f05)
                self.assertEqual(runtime.uc.reg_read(UC_X86_REG_ESP), stack)
                self.assertEqual(flags(runtime), [0] * base.bubble.SLOT_CAPACITY)
                self.assertEqual(runtime.capacity(), runtime.LIMIT)
                self.assertFalse(runtime.sent)
                self.assertFalse(runtime.local)

    def test_missing_special_manager_never_injects_local_receive_and_sends_once(self):
        runtime = base.HookRuntime()
        runtime.write32(runtime.PLAYER + 0x3fc, 0)
        runtime.arm()
        self.assertEqual(len(runtime.sent), 1)
        self.assertFalse(runtime.local)
        self.assertEqual(flags(runtime), [0] * base.bubble.SLOT_CAPACITY)

    def test_promoted_host_clears_previous_timer_and_keeps_original_send(self):
        runtime = base.HookRuntime()
        runtime.arm()
        runtime.write32(runtime.SESSION + 0x1310 + 0x3830, runtime.PLAYER)
        runtime.frame(5000)
        runtime.arm()
        self.assertEqual(len(runtime.sent), 2)
        self.assertEqual(len(runtime.local), 2)
        self.assertEqual(flags(runtime), [0] * base.bubble.SLOT_CAPACITY)
        self.assertFalse(runtime.exploded)


if __name__ == '__main__':
    unittest.main(verbosity=2)
