#!/usr/bin/env python3
"""Isolated x86 ABI checks; never starts or attaches to an installed Client.

First compile/run native/qqt-adventure-security/adapter_test.cpp with a JSON
output path, then pass that path here. The native fixture uses a public test
key only. --deps optionally points at the existing isolated Unicorn package.
"""
import argparse
import json
import struct
import sys
from pathlib import Path


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("fixture", type=Path)
    parser.add_argument("--deps", type=Path)
    parser.add_argument("--pydeps", type=Path)
    parser.add_argument("--net-center", type=Path)
    parser.add_argument("--packet-output", type=Path)
    parser.add_argument("--tdr-fixture", type=Path)
    args = parser.parse_args()
    if args.deps:
        sys.path.insert(0, str(args.deps.resolve()))
    if args.pydeps:
        sys.path.insert(0, str(args.pydeps.resolve()))
    from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
    from unicorn.x86_const import (
        UC_X86_REG_EAX, UC_X86_REG_EBX, UC_X86_REG_ECX, UC_X86_REG_EDX,
        UC_X86_REG_ESI, UC_X86_REG_EDI, UC_X86_REG_EBP, UC_X86_REG_ESP,
        UC_X86_REG_EFLAGS,
    )
    fixture = json.loads(args.fixture.read_text(encoding="utf-8"))
    regs = [UC_X86_REG_EAX, UC_X86_REG_EBX, UC_X86_REG_ECX, UC_X86_REG_EDX,
            UC_X86_REG_ESI, UC_X86_REG_EDI, UC_X86_REG_EBP, UC_X86_REG_ESP]
    source = bytes.fromhex("000f4241112233440012781100000016000030390000066a00000642")
    if args.tdr_fixture:
        original_tdr = json.loads(args.tdr_fixture.read_text(encoding="utf-8"))
        assert bytes.fromhex(original_tdr["request_play_hex"]) == source, "original TDR output no longer agrees with the native adapter fixture"
        source = bytes.fromhex(original_tdr["request_play_hex"])
    rewritten = bytes.fromhex(fixture["request_play_hex"])
    assert len(rewritten) == 83
    for kind, fail in [("first", False), ("next", False), ("send", False), ("send", True)]:
        uc = Uc(UC_ARCH_X86, UC_MODE_32)
        for address, size in [(0x100000, 0x30000), (0x200000, 0x10000),
                              (0x300000, 0x30000), (0x400000, 0x40000),
                              (0x500000, 0x20000), (0x600000, 0x1000)]:
            uc.mem_map(address, size)
        slot = {"first": 0, "next": 1, "send": 2}[kind]
        entry, callback, target = 0x100000 + slot * 0x10000, 0x300000 + slot * 0x10000, 0x400000 + slot * 0x10000
        uc.mem_write(entry, bytes.fromhex(fixture[kind + "_stub"]))
        uc.mem_write(callback, b"\xc2" + struct.pack("<H", 12 if kind == "send" else 4))
        initial = [0x11111111, 0x22222222, 0x33333333, 0x44444444,
                   0x500000, 0x66666666, 0x208000, 0x207000]
        for register, value in zip(regs, initial):
            uc.reg_write(register, value)
        uc.reg_write(UC_X86_REG_EFLAGS, 0x246)
        uc.mem_write(initial[7], struct.pack("<II", 0x700000, 0x600000))
        uc.mem_write(0x600000, struct.pack("<II", 11, 1600))
        uc.mem_write(initial[6] - 0x2360, struct.pack("<II", 19, 1601))
        uc.mem_write(initial[4] + 0x0e, struct.pack("<I", 0x778899aa))
        uc.mem_write(initial[4] + 0x21e4, struct.pack("<H", 7))
        uc.mem_write(initial[4] + 0x20a8, struct.pack("<I", 0x510100))
        uc.mem_write(0x510100, struct.pack("<I", 0xdeadbeef))
        uc.mem_write(initial[6] - 0x11a8, source)
        uc.mem_write(initial[6] - 0x14, struct.pack("<I", len(source)))
        calls, stops = [], []

        def hook(machine, address, _size, _data):
            if address == callback:
                esp = machine.reg_read(UC_X86_REG_ESP)
                arguments = struct.unpack("<" + "I" * (3 if kind == "send" else 1),
                                          bytes(machine.mem_read(esp + 4, 12 if kind == "send" else 4)))
                calls.append(arguments)
                if kind == "first":
                    assert arguments == (0x600000,)
                elif kind == "next":
                    assert arguments == (initial[6] - 0x2360,)
                else:
                    assert arguments == (initial[6] - 0x11a8, initial[6] - 0x14, 7)
                    assert bytes(machine.mem_read(arguments[0], len(source))) == source
                    machine.mem_write(arguments[0], rewritten if not fail else source)
                    machine.mem_write(arguments[1], struct.pack("<I", len(rewritten) if not fail else 0))
                # A real stdcall callback may clobber volatile registers/flags.
                machine.reg_write(UC_X86_REG_EAX, 0 if fail else 1)
                machine.reg_write(UC_X86_REG_ECX, 0xaaaaaaaa)
                machine.reg_write(UC_X86_REG_EDX, 0xbbbbbbbb)
                machine.reg_write(UC_X86_REG_EFLAGS, 0x202)
            if address in (target, 0x430000):
                stops.append(address)
                machine.emu_stop()

        uc.hook_add(UC_HOOK_CODE, hook)
        uc.emu_start(entry, 0, count=100)
        assert len(calls) == 1 and stops == [0x430000 if fail else target], (kind, fail, calls, stops)
        expected = initial[:]
        if kind == "next":
            expected[0], expected[5] = 0x778899aa, initial[4] + 0x0e
        if kind == "send" and not fail:
            expected[0], expected[2] = 0xdeadbeef, 0x510100
        assert [uc.reg_read(register) for register in regs] == expected, (kind, fail)
        assert uc.reg_read(UC_X86_REG_EFLAGS) == 0x246, (kind, fail)
        if kind == "send":
            assert struct.unpack("<I", bytes(uc.mem_read(initial[6] - 0x14, 4)))[0] == (0 if fail else 83)
    print("x86 first-stage, next-stage and complete-TDR send hooks passed: native offsets, stdcall stack, all registers/flags, encrypted length and fail-closed branch.")
    if args.net_center:
        if not args.packet_output:
            parser.error("--net-center requires --packet-output")
        emulate_netcenter(args.net_center, args.packet_output, fixture, source, rewritten)


def emulate_netcenter(module, output, fixture, source, rewritten):
    """Run original REQUEST_PLAY framing, QQTEA and queue instructions.

    Only external factory/TDR output, sequence source, CRT and Winsock imports
    are fixtures. The original native inner/outer builders and TEA rounds run
    unchanged; no native Client is executed. TDR output and AES rewrite are the
    separately tested native adapter's byte fixture, not a Python reimplementation.
    """
    import hashlib
    import pefile
    from capstone import Cs, CS_ARCH_X86, CS_MODE_32
    from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
    from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

    raw = module.read_bytes()
    expected_hash = "bb52a9dcc5957d9f243b279777f34cd8793b5e304bd14f48745619c20eca9d32"
    assert hashlib.sha256(raw).hexdigest() == expected_hash, "unsupported NetCenter binary; no emulation"
    pe = pefile.PE(data=raw)
    base = pe.OPTIONAL_HEADER.ImageBase
    assert base == 0x10000000
    image = pe.get_memory_mapped_image()
    uc = Uc(UC_ARCH_X86, UC_MODE_32)
    uc.mem_map(base, (len(image) + 0xfff) & ~0xfff)
    uc.mem_write(base, image)
    for address, size in [(0x120000, 0x1000), (0x200000, 0x100000),
                          (0x300000, 0x30000), (0x500000, 0x10000), (0x600000, 0x10000)]:
        uc.mem_map(address, size)
    stub = bytearray.fromhex(fixture["send_stub"])
    for instruction in Cs(CS_ARCH_X86, CS_MODE_32).disasm(stub, 0x120000):
        if instruction.bytes[0] == 0xe9:
            old_target = instruction.address + 5 + struct.unpack("<i", instruction.bytes[1:])[0]
            target = {0x420000: base + 0x194a4, 0x430000: base + 0x195ee}[old_target]
            offset = instruction.address - 0x120000 + 1
            stub[offset:offset+4] = struct.pack("<i", target - instruction.address - 5)
    uc.mem_write(0x120000, bytes(stub))
    uc.mem_write(base + 0x1949c, b"\xe9" + struct.pack("<i", 0x120000 - base - 0x1949c - 5) + b"\x90" * 3)

    def word(address, value):
        uc.mem_write(address, struct.pack("<I", value))

    # A real NetCenter instance's verified fields; service factories are local
    # inert vtables. The original code selects the correct encryption record.
    word(0x500004, 0x500100)
    word(0x500100, 0x500200)
    word(0x500214, 0x301000)
    word(0x600000, 0x600100)
    word(0x600110, 0x302000)
    word(0x600200, 0x600300)
    word(0x600320, 0x304000)
    word(0x600400, 0x600500)
    word(0x600508, 0x303000)
    word(0x5020a8, 0x600400)
    word(0x5020b0, 1000001)
    uc.mem_write(0x5020b4, bytes(range(0x10, 0x20)))
    uc.mem_write(0x5020c4, bytes(range(0x20, 0x40)))
    uc.mem_write(0x502144, b"\x20")
    uc.mem_write(0x5021e0, struct.pack("<H", 0xffff))
    uc.mem_write(0x5021e4, struct.pack("<H", 7))
    word(0x600800, 1000001)
    esp = 0x2f0000
    uc.mem_write(esp, struct.pack("<III", 0x305000, 0x600800, 0))
    uc.reg_write(UC_X86_REG_ESP, esp)
    uc.reg_write(UC_X86_REG_ECX, 0x500000)
    completed, packets, calls, recent = [], [], [], []

    def finish(result=0, pop=0):
        current = uc.reg_read(UC_X86_REG_ESP)
        destination = struct.unpack("<I", bytes(uc.mem_read(current, 4)))[0]
        uc.reg_write(UC_X86_REG_ESP, current + 4 + pop)
        uc.reg_write(UC_X86_REG_EAX, result)
        uc.reg_write(UC_X86_REG_EIP, destination)

    def hook(machine, address, _size, _data):
        recent.append(address)
        del recent[:-12]
        stack = machine.reg_read(UC_X86_REG_ESP)
        def args(count):
            return struct.unpack("<" + "I" * count, bytes(machine.mem_read(stack + 4, count * 4)))
        if address == 0x301000:  # factory.QueryInterface, stdcall three args
            _this, iid, dest = args(3)
            assert iid in (base + 0x2f290, base + 0x2f370)
            word(dest, 0x600000 if iid == base + 0x2f290 else 0x600200)
            finish(0, 12)
        elif address == 0x302000:  # external encoder.Export(schema=03FB)
            _this, schema, dest, length, _native, version = args(6)
            assert schema == 0x03fb and version == 1
            machine.mem_write(dest, source)
            word(length, len(source))
            calls.append("legacy_TDR_fixture")
            finish(0, 24)
        elif address == 0x320000:  # native adapter callback (tested in C++)
            dest, length, room = args(3)
            assert room == 7 and bytes(machine.mem_read(dest, len(source))) == source
            machine.mem_write(dest, rewritten)
            word(length, len(rewritten))
            calls.append("native_AES_adapter_fixture")
            finish(1, 12)
        elif address == 0x303000:  # clock/sequence thiscall
            finish(41)
        elif address == 0x304000:  # final whole TCP packet queue, stdcall
            _this, length, packet, _section, sequence = args(5)
            assert sequence == 41
            packets.append(bytes(machine.mem_read(packet, length)))
            finish(1, 20)
        elif address == base + 0x27a96:  # cdecl memcpy
            dest, src, length = args(3)
            assert length <= 2048
            machine.mem_write(dest, bytes(machine.mem_read(src, length)))
            finish(dest)
        elif address in (base + 0x27f5e, base + 0x27f64, base + 0x27f6a, base + 0x27f70):  # htons/htonl/ntohs/ntohl imports
            value = args(1)[0]
            size = 2 if address in (base + 0x27f64, base + 0x27f6a) else 4
            result = int.from_bytes((value & ((1 << (size * 8)) - 1)).to_bytes(size, "little"), "big")
            finish(result, 4)
        elif address == base + 0x2a19a:  # rand import, deterministic QA padding
            finish(0x37)
        elif address == base + 0x18b1:  # queue packet-size statistics helper
            finish()
        elif address == 0x305000:
            completed.append(machine.reg_read(UC_X86_REG_EAX))
            machine.emu_stop()

    uc.hook_add(UC_HOOK_CODE, hook)
    try:
        uc.emu_start(base + 0x19436, 0, count=1000000)
    except Exception:
        print("Original native fixture stopped at", hex(uc.reg_read(UC_X86_REG_EIP)), "recent:", [hex(value) for value in recent])
        raise
    assert completed == [1] and len(packets) == 1, (completed, len(packets))
    assert calls == ["legacy_TDR_fixture", "native_AES_adapter_fixture"], calls
    packet = packets[0]
    assert int.from_bytes(packet[:4], "big") == len(packet) and len(packet) == 162
    assert packet[16:18] == bytes([1,32]) and packet[18:50] == bytes(range(0x20,0x40))
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(packet)
    print("Original NetCenter REQUEST_PLAY dispatch -> signed post-TDR hook -> original QQTEA rounds/inner header/outer ST -> complete TCP queue passed; 162-byte packet fixture written for Go decoding.")


if __name__ == "__main__":
    main()
