"""Ordinary full-width appearance IDs through compiled recovery and native FA4.

Uses the captured default 0xF20C7FFF, not a one-byte stand-in. The native
constructor and FA3 placement segment run as x86 instructions. Scene storage,
allocation/rendering/network and protected-value wrappers remain fixtures.
"""
from pathlib import Path
import argparse
import importlib.util
import struct
import sys
import unittest

parser = argparse.ArgumentParser(add_help=False)
parser.add_argument('--source-root', type=Path)
options, remaining = parser.parse_known_args()
ROOT = options.source_root or Path(__file__).resolve().parents[1]
sys.argv = [sys.argv[0]] + remaining
spec = importlib.util.spec_from_file_location('peer_fixture', ROOT / 'scripts/test-bubble-peer-fallback.py')
peer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(peer)
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_ESP

DEFAULT = 0xF20C7FFF
APPEARANCES = (DEFAULT, 0xF20C0001, 0xF20C00DA)


class AppearanceChecks(unittest.TestCase):
    def test_native_constructor_keeps_full_appearance_and_native_record_uses_low_byte(self):
        w = peer.PeerWorld()
        sp = w.STACK + 0x8000
        w.uc.reg_write(UC_X86_REG_ESP, sp)
        w.uc.reg_write(UC_X86_REG_ECX, w.BOMB)
        w.uc.mem_write(sp, struct.pack('<4I', w.STOP, DEFAULT, 7, 9))
        w.uc.emu_start(0x5df3d1, w.STOP, count=10000)
        self.assertEqual(w.uc.reg_read(UC_X86_REG_ESP), sp + 16)
        self.assertEqual(w.uc.reg_read(UC_X86_REG_EAX), w.BOMB)
        self.assertEqual(w.read32(w.BOMB), 0x7a35cc)
        self.assertEqual([w.read32(w.BOMB + offset) for offset in (4, 8, 12)], [DEFAULT, 7, 9])
        # FUN_005D434C copies the full type for its 13/14 geometry test, then
        # emits only AL to the one-byte FA4 field, matching the wire protocol.
        data = peer.base.DATA
        self.assertEqual(data[0x1d43b1:0x1d43b7], bytes.fromhex('8a4df8884816'))
        self.assertEqual(data[0x1d4407:0x1d441d], bytes.fromhex('8b45088b400483e80d0f848b020000480f84b4010000'))

    def test_native_received_default_appearance_arms_after_insertion(self):
        w = peer.PeerWorld()
        bomb = w.native_peer_creation(style=DEFAULT)
        self.assertEqual(w.read32(bomb + 4), DEFAULT)
        self.assertTrue(w.observe(bomb), 'Legal ordinary appearance was excluded from recovery')
        self.assertEqual(w.pending(), 1)
        w.advance(4999)
        self.assertEqual(w.packets, [])
        w.advance(5000)
        self.assertEqual(w.live_bombs, [])
        self.assertEqual(w.peer_used(), 0)
        self.assertEqual(w.sent, [])

    def test_full_appearance_peer_roots_expire_once_and_keep_native_range(self):
        for style in APPEARANCES:
            with self.subTest(appearance=hex(style)):
                w = peer.PeerWorld()
                bomb = w.peer(style=style)
                self.assertEqual(w.pending(), 1)
                w.observe(bomb, now=3000)
                record = w.peer_record(bomb)
                w.advance(4999)
                self.assertEqual(w.packets, [])
                w.advance(5000)
                self.assertEqual(w.live_bombs, [])
                self.assertEqual(w.packets[0][13], style & 255)
                self.assertEqual(list(w.packets[0][16:20]), [3, 5, 4, 6])
                self.assertEqual(w.peer_used(), 0)
                w.host_message(records=[record])
                w.host_message(records=[record])
                self.assertEqual([packet[6] for packet in w.packets], [1, 0, 0])
                self.assertEqual(len(w.removed_bombs), 1)
                self.assertEqual(w.peer_used(), 0)
                self.assertEqual(w.sent, [])

    def test_native_authority_first_cancels_full_appearance_timer(self):
        w = peer.PeerWorld()
        bomb = w.peer(style=DEFAULT)
        self.assertEqual(w.pending(), 1)
        w.host_message(records=[w.peer_record(bomb)])
        w.advance(5000)
        self.assertEqual(w.live_bombs, [])
        self.assertEqual(w.pending(), 0)
        self.assertEqual(len(w.packets), 1)
        self.assertEqual(w.peer_used(), 0)

    def test_full_appearance_chain_member_does_not_block_local_root(self):
        w = peer.PeerWorld()
        w.keyboard_success()
        w.peer(style=DEFAULT, row=5, col=5)
        w.advance(5000)
        self.assertEqual(w.live_bombs, [])
        self.assertEqual(w.packets[0][6], 2)
        self.assertEqual(w.capacity(), w.LIMIT)
        self.assertEqual(w.peer_used(), 0)
        self.assertEqual(len(w.sent), 1)  # Original local placement only.

    def test_full_appearance_local_root_keeps_capacity_accounting(self):
        w = peer.PeerWorld()
        w.keyboard_success(style=DEFAULT)
        w.advance(5000)
        self.assertEqual(w.live_bombs, [])
        self.assertEqual(w.capacity(), w.LIMIT)
        self.assertEqual(w.packets[0][13], 255)
        w.host_message()
        self.assertEqual(w.capacity(), w.LIMIT)
        self.assertEqual(len(w.removed_bombs), 1)

    def test_full_appearance_preserves_host_mode_practice_npc_and_identity_guards(self):
        for mode in ('host', 'competitive', 'practice', 'npc', 'local'):
            with self.subTest(mode=mode):
                w = peer.PeerWorld(host=mode == 'host')
                if mode == 'competitive':
                    w.write32(w.MODE, 0x7a3f24)
                owner = 30001 if mode == 'npc' else w.PLAYER_ID if mode == 'local' else 8
                w.peer(style=DEFAULT, owner=owner, enabled=mode != 'practice')
                w.advance(5000, enabled=mode != 'practice')
                self.assertEqual(w.packets, [])
                self.assertEqual(w.pending(), 0)

    def test_native_special_shapes_and_unknown_wide_types_still_retry_without_removal(self):
        for style in (13, 14, 0xF20C000D, 0xF20C000E, 256, 0xFFFFFFFF, 0xF10C7FFF):
            with self.subTest(style=hex(style)):
                w = peer.PeerWorld()
                w.peer(style=style)
                self.assertEqual(w.pending(), 0)
                w.advance(5000)
                self.assertEqual(w.packets, [])
                self.assertEqual(len(w.live_bombs), 1)
                # An unknown/special chain member must still keep the whole
                # local fallback pending, without partially deleting objects.
                w.keyboard_success(row=5, col=5)
                w.advance(9000)
                self.assertEqual(w.packets, [])
                self.assertEqual(len(w.live_bombs), 2)
                self.assertEqual(w.removed_bombs, [])

    def test_native_fa4_reserved_types_keep_their_special_capacity_accounting(self):
        for style in (0xF20C000D, 0xF20C000E):
            with self.subTest(style=hex(style)):
                w = peer.PeerWorld()
                bomb = w.peer(style=style)
                self.assertEqual(w.pending(), 0)
                w.host_message(records=[w.peer_record(bomb)])
                self.assertEqual(w.live_bombs, [])
                # The unchanged native FA4 consumer skips ordinary capacity
                # release for wire types 13/14. Do not synthesize that path as
                # if it were an ordinary player bubble.
                self.assertEqual(w.peer_used(), 1)


if __name__ == '__main__':
    unittest.main(verbosity=2)
