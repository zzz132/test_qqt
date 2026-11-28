"""Derive the approved 39/40 badge bases; never redraw or regenerate 31..38.

Crop / uniform scale / centre only.  The multi-frame shimmer is produced from
these 25px and 50px bases by the Go DIMG generator
(`cmd/qqt-adventure-rank-anim`), which keeps one canvas, one geometry and one
alpha silhouette for every frame.  This script writes preview/derived PNGs and
metadata only; the shipped `resources/` tree belongs to that Go step.
"""
import hashlib
import json
from pathlib import Path
import sys

import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
ART = ROOT / 'assets/art/adventure-ranks'
OUT = ROOT / 'internal/game/adventureicons/resources'
NATIVE = ART / 'native'

# Approved art only.  Earlier drafts (levels31-40*.png, level39/40-20261107.png,
# A-D / recoloured 29 variants) are superseded and must not be used.
APPROVED = {
    39: ART / 'source/level39-approved-20261107.png',
    40: ART / 'source/level40-approved-20261107.png',
}
KEEP = range(31, 39)
FIT = 23.0          # approved tops target a 23/46 visible bound
ALPHA_FLOOR = 96    # same visibility threshold as v3


def digest(data):
    return hashlib.sha256(data).hexdigest()


def read_manifest():
    return json.loads((OUT / 'manifest.json').read_text(encoding='utf-8'))


def verify_retained(manifest):
    """31..38 must stay byte-identical; refusing here is safer than redrawing."""
    for level in KEEP:
        rel = 'object/ui/level/adventure/%03d.img' % level
        path = OUT / rel
        if not path.is_file():
            raise SystemExit('missing retained badge: ' + rel)
        if digest(path.read_bytes()) != manifest['files'][rel]:
            raise SystemExit('retained badge changed; refusing to rebuild: ' + rel)
    print('retained 31..38 verified byte-identical (%d files)' % len(list(KEEP)))


def derive(level, source):
    atlas = Image.open(source).convert('RGBA')
    alpha = np.asarray(atlas)[:, :, 3]
    if np.any(alpha[0] >= ALPHA_FLOOR) or np.any(alpha[-1] >= ALPHA_FLOOR) \
            or np.any(alpha[:, 0] >= ALPHA_FLOOR) or np.any(alpha[:, -1] >= ALPHA_FLOOR):
        raise SystemExit('approved art touches its own border: ' + source.name)
    ys, xs = np.where(alpha >= ALPHA_FLOOR)
    if not len(xs):
        raise SystemExit('empty approved art: ' + source.name)
    crop = (int(xs.min()), int(ys.min()), int(xs.max()) + 1, int(ys.max()) + 1)
    cell = atlas.crop(crop)
    images, scales = {}, {}
    for factor in (1, 2):
        scale = min(FIT * factor / cell.width, FIT * factor / cell.height)
        small = cell.resize((max(1, round(cell.width * scale)),
                             max(1, round(cell.height * scale))),
                            Image.Resampling.LANCZOS)
        px = np.asarray(small).copy()
        px[px[:, :, 3] < ALPHA_FLOOR] = 0
        px[px[:, :, 3] >= ALPHA_FLOOR, 3] = 255
        small = Image.fromarray(px)
        canvas = Image.new('RGBA', (25 * factor, 25 * factor))
        canvas.alpha_composite(small, ((canvas.width - small.width) // 2,
                                       (canvas.height - small.height) // 2))
        images[factor] = canvas
        scales[factor] = round(scale, 6)
    return dict(crop=crop, images=images, scales=scales,
                source_sha256=digest(source.read_bytes()),
                source_size=list(atlas.size))


def main():
    manifest = read_manifest()
    verify_retained(manifest)
    NATIVE.mkdir(parents=True, exist_ok=True)
    meta = {}
    for level, source in APPROVED.items():
        if not source.is_file():
            raise SystemExit('missing approved art: ' + str(source))
        result = derive(level, source)
        base, hd = result['images'][1], result['images'][2]
        base.save(NATIVE / ('%03d.png' % level))
        hd.save(NATIVE / ('%03d-hd.png' % level))
        alpha = np.asarray(base)[:, :, 3]
        ys, xs = np.where(alpha > 0)
        meta[str(level)] = dict(
            source=source.relative_to(ROOT).as_posix(),
            source_sha256=result['source_sha256'],
            source_size=result['source_size'],
            crop=list(result['crop']),
            scale_25=result['scales'][1], scale_50=result['scales'][2],
            canvas=[25, 25], hd_canvas=[50, 50],
            base_25=NATIVE.joinpath('%03d.png' % level).relative_to(ROOT).as_posix(),
            base_25_sha256=digest((NATIVE / ('%03d.png' % level)).read_bytes()),
            base_50=NATIVE.joinpath('%03d-hd.png' % level).relative_to(ROOT).as_posix(),
            base_50_sha256=digest((NATIVE / ('%03d-hd.png' % level)).read_bytes()),
            visible_25=[int(xs.max() - xs.min() + 1), int(ys.max() - ys.min() + 1)],
            visible_origin_25=[int(xs.min()), int(ys.min())],
            alpha_levels=sorted({int(v) for v in np.unique(alpha)}),
            fit=FIT, alpha_floor=ALPHA_FLOOR,
            note='crop/scale/centre only; frames and DIMG/HD encoding are Go',
        )
        print('derived %d: crop=%s visible=%s alpha=%s' % (
            level, result['crop'], meta[str(level)]['visible_25'],
            meta[str(level)]['alpha_levels']))
    (NATIVE / 'top-ranks-20261107-derived.json').write_text(
        json.dumps(dict(schema_version=1, levels=sorted(APPROVED), bases=meta),
                   ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print('wrote native/039.png, native/040.png, native/039-hd.png, native/040-hd.png + metadata')
    print('resources/ untouched by this step; run: go run ./cmd/qqt-adventure-rank-anim')


if __name__ == '__main__':
    sys.exit(main())
