"""Run the shipped banana effect with controlled motion in an offline x86 client image."""
import argparse
import hashlib
import json
import os
import struct
import subprocess
from pathlib import Path

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32
from unicorn.x86_const import UC_X86_REG_EBX, UC_X86_REG_ECX, UC_X86_REG_ESI, UC_X86_REG_ESP

TABLE = 0x7A3494
ARENA = 0x2000000
STACK = ARENA + 0xF000
RETURN = ARENA + 0xF800
NATIVE_UPDATE = 0x5DB52B
CLEAR_EFFECT = 0x5ADF32


def symbols(nm, features):
    lines = subprocess.check_output([str(nm), '-n', str(features)], text=True).splitlines()
    def address(part):
        matches = [int(line.split()[0], 16) for line in lines if part in line]
        assert len(matches) == 1, part
        return matches[0]
    return address('qqt_banana_slideL7destroy'), address('qqt_banana_slideL6update')


class BananaFixture:
    def __init__(self, client, features, nm):
        self.cpu = Uc(UC_ARCH_X86, UC_MODE_32)
        self.cpu.mem_map(ARENA, 0x10000)
        game = pefile.PE(str(client))
        assert game.OPTIONAL_HEADER.ImageBase == 0x400000
        self.map_image(game, 0x400000)
        assert self.cpu.mem_read(0x1137000, 8) == b'QQTFPS04'
        assert self.word(TABLE + 4) == NATIVE_UPDATE
        assert self.word(TABLE) == 0x5DB504
        # Use the actual x86 Windows CRT conversion used by the retail status.
        crt = pefile.PE(str(Path(os.environ['SystemRoot']) / 'SysWOW64/msvcrt.dll'))
        imports = [(module.dll.lower(), entry.name, entry.address) for module in game.DIRECTORY_ENTRY_IMPORT
                   for entry in module.imports if entry.address == 0x862198]
        assert imports == [(b'msvcrt.dll', b'_ftol', 0x862198)]
        ftol = next(s.address for s in crt.DIRECTORY_ENTRY_EXPORT.symbols if s.name == b'_ftol')
        self.map_image(crt, 0x31000000)
        self.put(0x862198, 0x31000000 + ftol)
        # The actor, its motion and its allocation are fixture-owned. Leave
        # the native status destructor and the real owner-clearing call intact.
        self.cpu.mem_write(0x61FE7F, b'\xC3')
        if features is not None:
            module = pefile.PE(str(features), fast_load=True)
            self.map_image(module, module.OPTIONAL_HEADER.ImageBase)
            destructor, update = symbols(nm, features)
            self.put(TABLE, destructor)
            self.put(TABLE + 4, update)

    def map_image(self, pe, base):
        size = (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095
        self.cpu.mem_map(base, size)
        self.cpu.mem_write(base, pe.get_memory_mapped_image(ImageBase=base))

    def put(self, addr, value):
        self.cpu.mem_write(addr, struct.pack('<I', value))

    def word(self, addr):
        return struct.unpack('<I', self.cpu.mem_read(addr, 4))[0]

    def call(self, target, this, arg):
        self.cpu.reg_write(UC_X86_REG_ECX, this)
        self.cpu.reg_write(UC_X86_REG_ESP, STACK)
        self.cpu.mem_write(STACK, struct.pack('<Ii', RETURN, arg))
        self.cpu.emu_start(target, RETURN, count=12000)
        assert self.cpu.reg_read(UC_X86_REG_ESP) == STACK + 8, 'status callback did not return with retail ABI'

    def seed(self, slot):
        actor = ARENA + 0x1000 + slot * 0x1200
        status = actor + 0x1000
        self.cpu.mem_write(actor, b'\0' * 0x1100)
        self.put(status + 4, actor)
        self.put(actor + 0x3E8, status)
        self.cpu.reg_write(UC_X86_REG_ESI, status)
        self.cpu.emu_start(0x5DB4C7, 0x5DB4CD, count=16)
        assert self.word(status) == TABLE and self.word(status + 8) == 33
        return actor, status

    def move(self, actor, previous, current):
        self.cpu.mem_write(actor + 0x3A8, struct.pack('<ff', *previous))
        self.cpu.mem_write(actor + 0x338, struct.pack('<ff', *current))

    def tick(self, status, elapsed):
        # Use the actual actor tick: load the current effect and call its update slot.
        self.cpu.reg_write(UC_X86_REG_ESI, self.word(status + 4))
        self.cpu.reg_write(UC_X86_REG_EBX, elapsed)
        self.cpu.reg_write(UC_X86_REG_ESP, STACK)
        self.cpu.emu_start(0x5AC2B8, 0x5AC2C8, count=12000)
        assert self.cpu.reg_read(UC_X86_REG_ESP) == STACK

    def active(self, actor, status):
        return self.word(actor + 0x3E8) == status


def corridor(fixture, fps, speed, direction, *, jitter=False, stale_at_wall=False):
    actor, status = fixture.seed(0)
    start = (300.125, 300.25)
    previous = start
    fixture.move(actor, start, start)
    fixture.tick(status, 0)
    last = 0
    first_wall = None
    frame = 0
    dx, dy = direction
    while last <= 1000 * 80 / speed + 180:
        frame += 1
        now = round(frame * 1000 / fps) if not jitter else last + (1, 8, 4, 16, 0, 7)[(frame - 1) % 6]
        distance = min(80, speed * now / 1000)
        pos = (start[0] + distance * dx, start[1] + distance * dy)
        if distance == 80 and first_wall is None:
            first_wall = now
        if not stale_at_wall or previous != pos:
            fixture.move(actor, previous, pos)
        fixture.tick(status, now - last)
        if not fixture.active(actor, status):
            return dict(fps=fps, speed=speed, direction=direction, travelled=round(distance, 3),
                        stop_ms=now, wall_hold_ms=None if first_wall is None else now-first_wall)
        last, previous = now, pos
    fixture.call(CLEAR_EFFECT, actor, 0)
    return dict(fps=fps, speed=speed, direction=direction, travelled=80, stop_ms=None, wall_hold_ms=None)


def check_lifetimes(f):
    a, s = f.seed(0)
    b, t = f.seed(1)
    first, second = (300.0, 100.0), (500.0, 600.0)
    f.move(a, first, first)
    f.move(b, second, second)
    f.tick(s, 100)
    f.tick(t, 100)
    assert f.active(a,s) and f.active(b,t), 'a delayed first observation cancelled a new effect'
    for frame in range(1, 9):
        p = (300.0 + frame / 256, 100.0)
        f.move(a, first, p)
        first = p
        f.tick(s, 4)
        f.tick(t, 4)
    assert f.active(a,s) and f.active(b,t)
    f.tick(t, 0)
    assert f.active(b,t)
    f.tick(t, 1)
    assert f.active(a,s) and not f.active(b,t), 'one actor cleared the other actor’s slide'
    f.call(CLEAR_EFFECT, a, 0)
    a, s = f.seed(0)
    f.move(a, first, first)
    f.tick(s, 28)
    f.tick(s, 32)
    assert f.active(a,s), 'reused effect inherited the preceding stationary interval'
    f.tick(s, 1)
    assert not f.active(a,s)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client', required=True, type=Path)
    p.add_argument('--features', type=Path)
    p.add_argument('--nm', type=Path)
    p.add_argument('--out', required=True, type=Path)
    args = p.parse_args()
    f = BananaFixture(args.client, args.features, args.nm)
    cases = [corridor(f, fps, speed, direction)
             for fps in (30, 64, 128, 256, 512)
             for speed in (40, 72, 140, 160, 180, 204, 232, 268, 320, 520)
             for direction in ((1,0),(-1,0),(0,1),(0,-1))]
    early = [c for c in cases if c['travelled'] < 80]
    if args.features:
        extra = [corridor(f, 256, 120, (1,0), jitter=True),
                 corridor(f, 30, 240, (0,-1), stale_at_wall=True)]
        assert not early and all(c['wall_hold_ms'] is not None and 0 <= c['wall_hold_ms'] <= 67 for c in cases+extra), cases+extra
        check_lifetimes(f)
    else:
        assert any(c['fps']==256 and c['speed']==140 for c in early), 'negative control did not reproduce'
    result = dict(client_sha256=hashlib.sha256(args.client.read_bytes()).hexdigest(),
                  features_sha256=hashlib.sha256(args.features.read_bytes()).hexdigest() if args.features else None,
                  cases=len(cases), early_stops=len(early), corridor=cases)
    args.out.write_text(json.dumps(result, indent=2)+'\n', encoding='utf-8')
    print('corridor cases',len(cases),'early',len(early))
    print(next(c for c in cases if c['fps']==256 and c['speed']==140 and c['direction']==(1,0)))


if __name__=='__main__':
    main()
