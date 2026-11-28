"""Run retail chat routing in isolated x86 emulation; never launch the client.

The command-name lookup, /KINCHAT off state writes and caller branch bytes are
native. CString/CRT helpers, parser tokenization, UI interfaces and networking
are explicit fixtures. This diagnoses dispatch, not a live multiplayer session.
Requires pefile and unicorn. Inputs are read-only; --fixed is a separately
patched copy produced by qqt-static-staff-dissolve.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EBX,
    UC_X86_REG_ECX, UC_X86_REG_EDI, UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_ESP)

BASE, DATA, STACK = 0x10000000, 0x03000000, 0x02000000
OLD_HASH = '69360e75a948f006e180114c390e60f846c0f52bb68949bdd71d4facccde7dc6'


def machine(raw):
    pe = pefile.PE(data=raw)
    assert pe.OPTIONAL_HEADER.ImageBase == BASE
    image = pe.get_memory_mapped_image()
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(BASE, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(BASE, image)
    u.mem_map(DATA, 0x100000)
    u.mem_map(STACK, 0x100000)
    return u


def put(u, at, value): u.mem_write(at, struct.pack('<I', value))
def get(u, at): return struct.unpack('<I', u.mem_read(at, 4))[0]


def string(u, at):
    out = bytearray()
    while u.mem_read(at + len(out), 1) != b'\0':
        out.extend(u.mem_read(at + len(out), 1))
        assert len(out) < 2048
    return bytes(out)


def ret(u, value=0, pop=0):
    sp = u.reg_read(UC_X86_REG_ESP)
    u.reg_write(UC_X86_REG_EAX, value)
    u.reg_write(UC_X86_REG_EIP, get(u, sp))
    u.reg_write(UC_X86_REG_ESP, sp + 4 + pop)


def command_id(raw, command):
    u = machine(raw)
    frame, word, compare = STACK + 0x8000, DATA + 0x1000, DATA + 0x70000
    u.mem_write(word, command.split(' ', 1)[0].encode('gbk') + b'\0')
    put(u, frame + 8, word)
    put(u, BASE + 0x73d2c, compare)
    u.reg_write(UC_X86_REG_EBP, frame)
    u.reg_write(UC_X86_REG_ESP, frame - 0x100)
    def hook(uc, address, size, _):
        if address == compare:
            sp = uc.reg_read(UC_X86_REG_ESP)
            a, b = string(uc, get(uc, sp + 4)), string(uc, get(uc, sp + 8))
            ret(uc, int(a.lower() != b.lower()))
        elif address == BASE + 0x49e10:  # CString destructor boundary
            ret(uc)
        elif address == BASE + 0x3a388:
            uc.emu_stop()
    u.hook_add(UC_HOOK_CODE, hook)
    u.emu_start(BASE + 0x3a0b7, BASE + 0x3a390, count=10000)
    return u.reg_read(UC_X86_REG_ESI)


def kinchat_off(raw):
    u = machine(raw)
    section, parsed, compare = DATA, DATA + 0x20000, DATA + 0x70000
    put(u, parsed, 0x1b)
    u.mem_write(parsed + 0x28, b'off\0')
    put(u, section + 0xc5dc, 123456)
    u.mem_write(section + 0xc5e0, b'X' * 40)
    put(u, BASE + 0x73dc8, compare)
    u.reg_write(UC_X86_REG_ESI, section)
    u.reg_write(UC_X86_REG_EDI, parsed)
    u.reg_write(UC_X86_REG_EBP, STACK + 0x8000)
    u.reg_write(UC_X86_REG_ESP, STACK + 0x7000)
    calls = []
    def hook(uc, address, size, _):
        sp = uc.reg_read(UC_X86_REG_ESP)
        if address == BASE + 0x198d:  # current chat UI category
            ret(uc)
        elif address == compare:
            ret(uc, int(string(uc, get(uc, sp + 4)) != string(uc, get(uc, sp + 8))))
        elif address == BASE + 0x2621:  # reset whisper recipient boundary
            calls.append((get(uc, sp + 4), get(uc, sp + 8)))
            ret(uc, pop=8)
        elif address == BASE + 0x499bc:  # memset
            at, value, length = (get(uc, sp + n) for n in (4, 8, 12))
            uc.mem_write(at, bytes([value & 255]) * length)
            ret(uc, at)
        elif address == BASE + 0x256f7:  # success return before SEH epilogue
            uc.emu_stop()
    u.hook_add(UC_HOOK_CODE, hook)
    u.emu_start(BASE + 0x2504d, BASE + 0x266e2, count=10000)
    assert u.reg_read(UC_X86_REG_EAX) == 1
    assert calls == [(0, 0)] and get(u, section + 0xc5dc) == 0
    assert bytes(u.mem_read(section + 0xc5e0, 40)) == bytes(40)


def route(raw, command, command_number, recognized):
    u = machine(raw)
    text, sp = DATA + 0x20000, STACK + 0x8000
    u.mem_write(text, command.encode('gbk') + b'\0')
    put(u, sp, DATA + 0x80000)
    put(u, sp + 4, text)
    put(u, sp + 8, len(command.encode('gbk')))
    u.reg_write(UC_X86_REG_ESP, sp)
    u.reg_write(UC_X86_REG_ECX, DATA)
    result = []
    ends = {0x24e0f: 'invalid', 0x24e68: 'invalid', 0x24e94: 'send', 0x24ee2: 'done'}
    def hook(uc, address, size, _):
        if address == BASE + 0x1b18:  # parser tokenization boundary
            stack = uc.reg_read(UC_X86_REG_ESP)
            put(uc, get(uc, stack + 4), command_number)
            ret(uc, int(command.startswith('/')))
        elif address == BASE + 0x1212:  # native handler result, checked separately above
            ret(uc, recognized, 4)
        elif address - BASE in ends:
            if address == BASE + 0x24e68 and bytes(uc.mem_read(address, 1)) == b'\xeb':
                return  # repaired unknown-command jump, not the old error block
            result.append(ends[address - BASE])
            uc.emu_stop()
    u.hook_add(UC_HOOK_CODE, hook)
    u.emu_start(BASE + 0x24dcb, BASE + 0x24eee, count=1000)
    assert len(result) == 1, result
    return result[0]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--legacy', type=Path, required=True)
    ap.add_argument('--fixed', type=Path, required=True)
    args = ap.parse_args()
    legacy, fixed = args.legacy.read_bytes(), args.fixed.read_bytes()
    assert hashlib.sha256(legacy).hexdigest() == OLD_HASH, 'unexpected native fixture'
    assert legacy[0x61a2c:0x61a38].decode('gbk') == '输入无效命令'
    original = bytearray(legacy)
    original[0x24e07:0x24e0f] = bytes.fromhex('39bdd8f7ffff7547')
    original[0x24e66:0x24e68] = bytes.fromhex('757a')
    original = bytes(original)
    assert fixed[0x24e66:0x24e6e] == bytes.fromhex('757aeb2a90909090')
    # Ensure the independently built Go patch changed only this dispatch site.
    assert fixed[:0x24e66] == legacy[:0x24e66] and fixed[0x24e6e:] == legacy[0x24e6e:]
    assert command_id(legacy, '/kinchat off') == 0x1b
    kinchat_off(legacy)
    tests = []
    for command in ['/kinchat off', '/kinchat on', '/whoami', '/qqt screen source',
                    '/qqt petcodex 3 0', '/qqt events status', '/qqt pve-tier sync',
                    '/解散房间 400', '/unknown-command', 'normal chat']:
        number = command_id(legacy, command) if command.startswith('/') else 0
        recognized = int(number != 0)
        before = route(legacy, command, number, recognized)
        after = route(fixed, command, number, recognized)
        retail = route(original, command, number, recognized)
        assert after == ('done' if recognized else 'send'), (command, after)
        assert before == ('invalid' if recognized else 'send'), (command, before)
        if recognized:
            assert retail == 'done', (command, retail)
        tests.append({'command': command, 'native_id': number, 'retail': retail, 'legacy': before, 'fixed': after})
    print(json.dumps({'legacy_sha256': OLD_HASH, 'fixed_sha256': hashlib.sha256(fixed).hexdigest(),
        'kinchat_off_native_state_reset': True, 'cases': tests,
        'scope': 'isolated native dispatch emulation; no live server/player database'}, ensure_ascii=True, indent=2))


if __name__ == '__main__': main()
