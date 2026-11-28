"""Apply the reviewed native blue frame to DIMG shop icons."""
import hashlib
import struct

import numpy as np
from PIL import Image

SIZE = (56, 53)
INTERIOR = (6, 6, 50, 47)


def decode(data):
    if data[:8] != b'QQF\x1aDIMG':
        raise ValueError('not a DIMG icon')
    count, directions = struct.unpack_from('<2I', data, 16)
    if not 1 <= count <= 1024 or not 1 <= directions <= 32 or count % directions:
        raise ValueError('invalid DIMG frame or direction count')
    offset, frames = 40, []
    for _ in range(count):
        magic, x, y, mode = struct.unpack_from('<IiiI', data, offset)
        if magic:
            raise ValueError('unsupported DIMG frame header')
        offset += 16
        if mode == 0:
            frames.append((x, y, None, None))
            continue
        width, height, _ = struct.unpack_from('<3I', data, offset)
        offset += 12
        if width == height == 0:
            frames.append((x, y, None, None))
            continue
        if not 1 <= width <= 4096 or not 1 <= height <= 4096:
            raise ValueError('invalid DIMG frame size')
        pixels = width * height
        size = pixels * {3: 3, 0x11000000: 3, 8: 4, 16: 3}[mode]
        raw = data[offset:offset + size]
        if len(raw) != size:
            raise ValueError('truncated DIMG pixels')
        offset += size
        key = hashlib.sha256(b'QQTHDS01' + struct.pack('<3I', mode, width, height) + raw).digest()
        if mode == 8:
            image = Image.frombytes('RGBA', (width, height), raw, 'raw', 'BGRA')
        elif mode == 16:
            image = Image.frombytes('RGB', (width, height), raw, 'raw', 'BGR').convert('RGBA')
        else:
            color = np.frombuffer(raw[:pixels * 2], dtype='<u2')
            rgba = np.empty((pixels, 4), dtype=np.uint8)
            rgba[:, 0] = (color >> 11) * 255 // 31
            rgba[:, 1] = ((color >> 5) & 63) * 255 // 63
            rgba[:, 2] = (color & 31) * 255 // 31
            rgba[:, 3] = (np.minimum(np.frombuffer(raw[pixels * 2:], dtype=np.uint8), 32).astype(np.uint16) * 255 + 16) // 32
            image = Image.fromarray(rgba.reshape(height, width, 4))
        frames.append((x, y, image, key))
    if offset != len(data) and struct.unpack_from('<I', data, 8)[0] != 65537:
        raise ValueError('trailing legacy DIMG pixels')
    if not directions or count % directions:
        raise ValueError('invalid DIMG directions')
    return directions, frames


def encode(images, directions):
    width, height = SIZE
    result = bytearray(b'QQF\x1aDIMG' + struct.pack('<4I2i2I', 65537, 24, len(images), directions, 0, 0, width, height))
    for image in images:
        result += struct.pack('<Iii4I', 0, 0, 0, 8, width, height, (width * 4 + 7) & ~7)
        result += image.tobytes('raw', 'BGRA')
    return bytes(result)


def is_framed(image):
    if image is None or image.size != SIZE:
        return False
    rgba = np.array(image)
    blue = ((rgba[:, :, 2].astype(float) > rgba[:, :, 0] * 1.25) &
            (rgba[:, :, 2] > 90) & (rgba[:, :, 1] > 20) & (rgba[:, :, 3] > 180))
    return (all(float(side.mean()) >= 0.80 for side in (blue[2, :], blue[-3, :], blue[:, 2], blue[:, -3]))
            and has_plain_border(image))


def has_plain_border(image):
    if image is None or image.size != SIZE:
        return False
    rgba = np.array(image).astype(float)
    lines = (rgba[2, 6:50], rgba[-3, 6:50], rgba[6:47, 2], rgba[6:47, -3])
    if not all(float((line[:, 3] > 180).mean()) > 0.95 and float(line[:, :3].std(axis=0).max()) < 16 for line in lines):
        return False
    outer = np.concatenate(lines)[:, :3].mean(axis=0)
    inner = np.concatenate((rgba[4, 6:50], rgba[-5, 6:50], rgba[6:47, 4], rgba[6:47, -5]))[:, :3].mean(axis=0)
    return float(outer.max() - outer.min()) > 35 and float(np.abs(inner - outer).sum()) > 45


def content_frames(frames):
    result = []
    bounds = []
    for x, y, image, key in frames:
        if image is not None and (is_framed(image) or has_plain_border(image)):
            image = image.crop(INTERIOR)
            x, y = x + INTERIOR[0], y + INTERIOR[1]
        box = image.getbbox() if image is not None else None
        if box:
            bounds.append((x + box[0], y + box[1], x + box[2], y + box[3]))
        result.append((x, y, image, key))
    if not bounds:
        raise ValueError('shop icon has no visible content')
    union = (min(b[0] for b in bounds), min(b[1] for b in bounds),
             max(b[2] for b in bounds), max(b[3] for b in bounds))
    return result, union


def compose(frames, bounds, template, scale=1, physical=None):
    width, height = bounds[2] - bounds[0], bounds[3] - bounds[1]
    factor = min((INTERIOR[2] - INTERIOR[0]) / width, (INTERIOR[3] - INTERIOR[1]) / height, 1)
    target = (max(1, round(width * factor * scale)), max(1, round(height * factor * scale)))
    x = INTERIOR[0] * scale + ((INTERIOR[2] - INTERIOR[0]) * scale - target[0]) // 2
    y = INTERIOR[1] * scale + ((INTERIOR[3] - INTERIOR[1]) * scale - target[1]) // 2
    border = template.resize((SIZE[0] * scale, SIZE[1] * scale), Image.Resampling.NEAREST)
    result = []
    for frame_x, frame_y, image, key in frames:
        source_scale = 1
        source = image
        if physical is not None and key in physical:
            source = physical[key]
            source_scale = source.width / image.width
            if source.height / image.height != source_scale:
                raise ValueError('nonuniform HD icon geometry')
        canvas = Image.new('RGBA', (round(width * source_scale), round(height * source_scale)))
        if source is not None:
            canvas.alpha_composite(source, (round((frame_x - bounds[0]) * source_scale), round((frame_y - bounds[1]) * source_scale)))
        canvas = canvas.resize(target, Image.Resampling.LANCZOS)
        output = Image.new('RGBA', border.size)
        output.alpha_composite(canvas, (x, y))
        output.alpha_composite(border)
        result.append(output)
    return result


def add_frame(data, template, physical=None):
    directions, frames = decode(data)
    if all(is_framed(image) for _, _, image, _ in frames):
        return data, None
    if physical is not None:
        physical = dict(physical)
        for _, _, image, key in frames:
            if (is_framed(image) or has_plain_border(image)) and key in physical:
                scale = physical[key].width / image.width
                physical[key] = physical[key].crop(tuple(round(v * scale) for v in INTERIOR))
    content, bounds = content_frames(frames)
    native = compose(content, bounds, template)
    hd = compose(content, bounds, template, scale=2, physical=physical) if physical is not None else None
    return encode(native, directions), hd
