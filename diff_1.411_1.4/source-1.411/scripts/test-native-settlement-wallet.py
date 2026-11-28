"""Exercise native match-end wallet addition against absolute 0x009B refresh.

Maps real Client.exe and QQTSection.dll, without starting either. Graphics,
COM UI, actor lookup/ownership, logger and profile lookup are fixture boundaries.
The match-end conditions, CGameData call, money addition and profile writes run
as original x86 instructions. This is not a live player-session reproduction.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_ECX,
    UC_X86_REG_EDI, UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_ESP)

DATA, STACK = 0x03000000, 0x02000000
LAYER, GAME, ACTOR = DATA, DATA + 0x60000, DATA + 0x80000
GD, SECTION, PUBLIC, ROLE = (DATA + x for x in (0xa0000, 0xc0000, 0xe0000, 0xf0000))
MSG, TABLE, IFACE, STOP = (DATA + x for x in (0x100000, 0x110000, 0x112000, 0x1ff000))


def put(u, a, v):
    u.mem_write(a, struct.pack('<I', v))


def get(u, a):
    return struct.unpack('<I', u.mem_read(a, 4))[0]


def ret(u, pop=0, value=0):
    sp = u.reg_read(UC_X86_REG_ESP)
    u.reg_write(UC_X86_REG_EAX, value)
    u.reg_write(UC_X86_REG_EIP, get(u, sp))
    u.reg_write(UC_X86_REG_ESP, sp + 4 + pop)


class Fixture:
    def __init__(self, client, section, patched):
        self.u = u = Uc(UC_ARCH_X86, UC_MODE_32)
        for path, base in ((client, 0x400000), (section, 0x10000000)):
            p = pefile.PE(str(path))
            assert p.OPTIONAL_HEADER.ImageBase == base
            u.mem_map(base, (p.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
            u.mem_write(base, p.get_memory_mapped_image())
        assert bytes(u.mem_read(0x5a2d98, 3)) == (b'\x83\xc4\x04' if patched else b'\xff\x50\x4c')
        assert bytes(u.mem_read(0x1002d50e, 6)) == bytes.fromhex('01bee0010000')
        u.mem_map(DATA, 0x200000)
        u.mem_map(STACK, 0x100000)
        put(u, LAYER + 0x7d4, GAME)
        put(u, LAYER + 0x7d0, GD)
        put(u, LAYER + 0x20, 0x101)  # count=1, first player id=1
        put(u, ACTOR + 0x328, 1)
        put(u, GD, 0x1005419c)
        put(u, GD + 0x11fdc, SECTION)
        put(u, SECTION + 0x1a8, 1000001)
        put(u, 0x7faf04, IFACE)
        put(u, IFACE, TABLE)
        put(u, TABLE + 0x14, STOP - 4)
        self.ui, self.owner = [], True
        self.money_calls = 0
        u.hook_add(UC_HOOK_CODE, self.hook)

    def hook(self, u, a, size, _):
        if a == STOP - 4:  # COM query: graphics interface absent
            ret(u, 12)
        elif a in (0x5a2387, 0x5c9153, 0x10001ec4):
            ret(u)  # graphics cleanup / logger
        elif a == 0x5a287f:
            ret(u, 4, ACTOR)
        elif a == 0x404cc3:
            ret(u, 4, int(self.owner))
        elif a == 0x10002888:
            ret(u, 8)  # pattern list
        elif a == 0x10001a37:
            ret(u, 4, PUBLIC)
        elif a == 0x1000164a:
            ret(u, 4, ROLE)
        elif a == 0x10001816:
            self.ui.append(get(u, SECTION + 0x1e0))
            ret(u)
        elif a == 0x1002d4fb:
            self.money_calls += 1  # observe, do not replace real money update
        elif a in (0x5a2d9b, 0x5a2e41, 0x5a2f45):
            u.emu_stop()  # after wallet call, or native branch that bypasses it

    def refresh(self, money, points=8900):
        u = self.u
        fields = [1000001, 1234, 1, 2, 3, 4, points, 5, money, 6, 7, 8, 9, 18000, 10]
        u.mem_write(MSG, struct.pack('<15I', *fields) + b'\0')
        u.reg_write(UC_X86_REG_EBP, STACK + 0x8000)
        u.reg_write(UC_X86_REG_ESP, STACK + 0x7f00)
        u.reg_write(UC_X86_REG_EDI, SECTION)
        u.reg_write(UC_X86_REG_ESI, MSG)
        u.emu_start(0x10020591, 0x1002072a, count=5000)
        assert u.reg_read(UC_X86_REG_EIP) == 0x1002072a
        assert get(u, SECTION + 0x1dc) == points
        assert get(u, SECTION + 0x1f7) == 18000
        assert get(u, PUBLIC + 0x34) == get(u, ROLE + 0x38) == money
        assert self.balance() == money and self.ui[-1] == money

    def end(self, coins, mode=0, owner=True):
        u = self.u
        put(u, ACTOR + 0x39c, coins)
        put(u, LAYER + 0x56ee0, mode)
        self.owner = owner
        sp = STACK + 0xf0000
        put(u, sp, STOP)
        u.reg_write(UC_X86_REG_ESP, sp)
        u.reg_write(UC_X86_REG_ECX, LAYER)
        u.emu_start(0x5a2c6d, STOP, count=10000)
        assert u.reg_read(UC_X86_REG_EIP) in (0x5a2d9b, 0x5a2e41)
        # Original function frame + three saved regs, no leaked wallet argument.
        assert u.reg_read(UC_X86_REG_ESP) == sp - 4 - 0x54 - 12
        assert get(u, ACTOR + 0x39c) == coins  # pickup tally is preserved
        return self.balance()

    def balance(self):
        return get(self.u, SECTION + 0x1e0)


def run(client, section, patched):
    f = Fixture(client, section, patched)
    cases = []
    for points, coins in ((260, 600), (8900, 100), (1000000, 0), (700, 700), (4000000000, 1000)):
        f.refresh(1500, points)
        after = f.end(coins)
        assert after == 1500 + (0 if patched else coins)
        assert get(f.u, SECTION + 0x1dc) == points
        cases.append({'points': points, 'coins': coins, 'balance_after_end': after})
    # End before refresh, repeated end after refresh, purchase then stale end,
    # zero balance, and re-entry authoritative snapshot.
    for target in (1700, 1200, 0, 850):
        f.end(100)
        f.refresh(target)
        for _ in range(2):
            f.end(100)
        assert f.balance() == target + (0 if patched else 200)
        f.refresh(target)
    f.refresh(625)
    assert f.end(100, mode=3) == 625
    assert f.end(100, owner=False) == 625
    assert (f.money_calls == 0) == patched
    return {'cases': cases, 'native_wallet_add_calls': f.money_calls,
            'purchase_zero_repeat_reentry_and_skipped_modes': 'passed'}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--original', type=Path, required=True)
    p.add_argument('--candidate', type=Path, required=True)
    p.add_argument('--section', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args()
    before, after = a.original.read_bytes(), a.candidate.read_bytes()
    pe = pefile.PE(data=before)
    at = pe.get_offset_from_rva(0x1a2d98)
    assert len(before) == len(after)
    assert before[:at] == after[:at] and before[at+3:] == after[at+3:]
    result = {'original': run(a.original, a.section, False),
              'candidate': run(a.candidate, a.section, True),
              'sha256': {str(x): hashlib.sha256(x.read_bytes()).hexdigest()
                         for x in (a.original, a.candidate, a.section)},
              'limitations': ['Explicit graphics/COM, lookup, ownership and logger fixture boundaries',
                              'Native refresh body and match-end wallet path; no live match or packet timing capture',
                              'Proves duplicate local coins, not that points are credited as coins']}
    a.output.write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
    print('Native original inflation reproduced; candidate matrix passed.')


if __name__ == '__main__':
    main()
