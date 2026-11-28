#!/usr/bin/env python3
"""Run original QQTEncoder TDR code in isolated x86 Unicorn memory.

Only reads the explicitly supplied inactive DLL and QQTMsgData.bin. Never
loads a Windows DLL, starts/attaches to a Client or opens player data. The
original file loader validates and retains the real schema blob; only CRT
file/memory operations and the single-threaded MFC lock are simulated.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import sys


def encode_fixture(encoder_path, msgdata_path, schema_id, native_fixture):
    import pefile
    from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
    from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

    raw = encoder_path.read_bytes()
    schema = msgdata_path.read_bytes()
    pe = pefile.PE(data=raw)
    base = pe.OPTIONAL_HEADER.ImageBase
    assert base == 0x10000000 and pe.FILE_HEADER.Machine == 0x14c
    mapped = pe.get_memory_mapped_image()
    assert mapped[0x144b:0x1452] == bytes.fromhex("558bec83ec1856"), "original encode signature mismatch"
    uc = Uc(UC_ARCH_X86, UC_MODE_32)
    uc.mem_map(base, (len(mapped) + 0xfff) & ~0xfff)
    uc.mem_write(base, mapped)
    for address, size in [(0x100000, 0x1000), (0x200000, 0x20000), (0x300000, 0x20000), (0x400000, 0x400000)]:
        uc.mem_map(address, size)
    finish = 0x100000
    heap = [0x400000]
    position = [0]
    hits = {}
    swaps = {}
    for imported in pe.DIRECTORY_ENTRY_IMPORT:
        if imported.dll.lower() == b"ws2_32.dll":
            for item in imported.imports:
                address = 0x100200 + len(swaps) * 0x10
                swaps[address] = 2 if item.name in (b"htons", b"ntohs") else 4
                uc.mem_write(item.address, struct.pack("<I", address))

    def read32(address):
        return struct.unpack("<I", bytes(uc.mem_read(address, 4)))[0]

    def write32(address, value):
        uc.mem_write(address, struct.pack("<I", value & 0xffffffff))

    def arguments(count):
        return struct.unpack("<" + "I" * count, bytes(uc.mem_read(uc.reg_read(UC_X86_REG_ESP) + 4, count * 4)))

    def complete(value=0, cleanup=0):
        esp = uc.reg_read(UC_X86_REG_ESP)
        uc.reg_write(UC_X86_REG_EAX, value & 0xffffffff)
        uc.reg_write(UC_X86_REG_EIP, read32(esp))
        uc.reg_write(UC_X86_REG_ESP, esp + 4 + cleanup)

    def hook(_machine, address, _size, _data):
        if address == finish:
            uc.emu_stop()
            return
        if address in swaps:
            size = swaps[address]
            value = arguments(1)[0] & ((1 << (size * 8)) - 1)
            complete(int.from_bytes(value.to_bytes(size, "little"), "big"), 4)
            return
        rva = address - base
        if rva not in (0x769a, 0x75b0, 0x742d, 0x734c, 0x72bf, 0x71a8, 0x73b0, 0x7160, 0x6238):
            return
        hits[hex(rva)] = hits.get(hex(rva), 0) + 1
        if rva == 0x769a:  # fopen: the only fixture file is the supplied schema
            position[0] = 0
            complete(1)
        elif rva == 0x75b0:  # fseek
            _file, offset, origin = arguments(3)
            offset = struct.unpack("<i", struct.pack("<I", offset))[0]
            position[0] = offset + (len(schema) if origin == 2 else position[0] if origin == 1 else 0)
            complete(0)
        elif rva == 0x742d:  # ftell
            complete(position[0])
        elif rva == 0x734c:  # rewind
            position[0] = 0
            complete(0)
        elif rva == 0x72bf:  # calloc
            count, size = arguments(2)
            amount = count * size
            assert 0 < amount < 0x300000
            result = heap[0]
            heap[0] += (amount + 15) & ~15
            assert heap[0] < 0x800000
            complete(result)
        elif rva == 0x71a8:  # fread
            dest, size, count, _file = arguments(4)
            assert size != 0
            data = schema[position[0]:position[0]+size*count]
            uc.mem_write(dest, data)
            position[0] += len(data)
            complete(len(data) // size)
        elif rva in (0x73b0, 0x7160):  # fclose/free
            complete(0)
        elif rva == 0x6238:  # single-threaded lock guard constructor
            guard = uc.reg_read(UC_X86_REG_ECX)
            mutex = arguments(1)[0]
            write32(guard, read32(mutex + 4))
            write32(guard + 4, mutex)
            write32(mutex + 4, 1)
            complete(guard, 4)

    uc.hook_add(UC_HOOK_CODE, hook)

    def call(rva, args, ecx=0):
        esp = 0x318000
        uc.mem_write(esp, struct.pack("<" + "I" * (len(args) + 1), finish, *args))
        uc.reg_write(UC_X86_REG_ESP, esp)
        uc.reg_write(UC_X86_REG_ECX, ecx)
        try:
            uc.emu_start(base + rva, 0, count=2_000_000)
        except Exception as error:
            raise RuntimeError(f"original TDR stopped at EIP={uc.reg_read(UC_X86_REG_EIP):08x}, stack={bytes(uc.mem_read(uc.reg_read(UC_X86_REG_ESP), 20)).hex()}") from error
        assert uc.reg_read(UC_X86_REG_EIP) == finish, "original TDR did not return within instruction budget"
        return uc.reg_read(UC_X86_REG_EAX)

    filename, iface, native, output, length = 0x201000, 0x202024, 0x204000, 0x206000, 0x209000
    uc.mem_write(filename, b"QQTMsgData.bin\0")
    write32(iface - 8, 0x20a000)
    write32(iface, base + 0x1a138)
    # Original loader 0x21E0 uses fopen/fseek/fread and validates UD/g/length.
    assert call(0x21e0, [iface - 4, filename]) == 0, "original schema loader failed"
    assert read32(iface - 4) >= 0x400000
    assert len(native_fixture) < 0x2000
    uc.mem_write(native, native_fixture)
    write32(length, 0x800)
    assert call(0x144b, [iface, schema_id, output, length, native, 1]) == 0, "original TDR encode failed"
    size = read32(length)
    encoded = bytes(uc.mem_read(output, size))
    return {"encoder_sha256": hashlib.sha256(raw).hexdigest(), "msgdata_sha256": hashlib.sha256(schema).hexdigest(),
            "original_loader_rva": "0x21e0", "original_encode_rva": "0x144b", "schema": "0x%04x" % schema_id,
            "native_hex": native_fixture.hex(), "wire_hex": encoded.hex(),
            "length": size, "simulated_external_calls": hits,
            "behavior": "original native TDR loader and encode; isolated Unicorn only"}


def encode_request_play(encoder_path, msgdata_path):
    # Native REQUEST_PLAY is packed: LE UIN/tag/length, then opaque GameData.
    opaque = struct.pack("<I", 0x1178) + struct.pack(">HIII", 22, 12345, 1642, 1602)
    native = struct.pack("<IIH", 1000001, 0x11223344, len(opaque)) + opaque
    result = encode_fixture(encoder_path, msgdata_path, 0x3fb, native)
    expected = struct.pack(">IIH", 1000001, 0x11223344, len(opaque)) + opaque
    assert result["length"] == 28 and result["wire_hex"] == expected.hex()
    result["native_request_play_hex"] = result["native_hex"]
    result["request_play_hex"] = result["wire_hex"]
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("encoder", type=Path)
    parser.add_argument("msgdata", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--deps", type=Path)
    parser.add_argument("--pydeps", type=Path)
    args = parser.parse_args()
    for path in (args.deps, args.pydeps):
        if path:
            sys.path.insert(0, str(path.resolve()))
    result = encode_request_play(args.encoder, args.msgdata)
    args.output.write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"ok": True, "schema": result["schema"], "length": result["length"], "output": str(args.output)}, ensure_ascii=False))


if __name__ == "__main__":
    main()
