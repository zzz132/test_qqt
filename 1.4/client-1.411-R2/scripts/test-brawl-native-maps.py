"""Execute original x86 map generation for every selectable rule-4 map."""
import argparse
import ast
import collections
import pathlib
import runpy
import struct
import subprocess


def main():
    p = argparse.ArgumentParser()
    p.add_argument('--client', type=pathlib.Path, required=True)
    p.add_argument('--client-root', type=pathlib.Path, required=True)
    p.add_argument('--helper', type=pathlib.Path, required=True)
    p.add_argument('--output', type=pathlib.Path, required=True)
    p.add_argument('--recipe-check', type=pathlib.Path)
    args = p.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    native = runpy.run_path(str(pathlib.Path(__file__).with_name('test-practice-native-scene.py')))['NativeScene']
    tree = ast.parse((args.client_root / 'map/mapDesc.py').read_text(encoding='gbk'))
    rows = next(ast.literal_eval(n.value) for n in tree.body if isinstance(n, ast.Assign)
                and any(isinstance(t, ast.Name) and t.id == 'mapDesc' for t in n.targets))
    fixtures = []
    for row in rows:
        path = args.client_root / 'map' / row[6]
        if not row[0] or not row[11] or not path.is_file() or struct.unpack_from('<I', path.read_bytes(), 4)[0] != 4:
            continue
        data = subprocess.check_output([str(args.helper.resolve()), '-client-root', str(args.client_root),
                                        '-map', str(row[0]), '-seed', '123'], timeout=60)
        count, targets = struct.unpack_from('<HH', data, 148)
        end = 152 + 6*count + 4*targets
        assert data[end:end+4] == b'QPD1'
        pending_count = struct.unpack_from('<H', data, end+4)[0]
        assert len(data) == end+6+pending_count*6
        hidden = dict(struct.unpack_from('<IH', data, 152+6*i) for i in range(count))
        pending = dict(struct.unpack_from('<IH', data, end+6+6*i) for i in range(pending_count))
        quota = collections.Counter(hidden)
        quota.update(pending)
        for i, lo, hi in ((1,17,23),(2,18,23),(3,19,25),(6,3,3),(7,2,2),(8,3,3),
                          (25,3,3),(23,3,3),(27,3,3),(5,1,3),(4,1,3)):
            assert lo <= quota[i] <= hi, (row[0], i, quota)
        forms = {101,104,107,108,109,110,114}
        assert set(quota) <= forms | {1,2,3,4,5,6,7,8,23,25,27}
        assert 2 <= sum(quota[i] for i in forms) <= 3
        assert not any(i in pending for i in forms), 'opening transformations deferred'
        assert 75 <= sum(quota.values()) <= 97
        scene = native(args.client, path)
        if not fixtures:
            # Run the original delayed initializer only at its safe capacity.
            # Verify the managed extension retains its exact native RNG contract.
            begin = bytearray(0x5ae)
            struct.pack_into('<I', begin, 12, 123)
            begin[0x25b] = 1
            struct.pack_into('<IH', begin, 0x25c, 1, 64)
            dispatcher, address = 0x2140000, 0x2150000
            scene.u.mem_write(dispatcher, bytes(0x800))
            scene.u.mem_write(address, bytes(begin))
            scene.call(0x5e2975, dispatcher, [address])
            assert scene.read32(dispatcher+0x22c) == 64
            state = 123
            for i in range(64):
                a = (state*0x41c64e6d+0x3039) & 0xffffffff
                b = (a*0x41c64e6d+0x3039) & 0xffffffff
                state = (b*0x41c64e6d+0x3039) & 0xffffffff
                draw = ((((a >> 16) % 0x800) << 10) ^ ((b >> 16) % 0x400)) << 10 ^ ((state >> 16) % 0x400)
                assert scene.read32(dispatcher+0x30+i*8) == (6+draw % 10)*10000
            print('PASS original delayed initializer x86 instructions: all 64 due times match managed RNG', flush=True)
        output = scene.generate(123, data[152:152+6*count])
        assert collections.Counter(i for i, _, _ in output) == hidden, (row[0], hidden, output)
        ordinary = scene.cells(0x434, 0x438)
        assert all((r, c) in ordinary for _, r, c in output)
        assert len({(r, c) for _, r, c in output}) == len(output)
        fixture = args.output / f'map{row[0]}.qpr'
        fixture.write_bytes(data)
        fixtures.append(fixture)
        print(f'PASS brawl map {row[0]}: quota={sum(quota.values())}, '
              f'hidden={sum(hidden.values())}, opening forms={sum(quota[i] for i in forms)}, '
              f'bird reserve={sum(pending.values())}', flush=True)
    assert fixtures, 'no brawl maps'
    if args.recipe_check:
        subprocess.run([str(args.recipe_check.resolve()), *map(str, fixtures)], check=True, timeout=60)
    print(f'PASS {len(fixtures)} actual rule-4 maps; original x86 output equals every hidden quota', flush=True)


if __name__ == '__main__':
    main()
