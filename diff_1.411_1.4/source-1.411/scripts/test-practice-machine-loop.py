"""Reproduce the legacy mechanical-practice loop without launching a client.

Requires pefile/unicorn and the practice recipe helper. The installed x86
decoder and generators execute unchanged. NativeScene supplies file/heap/CRT
fixtures; strcmp below supplies the CRT operation used by the legacy branch.
The legacy baseline is stopped after proving that its circular item search has
visited every exhausted quota twice. The current recipe path must return.
"""
import argparse
import importlib.util
import pathlib
import struct
import subprocess

from unicorn import UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EBP, UC_X86_REG_ECX, UC_X86_REG_EDX, UC_X86_REG_EIP, UC_X86_REG_ESP


spec = importlib.util.spec_from_file_location(
    "practice_native_scene", pathlib.Path(__file__).with_name("test-practice-native-scene.py"))
scene_module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(scene_module)


class MapFixture:
    """The emulated fopen uses bytes supplied by NativeScene, not this name."""
    def __init__(self, path):
        self.path = path
        self.name = path.name

    def read_bytes(self):
        return self.path.read_bytes()

    def __str__(self):
        return self.path.name  # Permit non-ASCII directories on the test host.


class MachineScene(scene_module.NativeScene):
    def __init__(self, client, map_file, legacy=False):
        self.legacy = legacy
        self.entered_fallback = False
        self.exhausted_cycle = []
        self.loop_proof = None
        super().__init__(client, MapFixture(map_file), practice=legacy)
        if legacy:
            assert self.read32(self.map + 0x24) == 9
        else:
            assert self.read32(self.map + 0x24) == 7
        # 0x5C115A normally copies the catalog family before decoding. It is
        # required here: an empty family bypasses the old mechanical table and
        # incorrectly makes the legacy generator appear to finish normally.
        self.u.mem_write(self.map, b"machine\0")
        # The old practice spawn hook restored only the map's native rule.
        self.u.mem_write(self.map + 0x24, struct.pack("<I", 7))
        self.u.hook_add(UC_HOOK_CODE, self.observe_generator)

    def cstring(self, pointer):
        result = bytearray()
        for index in range(256):
            value = self.u.mem_read(pointer + index, 1)[0]
            if not value:
                return bytes(result)
            result.append(value)
        raise AssertionError("unterminated native fixture string")

    def hook(self, uc, address, size, data):
        if self.imports.get(address) == b"strcmp":
            stack = uc.reg_read(UC_X86_REG_ESP)
            left = self.cstring(self.read32(stack + 4))
            right = self.cstring(self.read32(stack + 8))
            self.ret(0, ((left > right) - (left < right)) & 0xFFFFFFFF)
            return
        super().hook(uc, address, size, data)

    def observe_generator(self, uc, address, _size, _data):
        if address == 0x879CB6:
            self.entered_fallback = True
        if address != 0x5C348B:
            return
        assert self.legacy and self.entered_fallback, "current practice entered tutorial item search"
        count = self.read32(self.map + 0x30)
        assert 0 < count <= 100
        tally = self.read32(uc.reg_read(UC_X86_REG_EBP) - 0x20)
        assigned = tuple(self.read32(tally + 4 * index) for index in range(count))
        limits = tuple(self.read32(self.map + 0x3C + 16 * index) for index in range(count))
        if not all(value >= limit for value, limit in zip(assigned, limits)):
            self.exhausted_cycle.clear()
            return
        # The actual x86 loop only increments its candidate modulo count.
        # Neither quota nor tally changes on this branch, so a full repeated
        # cycle proves there is no eligible item and no way to leave the loop.
        self.exhausted_cycle.append((uc.reg_read(UC_X86_REG_EDX), assigned, limits))
        if len(self.exhausted_cycle) >= 2 * count:
            first, second = self.exhausted_cycle[-2 * count:-count], self.exhausted_cycle[-count:]
            assert first == second and {entry[0] for entry in first} == set(range(count))
            self.loop_proof = {"assigned": assigned, "limits": limits, "item_count": count}
            uc.emu_stop()

    def run_generator(self, seed, items):
        self.u.mem_write(self.map + 0x36AC, struct.pack("<I", seed))
        self.u.mem_write(0x2005000, items or b"\0")
        args = [1, len(items) // 6, 0x2005000, 0x2007000]
        self.u.mem_write(self.stack, struct.pack("<5I", self.stop, *args))
        self.u.reg_write(UC_X86_REG_ESP, self.stack)
        # call() would treat our intentional legacy-cycle stop as a timeout.
        self.u.reg_write(UC_X86_REG_ECX, self.map)
        self.u.emu_start(0x5C2CE7, self.stop, count=2_000_000)
        if self.legacy:
            assert self.loop_proof, "legacy mechanical loop was not reproduced"
        else:
            assert self.u.reg_read(UC_X86_REG_EIP) == self.stop, "mechanical generator did not return"
            assert not self.entered_fallback, "mechanical recipe entered tutorial generator"
        return self.output


def recipe(helper, client_root, map_id, seed):
    data = subprocess.check_output([str(helper.resolve()), "-client-root", str(client_root.resolve()),
                                    "-map", str(map_id), "-seed", str(seed)], timeout=15)
    assert data[:4] == b"QPR1" and struct.unpack_from("<4I", data, 4) == (1, map_id, 7, seed)
    count, objectives = struct.unpack_from("<HH", data, 148)
    assert len(data) == 152 + count * 6 + objectives * 4
    filename = data[84:148].split(b"\0", 1)[0].decode("ascii")
    return client_root / "map" / filename, data[152:152 + count * 6]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", type=pathlib.Path, required=True)
    parser.add_argument("--client-root", type=pathlib.Path, required=True)
    parser.add_argument("--helper", type=pathlib.Path, required=True)
    args = parser.parse_args()
    first_map, _ = recipe(args.helper, args.client_root, 1301, 123)
    legacy = MachineScene(args.client, first_map, legacy=True)
    legacy.run_generator(123, b"")
    assert legacy.loop_proof["assigned"] == (0, 0, 0, 2, 2)
    assert legacy.loop_proof["limits"] == (0, 0, 0, 2, 2)
    print("PASS old map 1301: proved circular native search at 0x005C348B; all five quotas exhausted")
    for map_id in range(1301, 1312):
        for seed in (1, 123, 0xFFFFFFFF):
            map_file, items = recipe(args.helper, args.client_root, map_id, seed)
            scene = MachineScene(args.client, map_file)
            output = scene.run_generator(seed, items)
            special = scene.cells(0x1D38, 0x1D3C)
            assert all((row, column) in special for _item, row, column in output)
            assert len(output) % 2 == 0, "mechanical boxes must be generated in pairs"
        print(f"PASS map {map_id}: original mechanical generator returns for all three seeds")
    print("PASS legacy hang reproduced safely; all 11 selectable mechanical maps use native recipe generation")


if __name__ == "__main__":
    main()
