"""Verify real x86 treasure wall generation against conserved helper recipes.

No client process, account, server or deployment is used. Bird receipt and
retry/migration coverage is provided by test-overflow-item-supply.py.
"""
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
    args = p.parse_args()
    native = runpy.run_path(str(pathlib.Path(__file__).with_name('test-practice-native-scene.py')))['NativeScene']
    tree = ast.parse((args.client_root / 'map/mapDesc.py').read_text(encoding='gbk'))
    rows = next(ast.literal_eval(n.value) for n in tree.body if isinstance(n, ast.Assign)
                and any(isinstance(t, ast.Name) and t.id == 'mapDesc' for t in n.targets))
    for row in rows:
        if row[1] != 'treasure' or not row[11]:
            continue
        seed = 123
        data = subprocess.check_output([str(args.helper.resolve()), '-client-root', str(args.client_root),
                                        '-map', str(row[0]), '-seed', str(seed)], timeout=60)
        count, targets = struct.unpack_from('<HH', data, 148)
        end = 152 + 6*count + 4*targets
        assert data[end:end+4] == b'QPD1'
        pending_count = struct.unpack_from('<H', data, end+4)[0]
        assert len(data) == end+6+pending_count*6
        hidden = dict(struct.unpack_from('<IH', data, 152+6*i) for i in range(count))
        pending = dict(struct.unpack_from('<IH', data, end+6+6*i) for i in range(pending_count))
        quota = collections.Counter(hidden)
        quota.update(pending)
        assert all(quota[i] == 13 for i in (1, 2, 3)), quota
        assert all(1 <= quota[i] <= 4 for i in (6, 7, 8)), quota
        assert all(1 <= quota[i] <= 3 for i in (23, 25)), quota
        assert quota[101] in (0, 6), quota
        assert {i: quota[i] for i in (150, 151, 152)} == {150: 8, 151: 4, 152: 2}
        assert all(i < 150 for i in pending)
        scene = native(args.client, args.client_root / 'map' / row[6])
        ordinary, gems = scene.cells(0x434, 0x438), scene.cells(0x1d38, 0x1d3c)
        assert sum(v for i, v in hidden.items() if i < 150) <= len(ordinary)
        assert all(hidden.get(i, 0) for i in quota if i < 150) or len(ordinary) < 9
        items = data[152:152+6*count]
        if items and struct.unpack_from('<I', items)[0] >= 150:
            items = struct.pack('<IH', 1, 0) + items  # production sentinel normalization
        output = scene.generate(seed, items)
        actual = collections.Counter(i for i, _, _ in output)
        assert actual == hidden, (row[0], actual, hidden)
        assert len({(r, c) for _, r, c in output}) == len(output)
        assert all((r, c) in (gems if i >= 150 else ordinary) for i, r, c in output)
        print(f'PASS map {row[0]}: ordinary={len(ordinary)}, gems={len(gems)}, '
              f'hidden shoes={hidden.get(3, 0)}, bird shoes={pending.get(3, 0)}, '
              f'bird reserve={sum(pending.values())}', flush=True)


if __name__ == '__main__':
    main()
