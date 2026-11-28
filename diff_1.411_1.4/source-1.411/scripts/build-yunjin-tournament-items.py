#!/usr/bin/env python3
"""Encode the approved Yunjin animations and red-framed inventory icons."""
import argparse
import importlib.util
import io
import json
from pathlib import Path
import struct
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

from PIL import Image
from set_quality_icons import HALLOWEEN_PROVENANCE, framed_icon


ROOT = Path(__file__).resolve().parents[1]
ARCHIVES = Path("build-assets/resource-cache/item-zips")
CATALOG = Path("internal/game/authoreditems/catalog.json")
MANIFEST = Path("internal/game/authoreditemassets/manifest.json")
INPUTS = Path("configs/build-inputs-manifest.json")
THEMES = ("绛霞争魁", "沧澜寻迹")
ITEM_IDS = set(range(34002, 34008))
MODELS = {
    "bomb": (("stand", "46x57", (46, 57), 4),),
    "bg": (("stand", "待机", (100, 100), 6),),
    "namecard": (
        ("stand", "待机", (307, 22), 6),
        ("walk", "移动", (115, 18), 6),
        ("trigger", "触发", (133, 43), 6),
    ),
}
spec = importlib.util.spec_from_file_location("authored_builder", ROOT/"scripts/build-authored-items-1.3.py")
helper = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helper)


def read_frames(source, folder, size, count):
    files = [f"{folder}/frame_{i:03d}.png" for i in range(count)]
    actual = sorted(name for name in source.namelist() if name.startswith(folder+"/frame_"))
    if actual != files:
        raise ValueError(f"Unexpected animation sequence: {folder}")
    frames = [Image.open(io.BytesIO(source.read(name))).convert("RGBA") for name in files]
    if any(frame.size != size for frame in frames) or len({f.tobytes() for f in frames}) != count:
        raise ValueError(f"Unexpected native dimensions or repeated phase: {folder}")
    return frames


def resize_all(frames):
    return [frame.resize((frame.width*2, frame.height*2), Image.Resampling.LANCZOS) for frame in frames]


def bubble_icon(frame):
    bounds = frame.getchannel("A").point(lambda value: 255 if value >= 24 else 0).getbbox()
    icon = Image.new("RGBA", (100, 100))
    art = helper.fitted(frame.crop(bounds), (90, 90))
    icon.alpha_composite(art, (5, 5))
    return icon.resize((50, 50), Image.Resampling.LANCZOS), icon


def build_pack(item, source, source_path, output):
    category, number = item["category"], item["resource_id"]
    theme = THEMES[number-1600]
    prefix = theme if category == "bomb" else f"{category}/{theme}"
    stem = f"{category}{number}"
    members, records = {}, {}

    def add(path, frames, hd):
        data = helper.encode(frames)
        members[path] = data
        for (key, logical), frame in zip(helper.keys(data), hd, strict=True):
            if frame.size != tuple(side*2 for side in logical):
                raise ValueError(f"Wrong HD frame size for {path}")
            blob = b"QTHDPIX1" + struct.pack("<2I", *frame.size) + frame.tobytes("raw", "BGRA")
            digest = helper.sha(blob)
            record = bytes.fromhex(key) + struct.pack("<4I", *logical, *frame.size) + bytes.fromhex(digest)
            if key in records and records[key] != record:
                raise ValueError(f"Conflicting HD key for {path}")
            records[key] = record
            members[f"res/qqt-hd/pixels/{digest}.bin"] = blob

    for action, folder, size, count in MODELS[category]:
        suffix = "" if category == "bomb" else "/PNG序列帧"
        native = read_frames(source, f"{prefix}/{folder}{suffix}", size, count)
        if category == "bomb":
            high = read_frames(source, f"{prefix}/184x228", (184, 228), count)
            hd = [frame.resize((92, 114), Image.Resampling.LANCZOS) for frame in high]
        else:
            hd = resize_all(native)
        add(f"object/{category}/{stem}_{action}.img", native, hd)
    if category == "bomb":
        icon, hd_icon = bubble_icon(high[2])
    else:
        icon, = read_frames(source, f"{prefix}/图标/PNG序列帧", (56, 53), 1)
        # The source icon already contains a blue frame. Keep the artwork inside it.
        icon = icon.crop((8, 8, 48, 45))
        hd_icon, = resize_all([icon])
    icon, hd_icon = framed_icon(icon, hd_icon, "A-red")
    add(f"res/uiRes/icon/{category}/{stem}.img", [icon], [hd_icon])

    mapped = sorted(members)
    members["HDIndex.bin"] = b"QQTHDIM1" + struct.pack("<I", len(records)) + b"".join(
        records[key] for key in sorted(records)
    )
    ini = "[batch]\r\n" + "".join(
        f"src{i}={name}\r\ndst{i}={name}\r\n\r\n" for i, name in enumerate(mapped, 1)
    ) + f"count={len(mapped)}\r\n"
    relative = f"{category}/{stem}.zip"
    path = output/ARCHIVES/relative
    path.parent.mkdir(parents=True, exist_ok=True)
    with ZipFile(path, "w", compression=ZIP_DEFLATED) as archive:
        for name, data in sorted({**members, "FilePath.ini": ini.encode("ascii")}.items()):
            entry = ZipInfo("payload/"+name, date_time=(2026, 11, 13, 0, 0, 0))
            entry.compress_type = ZIP_DEFLATED
            entry.external_attr = 0o100644 << 16
            archive.writestr(entry, data, compresslevel=9)
    return {
        "item_id": item["item_id"], "archive": relative,
        "sha256": helper.sha(path.read_bytes()),
        "source_archive": source_path.name, "source_sha256": helper.sha(source_path.read_bytes()),
        "files": {name: helper.sha(data) for name, data in sorted(members.items())},
        "icon_frame": {**HALLOWEEN_PROVENANCE, "style": "A-red"},
    }


def update_json(path, output, change):
    baseline = output/path if (output/path).exists() else ROOT/path
    data = json.loads(baseline.read_text(encoding="utf-8"))
    change(data)
    (output/path).parent.mkdir(parents=True, exist_ok=True)
    (output/path).write_text(json.dumps(data, ensure_ascii=False, indent=2)+"\n", encoding="utf-8")


def build(bubble_zip, equipment_zip, output):
    catalog = json.loads((ROOT/CATALOG).read_text(encoding="utf-8"))
    items = [item for item in catalog if item["item_id"] in ITEM_IDS]
    if len(items) != len(ITEM_IDS):
        raise ValueError("Incomplete Yunjin catalog")
    with ZipFile(bubble_zip) as bubble, ZipFile(equipment_zip) as equipment:
        packs = []
        for item in items:
            is_bubble = item["category"] == "bomb"
            packs.append(build_pack(item, bubble if is_bubble else equipment,
                                    bubble_zip if is_bubble else equipment_zip, output))
    update_json(MANIFEST, output, lambda data: data.__setitem__(slice(None), [
        *(row for row in data if row["item_id"] not in ITEM_IDS), *packs
    ]))
    files = {
        (ARCHIVES/pack["archive"]).as_posix(): {
            "path": (ARCHIVES/pack["archive"]).as_posix(),
            "bytes": (output/ARCHIVES/pack["archive"]).stat().st_size,
            "sha256": pack["sha256"], "origin": "reviewed-yunjin-tournament-20261113",
        } for pack in packs
    }
    update_json(INPUTS, output, lambda data: data["files"].__setitem__(slice(None), [
        *(row for row in data["files"] if row["path"] not in files), *files.values()
    ]))
    print(f"Built {len(packs)} Yunjin tournament item archives")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bubble-zip", required=True, type=Path)
    parser.add_argument("--equipment-zip", required=True, type=Path)
    parser.add_argument("--output-root", type=Path, default=ROOT)
    args = parser.parse_args()
    build(args.bubble_zip, args.equipment_zip, args.output_root)
