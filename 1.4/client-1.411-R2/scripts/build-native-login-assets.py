#!/usr/bin/env python3
"""Convert the reviewed launcher artwork to the client's native DIMG format."""
from pathlib import Path
import argparse
import struct
from PIL import Image


def convert(source, target, size):
    image = (source if isinstance(source, Image.Image) else Image.open(source)).convert('RGBA').resize(size, Image.Resampling.LANCZOS)
    width, height = size
    # Use the legacy UI renderer's RGB565 + 0..32 alpha layout, matching its
    # original login artwork. The catalog decoder also supports BGRA, but the
    # native UI texture loader interprets that newer variant differently.
    header = b'QQF\x1aDIMG' + struct.pack('<8I', 65536, 24, 1, 1, 0, 0, width, height)
    frame = struct.pack('<7I', 0, 0, 0, 3, width, height, width * 2)
    pixels = bytearray()
    alpha = bytearray()
    for r, g, b, a in image.getdata():
        pixels += struct.pack('<H', (r >> 3) << 11 | (g >> 2) << 5 | (b >> 3))
        alpha.append((a * 32 + 127) // 255)
    target.write_bytes(header + frame + pixels + alpha)
    assert target.stat().st_size == 68 + width * height * 3


def convert_bgra(source, target):
    # The physical renderer maps this texture into the original logical rect.
    # Preserve reviewed source pixels instead of downscaling them first and
    # enlarging that reduced copy again when the player expands the window.
    with Image.open(source) as opened:
        image = opened.convert('RGBA')
    if not (0 < image.width <= 2048 and 0 < image.height <= 2048):
        raise ValueError('Login artwork exceeds the supported 2048-pixel texture edge')
    target.write_bytes(b'QQTBGRA1' + struct.pack('<II', *image.size) + image.tobytes('raw', 'BGRA'))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client_root', type=Path)
    args = parser.parse_args()
    artwork = Path(__file__).resolve().parents[1] / 'cmd/qqt-launcher-wpf/Client/Assets'
    output = args.client_root / 'object/ui/login'
    output.mkdir(parents=True, exist_ok=True)
    convert(artwork / 'client-background.png', output / 'qqt_native_background.img', (800, 600))
    convert(artwork / 'client-brand.png', output / 'qqt_native_brand.img', (250, 187))
    convert(Image.new('RGBA', (800, 600)), output / 'qqt_native_transparent.img', (800, 600))
    convert_bgra(artwork / 'client-background.png', output / 'qqt_background_hd.bgra')
    convert_bgra(artwork / 'client-brand.png', output / 'qqt_brand_hd.bgra')
    print('Native login assets ready')
