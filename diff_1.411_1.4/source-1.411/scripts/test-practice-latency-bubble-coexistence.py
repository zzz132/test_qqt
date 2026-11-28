"""Run real x86 bubble instructions with latency's sender tail interception.

The sender stand-ins preserve the fastcall wrapper's ECX/stack ABI and immediately
delegate to the original native send (latency off / multiplayer). Delayed practice
behavior itself is covered by practice_latency_test.cpp, compiled from features.cpp.
"""
import importlib.util
from pathlib import Path
import struct
import unittest

from unicorn.x86_const import UC_X86_REG_ECX, UC_X86_REG_ESP

SOURCE = Path(__file__).with_name('test-bubble-selfexplode.py')
spec = importlib.util.spec_from_file_location('bubble_coexistence_source', SOURCE)
base = importlib.util.module_from_spec(spec)
spec.loader.exec_module(base)
OriginalRuntime = base.HookRuntime


class CoexistenceRuntime(OriginalRuntime):
    def __init__(self, data=base.FIXED, host=False):
        super().__init__(data, host)
        self.tail_calls = []
        self.tail_targets = {}
        # The deliberately broken RX-state fixture is used by an existing
        # crash-regression test and must remain rejected, not be repaired here.
        if base.bubble.classify(data) != 'patched':
            return
        calls = [(0x622af5, 0x87960b),
                 (base.bubble.ORDINARY_CAVE+len(base.bubble.ordinary_hook_bytes())-5,
                  base.bubble.ORDINARY_TARGET)]
        for index, (tail, native) in enumerate(calls):
            wrapper = self.STOP + 0x200 + index*0x20
            self.tail_targets[wrapper] = native
            self.uc.mem_write(tail, b'\xe9' + struct.pack('<i', wrapper-tail-5))
            self.uc.mem_write(wrapper, b'\xe9' + struct.pack('<i', native-wrapper-5))

    def callback(self, uc, address, size, value):
        if address in self.tail_targets:
            stack = uc.reg_read(UC_X86_REG_ESP)
            self.tail_calls.append((self.tail_targets[address], uc.reg_read(UC_X86_REG_ECX),
                                    self.read32(stack+4), self.read32(stack+8)))
        super().callback(uc, address, size, value)


base.HookRuntime = CoexistenceRuntime


class TailABI(unittest.TestCase):
    def test_tail_wrappers_preserve_native_sender_and_fallback(self):
        for host in (False, True):
            for ordinary in (False, True):
                with self.subTest(host=host, ordinary=ordinary):
                    runtime = CoexistenceRuntime(host=host)
                    packet = runtime.PACKET if ordinary else runtime.STACK+0x9000-16
                    if ordinary:
                        runtime.ordinary()
                    else:
                        runtime.arm()
                    self.assertEqual(runtime.tail_calls, [(
                        base.bubble.ORDINARY_TARGET if ordinary else 0x87960b,
                        runtime.SESSION, 0xfa3, packet)])
                    self.assertEqual(len(runtime.sent), 1)
                    self.assertEqual(len(runtime.local), 0 if ordinary else 1)
                    runtime.frame(5000)
                    self.assertEqual(len(runtime.exploded), 0 if host else 1)
                    if not host:
                        self.assertEqual(runtime.cancel(), 0)


if __name__ == '__main__':
    suite = unittest.TestLoader().loadTestsFromTestCase(base.BubblePatchTests)
    suite.addTests(unittest.TestLoader().loadTestsFromTestCase(TailABI))
    result = unittest.TextTestRunner(verbosity=2).run(suite)
    raise SystemExit(not result.wasSuccessful())
