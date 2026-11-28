"""Static checks against the repository reference image; never execute it."""
from pathlib import Path
import struct

ROOT = Path(__file__).resolve().parents[1]
data = (ROOT / "build-assets/client-no-tp/Client.exe").read_bytes()
pe = struct.unpack_from("<I", data, 0x3C)[0]
assert data[pe:pe + 4] == b"PE\0\0"
sections = struct.unpack_from("<H", data, pe + 6)[0]
optional_size = struct.unpack_from("<H", data, pe + 20)[0]
base = struct.unpack_from("<I", data, pe + 24 + 28)[0]
assert base == 0x400000

def at(va, n):
    rva = va - base
    for i in range(sections):
        section = pe + 24 + optional_size + i * 40
        virtual_size, address, size, raw = struct.unpack_from("<IIII", data, section + 8)
        if address <= rva and rva + n <= address + min(size, virtual_size):
            return data[raw + rva - address:raw + rva - address + n]
    raise AssertionError(hex(va))

def call(va, target):
    b = at(va, 5)
    assert b[0] == 0xE8 and va + 5 + struct.unpack_from("<i", b, 1)[0] == target

# Hook whole instructions, preserving the original stack-probe call at +8.
assert at(0x5A3BE2, 8) == bytes.fromhex("55 8b ec b8 d4 23 00 00")
assert at(0x5A3BEA, 1) == b"\xe8"
# Both the live player-construction path and layer getter are in the reference.
call(0x886423, 0x5A3BE2)
assert bytes.fromhex("8d 85 84 db ff ff") in at(0x8863E6, 40)  # PLAYER_INFO_IN_ROOM output
assert bytes.fromhex("8b 88 e0 6e 05 00 83 f9 01") in at(0x5A3BE2, 60)
# FAC and FAD have different receivers; the bird-only FAE receiver is not one.
assert at(0x605482, 7) == bytes.fromhex("81 7d 08 ac 0f 00 00")
assert at(0x604DC6, 7) == bytes.fromhex("81 7d 08 ad 0f 00 00")
assert at(0x604DD3, 3) == bytes.fromhex("8b 56 06")  # packed item ID at +6
assert at(0x7A4560, 4) == struct.pack("<I", 0x60C357)
call(0x60C3A7, 0x60C518)
print("reference pet getter, player constructor, collision, FAC/FAD sites: PASS")
