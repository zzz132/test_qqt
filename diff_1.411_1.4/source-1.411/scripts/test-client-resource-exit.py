"""Execute the original image-cache release and exit guard in isolated x86.

Requires pefile and unicorn. Windows segment/SEH layout is modeled; the low
null page stays unmapped. String construction and external graphics/member
cleanup are explicit fixture boundaries. No live client or account is used.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import unittest

import pefile
from unicorn import Uc, UcError, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE, UC_HOOK_MEM_INVALID
from unicorn.x86_const import (UC_X86_REG_CS, UC_X86_REG_DS, UC_X86_REG_ES,
    UC_X86_REG_SS, UC_X86_REG_FS, UC_X86_REG_GDTR, UC_X86_REG_ESP,
    UC_X86_REG_EIP, UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EBX,
    UC_X86_REG_ESI, UC_X86_REG_EDI, UC_X86_REG_ECX)

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('exit_patch', ROOT /
    'deployment/9yue15/runtime/patches/client-resource-exit.py')
PATCH = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(PATCH)


def execute(data, live_cache, outer=False):
    pe = pefile.PE(data=data)
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(0x400000, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(0x400000, pe.get_memory_mapped_image())
    u.mem_map(0x2000000, 0x100000)
    u.mem_map(0x3000000, 0x100000)

    def put(address, value):
        u.mem_write(address, struct.pack('<I', value))

    def get(address):
        return struct.unpack('<I', u.mem_read(address, 4))[0]

    # FS:[0] lives in a real segment at TEB, not in a mapped null page.
    gdt, teb = 0x300d000, 0x300e000
    u.mem_write(gdt + 8, struct.pack('<Q', 0x00cf9b000000ffff))
    u.mem_write(gdt + 16, struct.pack('<Q', 0x00cf93000000ffff))
    u.mem_write(gdt + 24, struct.pack('<II', 0xfff | ((teb & 0xffff) << 16),
        ((teb >> 16) & 255) | (0x93 << 8) | (0x40 << 16) | (teb & 0xff000000)))
    u.reg_write(UC_X86_REG_GDTR, (0, gdt, 0xfff, 0))
    for reg, value in ((UC_X86_REG_CS, 8), (UC_X86_REG_DS, 16),
                      (UC_X86_REG_ES, 16), (UC_X86_REG_SS, 16), (UC_X86_REG_FS, 24)):
        u.reg_write(reg, value)
    stop, sp, filename, head, obj = 0x300f000, 0x20f0000, 0x3001000, 0x3002000, 0x3003000
    u.mem_write(filename, b'object/ui/game/gameTop.img\0')
    put(sp, stop)
    put(sp + 4, filename)
    put(sp + 8, 0xffffffff)
    put(0x7fb9b4, head if live_cache else 0)
    put(0x7fb9d8, head)
    for index in range(3):
        put(head + 4 * index, head)  # initialized, empty native tree
    for slot, stub in ((0x86203c, 0x300f100), (0x862038, 0x300f110),
                       (0x862018, 0x300f120), (0x862014, 0x300f130)):
        put(slot, stub)
    put(obj + 8, 2)  # native file-backed image object
    put(obj + 0x24, 0xffffffff)
    trace, cleanup, invalid = [], [], []

    def ret(pop=0, value=0):
        stack = u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EAX, value)
        u.reg_write(UC_X86_REG_EIP, get(stack))
        u.reg_write(UC_X86_REG_ESP, stack + 4 + pop)

    def hook(machine, address, size, _):
        if address in (0x47f505, 0x485c99):
            trace.append(address)
        if address == 0x40cc2a:  # image cache key formatting
            ret(value=filename)
        elif address == 0x40550b:  # std::string constructor
            ret(4, u.reg_read(UC_X86_REG_ECX))
        elif address == 0x401c71:  # std::string destructor
            ret()
        elif address in (0x300f100, 0x300f110):  # CRT Lockit
            ret()
        elif address == 0x300f120:  # std::string::c_str
            ret(value=filename)
        elif address in (0x40e2c8, 0x62028e, 0x300f130, 0x40e269):
            cleanup.append(address)
            ret(16 if address == 0x62028e else 0)

    def fault(machine, access, address, size, value, _):
        invalid.append((address, u.reg_read(UC_X86_REG_EIP)))
        return False

    u.hook_add(UC_HOOK_CODE, hook)
    u.hook_add(UC_HOOK_MEM_INVALID, fault)
    preserved = {UC_X86_REG_EBP: 0x2008000, UC_X86_REG_EBX: 0x12345678,
                 UC_X86_REG_ESI: 0x23456789, UC_X86_REG_EDI: 0x34567890}
    for reg, value in preserved.items():
        u.reg_write(reg, value)
    u.reg_write(UC_X86_REG_ECX, obj if outer else 0)
    u.reg_write(UC_X86_REG_ESP, sp)
    failed = False
    try:
        u.emu_start(0x47f400 if outer else 0x47f500, stop, count=20000)
    except UcError:
        failed = True
    return dict(failed=failed, ip=u.reg_read(UC_X86_REG_EIP), invalid=invalid,
                trace=trace, cleanup=cleanup, stack=u.reg_read(UC_X86_REG_ESP),
                expected_stack=sp + 4, seh=get(teb),
                registers_preserved=all(u.reg_read(r) == v for r, v in preserved.items()))


class ExitTests(unittest.TestCase):
    def test_reported_fault_reproduces_exactly(self):
        result = execute(self.original, False, outer=True)
        self.assertTrue(result['failed'])
        self.assertEqual(result['ip'], 0x485c99)
        self.assertEqual(result['invalid'], [(4, 0x485c99)])

    def test_destroyed_cache_release_returns_safely(self):
        result = execute(self.fixed, False)
        self.assertFalse(result['failed'])
        self.assertEqual(result['ip'], 0x300f000)
        self.assertEqual(result['trace'], [])
        self.assertEqual(result['stack'], result['expected_stack'])
        self.assertTrue(result['registers_preserved'])
        self.assertEqual(result['seh'], 0)

    def test_live_cache_runs_unchanged_native_release(self):
        original = execute(self.original, True)
        fixed = execute(self.fixed, True)
        self.assertFalse(original['failed'])
        self.assertEqual(original, fixed)
        self.assertEqual(fixed['trace'], [0x47f505, 0x485c99])

    def test_outer_destructor_continues_member_cleanup(self):
        for live in (False, True):
            result = execute(self.fixed, live, outer=True)
            self.assertFalse(result['failed'], result)
            self.assertEqual(result['cleanup'], [0x40e2c8, 0x62028e, 0x300f130, 0x40e269])
            self.assertEqual(result['stack'], result['expected_stack'])
            self.assertTrue(result['registers_preserved'])
            self.assertEqual(result['seh'], 0)

    def test_patch_verification_and_idempotence(self):
        self.assertTrue(PATCH.inspect(self.fixed))
        self.assertEqual(PATCH.patched_image(self.fixed), self.fixed)
        _, _, _, sections = PATCH.layout(self.fixed)
        owned = next(s for s in sections if s[0] == PATCH.SECTION_NAME)
        for index in (owned[3], PATCH.offset(sections, PATCH.HOOK_VA, 5),
                      PATCH.offset(sections, 0x4866bf, 4)):
            damaged = bytearray(self.fixed)
            damaged[index] ^= 1
            with self.assertRaises(ValueError):
                PATCH.inspect(damaged)

    def test_original_release_body_is_unchanged(self):
        _, _, _, before = PATCH.layout(self.original)
        _, _, _, after = PATCH.layout(self.fixed)
        for address, size in ((0x47f505, 0xcb), (0x47f400, 0xc8),
                              (0x485c60, 0xcd), (0x4866b0, 0x22)):
            a, b = PATCH.offset(before, address, size), PATCH.offset(after, address, size)
            self.assertEqual(self.original[a:a + size], self.fixed[b:b + size])


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    ExitTests.original = args.client.read_bytes()
    ExitTests.fixed = PATCH.patched_image(ExitTests.original)
    result = unittest.TextTestRunner(verbosity=2).run(unittest.defaultTestLoader.loadTestsFromTestCase(ExitTests))
    args.output.write_text(json.dumps(dict(passed=result.wasSuccessful(), tests=result.testsRun,
        client_sha256=hashlib.sha256(ExitTests.original).hexdigest(),
        candidate_sha256=hashlib.sha256(ExitTests.fixed).hexdigest(),
        reproduced_ip='0x00485c99', reproduced_read='0x4',
        limitations=['String/Lockit and graphics/member cleanup are fixture boundaries',
                     'Active empty-cache path; no full cache population or live GUI shutdown validation']), indent=2) + '\n', encoding='utf-8')
    raise SystemExit(0 if result.wasSuccessful() else 1)
