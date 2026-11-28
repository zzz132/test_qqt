"""Run the installed x86 map decoder and wall generator in isolation.

Requires pefile/unicorn. File I/O, heap allocation and vector append are stubs;
map decoding, pool selection, capacity limits and coordinate shuffles execute
the original Client.exe instructions. Input normalization comes from the
compiled practice_recipe_test, not a Python copy of the fix.
"""
import argparse
import ast
import collections
import functools
import pathlib
import struct
import subprocess

import pefile
from unicorn import Uc, UcError, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP


@functools.lru_cache(maxsize=1)
def client_image(client):
    pe = pefile.PE(str(client))
    return pe, pe.get_memory_mapped_image()


class NativeScene:
    def __init__(self, client, map_file, practice=False, initialize_objectives=True):
        pe, self.image = client_image(client)
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        self.u.mem_map(0x400000, (len(self.image) + 4095) // 4096 * 4096)
        self.u.mem_write(0x400000, self.image)
        self.u.mem_map(0, 4096)  # isolated exception-registration chain
        self.u.mem_map(0x2000000, 0x200000)
        self.map, self.stack, self.stop = 0x2000000, 0x21F0000, 0x2009000
        # Real maps are constructed on the stack, not in zeroed storage.
        self.u.mem_write(self.map + 0x3684, b"\xcc" * 36)
        if initialize_objectives:
            self.u.mem_write(self.map + 0x3684, bytes(36))
        self.position, self.heap, self.output = 0, 0x2060000, []
        self.filedata = map_file.read_bytes()
        self.imports = {}
        pages = set()
        for library in pe.DIRECTORY_ENTRY_IMPORT:
            for entry in library.imports:
                target = self.read32(entry.address)
                self.imports[target] = entry.name
                page = target & ~4095
                if page not in pages and not 0x400000 <= target < 0x400000 + len(self.image):
                    self.u.mem_map(page, 4096)
                    pages.add(page)
                if entry.name == b"_ftol":
                    # Execute the CRT's x87 truncation contract, including ST0 pop.
                    self.u.mem_write(target, bytes.fromhex(
                        "55 89e5 83ec20 83e4f0 d97c240c 668b44240c "
                        "660d000c 6689442408 d96c2408 df3c24 d96c240c "
                        "8b0424 8b542404 89ec 5d c3"))
        self.u.mem_write(0x806A78 + 0x56F04, bytes([practice]))
        self.u.hook_add(UC_HOOK_CODE, self.hook)
        # fopen is stubbed with filedata, so only the native map name is needed;
        # the installed client's parent directories may contain Unicode.
        self.u.mem_write(0x2008000, map_file.name.encode("ascii") + b"\0")
        self.call(0x87C386, self.map, [0x2008000])
        assert self.u.reg_read(UC_X86_REG_EAX) & 255, "native map decoder failed"

    def read32(self, address):
        return struct.unpack("<I", self.u.mem_read(address, 4))[0]

    def ret(self, pop, result=0):
        stack = self.u.reg_read(UC_X86_REG_ESP)
        self.u.reg_write(UC_X86_REG_EAX, result)
        self.u.reg_write(UC_X86_REG_EIP, self.read32(stack))
        self.u.reg_write(UC_X86_REG_ESP, stack + 4 + pop)

    def hook(self, uc, address, size, _):
        stack = uc.reg_read(UC_X86_REG_ESP)
        if address == 0x5A1DE1:
            self.ret(0, 0x806A78)
        elif address == 0x5C34E2 and uc.reg_read(UC_X86_REG_ECX) == 0x2007000:
            self.output.append(struct.unpack("<IHH", uc.mem_read(self.read32(stack + 4), 8)))
            self.ret(4)
        elif address in self.imports and self.imports[address] != b"_ftol":
            function = self.imports[address]
            args = [self.read32(stack + 4*i) for i in range(1, 5)]
            if function == b"_EH_prolog":
                return_address = self.read32(stack)
                uc.mem_write(stack - 12, struct.pack("<IIII", self.read32(0), uc.reg_read(UC_X86_REG_EAX), 0xFFFFFFFF, uc.reg_read(UC_X86_REG_EBP)))
                uc.mem_write(0, struct.pack("<I", stack - 12))
                uc.reg_write(UC_X86_REG_EBP, stack)
                uc.reg_write(UC_X86_REG_ESP, stack - 12)
                uc.reg_write(UC_X86_REG_EIP, return_address)
            elif function == b"fopen":
                self.position = 0
                self.ret(0, 0x2050000)
            elif function == b"fread":
                chunk = self.filedata[self.position:self.position + args[1]*args[2]]
                uc.mem_write(args[0], chunk)
                self.position += len(chunk)
                self.ret(0, len(chunk) // args[1])
            elif function == b"ftell":
                self.ret(0, self.position)
            elif function == b"fseek":
                offset = struct.unpack("<i", struct.pack("<I", args[1]))[0]
                self.position = (0 if args[2] == 0 else self.position if args[2] == 1 else len(self.filedata)) + offset
                self.ret(0)
            elif function in (b"fclose", b"??3@YAXPAX@Z", b"??_V@YAXPAX@Z", b"free"):
                self.ret(0)
            elif function in (b"??2@YAPAXI@Z", b"??_U@YAPAXI@Z", b"malloc"):
                pointer = self.heap
                self.heap += (args[0] + 15) & ~15
                assert self.heap < 0x2180000, "native heap exceeded fixture capacity"
                self.ret(0, pointer)
            elif function == b"memcpy":
                uc.mem_write(args[0], bytes(uc.mem_read(args[1], args[2])))
                self.ret(0, args[0])
            elif function == b"memset":
                uc.mem_write(args[0], bytes([args[1] & 255]) * args[2])
                self.ret(0, args[0])
            else:
                raise AssertionError(f"unstubbed native dependency: {function!r}")

    def call(self, address, this, args):
        self.u.mem_write(self.stack, struct.pack("<" + "I"*(len(args)+1), self.stop, *args))
        self.u.reg_write(UC_X86_REG_ESP, self.stack)
        self.u.reg_write(UC_X86_REG_ECX, this)
        try:
            self.u.emu_start(address, self.stop, count=2_000_000)
        except UcError as error:
            raise AssertionError(f"native instruction failed at {self.u.reg_read(UC_X86_REG_EIP):08X}: {error}") from error
        assert self.u.reg_read(UC_X86_REG_EIP) == self.stop, "native instruction budget exhausted"

    def cells(self, count_offset, cells_offset):
        count = self.read32(self.map + count_offset)
        return {struct.unpack("<HH", self.u.mem_read(self.map + cells_offset + 4*i, 4)) for i in range(count)}

    def generate(self, seed, items):
        self.u.mem_write(0x806A78 + 0x56F04, b"\0")
        self.u.mem_write(self.map + 0x36AC, struct.pack("<I", seed))
        self.u.mem_write(0x2005000, items)
        self.output = []
        self.call(0x5C2CE7, self.map, [1, len(items)//6, 0x2005000, 0x2007000])
        return self.output


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--client", type=pathlib.Path, required=True)
    parser.add_argument("--client-root", type=pathlib.Path, required=True)
    parser.add_argument("--helper", type=pathlib.Path, required=True)
    parser.add_argument("--fixture", type=pathlib.Path, action="append", default=[])
    parser.add_argument("--all-maps", action="store_true")
    args = parser.parse_args()
    _, image = client_image(args.client)
    decode_call = image[0x5C84C2-0x400000:0x5C84C2-0x400000+5]
    assert decode_call[0] == 0xE8 and 0x5C84C7 + struct.unpack_from("<i", decode_call, 1)[0] == 0x87C386
    for table, original in ((0x7A37F0, 0x5F4D51), (0x7A44FC, 0x5F4D51),
                            (0x7A44B0, 0x5F4D51), (0x7A4464, 0x60B3E7),
                            (0x7A4418, 0x60B1D9), (0x7A43CC, 0x5F4D51),
                            (0x7A4380, 0x5F4D51), (0x7A4334, 0x5F4D51),
                            (0x7A4250, 0x5F4D51), (0x7A429C, 0x6094D6)):
        assert struct.unpack_from("<I", image, table + 0x24 - 0x400000)[0] == original
    print("PASS native map hook and all rule timer targets")
    # Cover every selectable native controller and all eight tank maps.
    map_ids = (1, 701, 801, 1001, 1101, 1201, 1301, 1401, *range(1701, 1709))
    if args.all_maps:
        tree = ast.parse((args.client_root / "map" / "mapDesc.py").read_text(encoding="gbk"))
        rows = next(ast.literal_eval(node.value) for node in tree.body
                    if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "mapDesc" for t in node.targets))
        selected = set()
        for row in rows:
            path = args.client_root / "map" / row[6]
            if row[0] and row[11] and path.is_file() and struct.unpack_from("<I", path.read_bytes(), 4)[0] in (*range(1, 9), 13):
                selected.add(row[0])
        map_ids = sorted(selected)
    for map_id in map_ids:
        data = subprocess.check_output([str(args.helper.resolve()), "-client-root", str(args.client_root.resolve()), "-map", str(map_id), "-seed", "123"])
        rule, seed = struct.unpack_from("<II", data, 12)
        filename = data[84:148].split(b"\0", 1)[0].decode("ascii")
        count, objective_count = struct.unpack_from("<HH", data, 148)
        scene = NativeScene(args.client, args.client_root / "map" / filename)
        assert scene.read32(scene.map + 0x24) == rule, (map_id, "rule mismatch")
        assert scene.read32(scene.map + 0x3684) == objective_count, (map_id, "objective count mismatch")
        coordinates = data[152+6*count:152+6*count+4*objective_count]
        assert bytes(scene.u.mem_read(scene.map + 0x3688, len(coordinates))) == coordinates
        ordinary = scene.cells(0x434, 0x438)
        special = scene.cells(0x1D38, 0x1D3C)
        output = scene.generate(seed, data[152:152+6*count])
        if rule == 13:
            requested = collections.Counter()
            for index in range(count):
                item, quantity = struct.unpack_from("<IH", data, 152+6*index)
                requested[item] += quantity
            generated = collections.Counter(item for item, _, _ in output)
            # A coordinate-only loop silently passes an empty generator output.
            # Use this seed's actual recipe, retaining its probability choices
            # and respecting the map's ordinary-wall capacity.
            total = sum(requested.values())
            assert ordinary and total > 0 and output, (map_id, "empty tank wall rewards")
            assert len(output) == min(len(ordinary), total), (map_id, "missing tank wall rewards", generated, requested)
            assert all(quantity <= requested[item] for item, quantity in generated.items()), (map_id, "unexpected tank wall reward", generated, requested)
            for item in (116, 119, 120):
                assert requested[item] > 0, (map_id, "missing tank pickup in recipe", item)
            if total <= len(ordinary):
                assert generated == requested, (map_id, "tank pickup quantities differ", generated, requested)
        for item, row, column in output:
            # Mechanical mode uses the native symmetric special-cell pool for
            # both its generated machine boxes (201) and paired wall items.
            expected = special if rule == 7 or 150 <= item < 166 else ordinary
            assert (row, column) in expected, (map_id, item, row, column, "wrong wall pool")
        print(f"PASS map {map_id}: native rule {rule}, {len(ordinary)} ordinary/{len(special)} special cells, {len(output)} items")
    print(f"PASS {len(map_ids)} maps decoded and generated by original native instructions")
    # Reproduce the old wrapper's false rejection against uninitialized fields.
    for map_id in (1, 701, 1001, 1101, 1401):
        data = subprocess.check_output([str(args.helper.resolve()), "-client-root", str(args.client_root.resolve()), "-map", str(map_id), "-seed", "123"])
        filename = data[84:148].split(b"\0", 1)[0].decode("ascii")
        uninitialized = NativeScene(args.client, args.client_root / "map" / filename, initialize_objectives=False)
        assert uninitialized.read32(uninitialized.map + 0x3684) == 0xCCCCCCCC, map_id
    print("PASS reproduced native unwritten objective counts for all five affected rules")
    for fixture in args.fixture:
        data = fixture.read_bytes()
        rule, seed = struct.unpack_from("<II", data, 12)
        filename = data[84:148].split(b"\0", 1)[0].decode("ascii")
        normalized = pathlib.Path(str(fixture) + ".native").read_bytes()
        count = struct.unpack_from("<I", normalized)[0]
        assert len(normalized) == 4 + count*6 and struct.unpack_from("<IH", normalized, 4) == (1, 0)
        scene = NativeScene(args.client, args.client_root / "map" / filename)
        special = scene.cells(0x1D38, 0x1D3C)
        output = scene.generate(seed, normalized[4:])
        assert output and all(150 <= item < 166 and (row, col) in special for item, row, col in output)
        assert len(output) == sum(struct.unpack_from("<H", normalized, offset)[0] for offset in range(8, len(normalized), 6))
        scene.u.mem_write(scene.map + 0x1D38, struct.pack("<I", 1))
        assert len(scene.generate(seed, normalized[4:])) == 1, "special overflow leaked to ordinary walls"
        legacy = NativeScene(args.client, args.client_root / "map" / filename, practice=True)
        assert legacy.read32(legacy.map + 0x24) == 9
        assert legacy.read32(legacy.map + 0x3684) == 0
        print(f"PASS rule {rule}: empty ordinary pool, special capacity and original practice decode regression")


if __name__ == "__main__":
    main()
