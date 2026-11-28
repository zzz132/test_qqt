"""Check the native map decoder's partial objective-field initialization.

Requires pefile/unicorn and the practice recipe helper. No client is launched.
The real x86 decoder runs with clean and deliberately dirty objective storage.
Rules 1/2/4/5/8 leave that storage untouched; rules 3/6/7/13 decode the count
and only the active coordinates. The clean-storage pass proves that explicit
initialization preserves every rule's native objective data. This isolates the
decoder contract; it does not execute the injected practiceDecodeMap hook.
"""
import argparse
import importlib.util
import pathlib
import struct
import subprocess


spec = importlib.util.spec_from_file_location(
    "practice_native_scene", pathlib.Path(__file__).with_name("test-practice-native-scene.py"))
scene_module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(scene_module)

OBJECTIVE_COUNT = 0x3684
OBJECTIVE_BYTES = 4 + 8 * 4
SENTINEL = b"\xa5" * OBJECTIVE_BYTES
MAP_RULES = ((1, 1), (701, 2), (801, 3), (1001, 4), (1101, 5),
             (1201, 6), (1301, 7), (1401, 8), (1701, 13))
NATIVE_OBJECTIVE_RULES = {3, 6, 7, 13}


def recipe(helper, client_root, map_id, expected_rule):
    data = subprocess.check_output(
        [str(helper.resolve()), "-client-root", str(client_root.resolve()),
         "-map", str(map_id), "-seed", "123"], timeout=15)
    assert data[:4] == b"QPR1"
    assert struct.unpack_from("<4I", data, 4) == (1, map_id, expected_rule, 123)
    count, objective_count = struct.unpack_from("<HH", data, 148)
    assert objective_count <= 8
    assert len(data) == 152 + count * 6 + objective_count * 4
    filename = data[84:148].split(b"\0", 1)[0].decode("ascii")
    coordinates = data[152 + count * 6:]
    return client_root / "map" / filename, objective_count, coordinates


def objective_storage(scene):
    return bytes(scene.u.mem_read(scene.map + OBJECTIVE_COUNT, OBJECTIVE_BYTES))


def decode_again(scene, storage):
    scene.u.mem_write(scene.map + OBJECTIVE_COUNT, storage)
    # NativeScene already supplied the ASCII filename and emulated file I/O.
    scene.call(0x87C386, scene.map, [0x2008000])
    assert scene.u.reg_read(scene_module.UC_X86_REG_EAX) & 255
    return objective_storage(scene)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", type=pathlib.Path, required=True)
    parser.add_argument("--client-root", type=pathlib.Path, required=True)
    parser.add_argument("--helper", type=pathlib.Path, required=True)
    args = parser.parse_args()
    untouched_rules = []
    for map_id, rule in MAP_RULES:
        map_file, count, coordinates = recipe(args.helper, args.client_root, map_id, rule)
        scene = scene_module.NativeScene(args.client, map_file)
        assert scene.read32(scene.map + 0x24) == rule
        active = struct.pack("<I", count) + coordinates
        expected = active.ljust(OBJECTIVE_BYTES, b"\0")
        assert objective_storage(scene) == expected, (map_id, "clean decoder differs from recipe")

        dirty = decode_again(scene, SENTINEL)
        if rule in NATIVE_OBJECTIVE_RULES:
            assert dirty[:len(active)] == active, (map_id, "active objective data was not decoded")
            assert dirty[len(active):] == SENTINEL[len(active):], (map_id, "unexpected tail write")
        else:
            assert count == 0, (map_id, "recipe unexpectedly requires native objectives")
            assert dirty == SENTINEL, (map_id, "native partial-initialization contract changed")
            untouched_rules.append(rule)

        initialized = decode_again(scene, bytes(OBJECTIVE_BYTES))
        assert initialized == expected, (map_id, "initialized decoder differs from recipe")
        print(f"PASS map {map_id}, rule {rule}: dirty count 0x{struct.unpack_from('<I', dirty)[0]:08X}; "
              f"initialized count {count}, active coordinates match native recipe")
    assert untouched_rules == [1, 2, 4, 5, 8]
    print("PASS all nine rules: partial native writes reproduced; initialized storage preserves objectives")


if __name__ == "__main__":
    main()
