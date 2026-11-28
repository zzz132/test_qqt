"""Read-only retail PE checks for the ordinary scene and football hooks.

This checks a file, never a running process. The separate x86 fixture verifies
the wrappers with ABI-correct stand-ins; neither check proves multiplayer play.
"""
import argparse
import hashlib
import json
import pathlib
import struct


def verify(client):
    data = client.read_bytes()
    assert data[:2] == b"MZ", "not a PE image"
    nt = struct.unpack_from("<I", data, 0x3C)[0]
    assert data[nt:nt + 4] == b"PE\0\0", "not a PE image"
    machine, sections = struct.unpack_from("<HH", data, nt + 4)
    optional_size = struct.unpack_from("<H", data, nt + 20)[0]
    optional = nt + 24
    assert machine == 0x14C and struct.unpack_from("<H", data, optional)[0] == 0x10B, "requires x86 PE32"
    base = struct.unpack_from("<I", data, optional + 28)[0]
    assert base == 0x400000, "retail image base changed"
    section_base = optional + optional_size

    def at(address, count):
        rva = address - base
        for index in range(sections):
            entry = section_base + index * 40
            virtual_size, virtual_address, raw_size, raw_at = struct.unpack_from("<IIII", data, entry + 8)
            if virtual_address <= rva < virtual_address + max(virtual_size, raw_size):
                offset = rva - virtual_address
                assert offset + count <= raw_size, "signature is outside file-backed image"
                return data[raw_at + offset:raw_at + offset + count]
        raise AssertionError("address has no file-backed section: " + hex(address))

    checked = []

    def exact(name, address, expected):
        actual = at(address, len(expected))
        assert actual == expected, "%s at %s: %s != %s" % (name, hex(address), actual.hex(), expected.hex())
        checked.append({"name": name, "address": hex(address), "bytes": actual.hex()})

    def pointer(name, address, target):
        exact(name, address, struct.pack("<I", target))

    def call(name, address, target):
        exact(name, address, b"\xe8" + struct.pack("<I", (target - address - 5) & 0xFFFFFFFF))

    for address, target in ((0x7A1BC0, 0x5AC4C8), (0x7A1D20, 0x5AC4C8),
                            (0x7A1F48, 0x5AC4C8), (0x7A1E54, 0x5B9FA1), (0x7A35D8, 0x5DF543)):
        pointer("C26 draw slot", address, target)
    # Hidden-emotion supplement: pin the native message's overlay object,
    # draw-subobject adjustment, unobstructed draw and hidden early exits.
    exact("emotion event selects actor+420", 0x5FD472, bytes.fromhex("8b8820040000"))
    exact("avatar draw receives actor+318", 0x5AC5CB, bytes.fromhex("8dbee8fcffff"))
    exact("emotion native overlay draw", 0x5AC8E1,
          bytes.fromhex("8b8e200400003bcb74058b01ff500c"))
    exact("ordinary shelter early exit", 0x5AC59E, bytes.fromhex("ff500c5f5ec3"))
    exact("alternate shelter early exit", 0x5BA086, bytes.fromhex("ff500c5f5ec3"))
    call("ordinary live canopy lookup", 0x5AC552, 0x5D865C)
    call("alternate live canopy lookup", 0x5BA03A, 0x5D865C)
    for address in (0x5AC56F, 0x5BA057):
        exact("shelter arrow object and draw slot", address,
              bytes.fromhex("8b8ef400000085c974058b01ff500c"))
    exact("local marker selects playerArrow effect", 0x5D2F50,
          bytes.fromhex("88461074166a006a006810577f00"))
    exact("native player arrow resource", 0x7F5710, b"effect/playerArrow.eff\0")
    exact("controller state virtual dispatch", 0x5C0BDA, bytes.fromhex("8b49048b01ff6034"))
    exact("controller elapsed time field", 0x5C0770, bytes.fromhex("8b4108c3"))
    for address in (0x5FA35D, 0x5F994C, 0x5FAD03):
        call("C28 attribute call", address, 0x5FA37A)
    pointer("C28 initialize slot", 0x7A3E1C, 0x5F96CD)
    pointer("C28 scalar delete slot", 0x7A3E0C, 0x5F945B)
    call("C30 move", 0x6042BB, 0x5D88D4)
    for address in (0x5D3F49, 0x5D444E, 0x5D44AC, 0x5D450E, 0x5D456F):
        call("C30 range", address, 0x5D476F)
    call("C30 four-output expansion", 0x60E82F, 0x5D4937)
    exact("C30 move callee cleans five stack arguments", 0x5D88FD, b"\xc2\x14\x00")
    exact("C30 range callee cleans two stack arguments", 0x5D4934, b"\xc2\x08\x00")
    exact("C30 expansion callee cleans four stack arguments", 0x5D4C1C, b"\xc2\x10\x00")
    exact("C28 delete callee cleans flags argument", 0x5F9474, b"\xc2\x04\x00")
    exact("C28 attribute callee cleans three stack arguments", 0x5FAB2C, b"\xc2\x0c\x00")
    pointer("C16 soccer limit virtual slot", 0x7A4520, 0x5F4D51)
    exact("C16 original four-minute scalar", 0x5F4D51, bytes.fromhex("b880a90300c3"))
    exact("C16 HUD limit virtual call 1", 0x5B84D5, bytes.fromhex("ff5024"))
    exact("C16 HUD limit virtual call 2", 0x5B84EC, bytes.fromhex("ff5024"))
    # Copy length and offset are explicit in the retail constructor; the
    # complete wire structure includes its final GameTime scalar.
    exact("C16 GAME_BEGIN copy length 0x5ae", 0x5C8253, bytes.fromhex("68ae050000"))
    exact("C16 owned GAME_BEGIN copy offset 0x14", 0x5C8258, bytes.fromhex("8d4614"))
    exact("C16 GameTime wire offset 0x5aa", 0x608F8D, bytes.fromhex("8b87aa050000"))
    exact("C16 rule stores its owning game", 0x5F4960, bytes.fromhex("897804"))
    exact("C16 rule stores the native rule identifier", 0x5F4963, bytes.fromhex("897008"))
    return {"client": str(client), "client_sha256": hashlib.sha256(data).hexdigest(),
            "status": "PASS", "checks": checked,
            "limit": "File signatures and isolated x86 fixtures; native multiplayer/HUD acceptance remains pending."}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--client", type=pathlib.Path, required=True)
    parser.add_argument("--output", type=pathlib.Path)
    args = parser.parse_args()
    result = verify(args.client.resolve(strict=True))
    if args.output:
        args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print("PASS: %d retail signatures, SHA256 %s" % (len(result["checks"]), result["client_sha256"]))


if __name__ == "__main__":
    main()
