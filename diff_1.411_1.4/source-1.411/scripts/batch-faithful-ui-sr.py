"""Build inspectable PNG candidates, without changing client IMG geometry.

Uses official portable waifu2x-ncnn-vulkan with denoising disabled. RGB is
processed separately from alpha; no generative repainting is performed.
Requires Pillow and numpy. All output goes into a new working directory.
"""
from __future__ import annotations

import argparse
import csv
import hashlib
import json
from pathlib import Path
import subprocess

import numpy as np
from PIL import Image


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def bleed(image):
    """Push-pull visible colours into invisible pixels to avoid dark edges."""
    a = np.asarray(image, dtype=np.float32) / 255
    mask = (a[:, :, 3:4] > 0).astype(np.float32)
    if mask.all() or not mask.any():
        return image.convert('RGB')
    levels = []
    c, m = a[:, :, :3] * mask, mask[:, :, 0]
    while min(m.shape) > 1:
        levels.append((c, m))
        size = ((m.shape[1] + 1) // 2, (m.shape[0] + 1) // 2)
        c = np.stack([np.asarray(Image.fromarray(c[:, :, i]).resize(size, Image.Resampling.BOX)) for i in range(3)], 2)
        m = np.asarray(Image.fromarray(m).resize(size, Image.Resampling.BOX))
    fill = c / np.maximum(m[:, :, None], 1e-6)
    for c, m in reversed(levels):
        size = (m.shape[1], m.shape[0])
        up = np.stack([np.asarray(Image.fromarray(fill[:, :, i]).resize(size, Image.Resampling.BILINEAR)) for i in range(3)], 2)
        fill = np.where(m[:, :, None] > 0, c / np.maximum(m[:, :, None], 1e-6), up)
    rgb = np.where(mask > 0, a[:, :, :3], fill)
    return Image.fromarray(np.clip(rgb * 255 + .5, 0, 255).astype('uint8'))


def constrain(rgb, source, iterations=8):
    """Constrain downsampled colours, without claiming a shape-fidelity test."""
    hi = np.asarray(rgb, dtype=np.float32)
    lo = np.asarray(source, dtype=np.float32)
    for _ in range(iterations):
        back = hi.reshape(lo.shape[0], 2, lo.shape[1], 2, 3).mean((1, 3))
        delta = lo - back
        up = np.stack([np.asarray(Image.fromarray(delta[:, :, i]).resize(rgb.size, Image.Resampling.BICUBIC)) for i in range(3)], 2)
        hi = np.clip(hi + up, 0, 255)
    return Image.fromarray((hi + .5).astype('uint8'))


def resize_rgba(image, size):
    a = np.asarray(image, dtype=np.float32) / 255
    alpha = np.asarray(Image.fromarray(a[:, :, 3]).resize(size, Image.Resampling.BOX))
    colour = np.stack([np.asarray(Image.fromarray(a[:, :, i] * a[:, :, 3]).resize(size, Image.Resampling.BOX)) for i in range(3)], 2)
    rgb = colour / np.maximum(alpha[:, :, None], 1e-6)
    return Image.fromarray(np.clip(np.dstack((rgb, alpha)) * 255 + .5, 0, 255).astype('uint8'))


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--source', type=Path, required=True)
    p.add_argument('--inventory', type=Path, required=True)
    p.add_argument('--tool', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    p.add_argument('--sample', action='store_true')
    p.add_argument('--model', default='models-cunet')
    p.add_argument('--tta', action='store_true', help='Use eight rotated/reflected model evaluations for more consistent edge detail')
    args = p.parse_args()
    args.source = args.source.resolve()
    args.output = args.output.resolve()
    if args.output == args.source or args.source in args.output.parents or args.output in args.source.parents:
        raise ValueError('Source and output trees must be separate')
    if args.output.exists():
        raise ValueError('Use a new output directory; existing candidates must be preserved')
    with args.inventory.open(encoding='utf-8-sig', newline='') as f:
        rows = list(csv.DictReader(f))
    if args.sample:
        patterns = ['bg_selRoom', 'guideBar/player/dlg_playerInfo', 'selRoom/btn', 'pet/', 'shop/rolename', 'marriage/ring', 'task/bg_taskLevel', 'login/qqt_native_brand']
        chosen = []
        for pat in patterns:
            matches = [r for r in rows if pat in r['原路径']]
            chosen.extend(matches[:2])
        rows = list({(r['类别'], r['原路径']): r for r in chosen}.values())
    if not rows:
        raise ValueError('No input frames selected')
    args.output.mkdir(parents=True, exist_ok=True)
    inputs, raw = args.output / '_input_rgb', args.output / '_raw_2x'
    inputs.mkdir(exist_ok=True)
    raw.mkdir(exist_ok=True)
    jobs = []
    for index, row in enumerate(rows):
        source = args.source / row['类别'] / row['原路径']
        if args.source not in source.resolve().parents:
            raise ValueError(f'Input path leaves source tree: {source}')
        if sha(source) != row['原图SHA256']:
            raise ValueError(f'Source changed: {source}')
        image = Image.open(source).convert('RGBA')
        name = f'{index:05d}.png'
        # Preserve tiny pixel icons and sprite masks as pixel art.
        nearest = max(image.size) <= 32 or 'mask_demo' in row['原路径']
        if not nearest:
            bleed(image).save(inputs / name)
        jobs.append((row, source, image, name, nearest))
    command = [str(args.tool), '-i', str(inputs), '-o', str(raw), '-n', '-1', '-s', '2', '-t', '128', '-j', '2:2:2', '-m', str(args.tool.parent / args.model), '-f', 'png']
    if args.tta:
        command += ['-x']
    print(f'Running {len(jobs)} frames, {len(list(inputs.glob("*.png")))} neural inputs', flush=True)
    with (args.output / 'waifu2x.log').open('w', encoding='utf-8') as log:
        if any(not j[4] for j in jobs):
            subprocess.run(command, cwd=args.tool.parent, stdout=log, stderr=log, check=True)
    records = []
    for row, source, image, name, nearest in jobs:
        size = (image.width * 2, image.height * 2)
        if nearest:
            result = image.resize(size, Image.Resampling.NEAREST)
        else:
            rgb = Image.open(raw / name).convert('RGB')
            if rgb.size != size:
                raise ValueError(f'Wrong neural output dimensions: {source}')
            rgb = constrain(rgb, bleed(image))
            alpha = image.getchannel('A').resize(size, Image.Resampling.BICUBIC)
            # Zero-alpha pixels remain zero, even if alpha filtering overshoots.
            support = image.getchannel('A').point(lambda x: 255 if x else 0).resize(size, Image.Resampling.NEAREST)
            a = np.minimum(np.asarray(alpha), np.asarray(support))
            result = rgb.convert('RGBA')
            result.putalpha(Image.fromarray(a))
        out2 = args.output / 'HD_2x' / row['类别'] / row['原路径']
        out15 = args.output / 'HD_1_5x' / row['类别'] / row['原路径']
        out2.parent.mkdir(parents=True, exist_ok=True)
        out15.parent.mkdir(parents=True, exist_ok=True)
        result.save(out2)
        resize_rgba(result, ((image.width * 3 + 1) // 2, (image.height * 3 + 1) // 2)).save(out15)
        orig = np.asarray(image)
        back = np.asarray(result.resize(image.size, Image.Resampling.BOX)).astype(float)
        visible = orig[:, :, 3] > 0
        error = float(np.abs(back[:, :, :3] - orig[:, :, :3])[visible].mean()) if visible.any() else 0.
        new_alpha = int(np.count_nonzero(np.asarray(result.getchannel('A'))[np.asarray(image.getchannel('A').resize(size, Image.Resampling.NEAREST)) == 0]))
        method = 'nearest_pixel_art' if nearest else 'waifu2x_no_denoise_2x_colour_constraint' + ('_tta8' if args.tta else '')
        records.append({'category': row['类别'], 'path': row['原路径'], 'source_sha256': sha(source), 'output2_sha256': sha(out2), 'output15_sha256': sha(out15), 'original_width': image.width, 'original_height': image.height, 'method': method, 'visible_roundtrip_rgb_mae': round(error, 4), 'new_alpha_in_zero_region': new_alpha, 'review': 'manual_review_required', 'installed': False})
    with (args.output / 'inventory.csv').open('w', encoding='utf-8-sig', newline='') as f:
        writer = csv.DictWriter(f, fieldnames=list(records[0]))
        writer.writeheader()
        writer.writerows(records)
    (args.output / 'provenance.json').write_text(json.dumps({'repository': 'https://github.com/nihui/waifu2x-ncnn-vulkan', 'release': '20250915', 'license': 'MIT', 'executable_sha256': sha(args.tool), 'model_files': {p.name: sha(p) for p in sorted((args.tool.parent / args.model).glob('*')) if p.is_file()}, 'command': command, 'frames': len(records), 'client_modified': False, 'note': 'PNG candidates only; shape fidelity needs visual inspection. No IMG encoding or runtime validation.'}, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({'frames': len(records), 'alpha_errors': sum(r['new_alpha_in_zero_region'] for r in records), 'output': str(args.output)}, ensure_ascii=False), flush=True)


if __name__ == '__main__':
    main()
