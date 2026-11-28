"""Independent file/dimension/alpha checks for PNG SR candidates (not in-game QA)."""
from __future__ import annotations
import argparse
import csv
import hashlib
import json
from pathlib import Path
import numpy as np
from PIL import Image


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--source', type=Path, required=True)
    p.add_argument('--candidate', type=Path, required=True)
    args = p.parse_args()
    with (args.candidate / 'inventory.csv').open(encoding='utf-8-sig', newline='') as f:
        records = list(csv.DictReader(f))
    failures = []
    for row in records:
        rel = Path(row['category']) / row['path']
        source = args.source / rel
        original = Image.open(source).convert('RGBA')
        if digest(source) != row['source_sha256']:
            failures.append(f'Source hash: {rel}')
        for variant, key, factor in [('HD_2x', 'output2_sha256', 2), ('HD_1_5x', 'output15_sha256', 1.5)]:
            path = args.candidate / variant / rel
            with Image.open(path) as opened:
                expected = tuple(int(v * factor + .5) for v in original.size)
                if opened.mode != 'RGBA' or opened.size != expected:
                    failures.append(f'{variant} mode/dimensions: {rel}')
                if digest(path) != row[key]:
                    failures.append(f'{variant} hash: {rel}')
                if variant == 'HD_2x':
                    support = original.getchannel('A').resize(expected, Image.Resampling.NEAREST)
                    outside = np.asarray(support) == 0
                    if np.any(np.asarray(opened.getchannel('A'))[outside]):
                        failures.append(f'Alpha outside source support: {rel}')
                    if row['method'] == 'nearest_pixel_art' and not np.array_equal(np.asarray(opened), np.asarray(original.resize(expected, Image.Resampling.NEAREST))):
                        failures.append(f'Pixel art changed: {rel}')
    for variant in ['HD_2x', 'HD_1_5x']:
        actual = len(list((args.candidate / variant).rglob('*.png')))
        if actual != len(records):
            failures.append(f'{variant} count {actual} != inventory {len(records)}')
    report = {'frames': len(records), 'variants': 2, 'failures': failures, 'static_checks_passed': not failures, 'visual_all_frames_reviewed': False, 'client_integrated': False}
    (args.candidate / 'verification.json').write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps(report, ensure_ascii=False))
    if failures:
        raise SystemExit(1)


if __name__ == '__main__':
    main()
