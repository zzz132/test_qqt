"""Copy one retail bubble frame to a zero-offset UI DIMG, without scaling pixels.

Pixel planes are tight-packed: RGB565 is width*2 bytes per row and alpha is one
byte per pixel; the frame's stride field is only a rendering hint and is not the
read cursor. The default output keeps the accepted 40x33 carrier; other canvases
are explicit arguments so a source frame that does not fit cannot silently crop.
"""
import argparse
import hashlib
import json
import struct
from pathlib import Path


def read_frame(source):
    raw = source.read_bytes()
    if raw[:8] != b'QQF\x1aDIMG' or len(raw) < 68:
        raise ValueError('Expected retail DIMG')
    tag, x, y, mode, width, height, stride = struct.unpack_from('<Iii4I', raw, 40)
    if mode != 3:
        raise ValueError('Unexpected bubble frame layout')
    pixel_bytes = width * 2 * height + width * height
    if len(raw) < 68 + pixel_bytes or stride < width * 2:
        raise ValueError('Truncated bubble frame')
    rgb = raw[68:68 + width * 2 * height]
    alpha = raw[68 + width * 2 * height:68 + pixel_bytes]
    return dict(sha256=hashlib.sha256(raw).hexdigest(), x=x, y=y, width=width,
                height=height, stride=stride, rgb=rgb, alpha=alpha)


def place(frame, canvas, align):
    width, height = canvas
    if frame['width'] > width or frame['height'] > height:
        raise ValueError('Frame %dx%d does not fit %dx%d canvas'
                         % (frame['width'], frame['height'], width, height))
    if align == 'bottom':
        dx, dy = (width - frame['width']) // 2, height - frame['height']
    elif align == 'center':
        dx, dy = (width - frame['width']) // 2, (height - frame['height']) // 2
    else:
        raise ValueError('Unknown alignment: %s' % align)
    rgb = bytearray(width * 2 * height)
    alpha = bytearray(width * height)
    row_bytes = frame['width'] * 2
    for row in range(frame['height']):
        src = row * row_bytes
        dst = ((dy + row) * width + dx) * 2
        rgb[dst:dst + row_bytes] = frame['rgb'][src:src + row_bytes]
        s = row * frame['width']
        d = (dy + row) * width + dx
        alpha[d:d + frame['width']] = frame['alpha'][s:s + frame['width']]
    return dx, dy, bytes(rgb), bytes(alpha)


def verify(image, frame, canvas, dx, dy):
    width, height = canvas
    rgb = image[68:68 + width * 2 * height]
    alpha = image[68 + width * 2 * height:]
    row_bytes = frame['width'] * 2
    rows_ok = sum(rgb[((dy + row) * width + dx) * 2:
                      ((dy + row) * width + dx) * 2 + row_bytes]
                  == frame['rgb'][row * row_bytes:(row + 1) * row_bytes]
                  for row in range(frame['height']))
    alpha_ok = sum(alpha[(dy + row) * width + dx:(dy + row) * width + dx + frame['width']]
                   == frame['alpha'][row * frame['width']:(row + 1) * frame['width']]
                   for row in range(frame['height']))
    padding_clear = all(alpha[(dy + row) * width + x] == 0
                        for row in range(frame['height'])
                        for x in list(range(dx)) + list(range(dx + frame['width'], width)))
    visible = sum(1 for byte in frame['alpha'] if byte)
    return dict(rows_rgb_equal=rows_ok, rows_alpha_equal=alpha_ok,
                source_rows=frame['height'], padding_transparent=padding_clear,
                visible_source_pixels=visible)


def build(source, destination, canvas=(40, 33), align='center'):
    frame = read_frame(source)
    dx, dy, rgb, alpha = place(frame, canvas, align)
    width, height = canvas
    image = (b'QQF\x1aDIMG' + struct.pack('<8I', 65536, 24, 1, 1, 0, 0, width, height)
             + struct.pack('<Iii4I', 0, 0, 0, 3, width, height, width * 2)
             + rgb + alpha)
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.write_bytes(image)
    checks = verify(image, frame, canvas, dx, dy)
    if not (checks['rows_rgb_equal'] == frame['height'] == checks['rows_alpha_equal']
            and checks['padding_transparent']):
        raise ValueError('Copied pixels disagree with the source: %s' % checks)
    result = dict(source_sha256=frame['sha256'],
                  source_frame=[frame['x'], frame['y'], frame['width'], frame['height']],
                  source_stride=frame['stride'], canvas=[width, height],
                  offset=[dx, dy], align=align,
                  sha256=hashlib.sha256(image).hexdigest(), bytes=len(image),
                  pixel_bytes_unchanged=True)
    result.update(checks)
    return result


def preview(destination, png, scale=4):
    from PIL import Image, ImageDraw
    raw = Path(destination).read_bytes()
    width, height = struct.unpack_from('<2I', raw, 32)
    stride = struct.unpack_from('<I', raw, 40 + 24)[0]
    pixels = raw[68:68 + width * 2 * height]
    alpha = raw[68 + width * 2 * height:68 + width * 2 * height + width * height]
    image = Image.new('RGBA', (width, height), (0, 0, 0, 0))
    draw = ImageDraw.Draw(image)
    for y in range(height):
        for x in range(width):
            a = alpha[y * width + x]
            if not a:
                continue
            value = struct.unpack_from('<H', pixels, (y * width + x) * 2)[0]
            draw.point((x, y), fill=(((value >> 11) & 31) * 255 // 31,
                                     ((value >> 5) & 63) * 255 // 63,
                                     (value & 31) * 255 // 31,
                                     min(255, a * 255 // 32)))
    canvas = Image.new('RGBA', (width, height), (28, 48, 66, 255))
    canvas.alpha_composite(image)
    canvas.convert('RGB').resize((width * scale, height * scale),
                                 Image.Resampling.NEAREST).save(png)
    return dict(png=str(png), stride=stride, alpha_bytes=sum(1 for a in alpha if a))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=Path)
    parser.add_argument('destination', type=Path)
    parser.add_argument('--canvas', default='40x33')
    parser.add_argument('--align', default='center', choices=['center', 'bottom'])
    parser.add_argument('--png', type=Path)
    args = parser.parse_args()
    width, height = (int(part) for part in args.canvas.lower().split('x'))
    result = build(args.source, args.destination, (width, height), args.align)
    if args.png:
        result.update(preview(args.destination, args.png))
    print(json.dumps(result))
