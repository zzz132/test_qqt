#!/usr/bin/env python3
"""Build reviewed client-side balance/UI overlays in native QQF/DIMG form."""

from pathlib import Path
import argparse
import hashlib
import tempfile
import os
import struct
import zlib

from PIL import Image, ImageDraw, ImageFont


PROFILE_RESOURCE = r"object\ui\guideBar\player\dlg_playerInfo.img"
PET_DROP_RESOURCE = r"object\item\item28001_stand.img"


def read_archive_resource(client_root: Path, wanted: str) -> bytes:
    index = (client_root / "data/object.idx").read_bytes()
    if len(index) < 16:
        raise ValueError("object.idx is truncated")
    version, count, offset, size = struct.unpack_from("<4I", index)
    if version != 100 or offset != 16 or offset + size != len(index):
        raise ValueError("unsupported object.idx header")
    cursor = offset
    normalized = wanted.replace("/", "\\").lower()
    found = None
    for _ in range(count):
        if cursor + 2 > len(index):
            raise ValueError("object.idx path length is truncated")
        path_size = struct.unpack_from("<H", index, cursor)[0]
        cursor += 2
        if cursor + path_size + 16 > len(index):
            raise ValueError("object.idx entry is truncated")
        path = index[cursor:cursor + path_size].decode("ascii")
        cursor += path_size
        package_index, package_offset, expanded_size, compressed_size = struct.unpack_from("<4I", index, cursor)
        cursor += 16
        if path.replace("/", "\\").lower() == normalized:
            found = package_index, package_offset, expanded_size, compressed_size
    if cursor != len(index) or found is None:
        raise ValueError(f"resource is absent from object.idx: {wanted}")
    package_index, package_offset, expanded_size, compressed_size = found
    if package_index != 0:
        raise ValueError(f"resource uses unsupported package index {package_index}")
    package = (client_root / "data/object.pkg").read_bytes()
    compressed = package[package_offset:package_offset + compressed_size]
    data = zlib.decompress(compressed)
    if len(data) != expanded_size:
        raise ValueError(f"resource expanded to {len(data)} bytes, expected {expanded_size}")
    return data


def replace_archive_resource(client_root: Path, wanted: str, replacement: bytes) -> None:
    """Replace the indexed QQF resource used by the battle renderer.

    The native loader reads object.pkg through object.idx for indexed names;
    placing a loose file at the same path does not replace that scene sprite.
    """
    index_path = client_root / "data/object.idx"
    package_path = client_root / "data/object.pkg"
    index = bytearray(index_path.read_bytes())
    package = package_path.read_bytes()
    version, count, offset, size = struct.unpack_from("<4I", index)
    if version != 100 or offset != 16 or offset + size != len(index):
        raise ValueError("unsupported object.idx header")
    cursor = offset
    entries = []
    for _ in range(count):
        if cursor + 2 > len(index):
            raise ValueError("object.idx path length is truncated")
        path_size = struct.unpack_from("<H", index, cursor)[0]
        cursor += 2
        if cursor + path_size + 16 > len(index):
            raise ValueError("object.idx entry is truncated")
        path = index[cursor:cursor + path_size].decode("ascii")
        cursor += path_size
        package_index, package_offset, expanded_size, compressed_size = struct.unpack_from("<4I", index, cursor)
        if package_index != 0 or package_offset + compressed_size > len(package):
            raise ValueError(f"unsupported object package entry: {path}")
        entries.append((path, cursor, package_offset, expanded_size, compressed_size))
        cursor += 16
    if cursor != len(index):
        raise ValueError("object.idx contains trailing data")
    matches = [entry for entry in entries if entry[0].replace("/", "\\").lower() == wanted.replace("/", "\\").lower()]
    if len(matches) != 1:
        raise ValueError(f"expected one indexed resource for {wanted}, found {len(matches)}")
    _, metadata_offset, old_offset, _, old_size = matches[0]
    compressed = zlib.compress(replacement)
    delta = len(compressed) - old_size
    rewritten_package = package[:old_offset] + compressed + package[old_offset + old_size:]
    for path, entry_offset, package_offset, _, _ in entries:
        if entry_offset == metadata_offset:
            struct.pack_into("<III", index, entry_offset + 4, old_offset, len(replacement), len(compressed))
        elif package_offset > old_offset:
            struct.pack_into("<I", index, entry_offset + 4, package_offset + delta)
    package_temp = package_path.with_suffix(".pkg.tmp")
    index_temp = index_path.with_suffix(".idx.tmp")
    package_temp.write_bytes(rewritten_package)
    index_temp.write_bytes(index)
    os.replace(package_temp, package_path)
    os.replace(index_temp, index_path)


def decode_single_dimg(data: bytes) -> Image.Image:
    if len(data) < 68 or data[:8] != b"QQF\x1aDIMG":
        raise ValueError("resource is not QQF/DIMG")
    version, frame_info, frame_count, directions, _, _, canvas_width, canvas_height = struct.unpack_from("<8I", data, 8)
    if version not in (65536, 65537) or frame_info != 24 or frame_count != 1 or directions != 1:
        raise ValueError("only one-frame DIMG resources are supported")
    magic, x, y, mode, width, height, row_bytes = struct.unpack_from("<7I", data, 40)
    expected_row_bytes = width * (4 if mode == 8 else 2)
    if magic != 0 or x != 0 or y != 0 or mode not in (3, 8, 0x11000000) or row_bytes != expected_row_bytes:
        raise ValueError("unsupported DIMG frame layout")
    if width < 1 or height < 1 or x + width > canvas_width or y + height > canvas_height:
        raise ValueError("DIMG frame is outside its canvas")
    pixels = width * height
    payload_size = pixels * (4 if mode == 8 else 3)
    if len(data) < 68 + payload_size or (version == 65536 and len(data) != 68 + payload_size):
        raise ValueError("DIMG pixel payload has an unexpected size")
    rgba = bytearray(pixels * 4)
    if mode == 8:
        for index in range(pixels):
            blue, green, red, opacity = data[68 + index * 4:68 + index * 4 + 4]
            rgba[index * 4:index * 4 + 4] = bytes((red, green, blue, opacity))
    else:
        color_data = data[68:68 + pixels * 2]
        alpha_data = data[68 + pixels * 2:68 + pixels * 3]
        for index in range(pixels):
            value = struct.unpack_from("<H", color_data, index * 2)[0]
            rgba[index * 4:index * 4 + 4] = bytes((
                ((value >> 11) & 31) * 255 // 31,
                ((value >> 5) & 63) * 255 // 63,
                (value & 31) * 255 // 31,
                (min(alpha_data[index], 32) * 255 + 16) // 32,
            ))
    frame_image = Image.frombytes("RGBA", (width, height), bytes(rgba))
    canvas = Image.new("RGBA", (canvas_width, canvas_height))
    canvas.alpha_composite(frame_image, (x, y))
    return canvas


def encode_dimg(image: Image.Image) -> bytes:
    image = image.convert("RGBA")
    width, height = image.size
    header = b"QQF\x1aDIMG" + struct.pack("<8I", 65536, 24, 1, 1, 0, 0, width, height)
    frame = struct.pack("<7I", 0, 0, 0, 3, width, height, width * 2)
    colors = bytearray()
    alpha = bytearray()
    for red, green, blue, opacity in image.getdata():
        colors += struct.pack("<H", (red >> 3) << 11 | (green >> 2) << 5 | (blue >> 3))
        alpha.append((opacity * 32 + 127) // 255)
    return header + frame + colors + alpha


def locate_font() -> Path:
    for candidate in (
        Path(r"C:\Windows\Fonts\simhei.ttf"),
        Path(r"C:\Windows\Fonts\msyhbd.ttc"),
    ):
        if candidate.is_file():
            return candidate
    raise FileNotFoundError("a compatible Windows Chinese bold font was not found")


def build_profile_label(client_root: Path) -> Path:
    image = decode_single_dimg(read_archive_resource(client_root, PROFILE_RESOURCE))
    if image.size != (392, 497):
        raise ValueError(f"unexpected player-info panel size {image.size}")
    # The official version-65537 container declares one unused transparent
    # row after its 392x496 frame. Loose overlays use the visible frame size.
    image = image.crop((0, 0, 392, 496))
    origin_x, origin_y = 0, 0
    pixels = image.load()
    draw = ImageDraw.Draw(image)
    font = ImageFont.truetype(str(locate_font()), 15)

    def replace_label(y0: int, y1: int, text_y: int, text: str) -> None:
        x0, x1 = origin_x + 16, origin_x + 71
        left = [pixels[x0 - 1, y] for y in range(y0, y1)]
        right = [pixels[x1 + 1, y] for y in range(y0, y1)]
        for y in range(y0, y1):
            for x in range(x0, x1):
                ratio = (x - x0) / (x1 - x0)
                pixels[x, y] = tuple(round(left[y - y0][channel] * (1 - ratio) + right[y - y0][channel] * ratio) for channel in range(4))
        draw.text((origin_x + 19, text_y), text, font=font, fill=(255, 255, 255, 255), stroke_width=2, stroke_fill=(10, 78, 128, 255))

    replace_label(origin_y + 58, origin_y + 83, origin_y + 61, "专属ID")
    replace_label(origin_y + 359, origin_y + 383, origin_y + 360, "成就值")
    target = client_root / Path(PROFILE_RESOURCE.replace("\\", "/"))
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(encode_dimg(image))
    return target


ORIGINAL_PET_EGG = Path(__file__).resolve().parents[1] / 'assets/client-config/original-pet-egg/item28001_stand.img'
ORIGINAL_PET_EGG_SHA = '822d86c45e42e9576c30e4a99839f49ae7888cc35129298818babef06c6627c1'


def original_pet_bytes(source=ORIGINAL_PET_EGG):
    data = source.read_bytes()
    if len(data) != 12356 or hashlib.sha256(data).hexdigest() != ORIGINAL_PET_EGG_SHA:
        raise ValueError('Pet source must be the audited native IMG; PNG/redrawing is not accepted')
    return data


def atomic_pet_file(target, data):
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=target.parent, prefix='.pet-egg-', delete=False) as stream:
        temporary = Path(stream.name)
        stream.write(data)
    try:
        os.replace(temporary, target)
    finally:
        temporary.unlink(missing_ok=True)


def build_pet_drop(client_root: Path, source: Path = ORIGINAL_PET_EGG) -> Path:
    encoded = original_pet_bytes(source)
    target = client_root / Path(PET_DROP_RESOURCE.replace("\\", "/"))
    replace_archive_resource(client_root, PET_DROP_RESOURCE, encoded)
    atomic_pet_file(target, encoded)
    return target


def verify(client_root: Path) -> None:
    checks = ((PROFILE_RESOURCE, (392, 496)), (PET_DROP_RESOURCE, (64, 64)))
    for relative, expected_size in checks:
        path = client_root / Path(relative.replace("\\", "/"))
        if not path.is_file():
            raise FileNotFoundError(path)
        image = decode_single_dimg(path.read_bytes())
        if image.size != expected_size:
            raise ValueError(f"{path} is {image.size}, expected {expected_size}")
    if (client_root / Path(PET_DROP_RESOURCE.replace("\\", "/"))).read_bytes() != original_pet_bytes():
        raise ValueError("pet egg differs from audited original")
    if read_archive_resource(client_root, PET_DROP_RESOURCE) != (client_root / Path(PET_DROP_RESOURCE.replace("\\", "/"))).read_bytes():
        raise ValueError("indexed pet drop artwork does not match the new icon")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client_root", type=Path)
    parser.add_argument("--pet-source", type=Path, default=ORIGINAL_PET_EGG)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    if not args.check:
        original_pet_bytes(args.pet_source)
        profile = build_profile_label(args.client_root)
        pet = build_pet_drop(args.client_root, args.pet_source)
        print(f"Built client balance assets: {profile}, {pet}")
    verify(args.client_root)
    print("Client balance assets verified")


if __name__ == "__main__":
    main()
