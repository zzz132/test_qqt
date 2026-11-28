#!/usr/bin/env python3
"""Package the approved glass star animation and inventory icon for item 32738."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import runpy
import struct
import zipfile

from PIL import Image, ImageSequence

ROOT = Path(__file__).resolve().parents[1]
ITEM = 32738
STEM = f"platform{ITEM}"
ARCHIVE = f"platform/{STEM}.zip"
CACHE = f"build-assets/resource-cache/item-zips/{ARCHIVE}"
SOURCE = ROOT / "assets/activity-starfleece/source/star32738-glass.png"
SCENE_SIZE = 40
SCENE_FRAMES = 48
ICON_SIZE = 50


def sha(data):
    return hashlib.sha256(data).hexdigest()


def build():
    pet = runpy.run_path(str(Path(__file__).with_name("build-starfleece-pet-assets.py")))
    encoder = pet["encoder"]
    members, index = {}, {}
    with Image.open(SOURCE) as source:
        if source.size != (2 * SCENE_SIZE, 2 * SCENE_SIZE) or source.n_frames != SCENE_FRAMES:
            raise ValueError(f"expected {SCENE_FRAMES} frames of {2 * SCENE_SIZE}px source art")
        frames = [encoder.canonical(frame.convert("RGBA")) for frame in ImageSequence.Iterator(source)]

    def resource(name, physical, size):
        logical = [encoder.canonical(frame.resize((size, size), Image.Resampling.LANCZOS)) for frame in physical]
        dimensions = (size, size)
        data, keys = encoder.encode(logical, canvas=dimensions, directions=1)
        members[name] = data
        for key, frame in zip(keys, physical):
            pixels = b"QTHDPIX1" + struct.pack("<2I", *frame.size) + frame.tobytes("raw", "BGRA")
            digest = sha(pixels)
            members[f"res/qqt-hd/pixels/{digest}.bin"] = pixels
            index[key] = bytes.fromhex(key) + struct.pack("<4I", *dimensions, *frame.size) + bytes.fromhex(digest)

    resource(f"object/platform/{STEM}_stand.img", frames, SCENE_SIZE)
    icon = frames[0].resize((2 * ICON_SIZE, 2 * ICON_SIZE), Image.Resampling.LANCZOS)
    resource(f"res/uiRes/icon/platform/{STEM}.img", [encoder.canonical(icon)], ICON_SIZE)
    mapped = sorted(members)
    ini = "[batch]\r\n" + "".join(f"src{i}={name}\r\ndst{i}={name}\r\n\r\n" for i, name in enumerate(mapped, 1))
    ini += f"count={len(mapped)}\r\n"
    members["HDIndex.bin"] = b"QQTHDIM1" + struct.pack("<I", len(index)) + b"".join(index[k] for k in sorted(index))
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w") as archive:
        for name, payload in sorted({**members, "FilePath.ini": ini.encode("ascii")}.items()):
            entry = zipfile.ZipInfo("payload/" + name, date_time=(2026, 11, 16, 0, 0, 0))
            entry.external_attr = 0o100644 << 16
            archive.writestr(entry, payload, zipfile.ZIP_DEFLATED, compresslevel=9)
    return data.getvalue(), members


def register(check):
    data, members = build()
    metadata = [
        ("internal/game/authoreditems/catalog.json", "item_id", dict(
            item_id=ITEM, category="platform", resource_id=ITEM, name="星星",
            description="缀夜星活动材料，在特殊活动中兑换缀夜星宠物卡和虎甲外观。活动结束后清除。",
            frames=SCENE_FRAMES, storefront=False)),
        ("internal/game/authoreditemassets/manifest.json", "item_id", dict(
            item_id=ITEM, archive=ARCHIVE, sha256=sha(data),
            files={name: sha(content) for name, content in sorted(members.items())})),
        ("configs/build-inputs-manifest.json", "path", dict(
            path=CACHE, bytes=len(data), sha256=sha(data), origin="starfleece-glass-collectible")),
    ]
    pack = ROOT / CACHE
    if check and pack.read_bytes() != data:
        raise ValueError("stale star archive")
    for name, identity, row in metadata:
        path = ROOT / name
        source = path.read_text(encoding="utf-8")
        parsed = json.loads(source)
        rows = parsed["files"] if identity == "path" else parsed
        existing = next((value for value in rows if value[identity] == row[identity]), None)
        if existing == row:
            continue
        if check:
            raise ValueError(f"stale star registration in {name}")

        def format_row(value):
            if name.endswith("catalog.json"):
                return "  " + json.dumps(value, ensure_ascii=False, separators=(",", ":"))
            indent = "    " if identity == "path" else "  "
            return "\n".join(indent + line for line in json.dumps(value, ensure_ascii=False, indent=2).splitlines())

        if existing is None:
            end = source.index("\n  ],\n", source.index('"files": [')) if identity == "path" else source.rindex("\n]")
            source = source[:end] + ",\n" + format_row(row) + source[end:]
        else:
            previous = format_row(existing)
            if source.count(previous) != 1:
                raise ValueError(f"cannot locate star registration in {name}")
            source = source.replace(previous, format_row(row), 1)
        path.write_text(source, encoding="utf-8")
    if not check:
        pack.parent.mkdir(parents=True, exist_ok=True)
        pack.write_bytes(data)
    print(f"Verified {STEM}: {SCENE_FRAMES} {SCENE_SIZE}px scene frames and one {ICON_SIZE}px inventory icon")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true")
    register(parser.parse_args().check)
