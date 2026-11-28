"""Execute the actual x86 FA4 cancel hook against complete native packets.

Network, original receive/render and container callbacks use the existing
offline fixture. This proves byte preservation and sender/stack contracts;
it is not a live multiplayer, damage or network-ACK acceptance test.
"""
import importlib.util
from pathlib import Path
import struct
import unittest

spec = importlib.util.spec_from_file_location(
    'web_network_bubble_base', Path(__file__).with_name('test-bubble-selfexplode.py'))
base = importlib.util.module_from_spec(spec)
spec.loader.exec_module(base)


def packet_for(runtime, count, match):
    # The full 0x48C buffer is patterned so writes outside active records are
    # detectable too. Only documented native record fields are constructed.
    data = bytearray((i * 37 + 11) & 255 for i in range(0x48c))
    data[6] = count
    for index in range(count):
        at = 7 + 13 * index
        owner, tick, row, column = 100 + index, 50000 + index, 10 + index, 20 + index
        if index == match:
            owner, tick, row, column = runtime.PLAYER_ID, runtime.CLIENT_TIME, 4, 5
        struct.pack_into('<HI', data, at, owner, tick)
        data[at + 6:at + 13] = bytes((1, row, column, 2, 8, 3, 9))
    return bytes(data)


def receive(runtime, payload):
    runtime.uc.mem_write(runtime.PACKET, payload)
    runtime.run(base.bubble.hook_labels()['cancel'], (0xfa4, runtime.PACKET))
    return bytes(runtime.uc.mem_read(runtime.PACKET, len(payload)))


class NativeMultiBubbleCancelTests(unittest.TestCase):
    def test_late_multi_packet_first_middle_and_last_records_remain_byte_exact(self):
        for count in (2, 3, 4, 8):
            for match in range(count):
                with self.subTest(count=count, match=match):
                    runtime = base.HookRuntime()
                    runtime.arm()
                    runtime.frame(5000)
                    payload = packet_for(runtime, count, match)
                    after = receive(runtime, payload)
                    changed = [(i, a, b) for i, (a, b) in enumerate(zip(payload, after)) if a != b]
                    self.assertEqual(changed, [], 'multi-record FA4 was corrupted')
                    self.assertEqual(after, payload)
                    self.assertEqual(runtime.read32(runtime.SLOT), 2)
                    self.assertEqual(len(runtime.sent), 1)
                    self.assertEqual(runtime.exploded[-1][:2], (0xfa4, runtime.PACKET))
                    runtime.frame(9999)
                    self.assertEqual(runtime.read32(runtime.SLOT), 2)
                    runtime.frame(10000)
                    self.assertEqual(runtime.read32(runtime.SLOT), 0)

    def test_late_single_packet_only_count_is_suppressed_and_slot_is_cleared(self):
        runtime = base.HookRuntime()
        runtime.arm()
        runtime.frame(5000)
        payload = packet_for(runtime, 1, 0)
        after = receive(runtime, payload)
        expected = bytearray(payload)
        expected[6] = 0
        self.assertEqual(after, bytes(expected))
        self.assertEqual(runtime.read32(runtime.SLOT), 0)
        self.assertEqual(len(runtime.sent), 1)

    def test_host_first_multi_packet_cancels_matching_timer_without_changing_any_byte(self):
        for count in (1, 2, 3, 4, 8):
            for match in range(count):
                with self.subTest(count=count, match=match):
                    runtime = base.HookRuntime()
                    runtime.arm()
                    payload = packet_for(runtime, count, match)
                    self.assertEqual(receive(runtime, payload), payload)
                    self.assertEqual(runtime.read32(runtime.SLOT), 0)
                    runtime.frame(5000)
                    self.assertEqual(len(runtime.exploded), 1)
                    self.assertEqual(len(runtime.sent), 1)

    def test_unmatched_multi_packet_does_not_clear_pending_or_duplicate_guard(self):
        for expired in (False, True):
            with self.subTest(expired=expired):
                runtime = base.HookRuntime()
                runtime.arm()
                if expired:
                    runtime.frame(5000)
                payload = packet_for(runtime, 4, None)
                self.assertEqual(receive(runtime, payload), payload)
                self.assertEqual(runtime.read32(runtime.SLOT), 2 if expired else 1)
                self.assertEqual(len(runtime.sent), 1)


if __name__ == '__main__':
    unittest.main(verbosity=2)
