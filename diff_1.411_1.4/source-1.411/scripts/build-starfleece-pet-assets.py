"""Build 缀夜星's native pet resources from the approved v2 PNG sequence."""
import argparse
import hashlib
import importlib.util
import math
from pathlib import Path
import struct

from PIL import Image, ImageDraw

from original_pet_archives import write_group

CARD, PET_TYPE = 28086, 25920
PHYSICAL = 200
# Same body scale and anchors as the isolated 100px prototype. The orbit is
# outside the body and does not enter the face or cuff area.
STAGES = (
    ('幼年', 139, 93, (4, 19), (50, 58), (39, 31), (0.07, 0.57)),
    ('成年', 140, 84, (2, 17), (46, 53), (41, 33), (0.02, 0.33, 0.68)),
)
SAMPLE = Image.Resampling.LANCZOS

spec = importlib.util.spec_from_file_location('pet_encoder', Path(__file__).with_name('build-hellfire-pet-assets.py'))
encoder = importlib.util.module_from_spec(spec)
spec.loader.exec_module(encoder)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def new_plane():
    return Image.new('RGBA', (PHYSICAL, PHYSICAL))


def star(draw, x, y, radius, color):
    points = []
    for i in range(10):
        angle = i * math.pi / 5 - math.pi / 2
        r = radius if i % 2 == 0 else radius * 0.47
        points.append((2 * (x + r * math.cos(angle)), 2 * (y + r * math.sin(angle))))
    draw.polygon(points, fill=color)


def orbit(center, radii, offsets, frame, adult):
    plane = new_plane()
    draw = ImageDraw.Draw(plane)
    cx, cy = center
    rx, ry = radii
    if adult:
        ellipse = (2 * (cx - rx), 2 * (cy - ry), 2 * (cx + rx), 2 * (cy + ry))
        # Leave a fine, low-opacity trail. Behind-body compositing occludes it
        # wherever the hat, hands, locks or skirt occupy the canvas.
        draw.arc(ellipse, 7, 184, fill=(249, 201, 105, 49), width=2)
        draw.arc(ellipse, 184, 367, fill=(185, 145, 248, 48), width=2)
    for i, offset in enumerate(offsets):
        theta = math.tau * (frame / 6 + offset)
        x, y = cx + rx * math.cos(theta), cy + ry * math.sin(theta)
        r = (2.0 if adult else 1.65) + 0.24 * math.cos(theta + i)
        assert 0 < x - r - 1 < x + r + 1 < 100 and 0 < y - r - 1 < y + r + 1 < 100
        draw.ellipse((2*(x-r-.8), 2*(y-r-.8), 2*(x+r+.8), 2*(y+r+.8)), fill=(218, 171, 255, 36))
        star(draw, x, y, r, (255, 218, 116, 235 if adult else 207))
        star(draw, x, y, r * .58, (255, 250, 219, 253))
    return plane


def icon(source, size, limit, background):
    thumb = source.crop(source.getchannel('A').getbbox())
    thumb.thumbnail(limit, SAMPLE)
    canvas = Image.new('RGBA', (size, size), background)
    canvas.alpha_composite(thumb, ((size - thumb.width) // 2, (size - thumb.height) // 2))
    return canvas


def build(source, preview):
    files, index, sizes = {}, {}, {}
    def hd(key, native, physical):
        plane = b'QTHDPIX1' + struct.pack('<2I', *physical.size) + physical.tobytes('raw', 'BGRA')
        digest = sha(plane)
        files[f'res/qqt-hd/pixels/{digest}.bin'] = plane
        record = bytes.fromhex(key) + struct.pack('<4I', *native.size, *physical.size) + bytes.fromhex(digest)
        assert index.setdefault(key, record) == record

    if preview:
        preview.mkdir(parents=True, exist_ok=True)
    for age, model, side, shift, center, radii, offsets in STAGES:
        adult = age == '成年'
        sizes[age] = {}
        for action in ('stand', 'walk'):
            source_paths = sorted((source / age / '序列帧' / 'PNG_256' / action).glob('frame_*.png'))
            assert [p.name for p in source_paths] == [f'frame_{i:03}.png' for i in range(24)]
            native_frames, physical_frames, positions, bounds, bodies = [], [], [], [], []
            board = Image.new('RGBA', (600, 400), (30, 38, 54, 255)) if preview else None
            for i, path in enumerate(source_paths):
                with Image.open(path) as frame:
                    assert frame.size == (256, 256) and frame.mode == 'RGBA'
                    if i == 18 and action == 'stand':
                        portrait = frame.copy()
                    body = new_plane()
                    body.alpha_composite(frame.resize((side * 2, side * 2), SAMPLE), (shift[0] * 2, shift[1] * 2))
                alpha = body.resize((100, 100), SAMPLE).getchannel('A')
                x0, y0, x1, y1 = alpha.point(lambda a: 255 if a >= 16 else 0).getbbox()
                bodies.append((x1 - x0, y1 - y0))
                plane = orbit(center, radii, offsets, (i % 6 + (1 if action == 'walk' else 0)) % 6, adult)
                plane.alpha_composite(body)
                native = encoder.canonical(plane.resize((100, 100), SAMPLE))
                box = native.getchannel('A').getbbox()
                assert box and 0 < box[0] < box[2] < 100 and 0 < box[1] < box[3] < 100, (age, action, box)
                native_frames.append(native.crop(box))
                physical_frames.append(plane.crop(tuple(x * 2 for x in box)))
                positions.append(box[:2]); bounds.append(box)
                if board:
                    board.alpha_composite(native, ((i % 6)*100, (i // 6)*100))
            assert len({im.tobytes() for im in native_frames}) == 24
            max_body = list(map(max, zip(*bodies)))
            limit = (72, 72) if adult else (78, 61)
            assert all(a <= b for a, b in zip(max_body, limit)), (age, action, max_body)
            data, keys = encoder.encode(native_frames, offsets=positions)
            for key, small, big in zip(keys, native_frames, physical_frames):
                hd(key, small, big)
            files[f'object/pet/pet{model}_{action}.img'] = data
            sizes[age][action] = dict(body=max_body, canvas=[100, 100], frames=24, directions=4, render_bounds=bounds)
            if board:
                board.save(preview / f'{model}-{action}.png')
        big_icon = icon(portrait, 100, (84, 84), (207, 243, 255, 255))
        bag = big_icon.resize((50, 50), SAMPLE)
        data, keys = encoder.encode([bag], mode=3, canvas=(50, 50), directions=1)
        files[f'res/uiRes/icon/pet/pet{model}.img'] = data
        hd(keys[0], bag, big_icon)
        if adult:
            # Existing pet-card frames use a transparent 56px portrait plane.
            card = icon(portrait, 56, (40, 38), (0, 0, 0, 0))
            data, _ = encoder.encode([card], mode=3, canvas=(56, 56), directions=1)
            files[f'res/uiRes/icon/petcard/petcard{CARD}.img'] = data
    files['feline-index-140.bin'] = b'QQTHDIM1' + struct.pack('<I', len(index)) + b''.join(index[key] for key in sorted(index))
    manifest = dict(schema_version=1, pets=[dict(name='缀夜星', card=CARD, type=PET_TYPE, growth=139, adult=140)],
                    source='星绒巫灵-v2-手部修正版', directions=['right', 'back', 'left', 'front'],
                    animations=sizes, files={path: sha(data) for path, data in files.items()})
    write_group('starfleece', files, manifest)
    print(f'Wrote {len(files)} resources and {len(index)} HD records')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', type=Path, required=True)
    parser.add_argument('--preview', type=Path)
    args = parser.parse_args()
    build(args.source, args.preview)
