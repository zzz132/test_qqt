"""Read-only Hero map, sprite geometry and optional packaged-resource audit.

This does not start Client.exe, render native scenes or change player resources.
The local map input is pinned; a package is compared at effective loose/archive
resource level so an archive-backed sprite is not mistaken for a missing file.
"""
import argparse
import ast
import hashlib
import json
import re
import struct
import zipfile
import zlib
from pathlib import Path, PurePosixPath

HERO10_SHA = "065d5301ce68e4b4ae8b69d9be023f36c86eb5c259b9476471c19e3734d292c6"


def sha(data):
    return hashlib.sha256(data).hexdigest()


def relative(path):
    path = path.replace("\\", "/").lower()
    parts = PurePosixPath(path)
    if parts.is_absolute() or ".." in parts.parts or ":" in path:
        raise ValueError("Unsafe resource path: " + path)
    return path


class Resources:
    def __init__(self, root=None, package=None):
        self.root, self.package = root, package
        self.cache = {}
        if package:
            self.zip = zipfile.ZipFile(package)
            entries = [p for p in self.zip.namelist() if not p.endswith("/")]
            candidates = [p[:-len("data/object.idx")] for p in entries if p.lower().endswith("/data/object.idx") or p.lower() == "data/object.idx"]
            if len(candidates) != 1:
                raise ValueError("Package must have one client resource root")
            prefix = candidates[0]
            self.entries = {}
            for path in entries:
                if path.startswith(prefix):
                    key = relative(path[len(prefix):])
                    if key in self.entries:
                        raise ValueError("Duplicate package path: " + key)
                    self.entries[key] = path
        idx = self.loose("data/object.idx")
        version, count, offset, size = struct.unpack_from("<4I", idx)
        if version != 100 or offset != 16 or len(idx) != offset + size:
            raise ValueError("Unexpected object.idx envelope")
        self.archived = {}
        package_bytes = self.loose("data/object.pkg")
        self.cache["data/object.pkg"] = package_bytes
        for _ in range(count):
            length, = struct.unpack_from("<H", idx, offset)
            offset += 2
            path = relative(idx[offset:offset + length].decode("ascii"))
            offset += length
            number, start, expanded, compressed = struct.unpack_from("<4I", idx, offset)
            offset += 16
            if number != 0 or start + compressed > len(package_bytes) or path in self.archived:
                raise ValueError("Invalid object.idx resource: " + path)
            self.archived[path] = (start, expanded, compressed)
        if offset != len(idx):
            raise ValueError("Trailing object.idx bytes")

    def loose(self, path):
        path = relative(path)
        if self.root is not None:
            return (self.root / path).read_bytes()
        return self.zip.read(self.entries[path])  # ZipFile.read checks member CRC.

    def read(self, path):
        path = relative(path)
        present = (self.root / path).is_file() if self.root is not None else path in self.entries
        if present:
            return self.loose(path), "loose"
        if path not in self.archived:
            raise ValueError("Missing effective resource: " + path)
        start, expanded, compressed = self.archived[path]
        data = zlib.decompress(self.cache["data/object.pkg"][start:start + compressed])
        if len(data) != expanded:
            raise ValueError("Archive expanded length differs: " + path)
        return data, "object.pkg"


def dimg(data):
    if len(data) < 40 or data[:8] != b"QQF\x1aDIMG":
        raise ValueError("Not a DIMG sprite")
    version, header, count, directions = struct.unpack_from("<4I", data, 8)
    if version not in (0x10000, 0x10001) or header != 24 or not 1 <= directions <= count <= 256 or count % directions:
        raise ValueError("Unexpected DIMG header")
    cursor, frames = 40, []
    for _ in range(count):
        marker, x, y, mode = struct.unpack_from("<IiiI", data, cursor)
        cursor += 16
        if mode == 0:
            frames.append({"empty": True, "x": x, "y": y})
            continue
        width, height, stride = struct.unpack_from("<3I", data, cursor)
        cursor += 12
        if marker != 0 or not 1 <= width <= 16384 or not 1 <= height <= 16384 or width * height > 16000000:
            raise ValueError("Unexpected DIMG frame geometry")
        if version == 0x10000:
            if mode not in (1, 2, 3) or stride < width * 2:
                raise ValueError("Unexpected RGB565 frame")
            pixel_bytes = width * height * ((2 if mode & 1 else 0) + (1 if mode & 2 else 0))
        else:
            if mode not in (8, 16) or not stride:
                raise ValueError("Unexpected packed frame")
            pixel_bytes = width * height * (4 if mode == 8 else 3)
        source_key = sha(b"QQTHDS01" + struct.pack("<3I", mode, width, height) + data[cursor:cursor + pixel_bytes])
        cursor += pixel_bytes
        if cursor > len(data):
            raise ValueError("Truncated DIMG pixels")
        frames.append({"x": x, "y": y, "width": width, "height": height, "mode": mode, "source_key": source_key})
    if cursor != len(data):
        raise ValueError("Trailing DIMG bytes")
    return {"count": count, "directions": directions, "frames": frames}


def assignments(node):
    result = {}
    for line in node.body:
        if isinstance(line, ast.Assign):
            for target in line.targets:
                if isinstance(target, ast.Name):
                    result[target.id] = ast.literal_eval(line.value)
    return result


def audit(client, package=None, repo=None):
    source = Resources(root=client)
    packaged = Resources(package=package) if package else None
    records, maps, elements = {}, [], {}
    def read(path, strict=True):
        path = relative(path)
        data, location = source.read(path)
        if path not in records:
            records[path] = {"path": path, "bytes": len(data), "sha256": sha(data), "source": location}
            if packaged:
                other, other_location = packaged.read(path)
                records[path].update(package_source=other_location, package_sha256=sha(other), package_matches=other == data)
                if strict and other != data:
                    raise ValueError("Package resource differs: " + path)
        return data

    description = ast.parse(read("map/mapDesc.py", strict=False).decode("gbk"))
    entries = next(ast.literal_eval(x.value) for x in description.body if isinstance(x, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "mapDesc" for t in x.targets))
    heroes = [row for row in entries if row[1] == "sculpture"]
    if [row[0] for row in heroes] != list(range(1201, 1219)):
        raise ValueError("Unexpected official Hero map IDs")
    catalog = ast.parse(read("object/mapelem/mapelem.py", strict=False).decode("utf-8-sig"))
    defaults = next(assignments(c) for c in catalog.body if isinstance(c, ast.ClassDef) and c.name == "QQTMapElem")
    for node in catalog.body:
        if isinstance(node, ast.ClassDef) and re.fullmatch(r"QQTMapElem\d+", node.name):
            element_id = int(node.name[len("QQTMapElem"):])
            elements[element_id] = {**defaults, **assignments(node)}
    package_elements = {}
    if packaged:
        packaged_description = ast.parse(packaged.read("map/mapDesc.py")[0].decode("gbk"))
        packaged_entries = next(ast.literal_eval(x.value) for x in packaged_description.body if isinstance(x, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "mapDesc" for t in x.targets))
        if heroes != [row for row in packaged_entries if row[1] == "sculpture"]:
            raise ValueError("Package Hero map mapping differs")
        packaged_catalog = ast.parse(packaged.read("object/mapelem/mapelem.py")[0].decode("utf-8-sig"))
        packaged_defaults = next(assignments(c) for c in packaged_catalog.body if isinstance(c, ast.ClassDef) and c.name == "QQTMapElem")
        for node in packaged_catalog.body:
            if isinstance(node, ast.ClassDef) and re.fullmatch(r"QQTMapElem\d+", node.name):
                package_elements[int(node.name[len("QQTMapElem"):])] = {**packaged_defaults, **assignments(node)}
    needed = set()
    for row in heroes:
        map_id, _, name, width, height, players, filename, thumbnail, music, *_ = row
        data = read("map/" + filename)
        version, rule, native_players = struct.unpack_from("<3I", data)
        header = 12 if version == 3 else 20 if version == 4 else 0
        if not header or rule != 6 or native_players != players:
            raise ValueError("Hero map rule/player header differs: " + filename)
        if version == 4 and struct.unpack_from("<2I", data, 12) != (width, height):
            raise ValueError("Hero map geometry differs: " + filename)
        layers = [struct.unpack_from("<" + str(width * height) + "i", data, header + layer * width * height * 4) for layer in range(3)]
        layer_ids = [sorted({element for element in layer if element >= 12000}) for layer in layers]
        for ids in layer_ids:
            needed.update(ids)
        if map_id == 1210:
            if sha(data) != HERO10_SHA or layer_ids != [[], [12002, 12003, 12004, 12010, 12020, 12021], [12001]]:
                raise ValueError("Pinned Hero10 input/layers changed")
        preview = dimg(read("map/" + thumbnail))
        read("music/" + music)
        maps.append({"id": map_id, "name": name, "filename": filename, "version": version, "rule": rule, "width": width, "height": height, "players": players, "layer_ids": layer_ids, "preview": preview})
    element_records = []
    for element_id in sorted(needed):
        if element_id not in elements:
            raise ValueError("Missing map element class: " + str(element_id))
        metadata = elements[element_id]
        if packaged and metadata != package_elements.get(element_id):
            raise ValueError("Package Hero element metadata differs: " + str(element_id))
        image_id = metadata["imageID"]
        if image_id != element_id or not 12000 < image_id < 13000:
            raise ValueError("Hero image mapping differs: " + str(element_id))
        name = "object/mapelem/sculpture/elem%d" % (image_id - 12000)
        images = {"stand": dimg(read(name + "_stand.img"))}
        if metadata["LifeTime"] > 0:
            images["die"] = dimg(read(name + "_die.img"))
        # canDoSpecial controls gameplay interaction, not sprite-state naming.
        # The shipped bases 12008/12009 have no *_trigger image, while the
        # 12011/12012 scenery does. Audit an actual optional state when present.
        trigger = name + "_trigger.img"
        if trigger in source.archived or (client / trigger).is_file():
            images["trigger"] = dimg(read(name + "_trigger.img"))
        element_records.append({"id": element_id, "offset": list(metadata["offset"]), "size": list(metadata["size"]), "level": metadata["Level"], "life_time": metadata["LifeTime"], "can_move": metadata["canMove"], "grid_attr": list(metadata["GridAttr"]), "images": images})
    if elements[12003]["offset"] != (2, 13) or elements[12001]["GridAttr"] != (3855,):
        raise ValueError("Official Hero floor/barrel metadata differs")
    dimg(read("object/mapelem/sculpture/bomb9_stand.img"))
    pin_audit = None
    if repo:
        native = repo / "native/qqt-scale"
        header_files = {name: (native / name).read_bytes() for name in ("hd_image_adapter.h", "map_pixel_pins.h", "hero_floor_pins.h")}
        for include in (b'#include "map_pixel_pins.h"', b'#include "hero_floor_pins.h"'):
            if include not in header_files["hd_image_adapter.h"]:
                raise ValueError("HD adapter lacks Hero pin dependency")
        def pins(raw):
            return {bytes(int(v, 16) for v in re.findall(rb"0x([0-9a-fA-F]{2})", line)).hex() for line in raw.splitlines() if line.strip().startswith(b"{0x")}
        map_pins, floor_pins = pins(header_files["map_pixel_pins.h"]), pins(header_files["hero_floor_pins.h"])
        checked = []
        for record in records.values():
            if record["path"].startswith("object/mapelem/sculpture/") and record["path"].endswith(".img"):
                for frame in dimg(source.read(record["path"])[0])["frames"]:
                    if frame.get("mode") == 3:
                        if frame["source_key"] not in map_pins:
                            raise ValueError("Hero map frame is missing its HD source pin: " + record["path"])
                        checked.append({"path": record["path"], "source_key": frame["source_key"]})
        for element_id in (12001, 12005, 12006, 12007):
            key = dimg(source.read("object/mapelem/sculpture/elem%d_stand.img" % (element_id - 12000))[0])["frames"][0]["source_key"]
            if key not in floor_pins:
                raise ValueError("Hero floor has no native floor pin: " + str(element_id))
        pin_audit = {"repo": str(repo), "headers": [{"path": "native/qqt-scale/" + name, "sha256": sha(raw)} for name, raw in header_files.items()], "hero_map_frames_checked": checked, "floor_ids_checked": [12001, 12005, 12006, 12007], "native_render_executed": False}
    return {"status": "passed", "client": str(client), "package": str(package) if package else None,
            "native_game_started": False, "resources_modified": False,
            "hero_maps": maps, "map_elements": element_records,
            "resources": list(records.values()), "resource_count": len(records),
            "package_hero_mapping_and_element_metadata_match": True if packaged else None,
            "hd_dependency_and_source_pin_audit": pin_audit,
            "limitations": ["Checks serialized layer slots, metadata and effective resources; does not prove native draw order or moving-barrel explosion behaviour", "This is resource/package validation, not multiplayer BOSS or real-client gameplay acceptance"]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", type=Path, required=True)
    parser.add_argument("--package", type=Path)
    parser.add_argument("--repo", type=Path, help="also read native Hero floor/map source-pin dependencies")
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    client, output = args.client.resolve(strict=True), args.output.resolve()
    if output.is_relative_to(client) or output.exists():
        raise ValueError("Choose new evidence output outside the client")
    result = audit(client, args.package.resolve(strict=True) if args.package else None, args.repo.resolve(strict=True) if args.repo else None)
    with output.open("x", encoding="utf-8") as stream:
        json.dump(result, stream, ensure_ascii=False, indent=2)
        stream.write("\n")
    print(json.dumps({"status": result["status"], "maps": len(result["hero_maps"]), "elements": len(result["map_elements"]), "resources": result["resource_count"], "package_checked": bool(args.package)}))


if __name__ == "__main__":
    main()
