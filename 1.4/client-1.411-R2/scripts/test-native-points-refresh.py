"""Run QQTSection's real absolute-balance writes in an isolated x86 emulator.

Inputs are read only. No DLL initializer, client, account or network is run.
The decoded TDR struct starts at the proven handler body; profile lookup,
pattern-list storage and logging are explicit boundaries. Native writes and
the original refresh callback execute unchanged. Requires pefile/unicorn.
"""
import argparse
import hashlib
import struct
from pathlib import Path

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EDI, UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_ESP


BASE, DATA, STACK = 0x10000000, 0x03000000, 0x02000000
SECTION, MESSAGE, PUBLIC_PROFILE, ROLE_PROFILE = DATA, DATA + 0x10000, DATA + 0x20000, DATA + 0x21000


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client_root", type=Path)
    args = parser.parse_args()
    source = args.client_root / "QQTSection.dll"
    raw = source.read_bytes()
    pe = pefile.PE(data=raw)
    assert pe.OPTIONAL_HEADER.ImageBase == BASE
    image = pe.get_memory_mapped_image()
    # Fail rather than exercise a guessed handler in another client version.
    assert image[0x20591:0x2059a] == bytes.fromhex("807e3c008d463c76") + b"\x0e"
    assert image[0x206bc:0x206c8] == bytes.fromhex("8b461883c4108987dc010000")
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(BASE, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(BASE, image)
    u.mem_map(DATA, 0x30000)
    u.mem_map(STACK, 0x10000)

    def put(address, value):
        u.mem_write(address, struct.pack("<I", value))

    def get(address):
        return struct.unpack("<I", u.mem_read(address, 4))[0]

    def ret(pop, value):
        sp = u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EAX, value)
        u.reg_write(UC_X86_REG_EIP, get(sp))
        u.reg_write(UC_X86_REG_ESP, sp + 4 + pop)

    def hook(uc, address, size, data):
        if address == 0x10002888:  # pattern list storage boundary
            ret(8, 0)
        elif address == 0x10001a37:  # UIN-indexed public profile lookup
            ret(4, PUBLIC_PROFILE)
        elif address == 0x1000164a:  # own role profile lookup
            ret(4, ROLE_PROFILE)
        elif address == 0x10001ec4:  # variadic debug logger
            ret(0, 0)

    u.hook_add(UC_HOOK_CODE, hook)
    put(SECTION + 0x1a8, 1000001)
    public_offsets = [0x20, 0x24, 0x28, 0x2c, 0x30, 0x34, 0x1c, 0x3f, 0x43, 0x47, 0x4b, 0xe8]
    role_offsets = [0x24, 0x28, 0x2c, 0x30, 0x34, 0x38, 0x20, 0x43, 0x47, 0x4b, 0x4f, 0x23a0]
    own_offsets = [0x1cc, 0x1d0, 0x1d4, 0x1d8, 0x1dc, 0x1e0, 0x1c8, 0x1eb, 0x1ef, 0x1f3, 0x1f7, 0x2548]
    input_indices = [2, 3, 4, 5, 6, 8, 9, 10, 11, 12, 13, 14]
    for experience, courage in [(10000, 20000), (7500, 15000), (7500, 15000), (0, 0), (0, 0)]:
        values = [1000001, 1234, 1, 2, 3, 4, experience, 5, 625, 6, 7, 8, 9, courage, 10]
        u.mem_write(MESSAGE, struct.pack("<15I", *values) + b"\x01\x01" + struct.pack("<IHI", 200, 1, 500))
        u.reg_write(UC_X86_REG_EBP, STACK + 0x8000)
        u.reg_write(UC_X86_REG_ESP, STACK + 0x7f00)
        u.reg_write(UC_X86_REG_EDI, SECTION)
        u.reg_write(UC_X86_REG_ESI, MESSAGE)
        u.emu_start(0x10020591, 0x1002072a, count=3000)
        assert u.reg_read(UC_X86_REG_EIP) == 0x1002072a
        expected = [values[index] for index in input_indices]
        for address, offsets in [(PUBLIC_PROFILE, public_offsets), (ROLE_PROFILE, role_offsets), (SECTION, own_offsets)]:
            assert [get(address + offset) for offset in offsets] == expected
    print("PASS: real QQTSection handler replaces own/public/role balances, including decreases, zero and duplicate refresh")
    print("QQTSection.dll SHA256:", hashlib.sha256(raw).hexdigest())


if __name__ == "__main__":
    main()
