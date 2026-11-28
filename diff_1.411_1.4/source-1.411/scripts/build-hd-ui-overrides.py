"""Convert the returned 1.5x PNG frames into reversible loose DIMG overrides.

The client continues to own all widget rectangles and click regions. This
package changes only image pixels and their internal sprite dimensions.
"""
from __future__ import annotations

import argparse
import collections
import hashlib
import json
import pathlib
import shutil
import struct

import numpy as np
from PIL import Image

from currency_atlas import MONEY_ATLAS, original_money_atlas


HERE = pathlib.Path()
ART = pathlib.Path()
CLIENT = pathlib.Path()
INSTALLER = pathlib.Path(__file__).with_name("install-incremental-client-patch.ps1")


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def encode_pixels(image: Image.Image, mode: int) -> bytes:
    rgba = np.asarray(image.convert("RGBA"), dtype=np.uint8)
    if mode == 8:
        return np.ascontiguousarray(rgba[:, :, [2, 1, 0, 3]]).tobytes()
    if mode == 16:
        # DIMG 0x10001 / flag 0x10 is tightly stored BGR24, without alpha.
        return np.ascontiguousarray(rgba[:, :, [2, 1, 0]]).tobytes()
    if mode != 3:
        raise ValueError(f'Unsupported pixel format {mode}')
    red = rgba[:, :, 0].astype(np.uint16)
    green = rgba[:, :, 1].astype(np.uint16)
    blue = rgba[:, :, 2].astype(np.uint16)
    alpha = rgba[:, :, 3].astype(np.uint16)
    rgb565 = ((red >> 3) << 11) | ((green >> 2) << 5) | (blue >> 3)
    alpha32 = (alpha * 32 + 127) // 255
    return rgb565.astype("<u2").tobytes() + alpha32.astype(np.uint8).tobytes()


def encode_resource(entries: list[dict]) -> bytes:
    first = entries[0]
    path = first["resource_path"]
    original = ART / ("loose_img" if first["source"] == "loose_override" else "original_img") / path
    data = original.read_bytes()
    # NUMLABEL samples digit*9+0.5, y=0, width=9, height=13. Enlarging this
    # atlas without changing those native/Python cell metrics selects pieces
    # of other digits. Preserve its proven original pixels and cell geometry.
    if path == MONEY_ATLAS:
        return original_money_atlas(original)
    if data[:8] != b"QQF\x1aDIMG":
        raise ValueError(f"not DIMG: {path}")
    fields = list(struct.unpack_from("<8I", data, 8))
    if fields[1] != 24 or fields[2] != len(entries) or not fields[3] or fields[2] % fields[3]:
        raise ValueError(f"frame count mismatch: {path}")
    entries.sort(key=lambda item: item["frame_metadata"]["frame"])
    if [item["frame_metadata"]["frame"] for item in entries] != list(range(len(entries))):
        raise ValueError(f"frame order mismatch: {path}")
    output = bytearray(data[:40])
    canvas = None
    for index, item in enumerate(entries):
        metadata = item["frame_metadata"]
        if metadata["placement"] != "canvas":
            raise ValueError(f"hotspot resource should have been excluded: {path}")
        variant = item["variants"]["1_5x"]
        image_path = ART / variant["path"]
        png_bytes = image_path.read_bytes()
        if sha(png_bytes) != variant["sha256"]:
            raise ValueError(f"art hash mismatch: {image_path}")
        with Image.open(image_path) as opened:
            image = opened.convert("RGBA")
        if image.size != (variant["width"], variant["height"]):
            raise ValueError(f"art size mismatch: {path} frame {index}")
        if canvas is None:
            canvas = image.size
            struct.pack_into("<2I", output, 32, *canvas)
        elif canvas != image.size:
            raise ValueError(f"canvas size changed among frames: {path}")
        x, y = metadata["x"], metadata["y"]
        width, height = metadata["width"], metadata["height"]
        x1 = round(x * image.width / first["source_canvas_width"])
        x2 = round((x + width) * image.width / first["source_canvas_width"])
        y1 = round(y * image.height / first["source_canvas_height"])
        y2 = round((y + height) * image.height / first["source_canvas_height"])
        if not (0 <= x1 < x2 <= image.width and 0 <= y1 < y2 <= image.height):
            raise ValueError(f"scaled frame outside canvas: {path} frame {index}")
        frame = image.crop((x1, y1, x2, y2))
        mode = metadata["mode"]
        stride = frame.width * (4 if mode == 8 else 3 if mode == 16 else 2)
        output += struct.pack("<7I", 0, x1, y1, mode, frame.width, frame.height, stride)
        output += encode_pixels(frame, mode)
    return bytes(output)


def validate_resource(data: bytes, count: int) -> None:
    if data[:8] != b"QQF\x1aDIMG":
        raise ValueError("bad output header")
    fields = struct.unpack_from("<8I", data, 8)
    if fields[2] != count or not fields[3] or fields[2] % fields[3] or not fields[6] or not fields[7]:
        raise ValueError("bad output frame count or canvas")
    cursor = 40
    for _ in range(count):
        marker, x, y, mode, w, h, stride = struct.unpack_from("<7I", data, cursor)
        cursor += 28
        if (mode == 3 and fields[0] != 0x10000) or (mode in (8, 16) and fields[0] != 0x10001):
            raise ValueError('Pixel format incompatible with DIMG version')
        if marker or mode not in (3, 8, 16) or x + w > fields[6] or y + h > fields[7] or stride != w * (4 if mode == 8 else 3 if mode == 16 else 2):
            raise ValueError("bad output frame geometry")
        cursor += w * h * (4 if mode == 8 else 3)
    if cursor != len(data):
        raise ValueError("bad output length")


def main() -> None:
    global HERE, ART, CLIENT
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--art-root", required=True, type=pathlib.Path,
                        help="extracted QQTang-UI-HD-1200x900 directory")
    parser.add_argument("--client-root", required=True, type=pathlib.Path,
                        help="client-patched directory for exact install anchors")
    parser.add_argument("--out", required=True, type=pathlib.Path,
                        help="new output directory for payload and manifest")
    args = parser.parse_args()
    ART = args.art_root.resolve(strict=True)
    CLIENT = args.client_root.resolve(strict=True)
    HERE = args.out.resolve()
    if HERE.exists() and any(HERE.iterdir()):
        raise RuntimeError("output directory must be empty")
    HERE.mkdir(parents=True, exist_ok=True)
    assets = json.loads((ART / "metadata" / "hd_assets.json").read_text(encoding="utf-8"))["assets"]
    grouped = collections.defaultdict(list)
    for item in assets:
        path = item["resource_path"]
        if not path.startswith("object/ui/") or "/login/" in path or "/cursor/" in path:
            continue
        if item["frame_metadata"]["placement"] != "canvas":
            continue
        grouped[path].append(item)
    files = []
    skipped = []
    for path, entries in sorted(grouped.items()):
        # The package includes both packaged and loose versions of this one
        # profile panel. The loose override is the client's active resource.
        if any(item["source"] == "loose_override" for item in entries):
            entries = [item for item in entries if item["source"] == "loose_override"]
        if len({item["frame_metadata"]["frame"] for item in entries}) != len(entries):
            raise ValueError(f"duplicate frame: {path}")
        # A conservative staging limit, not a proven hardware/GFX limit.
        # The pinned GFX can tile wider images; atlas/widget integration still
        # needs separate verification before enlarging these resources.
        if any(max(item["variants"]["1_5x"]["width"],
                   item["variants"]["1_5x"]["height"]) > 2048 for item in entries):
            skipped.append(path)
            continue
        target = HERE / "payload" / path
        if target.exists():
            raise RuntimeError(f"staged output already exists: {target}")
        data = encode_resource(entries)
        if path != MONEY_ATLAS:
            validate_resource(data, len(entries))
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
        installed = CLIENT / path
        files.append({"path": path, "sha256": sha(data),
                      "previous_sha256": sha(installed.read_bytes()) if installed.exists() else ""})
    manifest = {
        "schema_version": 1,
        "source_revision": "QQTang-UI-HD-1200x900 1.5x PNGs; sha256 06adb10e342f3d3636a8a414b43af7407e039988987f53a4e4b5fc7226b6ff87",
        "anchor": {
            "client_exe_sha256": sha((CLIENT / "Client.exe").read_bytes()),
            "qqtsection_sha256": sha((CLIENT / "QQTSection.dll").read_bytes()),
        },
        "files": files,
    }
    (HERE / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")
    shutil.copy2(INSTALLER, HERE / "install.ps1")
    print(json.dumps({"resources": len(files), "skipped_oversize": skipped,
                      "bytes": sum((HERE / "payload" / item["path"]).stat().st_size for item in files)},
                     ensure_ascii=False))


if __name__ == "__main__":
    main()
