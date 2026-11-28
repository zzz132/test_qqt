"""Execute retail team notification, seat-cache update and rejection rollback.

TDR decoding, mutex/SEH setup and the final UI notification are fixture
boundaries. This does not start a game, use a real account or render the GPU.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_ESP

BASE, DATA, STACK = 0x10000000, 0x3000000, 0x2000000
STOP = DATA + 0xff000
SHA = '93a4c8cd1d0725c2b702078478480fc7916cad7d1ddf776f6ea0e2c319033867'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--section', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    raw = args.section.read_bytes()
    if hashlib.sha256(raw).hexdigest() != SHA:
        raise ValueError('Only the pinned retail QQTSection.dll is supported')
    p = pefile.PE(data=raw)
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(BASE, (p.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(BASE, p.get_memory_mapped_image())
    u.mem_map(0, 4096)
    u.mem_map(DATA, 0x100000)
    u.mem_map(STACK, 0x100000)
    section, room, message, frame = DATA + 0x10000, DATA + 0x40000, DATA + 0x70000, STACK + 0x8000
    receiver = section + 0xbf30
    painted = []

    def put(at, value): u.mem_write(at, struct.pack('<I', value))
    def get(at): return struct.unpack('<I', u.mem_read(at, 4))[0]
    def ret(pop, value=0):
        sp = u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EIP, get(sp))
        u.reg_write(UC_X86_REG_ESP, sp + 4 + pop)
        u.reg_write(UC_X86_REG_EAX, value)
    def packed(seat): return bytes(u.mem_read(room + 0xb6 + seat * 0x23e8, 1))[0]

    def boundary(uc, address, size, _):
        if address == BASE + 0x1a55:  # room occupied-seat predicate
            sp = uc.reg_read(UC_X86_REG_ESP)
            ret(4, int(get(get(sp + 4)) == 0))
        elif address == BASE + 0x1b2c:  # native seat-change UI dispatch
            seat = get(uc.reg_read(UC_X86_REG_ESP) + 4)
            painted.append((seat, packed(seat)))
            ret(4)

    u.hook_add(UC_HOOK_CODE, boundary)
    put(section + 0x1a8, 1000001)
    put(section + 0xc558, room)
    for seat, uin in enumerate((1000001, 1000002)):
        put(room + 0x9c + seat * 0x23e8, uin)
        u.mem_write(room + 0xb6 + seat * 0x23e8, bytes([0x10 + seat + 1]))
    put(section + 0xc7d0, 1)

    def run(entry):
        # Enter after the reviewed SEH/mutex prologue, execute the original
        # callback body, lookup, packed-byte write, UI dispatch and epilogue.
        put(frame, 0)
        put(frame + 4, STOP)
        put(frame + 8, receiver)
        put(frame + 12, message)
        put(frame - 0x10, DATA + 0x80000)
        put(frame - 0x14, 0)
        put(frame - 0xc, 0)
        u.reg_write(UC_X86_REG_EBP, frame)
        u.reg_write(UC_X86_REG_ESI, receiver)
        u.reg_write(UC_X86_REG_ESP, frame - 0x40)
        u.emu_start(BASE + entry, STOP, count=5000)
        assert u.reg_read(UC_X86_REG_EIP) == STOP
        assert u.reg_read(UC_X86_REG_ESP) == frame + 16

    def notify(uin, pid, team):
        u.mem_write(message, struct.pack('<IHB', uin, pid, team))
        run(0x21ce2)

    cases = []
    for team in range(1, 9):
        notify(1000001, 1, team)
        notify(1000002, 2, 9 - team)
        assert packed(0) == team * 16 + 1 and packed(1) == (9 - team) * 16 + 2
        assert get(section + 0xc7d0) == team
        assert painted[-2:] == [(0, packed(0)), (1, packed(1))]
        cases.append(dict(owner=team, peer=9-team))
    # Successful ACK alone does not redraw or correct an optimistic colour.
    u.mem_write(room + 0xb6, b'\x31')
    u.mem_write(message, struct.pack('<H', 0))
    run(0x2256b)
    assert packed(0) == 0x31
    notify(1000001, 1, 2)
    assert packed(0) == 0x21 and get(section + 0xc7d0) == 2
    # Failed ACK invokes the retained cache rollback, preserving seat nibble.
    u.mem_write(room + 0xb6, b'\x81')
    u.mem_write(message, struct.pack('<H', 1))
    run(0x2256b)
    assert packed(0) == 0x21 and painted[-1] == (0, 0x21)
    for _ in range(20): notify(1000001, 1, 2)
    assert packed(0) == 0x21

    # A full room with reordered identities exercises lookup beyond the two
    # initial seats. Each client identity takes a turn as the local player.
    # Wire PlayerID is deliberately distinct from the seat number.
    identities = [1000001 + (seat * 3) % 8 for seat in range(8)]
    for seat, uin in enumerate(identities):
        put(room + 0x9c + seat * 0x23e8, uin)
        u.mem_write(room + 0xb6 + seat * 0x23e8, bytes([0x10 + seat + 1]))
    full_room_notifications = 0
    for own_seat, own_uin in enumerate(identities):
        put(section + 0x1a8, own_uin)
        for cycle in range(8):
            expected = [(seat + cycle + own_seat) % 8 + 1 for seat in range(8)]
            for seat in reversed(range(8)):
                notify(identities[seat], 100 + seat, expected[seat])
                full_room_notifications += 1
            assert [packed(seat) for seat in range(8)] == [team * 16 + seat + 1 for seat, team in enumerate(expected)]
            assert get(section + 0xc7d0) == expected[own_seat]
            assert painted[-8:] == [(seat, packed(seat)) for seat in reversed(range(8))]

    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(dict(status='passed', section_sha256=SHA, colors=cases,
        successful_ack_alone_does_not_correct_color=True, authoritative_self_notification_corrects_color=True,
        rejection_rolls_back=True, seats_preserved=True, repeated_notifications=20,
        full_room_seats=8, local_identities=8, full_room_notifications=full_room_notifications,
        boundaries=__doc__), indent=2), encoding='utf-8')
    print('PASS: actual retail callbacks/cache updates, 8 colors, ACK rollback, 20 repeats; 8 seats x 8 local identities, 512 full-room notifications; seat nibbles and native UI dispatch retained')


if __name__ == '__main__': main()
