#!/usr/bin/env python3
"""Apply the approved dark equipment palette to the original Boss animation pixels."""
import argparse
import colorsys
from functools import lru_cache
import hashlib
import json
from pathlib import Path
import struct

from PIL import Image


ROOT = Path(__file__).resolve().parents[1] / 'assets/jie-prince-boss'
DARK_ROOT = ROOT.parent / 'jie-prince-boss-dark'


def rgb565(value):
    return ((value >> 11) & 31) * 255 // 31, ((value >> 5) & 63) * 255 // 63, (value & 31) * 255 // 31


def frames(data):
    if data[:8] != b'QQF\x1aDIMG':
        raise ValueError('expected native DIMG')
    header = struct.unpack_from('<8I', data, 8)
    if header[:2] != (65536, 24) or not header[3] or header[2] % header[3]:
        raise ValueError('unsupported animation header')
    cursor, result = 40, []
    for index in range(header[2]):
        marker, x, y, mode, width, height, stride = struct.unpack_from('<Iii4I', data, cursor)
        cursor += 28
        if marker or mode != 3 or width <= 0 or height <= 0 or stride != ((width * 2 + 7) & ~7):
            raise ValueError('unsupported frame layout')
        count = width * height
        plane = data[cursor:cursor + count * 3]
        if len(plane) != count * 3 or max(plane[count * 2:]) > 32:
            raise ValueError('invalid frame pixels')
        rgba = bytearray()
        for pixel, (color,) in enumerate(struct.iter_unpack('<H', plane[:count * 2])):
            rgba.extend((*rgb565(color), plane[count * 2 + pixel] * 255 // 32))
        image = Image.new('RGBA', header[6:8])
        image.alpha_composite(Image.frombytes('RGBA', (width, height), bytes(rgba)), (x, y))
        result.append((cursor, x, y, width, height, image))
        cursor += count * 3
    if cursor != len(data):
        raise ValueError('trailing animation data')
    return header, result


def face_bounds(image, birth=False):
    skin = []
    for y in range(image.height):
        for x in range(image.width):
            red, green, blue, alpha = image.getpixel((x, y))
            hue, saturation, _ = colorsys.rgb_to_hsv(red / 255, green / 255, blue / 255)
            if alpha >= 200 and 8 <= hue * 360 <= 40 and saturation > .12 and blue >= 32 and red >= green + 10:
                skin.append((x, y))
    if len(skin) < 8:
        return None
    if birth:
        # The entrance includes isolated orange sparks. Protect the actual
        # face cluster and its nearby forehead, rather than those particles.
        remaining, groups = set(skin), []
        while remaining:
            point = remaining.pop()
            group, todo = {point}, [point]
            while todo:
                x, y = todo.pop()
                for dx, dy in ((-1, 0), (1, 0), (0, -1), (0, 1), (-1, -1), (1, 1), (-1, 1), (1, -1)):
                    neighbor = x + dx, y + dy
                    if neighbor in remaining:
                        remaining.remove(neighbor)
                        group.add(neighbor)
                        todo.append(neighbor)
            groups.append(group)
        skin = list(max(groups, key=len))
        left, right = min(x for x, _ in skin), max(x for x, _ in skin)
        top, bottom = min(y for _, y in skin), max(y for _, y in skin)
        for group in groups:
            if len(group) >= 8 and any(left - 3 <= x <= right + 3 and top - 3 <= y <= bottom + 3 for x, y in group):
                skin.extend(group)
    return (min(x for x, _ in skin) - 1, min(y for _, y in skin) - 1,
            max(x for x, _ in skin) + 2, max(y for _, y in skin) + 2)


def transfer(data, lookup, action):
    header, original = frames(data)
    output = bytearray(data)
    records = []
    for offset, origin_x, origin_y, width, height, image in original:
        face = face_bounds(image, birth=action == 'birth')
        changed = protected = 0
        count = width * height
        for pixel in range(count):
            if not data[offset + count * 2 + pixel]:
                continue
            color, = struct.unpack_from('<H', data, offset + pixel * 2)
            red, green, blue = rgb565(color)
            x, y = origin_x + pixel % width, origin_y + pixel // width
            hue, saturation, _ = colorsys.rgb_to_hsv(red / 255, green / 255, blue / 255)
            facial = (face and face[0] <= x < face[2] and face[1] <= y < face[3]
                      and (hue * 360 < 43 or saturation < .16))
            if facial:
                protected += 1
                continue
            # The original death is already a gray spirit. Tint that spirit
            # into the same cold palette while preserving its native fade.
            if action == 'die' or (red >= green and red > blue + 10 and (red - green > 8 or green - blue > 8)):
                r, g, b = lookup((red, green, blue))
                new_color = (r >> 3) << 11 | (g >> 2) << 5 | (b >> 3)
                struct.pack_into('<H', output, offset + pixel * 2, new_color)
                changed += new_color != color
        # Color planes are the only writable bytes. Alpha, frame geometry,
        # direction ordering and canvas sizes remain byte-for-byte original.
        assert output[offset + count * 2:offset + count * 3] == data[offset + count * 2:offset + count * 3]
        assert output[offset - 28:offset] == data[offset - 28:offset]
        records.append({'changed_pixels': changed, 'protected_face_pixels': protected, 'face_bounds': face})
    assert output[:40] == data[:40]
    return bytes(output), records


def build(check=False, preview_dir=None):
    config = json.loads((ROOT / 'dark-palette.json').read_text(encoding='utf-8'))
    colors = {tuple(row[:3]): tuple(row[3:]) for row in config['rgb_lookup']}
    luminance = lambda color: 2126 * color[0] + 7152 * color[1] + 722 * color[2]

    @lru_cache(maxsize=None)
    def lookup(color):
        if color in colors:
            return colors[color]
        nearest = min(colors, key=lambda original: abs(luminance(original) - luminance(color)))
        return colors[nearest]

    outputs, summary = {}, []
    for name, digest in config['gold_sources'].items():
        source = ROOT / 'object/cloth' / name
        original = source.read_bytes()
        if hashlib.sha256(original).hexdigest() != digest:
            raise RuntimeError('gold animation differs from the approved source: ' + str(source))
        action = name.removeprefix('cloth20101_').removesuffix('.img')
        converted, details = transfer(original, lookup, action)
        header, rendered = frames(converted)
        if action == 'stand':
            for index, (*_, image) in enumerate(rendered):
                if hashlib.sha256(image.tobytes()).hexdigest() != config['approved_stand_rgba_sha256'][index]:
                    raise RuntimeError('stand frame differs from approved palette preview: ' + str(index))
        # A separate full-model role keeps the native numeric resource cache
        # and every original gold animation independent.
        target = DARK_ROOT / 'object/cloth' / name.replace('20101', '20301')
        outputs[target] = converted
        summary.append({'action': action, 'frames': header[2], 'directions': header[3],
                        'canvas': header[6:8], 'source_sha256': digest,
                        'output': target.relative_to(DARK_ROOT).as_posix(),
                        'sha256': hashlib.sha256(converted).hexdigest(), 'frame_checks': details})
        if preview_dir:
            preview_dir.mkdir(parents=True, exist_ok=True)
            for index, (*_, image) in enumerate(rendered):
                image.save(preview_dir / ('%s-%02d.png' % (action, index)))
    outputs[DARK_ROOT / 'manifest.json'] = (json.dumps(
        {'schema': 1, 'role_id': 203, 'cloth_id': 20301, 'actions': summary}, ensure_ascii=False, indent=2) + '\n').encode('utf-8')
    for target, data in outputs.items():
        if check:
            actual = target.read_bytes() if target.is_file() else None
            matches = actual == data or (target.suffix == '.json' and actual is not None
                                        and json.loads(actual) == json.loads(data))
            if not matches:
                raise RuntimeError('dark Boss asset is missing or stale: ' + str(target))
        else:
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
    return summary


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--preview-dir', type=Path)
    args = parser.parse_args()
    for action in build(args.check, args.preview_dir):
        print('%s: %d frames, %d directions; original geometry and alpha preserved' %
              (action['action'], action['frames'], action['directions']))
