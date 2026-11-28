"""Run the complete retail x86 room-member callback before/after suppression.

UI/COM and memory-copy boundaries are recorded doubles; native dispatch, seat
updates, arguments, continuation and return execute from the actual DLL. No
game or server is launched. Both preferred and relocated loads are covered.
"""
import argparse
import hashlib
import itertools
import json
import struct
from pathlib import Path

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (
    UC_X86_REG_EAX, UC_X86_REG_EBX, UC_X86_REG_ECX, UC_X86_REG_EDX,
    UC_X86_REG_ESI, UC_X86_REG_EDI, UC_X86_REG_EBP, UC_X86_REG_ESP,
    UC_X86_REG_EIP,
)

DATA, STACK = 0x03000000, 0x02000000
CONTROLLER, ROOT, VIEW, CHAT = (DATA + x for x in (0x10000, 0x28000, 0x38000, 0x39000))
FRIENDS, MEMBER, STOP = DATA + 0x3C000, DATA + 0x1000, DATA + 0x7F000
QUERY, OUTPUT, FORMAT, FRIEND = (DATA + x for x in (0x70000, 0x70010, 0x70020, 0x70030))


def put(u, p, v):
    u.mem_write(p, struct.pack('<I', v & 0xffffffff))


def get(u, p):
    return struct.unpack('<I', u.mem_read(p, 4))[0]


def string(u, p):
    result = bytearray()
    while u.mem_read(p + len(result), 1) != b'\0':
        result.extend(u.mem_read(p + len(result), 1))
        assert len(result) < 512
    return bytes(result)


def ret(u, value=0, pop=0):
    sp = u.reg_read(UC_X86_REG_ESP)
    u.reg_write(UC_X86_REG_EAX, value)
    u.reg_write(UC_X86_REG_EIP, get(u, sp))
    u.reg_write(UC_X86_REG_ESP, sp + 4 + pop)


def run(raw, base, identity, slot, quiet, who, null=False):
    pe = pefile.PE(data=raw)
    pe.relocate_image(base)
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(base, pe.get_memory_mapped_image())
    u.mem_map(DATA, 0x100000)
    u.mem_map(STACK, 0x100000)
    put(u, CONTROLLER + 0x11FDC, ROOT)
    put(u, ROOT + 0x2C, VIEW)
    put(u, ROOT + 0xC54C, FRIENDS)
    for obj, offset, fn in ((VIEW, 0x14, QUERY), (CHAT, 0x18, OUTPUT), (FRIENDS, 0x1C, FRIEND)):
        put(u, obj, obj + 0x100)
        put(u, obj + 0x100 + offset, fn)
    put(u, base + 0x73DA0, FORMAT)
    put(u, CONTROLLER + 0x11FE4, 100)
    put(u, CONTROLLER + 0x11FE8, 200)
    put(u, MEMBER, (100, 200, 300)[who])
    u.mem_write(MEMBER + 4, '\u6d4b\u8bd5'.encode('gbk') + b'\0')
    put(u, MEMBER + 0x20, identity)
    u.mem_write(MEMBER + 0x18, struct.pack('<H', 19))
    member_before = bytes(u.mem_read(MEMBER, 0x23E8))
    events, messages, formats = [], [], []

    def hook(uc, address, size, _):
        s = uc.reg_read(UC_X86_REG_ESP)
        if address == QUERY:
            assert get(uc, s + 4) == VIEW
            put(uc, get(uc, s + 12), CHAT)
            events.append(('query',))
            ret(uc, 0, 12)
        elif address == base + 0x499CE:
            dest, src, length = (get(uc, s + i) for i in (4, 8, 12))
            assert length == 0x23E8 and src == MEMBER
            events.append(('copy', dest - CONTROLLER, length))
            uc.mem_write(dest, bytes(uc.mem_read(src, length)))
            ret(uc, dest)
        elif address == base + 0x21DF:
            assert uc.reg_read(UC_X86_REG_ECX) == CONTROLLER
            events.append(('mode', quiet))
            ret(uc, quiet)
        elif address == base + 0x1B2C:
            assert uc.reg_read(UC_X86_REG_ECX) == CONTROLLER
            events.append(('seat', get(uc, s + 4)))
            ret(uc, 0, 4)
        elif address == FORMAT:
            out, fmt, name = (get(uc, s + i) for i in (4, 8, 12))
            fmt = string(uc, fmt)
            assert fmt.count(b'%s') == 1 and name == MEMBER + 4
            result = fmt.replace(b'%s', string(uc, name))
            formats.append(fmt.decode('gbk'))
            uc.mem_write(out, result + b'\0')
            ret(uc, len(result))
        elif address == OUTPUT:
            obj, kind, flag, text, color = (get(uc, s + i) for i in (4, 8, 12, 16, 20))
            assert (obj, kind, flag, color) == (CHAT, 2, 0, 0xB8FF79)
            messages.append(string(uc, text).decode('gbk'))
            ret(uc, 0, 20)
        elif address == FRIEND:
            args = tuple(get(uc, s + i) for i in (4, 8, 12, 16, 20))
            assert args == (FRIENDS, 19, 300, 0xffffffff, 0)
            events.append(('friend',) + args)
            ret(uc, 0, 20)
        elif address in (base + 0x2211, base + 0x19FB):
            assert uc.reg_read(UC_X86_REG_ECX) == CONTROLLER
            events.append(('refresh', address - base))
            ret(uc, 0x12345678)
        elif address == base + 0x2275:
            assert uc.reg_read(UC_X86_REG_ECX) == CONTROLLER
            events.append(('update', get(uc, s + 4)))
            ret(uc, 0, 4)

    u.hook_add(UC_HOOK_CODE, hook)
    sp = STACK + 0xF0000
    preserved = {UC_X86_REG_EBX: 0x55AABBCC, UC_X86_REG_ESI: 0x11223344,
                 UC_X86_REG_EDI: 0x44332211, UC_X86_REG_EBP: 0x99ABCDEF}
    for reg, value in preserved.items():
        u.reg_write(reg, value)
    u.reg_write(UC_X86_REG_ESP, sp)
    u.reg_write(UC_X86_REG_ECX, CONTROLLER)
    u.mem_write(sp, struct.pack('<3I', STOP, 0 if null else MEMBER, slot & 0xffffffff))
    u.emu_start(base + 0xA7DC, STOP, count=20000)
    assert u.reg_read(UC_X86_REG_ESP) == sp + 12, 'unbalanced member callback stack'
    assert all(u.reg_read(reg) == value for reg, value in preserved.items()), 'callee register corruption'
    assert bytes(u.mem_read(MEMBER, 0x23E8)) == member_before, 'mutated authenticated member input'
    state = bytes(u.mem_read(CONTROLLER, 0x12400))
    if not null and 0 <= slot <= 7:
        dest = CONTROLLER + slot * 0x23E8 + 0x9C
        expected = bytearray(member_before)
        if quiet and not ((identity >> 8) & 7):
            expected[0x1B] = 1  # retail mode-specific seat flag, after the copy
        assert bytes(u.mem_read(dest, 0x23E8)) == expected, (hex(base), hex(identity), slot, quiet, who)
        assert events[-1] == ('update', 0), 'skipped join continuation'
    else:
        assert not events and not messages, 'invalid input produced events'
    return dict(events=events, messages=messages, formats=formats, state=hashlib.sha256(state).hexdigest())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--original', type=Path, required=True)
    parser.add_argument('--fixed', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    old, new = args.original.read_bytes(), args.fixed.read_bytes()
    assert len(old) == len(new)
    pe = pefile.PE(data=old)
    offset = pe.get_offset_from_rva(0xA897)
    assert old[:offset] == new[:offset] and old[offset + 16:] == new[offset + 16:]
    for block in getattr(pe, 'DIRECTORY_ENTRY_BASERELOC', []):
        for entry in block.entries:
            if entry.type:
                assert not (entry.rva < 0xA8A7 and entry.rva + 4 > 0xA897), 'fixup overlaps patch'
    cases = []
    identities = (0, 2, 4, 0x100, 0x200, 0x10000, 0x20000, 0x40000,
                  0x80000, 0x60000, 0xC0000, 0x90000, 0xF0000, 0x70706, 0x80004)
    for base, identity, slot, quiet, who in itertools.product(
            (0x10000000, 0x12000000), identities, (0, 7), (0, 1), (0, 1, 2)):
        baseline = run(old, base, identity, slot, quiet, who)
        fixed = run(new, base, identity, slot, quiet, who)
        assert baseline['events'] == fixed['events'] and baseline['state'] == fixed['state']
        suppressed = bool(identity & 0x70006) and not quiet
        if suppressed:
            assert len(baseline['messages']) == 1 and '\u5de1\u5bdf\u5458\u5e2e\u52a9' in baseline['messages'][0]
            assert not fixed['messages'] and not fixed['formats'], 'staff message still rendered'
        else:
            assert baseline['messages'] == fixed['messages'] and baseline['formats'] == fixed['formats']
        cases.append(dict(base=hex(base), identity=hex(identity), slot=slot, quiet=quiet, who=who,
                          suppressed=suppressed, original=baseline, fixed=fixed))
    for base, slot, null in itertools.product((0x10000000, 0x12000000), (-1, 8, 0), (False, True)):
        if slot == 0 and not null:
            continue
        assert run(old, base, 0x40000, slot, 0, 0, null) == run(new, base, 0x40000, slot, 0, 0, null)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(dict(original_sha256=hashlib.sha256(old).hexdigest(),
        fixed_sha256=hashlib.sha256(new).hexdigest(), cases=cases), ensure_ascii=False, indent=2), encoding='utf-8')
    print('PASS:', len(cases), 'native room-member cases plus 10 invalid-input cases; only staff entry notices removed')


if __name__ == '__main__':
    main()
