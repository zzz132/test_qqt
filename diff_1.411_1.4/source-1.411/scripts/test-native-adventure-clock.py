#!/usr/bin/env python3
"""Exercise the original PVE clock and HUD arithmetic in isolated x86 memory.

Requires pefile and unicorn. Reads the explicitly supplied Client.exe; never
starts or attaches to a game process. This checks native arithmetic, not a
rendered game window.
"""

import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32
from unicorn.x86_const import (
    UC_X86_REG_EBP, UC_X86_REG_EBX, UC_X86_REG_ECX,
    UC_X86_REG_ESI, UC_X86_REG_ESP,
)


def verify(client):
    raw = client.read_bytes()
    pe = pefile.PE(data=raw)
    base = pe.OPTIONAL_HEADER.ImageBase
    assert base == 0x400000 and pe.FILE_HEADER.Machine == 0x14C
    mapped = pe.get_memory_mapped_image()
    assert pe.get_data(0x608F8D - base, 15) == bytes.fromhex(
        "8b87aa0500008b710469c0e8030000"
    ), "unrecognized PVE seconds-to-milliseconds initializer"
    assert pe.get_data(0x6094D6 - base, 4) == bytes.fromhex("8b4114c3")
    assert pe.get_data(0x79ED14 - base, 10) == b"%02d:%02d\0"
    uc = Uc(UC_ARCH_X86, UC_MODE_32)
    uc.mem_map(base, (len(mapped) + 0xFFF) & ~0xFFF)
    uc.mem_write(base, mapped)
    uc.mem_map(0x100000, 0x200000)
    begin, rule, game, scene, stack = 0x110000, 0x120000, 0x130000, 0x140000, 0x280000

    def write32(address, value):
        uc.mem_write(address, struct.pack("<I", value))

    def read32(address):
        return struct.unpack("<I", uc.mem_read(address, 4))[0]

    def execute(start, end):
        uc.emu_start(start, end, timeout=1_000_000, count=1000)

    results = []
    cases = [
        (1500, 0, "25:00"), (1500, 1000, "24:59"),
        (1500, 1_499_000, "00:01"), (1500, 1_500_000, "00:00"),
        (1500, 1_501_000, "00:00"), (300, 0, "05:00"),
        (600_000, 0, "10000:00"),
    ]
    for seconds, elapsed, expected in cases:
        write32(rule, 0x7A429C)
        write32(rule + 4, game)
        write32(begin + 0x5AA, seconds)
        write32(stack, 0x100000)
        write32(stack + 4, begin)
        write32(stack + 8, 0)
        uc.reg_write(UC_X86_REG_ESP, stack)
        uc.reg_write(UC_X86_REG_ECX, rule)
        # Stop before the scene constructor; the real PVE duration is stored.
        execute(0x608F83, 0x608FA9)
        native_ms = read32(rule + 0x14)
        assert native_ms == seconds * 1000

        write32(scene + 0x37F8, game)
        write32(game + 0x4EA4, rule)
        write32(scene + 0x3838, elapsed)
        uc.reg_write(UC_X86_REG_ESP, stack)
        uc.reg_write(UC_X86_REG_ESI, scene)
        # Actual HUD arithmetic calls the actual PVE vtable getter twice.
        execute(0x5B84B9, 0x5B84FC)
        remaining = uc.reg_read(UC_X86_REG_EBX)
        write32(stack, 0x100000)
        write32(stack + 4, remaining)
        uc.reg_write(UC_X86_REG_ESP, stack)
        execute(0x534F10, 0x534F3A)
        frame = uc.reg_read(UC_X86_REG_EBP)
        label = "%02d:%02d" % (read32(frame - 4), read32(frame - 8))
        assert label == expected, (seconds, elapsed, label, expected)
        results.append({
            "wire_seconds": seconds, "native_limit_ms": native_ms,
            "elapsed_ms": elapsed, "label": label,
            "fits_original_five_character_label": len(label) <= 5,
        })
    return {"client_sha256": hashlib.sha256(raw).hexdigest(), "cases": results,
            "scope": "original x86 PVE initializer and HUD arithmetic; no live game process"}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    report = json.dumps(verify(args.client), ensure_ascii=False, indent=2)
    if args.output:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(report + "\n", encoding="utf-8")
    print(report)
