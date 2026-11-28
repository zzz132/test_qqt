"""Keep the two owned weekly backgrounds and retire their separate shop entries."""

from __future__ import annotations

import hashlib
import json
import pathlib
import struct

import reviewed_item_registry

SCHEMA_VERSION = 1
PLAN = pathlib.Path(__file__).resolve().parents[1] / "internal" / "game" / "shopcatalog" / "weekly_backgrounds.json"


def load_plan(path: pathlib.Path = PLAN) -> dict:
    document = json.loads(path.read_text(encoding="utf-8"))
    if document.get("schema_version") != SCHEMA_VERSION:
        raise RuntimeError(f"unsupported weekly background plan schema in {path}")
    rental_days = int(document.get("rental_days", 0))
    if rental_days != 7:
        raise RuntimeError(f"weekly background rental must be 7 days, got {rental_days}")
    items = document.get("items", [])
    if len(items) != 2:
        raise RuntimeError(f"weekly background plan needs exactly 2 offers, got {len(items)}")
    seen = set()
    for item in items:
        item_id = int(item["item_id"])
        if item_id in seen or item["category"] != "bg" or int(item["commodity_id"]) != item_id:
            raise RuntimeError(f"weekly background plan identity is invalid: {item_id}")
        seen.add(item_id)
        for key in ("name", "description", "commodity_name", "source_art", "source_icon",
                    "source_art_sha256", "source_icon_sha256"):
            if not item.get(key):
                raise RuntimeError(f"weekly background {item_id} is missing {key}")
        description = item["description"]
        for percent in (int(item["points_percent"]), int(item["courage_percent"])):
            if f"所获积分增加{percent}%" not in description or f"所获勇气增加{percent}%" not in description:
                raise RuntimeError(f"weekly background {item_id} text does not match its reviewed percents")
        if "经验" in description or "糖币" in description:
            raise RuntimeError(f"weekly background {item_id} must not promise experience or sugar")
    return document


def digest(path: pathlib.Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def inspect_dimg(path: pathlib.Path) -> tuple[int, int, int]:
    """Prove the official .img really carries drawable frames."""
    data = path.read_bytes()
    if len(data) < 40 or data[:8] != b"QQF\x1aDIMG":
        raise RuntimeError(f"{path} is not a native QQTang .img")
    _mode, _bits, frames, planes, _ox, _oy, width, height = struct.unpack_from("<4I2i2I", data, 8)
    if frames < 1 or planes < 1 or width <= 0 or height <= 0 or frames > 64:
        raise RuntimeError(f"{path} has an implausible frame header: frames={frames} size={width}x{height}")
    offset = 40
    for _ in range(frames):
        _index, _x, _y, mode, frame_width, frame_height, _stride = struct.unpack_from("<Iii4I", data, offset)
        # Installed background planes use 3 (24bpp) or 8 (32bpp BGRA) frames;
        # every other mode would make the payload size unverifiable here.
        if frame_width <= 0 or frame_height <= 0 or mode not in (3, 8):
            raise RuntimeError(f"{path} has an invalid native frame at {offset}")
        bytes_per_pixel = 4 if mode == 8 else 3
        offset += 28 + frame_width * frame_height * bytes_per_pixel
        if offset > len(data):
            raise RuntimeError(f"{path} is truncated at {offset}")
    if offset != len(data):
        raise RuntimeError(f"{path} has {len(data) - offset} unexpected trailing bytes")
    return frames, width, height


def verify_artwork(client_root: pathlib.Path, document: dict) -> dict[int, dict]:
    """The two reviewed offers must reuse real installed backgrounds."""
    report = {}
    for item in document["items"]:
        item_id = int(item["item_id"])
        art = client_root / item["source_art"]
        icon = client_root / item["source_icon"]
        for path, wanted in ((art, item["source_art_sha256"]), (icon, item["source_icon_sha256"])):
            if not path.is_file():
                raise RuntimeError(f"weekly background {item_id} source art is missing: {path}")
            actual = digest(path)
            if actual.lower() != wanted.lower():
                raise RuntimeError(f"weekly background {item_id} source art differs from the reviewed file: {path}")
        frames, width, height = inspect_dimg(art)
        icon_frames, icon_width, icon_height = inspect_dimg(icon)
        report[item_id] = {
            "art": item["source_art"], "art_sha256": digest(art), "frames": frames,
            "art_size": [width, height],
            "icon": item["source_icon"], "icon_sha256": digest(icon), "icon_frames": icon_frames,
            "icon_size": [icon_width, icon_height],
        }
    return report


def reviewed_rows(document: dict) -> tuple[dict[int, tuple], dict[int, tuple]]:
    items, commodities = {}, {}
    for item in document["items"]:
        item_id = int(item["item_id"])
        items[item_id] = ("bg", int(item["resource_id"]), item["name"], item["description"], "", 0)
        commodities[item_id] = ("bg", int(item["resource_id"]), item["commodity_name"], item["description"])
    return items, commodities


def verify_original_backgrounds(table, document, path) -> None:
    for item in document["items"]:
        source_id = int(item["source_item_id"])
        expected = ("bg", int(item["resource_id"]), item["source_name"])
        if table.get(source_id, ())[:3] != expected:
            raise RuntimeError(f"{path} is missing original background {source_id} ({expected[2]})")


def sync(registry, client_root: pathlib.Path, check: bool = False) -> bool:
    document = load_plan()
    verify_artwork(client_root, document)
    wanted_items, wanted_commodities = reviewed_rows(document)
    changed = False

    commodity = client_root / "object" / "commodityCFG.py"
    commodity_pyc = commodity.with_suffix(".pyc")
    commodity_original = commodity.read_bytes()
    commodity_rows = registry.read_source_dictionary(commodity, "commodityList", source_bytes=commodity_original)
    commodity_before = registry.read_python23_data(commodity_pyc)
    compiled_commodities = {
        key: tuple(field.decode("gbk") if isinstance(field, bytes) else field for field in value)
        for key, value in commodity_before["commodityList"].items()
    }
    for table, path in ((commodity_rows, commodity), (compiled_commodities, commodity_pyc)):
        verify_original_backgrounds(table, document, path)
        for item_id, reviewed in wanted_commodities.items():
            if item_id in table and table[item_id] != reviewed:
                raise RuntimeError(f"{path} assigns reviewed commodity id {item_id} with different text")
    prepared = reviewed_item_registry.prepare_update(
        registry, commodity, "commodityList", commodity_original, commodity_rows,
        commodity_before, compiled_commodities, {}, check, remove_ids=tuple(wanted_commodities))

    # The two items deliberately reuse the original bg7/bg9 artwork, so this
    # item-only branch performs the literal-row synchronization instead of the
    # stricter reviewed_item_registry.sync resource-ownership check.
    source = client_root / "object" / "itemCFG.py"
    pyc = source.with_suffix(".pyc")
    _text, existing = registry.parse_python_dictionary_source(source)
    verify_original_backgrounds(existing, document, source)
    compiled = registry.read_python23_data(pyc)["itemList"]
    missing = {}
    for item_id, entry in sorted(wanted_items.items()):
        encoded = tuple(field.encode("gbk") if isinstance(field, str) else field for field in entry)
        current = existing.get(item_id)
        if current is not None and current != entry:
            raise RuntimeError(f"{source} already assigns reviewed item id {item_id} differently")
        cached = compiled.get(item_id)
        if cached is not None and cached != encoded:
            raise RuntimeError(f"{pyc} already assigns reviewed item id {item_id} differently")
        if current is None:
            missing[item_id] = entry
    if missing:
        changed |= insert_source_rows(source, missing, check, "item")
    added = registry.sync_dictionary_pyc(pyc, source, "itemList", check)
    changed |= bool(added)
    effective = registry.read_python23_data(pyc)["itemList"]
    for item_id, entry in wanted_items.items():
        encoded = tuple(field.encode("gbk") if isinstance(field, str) else field for field in entry)
        if effective.get(item_id) != encoded:
            raise RuntimeError(f"{pyc} effective itemList is missing reviewed row {item_id}")

    if prepared is not None:
        prepared()
        changed = True
    return changed


def insert_source_rows(path: pathlib.Path, entries: dict[int, tuple], check: bool, label: str) -> bool:
    text = path.read_bytes().decode("gbk")
    closing = text.rfind("}")
    if closing < 0:
        raise RuntimeError(f"{path} has no dictionary closing brace")
    line_start = text.rfind("\n", 0, closing) + 1
    newline = "\r\n" if "\r\n" in text else "\n"
    injection = "".join(f"\t\t{key}:{value!r},{newline}" for key, value in sorted(entries.items()))
    if check:
        raise RuntimeError(f"{path} is missing reviewed {label} rows {sorted(entries)}")
    path.write_bytes((text[:line_start] + injection + text[line_start:]).encode("gbk"))
    return True
