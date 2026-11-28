#!/usr/bin/env python3
"""Generate the icons for the local 炫水晶 forge crystal.

The shipped client has seven forge crystals (res/uiRes/icon/forge/forge1..7.img)
that all share one jewel shape and only differ in colour.  forge8.img does not
exist upstream, so this script derives it from one of the shipped icons: the
faceted gem body is re-hued into a full colour wheel (炫彩) while the metal rim,
the cap and the white star highlights keep their original grey/white pixels.

Two files are produced, because the client addresses them through two different
paths:

* res/uiRes/icon/forge/forge8.img - the categorized shop list formats
  res/uiRes/icon/%s/%s%d.img from the resource id recorded in itemCFG.py, so the
  forge crystal lives next to forge1..7.img.
* res/uiRes/icon/item/item20065.img - the backpack and the refineDlg
  (合成/锻造) material slots format res/uiRes/icon/item/item%d.img from the
  inventory item id, exactly like item20056.img/item20057.img for the blue and
  purple crystals.

forge8.img is a plain DIMG resource (magic "QQF\\x1aDIMG", version 0x10001, one
40x44 BGRA frame placed at (5,3) inside a 50x50 canvas), which is exactly the
layout of forge1..7.img.  item20065.img reuses the header of the shipped
item20057.img (version 0x10000, 16-bit RGB565 colour plane plus a 5-bit alpha
plane) so it stays byte-compatible with its sibling icons; only the pixel block
differs.  Both files therefore share one rainbow pixel buffer.

The script is idempotent: it only writes when the bytes actually change, and
--check reports whether the expected icons are already installed.
"""

from __future__ import annotations

import argparse
import colorsys
import math
import struct
import sys
from pathlib import Path

MAGIC = b"QQF\x1aDIMG"
HEADER_SIZE = 40
FRAME_HEADER_SIZE = 28
IMAGE_HEADER_SIZE = 12
ICON_RELATIVE_DIR = Path("res") / "uiRes" / "icon" / "forge"
ITEM_ICON_RELATIVE_DIR = Path("res") / "uiRes" / "icon" / "item"
RESOURCE_ID = 8
ITEM_ID = 20065
TEMPLATE_CANDIDATES = ("forge1.img", "forge7.img", "forge2.img")
ITEM_TEMPLATE_CANDIDATES = ("item20057.img", "item20056.img")

# Pixels below this saturation are the chrome rim, the cap and the sparkles.
GREY_SATURATION = 0.18
SATURATION_GAIN = 1.15
SATURATION_BOOST = 0.10
VALUE_GAIN = 1.02
HUE_OFFSET = 0.0


def parse_dimg(data: bytes, origin: str) -> tuple[bytes, list[tuple[int, int, int, int, bytes]]]:
    """Split a DIMG resource into its 40-byte header and its frames."""
    if data[:8] != MAGIC:
        raise ValueError(f"not a DIMG resource: {origin}")
    version, header_size, count, directions = struct.unpack_from("<4I", data, 8)
    if header_size != 24 or count < 1 or directions < 1:
        raise ValueError(f"unsupported DIMG header in {origin}: {version:#x}/{count}/{directions}")
    frames = []
    offset = HEADER_SIZE
    for _ in range(count):
        _, _, _, mode, width, height, stride = struct.unpack_from("<7I", data, offset)
        offset += FRAME_HEADER_SIZE
        length = stride * height if stride else width * height * 4
        frames.append((mode, width, height, data[offset : offset + length]))
        offset += length
    if offset != len(data):
        raise ValueError(f"unexpected trailing bytes in {origin}: {len(data) - offset}")
    return data[:HEADER_SIZE], frames


def rainbow_bytes(mode: int, width: int, height: int, pixels: bytes) -> bytes:
    """Re-hue the gem body into a colour wheel, keeping chrome and sparkles."""
    if mode != 8:
        raise ValueError(f"the forge icons are expected to be mode 8 (BGRA), got {mode}")
    out = bytearray(pixels)
    centre_x = width / 2.0
    centre_y = height / 2.0 + 2.0
    for y in range(height):
        for x in range(width):
            index = (y * width + x) * 4
            blue, green, red, alpha = pixels[index : index + 4]
            if alpha == 0:
                continue
            _, saturation, value = colorsys.rgb_to_hsv(red / 255.0, green / 255.0, blue / 255.0)
            if saturation < GREY_SATURATION:
                continue
            hue = (math.atan2(y - centre_y, x - centre_x) / (2.0 * math.pi) + HUE_OFFSET) % 1.0
            red, green, blue = colorsys.hsv_to_rgb(
                hue,
                min(1.0, saturation * SATURATION_GAIN + SATURATION_BOOST),
                min(1.0, value * VALUE_GAIN),
            )
            out[index] = min(255, int(blue * 255 + 0.5))
            out[index + 1] = min(255, int(green * 255 + 0.5))
            out[index + 2] = min(255, int(red * 255 + 0.5))
    return bytes(out)


def build_icon(template: Path) -> bytes:
    """Copy the template byte for byte, replacing the first frame's pixels."""
    data = template.read_bytes()
    header, frames = parse_dimg(data, str(template))
    rebuilt = bytearray(header)
    offset = HEADER_SIZE
    for index, (mode, width, height, pixels) in enumerate(frames):
        rebuilt += data[offset : offset + FRAME_HEADER_SIZE]
        offset += FRAME_HEADER_SIZE
        rebuilt += rainbow_bytes(mode, width, height, pixels) if index == 0 else pixels
        offset += len(pixels)
    return bytes(rebuilt)


def encode_mode3_pixels(width: int, height: int, bgra: bytes) -> bytes:
    """Pack a BGRA buffer the way the shipped item icons store it.

    The mode-3 layout is width*height 16-bit RGB565 values (the 40x44 canvas is
    centred inside a 50x50 frame, exactly like item20057.img) followed by a
    width*height alpha plane where each byte is a 0..32 value, matching the
    decoder in internal/game/itemcatalog/dimg.go.
    """
    count = width * height
    if len(bgra) < count * 4:
        raise ValueError(f"expected {count * 4} BGRA bytes, got {len(bgra)}")
    colour = bytearray()
    alpha = bytearray()
    for index in range(count):
        blue, green, red, a = bgra[index * 4 : index * 4 + 4]
        r5 = (red * 31 + 127) // 255
        g6 = (green * 63 + 127) // 255
        b5 = (blue * 31 + 127) // 255
        colour += struct.pack("<H", (r5 << 11) | (g6 << 5) | b5)
        alpha.append(min(32, (a * 32 + 127) // 255))
    return bytes(colour) + bytes(alpha)


def build_item_icon(template: Path | bytes, bgra: bytes) -> bytes:
    """Reuse the shipped item icon header and bolt on the rainbow pixels.

    item20057.img is a 40x44 mode-3 DIMG (version 0x10000) placed at (5,3) on a
    50x50 canvas, so its 68-byte prefix (sprite + frame + image header) is copied
    verbatim and only the pixel block is replaced. ``bgra`` is the raw 40x44
    BGRA buffer produced for forge8.img.
    """
    data = template if isinstance(template, bytes) else template.read_bytes()
    if data[:8] != MAGIC:
        raise ValueError(f"not a DIMG resource: {template}")
    _, x, y, mode = struct.unpack_from("<4I", data, 40)
    width, height, _ = struct.unpack_from("<3I", data, 56)
    if mode != 3:
        raise ValueError(f"item icon template must be mode 3, got {mode}")
    count = width * height
    if len(bgra) < count * 4:
        raise ValueError(f"expected {count * 4} BGRA bytes, got {len(bgra)}")
    return data[:68] + encode_mode3_pixels(width, height, bgra)


def write_preview(data: bytes, path: Path) -> None:
    from PIL import Image

    _, frames = parse_dimg(data, "generated icon")
    mode, width, height, pixels = frames[0]
    if mode != 8:
        raise ValueError(f"cannot preview mode {mode}")
    image = Image.frombuffer("RGBA", (width, height), pixels, "raw", "BGRA", 0, 1)
    path.parent.mkdir(parents=True, exist_ok=True)
    image.resize((width * 6, height * 6), Image.NEAREST).save(path)
    print(f"preview written: {path}")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client-root", required=True, help="client directory containing res/")
    parser.add_argument("--check", action="store_true", help="verify the icons without writing")
    parser.add_argument("--preview", help="optional path for a magnified PNG preview")
    args = parser.parse_args()

    icon_dir = Path(args.client_root) / ICON_RELATIVE_DIR
    template = next((icon_dir / name for name in TEMPLATE_CANDIDATES if (icon_dir / name).is_file()), None)
    if template is None:
        print(f"no forge icon template found in {icon_dir}", file=sys.stderr)
        return 1

    expected_forge = build_icon(template)
    forge_output = icon_dir / f"forge{RESOURCE_ID}.img"

    if args.preview:
        write_preview(expected_forge, Path(args.preview))

    _, frames = parse_dimg(expected_forge, "generated forge icon")
    rainbow = frames[0][3]

    item_icon_dir = Path(args.client_root) / ITEM_ICON_RELATIVE_DIR
    item_template = next(
        (item_icon_dir / name for name in ITEM_TEMPLATE_CANDIDATES if (item_icon_dir / name).is_file()),
        None,
    )
    if item_template is None:
        # R4 does not ship loose item20057.img. Derive the same standard
        # single-frame RGB565/alpha5 container from the verified forge icon.
        prefix = bytearray(expected_forge[:68])
        width, height = struct.unpack_from("<2I", prefix, 56)
        struct.pack_into("<I", prefix, 8, 0x10000)
        struct.pack_into("<I", prefix, 52, 3)
        struct.pack_into("<I", prefix, 64, (width * 2 + 3) & ~3)
        expected_item = bytes(prefix) + encode_mode3_pixels(width, height, rainbow)
    else:
        expected_item = build_item_icon(item_template, rainbow)
    item_output = item_icon_dir / f"item{ITEM_ID}.img"

    required = [(forge_output, expected_forge), (item_output, expected_item)]
    missing = [path for path, blob in required if not (path.is_file() and path.read_bytes() == blob)]

    if not missing:
        print(f"icons already up to date: {forge_output}\n                      {item_output}")
        return 0
    if args.check:
        for path, _ in required:
            if path not in missing:
                continue
            print(f"icon is missing or stale: {path}", file=sys.stderr)
        return 1

    for path, blob in required:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(blob)
        print(f"wrote {path} ({len(blob)} bytes)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
