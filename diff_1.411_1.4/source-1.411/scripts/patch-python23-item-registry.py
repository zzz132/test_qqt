#!/usr/bin/env python3
"""Patch local item entries and reviewed pet talents into the legacy client.

The legacy client imports object/itemCFG.pyc directly. Updating only the source
therefore leaves shop descriptions unavailable even when Commodity.ini contains
the product. This build-time tool edits the portable Python 2.3 code object with
xdis and preserves the original bytecode timestamp. Local room-control cards
remain present in the complete client item cache so categorized shop tabs,
ordinary backpacks and room-start rules share the same artwork, name and
description. The same pass synchronizes reviewed card text and PetCfg innate
skills so the card, owned-pet panel, and server settlement use one plan. No UI
bytecode is rewritten.
"""

from __future__ import annotations

import argparse
import ast
import json
import os
import pathlib
import re
import shutil
import struct
import sys
import tempfile


SOLO_BOSS_ID = 30098
SOLO_BOSS_RESOURCE_ID = 99
SOLO_BOSS_NAME = "单人BOSS卡"
SOLO_BOSS_DESCRIPTION = "持有且未收藏时，满足BOSS挑战条件即可单人开始竞技BOSS战。"
SOLO_BOSS_LEGACY_DESCRIPTIONS = (
    "持有此卡且满足BOSS挑战条件时，可以单人开始竞技BOSS战。",
)
COMPETITIVE_AI_ID = 30099
COMPETITIVE_AI_NAME = "AI对战卡"
COMPETITIVE_AI_DESCRIPTION = "持有且未收藏时，普通竞技开局自动补充AI对手。自由场补满可用位置；组队房只有一队且剩余位置足够时补充等人数对手，否则不能开始。AI只在本局出现。"
COMPETITIVE_AI_LEGACY_DESCRIPTIONS = (
    "放在背包时，符合条件的普通竞技房会自动补充AI对手；放入收藏柜即可关闭。",
    "持有且未收藏时，普通竞技开局自动补充AI对手。自由场补满可用位置；组队房只有一队时补充等人数对手。AI只在本局出现。",
)

# Temporary storefront workaround until the catalog is server-driven.
PURPLE_CRYSTAL_BUNDLE_ID = 120057
PURPLE_CRYSTAL_RESOURCE_ID = 7
PURPLE_CRYSTAL_BUNDLE_NAME = "紫水晶[5个"
PURPLE_CRYSTAL_DESCRIPTION = "神奇的七色水晶石，用来锻造道具。大概率锻造出5极特效和紫色。"

DEFAULT_PET_CARD_PLAN = pathlib.Path(__file__).resolve().parents[1] / "internal" / "game" / "petplan" / "client_card_plan.json"
DEFAULT_COMBINE_CATALOG = pathlib.Path(__file__).resolve().parents[1] / "data" / "qqt_combine_recipes.json"
DEFAULT_BUBBLE_BONUS_PLAN = pathlib.Path(__file__).with_name("bubble-dual-bonus-plan.json")
PET_TALENT_PATTERN = re.compile(r"(糖币|声望|积分|勇气|材料|亲密)(之光|闪耀)-?\d+%")
PET_CARD_EXTENSION_IDS = frozenset(range(28047, 28087))
LOVE_CARD_SEVEN_DAY_ID = 4062
LOVE_CARD_SEVEN_DAY_ENTRY = (
    "card", 319, "甜蜜爱情卡·七日", "背包使用后夫妻同局竞技亲密度加倍，持续七日。", "", 0,
)
VIP_STOCK_ENTRIES = {
    30121: ("card", 1, "VIP卡[1日", "购买后存放仓库；点击使用时开始计时，持续1日。", "", 0),
    30122: ("card", 1, "VIP卡[7日", "购买后存放仓库；点击使用时开始计时，持续7日。", "", 0),
    30123: ("card", 1, "VIP卡[3日", "领取后存放背包；点击使用时开始计时，持续3日。已有VIP时不消耗卡片。", "", 0),
}

# Purple Diamond is sold as a normal experience-card stock item. Both names
# deliberately share the original card artwork (resource 1); no placeholder
# image or custom shop dialog is introduced.
PURPLE_STOCK_ENTRIES = {
    30124: ("card", 1, "紫钻[7日", "购买后存放仓库；点击使用时开始计时，持续7日。紫钻期间经验加成30%。", "", 0),
    30125: ("card", 1, "紫钻[30日", "购买后存放仓库；点击使用时开始计时，持续30日。紫钻期间经验加成30%。", "", 0),
}
PURPLE_STOCK_COMMODITIES = {
    30124: ("card", 1, "紫钻[7日", "购买后存放仓库；点击使用时开始计时，持续7日。紫钻期间经验加成30%。"),
    30125: ("card", 1, "紫钻[30日", "购买后存放仓库；点击使用时开始计时，持续30日。紫钻期间经验加成30%。"),
}

VIP_EXPERIENCE_TEXT = "竞技经验倍率额外+1（当前2倍时为3倍）"


def vip_experience_description(description: str) -> str:
    if VIP_EXPERIENCE_TEXT in description:
        return description
    for old in ("获胜奖励积分加倍", "获胜后积分加倍"):
        if description.count(old) == 1:
            return description.replace(old, VIP_EXPERIENCE_TEXT, 1)
    raise RuntimeError("unknown VIP experience clause; existing privileges were not replaced")


def sync_vip_experience_text(client_root: pathlib.Path, check: bool) -> bool:
    """Only item 121's XP clause changes; other fields/rows stay byte-for-byte."""
    source = client_root / "object/itemCFG.py"
    pyc = source.with_suffix(".pyc")
    original = source.read_bytes()
    text, rows = parse_python_dictionary_source(source)
    if 121 not in rows:
        return False
    row = rows[121]
    if len(row) != 6 or row[2] != "VIP卡":
        raise RuntimeError("item 121 is not the expected VIP card")
    desired = row[:3] + (vip_experience_description(row[3]),) + row[4:]
    matches = [match for match in SOURCE_ENTRY_PATTERN.finditer(text) if int(match.group("item_id")) == 121]
    if len(matches) != 1:
        raise RuntimeError("VIP source entry is ambiguous")
    match = matches[0]
    updated = text[:match.start("value")] + repr(desired) + text[match.end("value"):]
    before = read_python23_data(pyc)
    compiled = before.get("itemList", {}).get(121)
    changed = updated.encode("gbk") != original
    prepared = None
    if compiled is not None:
        if len(compiled) != 6 or compiled[2] != "VIP卡".encode("gbk"):
            raise RuntimeError("effective item 121 is not the expected VIP card")
        prepared = compiled[:3] + (vip_experience_description(compiled[3].decode("gbk")).encode("gbk"),) + compiled[4:]
        changed |= prepared != compiled
    if not changed:
        return False
    if check:
        raise RuntimeError("VIP XP text is stale")
    if prepared is not None and prepared != compiled:
        rewrite_final_dictionary_rows(pyc, "itemList", before, {121: prepared}, pyc.read_bytes(), (source, original))
    if source.read_bytes() != original:
        raise RuntimeError("VIP source changed while preparing text")
    source.write_bytes(updated.encode("gbk"))
    return True

def configure_xdis(pytools: pathlib.Path) -> None:
    if not pytools.is_dir():
        raise RuntimeError(f"bundled xdis directory is missing: {pytools}")
    sys.path.insert(0, str(pytools))


def emit(opmap: dict[str, int], name: str, argument: int | None = None) -> bytes:
    opcode = opmap[name]
    if argument is None:
        return bytes((opcode,))
    if not 0 <= argument <= 0xFFFF:
        raise RuntimeError(f"{name} argument {argument} exceeds Python 2.3 wordcode")
    return bytes((opcode,)) + struct.pack("<H", argument)


class Marshal23Scanner:
    """Offset-only reader for the marshal types used by CPython 2.3 pyc files."""

    def __init__(self, data: bytes):
        self.data = data

    def int32(self, offset: int) -> int:
        return struct.unpack_from("<i", self.data, offset)[0]

    def skip(self, offset: int) -> int:
        tag = chr(self.data[offset])
        offset += 1
        if tag in "0NFTS.":
            return offset
        if tag in "iR":
            return offset + 4
        if tag == "I":
            return offset + 8
        if tag == "l":
            digits = self.int32(offset)
            return offset + 4 + abs(digits) * 2
        if tag == "f":
            return offset + 1 + self.data[offset]
        if tag == "g":
            return offset + 8
        if tag == "x":
            for _ in range(2):
                offset += 1 + self.data[offset]
            return offset
        if tag == "y":
            return offset + 16
        if tag in "stu":
            size = self.int32(offset)
            return offset + 4 + size
        if tag in "([":
            count = self.int32(offset)
            offset += 4
            for _ in range(count):
                offset = self.skip(offset)
            return offset
        if tag == "{":
            while chr(self.data[offset]) != "0":
                offset = self.skip(offset)
                offset = self.skip(offset)
            return offset + 1
        if tag == "c":
            offset += 16
            for _ in range(8):
                offset = self.skip(offset)
            offset += 4
            return self.skip(offset)
        raise RuntimeError(f"unsupported Python 2.3 marshal tag {tag!r} at 0x{offset - 1:X}")


def marshal_value(value: object) -> bytes:
    if isinstance(value, int):
        return b"i" + struct.pack("<i", value)
    if isinstance(value, str):
        value = value.encode("ascii")
    if isinstance(value, bytes):
        return b"s" + struct.pack("<i", len(value)) + value
    raise RuntimeError(f"unsupported injected constant {value!r}")


def migrate_marshaled_string(path: pathlib.Path, legacy_values: tuple[bytes, ...], replacement: bytes, check: bool = False) -> bool:
    """Replace a known string constant without changing bytecode indexes."""
    from xdis.load import load_module

    original = path.read_bytes()
    replacement_marshaled = marshal_value(replacement)
    rewritten = original
    changed = False
    for legacy in legacy_values:
        marker = marshal_value(legacy)
        if marker in rewritten:
            rewritten = rewritten.replace(marker, replacement_marshaled, 1)
            changed = True
            break
    if not changed:
        return False
    if check:
        raise RuntimeError(f"{path} contains a stale registry description")
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_bytes(rewritten)
    try:
        version, *_rest = load_module(str(temporary))
        if version != (2, 3):
            raise RuntimeError(f"rewritten bytecode verification failed: {temporary}")
        os.replace(temporary, path)
    finally:
        if temporary.exists():
            temporary.unlink()
    return True


SOURCE_ENTRY_PATTERN = re.compile(
    r"^(?P<indent>[ \t]*)(?P<item_id>\d+)[ \t]*:[ \t]*(?P<value>\(.*\))(?P<comma>,?)(?P<trailing>[ \t]*)(?P<carriage>\r?)$",
    re.MULTILINE,
)


def load_pet_card_plan(path: pathlib.Path) -> dict[int, dict[str, object]]:
    document = json.loads(path.read_text(encoding="utf-8"))
    if document.get("schema_version") != 1:
        raise RuntimeError(f"unsupported pet-card plan schema in {path}")
    result: dict[int, dict[str, object]] = {}
    for pet in document.get("pets", []):
        item_id = int(pet["card_item_id"])
        if item_id in result:
            raise RuntimeError(f"duplicate pet-card plan item {item_id}")
        talents = []
        for talent in pet.get("talents", []):
            kind = talent["kind"]
            if kind not in ("light", "shine"):
                raise RuntimeError(f"pet-card plan item {item_id} has invalid talent kind {kind!r}")
            suffix = "之光" if kind == "light" else "闪耀"
            talents.append(f"{talent['target']}{suffix}{int(talent['percent'])}%")
        description = pet.get("description_prefix", "BOSS地图掉落宠物卡。")
        if talents:
            description += pet.get('talent_label', '具有天赋：') + pet.get('talent_separator', '，').join(talents) + '。'
        else:
            description += "没有天赋。"
        result[item_id] = {"name": str(pet["name"]), "description": description, "talents": talents}
    if len(result) != 70:
        raise RuntimeError(f"pet-card plan contains {len(result)} pets, expected 70")
    return result


def parse_python_dictionary_source(path: pathlib.Path) -> tuple[str, dict[int, tuple[object, ...]]]:
    text = path.read_bytes().decode("gbk")
    entries: dict[int, tuple[object, ...]] = {}
    for match in SOURCE_ENTRY_PATTERN.finditer(text):
        try:
            value = ast.literal_eval(match.group("value"))
        except (SyntaxError, ValueError):
            continue
        if isinstance(value, tuple):
            entries[int(match.group("item_id"))] = value
    return text, entries


def load_bubble_bonus_plan(path: pathlib.Path) -> dict[int, dict[str, object]]:
    """Only the reviewed 32 bubbles convert reputation to two reward targets."""
    document = json.loads(path.read_text(encoding="utf-8"))
    if document.get("schema_version") != 1 or document.get("count") != 32:
        raise RuntimeError(f"unsupported bubble bonus plan in {path}")
    result: dict[int, dict[str, object]] = {}
    for item in document.get("items", []):
        item_id, percent = int(item["item_id"]), int(item["percent"])
        if item_id in result or not 1 <= percent <= 5:
            raise RuntimeError(f"invalid or duplicate bubble bonus item {item_id}")
        old_bonus = f"所获声望增加{percent}%"
        new_bonus = f"所获积分增加{percent}%，所获勇气增加{percent}%"
        if (item["old_description"].count(old_bonus) != 1
                or item["old_description"].replace(old_bonus, new_bonus) != item["description"]
                or "声望" not in item["old_name"]
                or item["old_name"].replace("声望", "积分/勇气") != item["name"]):
            raise RuntimeError(f"bubble bonus item {item_id} does not preserve its original percentage/wording")
        result[item_id] = item
    if len(result) != 32:
        raise RuntimeError(f"bubble bonus plan has {len(result)} entries, expected 32")
    return result


def sync_bubble_bonus_source(
    path: pathlib.Path, plan: dict[int, dict[str, object]], check: bool,
) -> tuple[bool, dict[int, tuple[object, ...]]]:
    from cosmetic_equipment_registry import cosmetic_text
    text, entries = parse_python_dictionary_source(path)
    desired = {}
    counts = {item_id: 0 for item_id in plan}
    for match in SOURCE_ENTRY_PATTERN.finditer(text):
        item_id = int(match.group("item_id"))
        if item_id in counts:
            counts[item_id] += 1
            # Retail commodityCFG repeats 13027. Keep its rows and order, but
            # refuse contradictory duplicate definitions rather than masking one.
            if ast.literal_eval(match.group("value")) != entries[item_id]:
                raise RuntimeError(f"{path} has conflicting duplicate bubble {item_id}")
    if any(count < 1 for count in counts.values()):
        raise RuntimeError(f"{path} is missing reviewed bubble rows: {counts}")
    for item_id, item in plan.items():
        value = entries[item_id]
        cosmetic_name, cosmetic_description = cosmetic_text(item_id)
        if (len(value) < 4 or value[0] != "bomb"
                or value[2] not in (item["old_name"], item["name"], cosmetic_name)
                or value[3] not in (item["old_description"], item["description"], cosmetic_description)):
            raise RuntimeError(f"{path} bubble {item_id} differs from the reviewed source; refusing to overwrite")
        desired[item_id] = value[:2] + (cosmetic_name, cosmetic_description) + value[4:]
    mismatched = [item_id for item_id in desired if entries[item_id] != desired[item_id]]
    if check and mismatched:
        raise RuntimeError(f"{path} bubble bonuses are stale: {mismatched}")
    if not mismatched:
        return False, desired

    def replace(match: re.Match[str]) -> str:
        item_id = int(match.group("item_id"))
        if item_id not in desired or item_id not in mismatched:
            return match.group(0)
        return f"{match.group('indent')}{item_id}:{desired[item_id]!r}{match.group('comma')}{match.group('trailing')}{match.group('carriage')}"

    path.write_bytes(SOURCE_ENTRY_PATTERN.sub(replace, text).encode("gbk"))
    return True, desired


def read_python23_data(path: pathlib.Path) -> dict[str, object]:
    """Evaluate constant-only registry opcodes, never execute imported code.

    Reading the final dictionary avoids treating an earlier, subsequently
    overwritten assignment as evidence that a patch is installed.
    """
    from xdis.bytecode import Bytecode
    from xdis.load import load_module
    from xdis.op_imports import get_opcode_module

    def normalize(value: object) -> object:
        # xdis decodes valid UTF-8 constants and leaves other strings as bytes.
        if isinstance(value, str):
            return value.encode("utf-8")
        if isinstance(value, tuple):
            return tuple(normalize(field) for field in value)
        return value

    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError(f"{path} uses Python {version}, expected Python 2.3")
    stack: list[object] = []
    namespace = {}
    for instruction in Bytecode(code, get_opcode_module(version)):
        op, arg = instruction.opname, instruction.arg
        required = {"DUP_TOP": 1, "ROT_THREE": 3, "STORE_SUBSCR": 3, "DELETE_SUBSCR": 2,
                    "STORE_NAME": 1, "RETURN_VALUE": 1}.get(op, 0)
        if op in ("BUILD_TUPLE", "BUILD_LIST"):
            required = arg
        if len(stack) < required:
            raise RuntimeError(f"{path} registry stack underflow at {instruction.offset}: {op}")
        if op == "LOAD_CONST":
            if not 0 <= arg < len(code.co_consts):
                raise RuntimeError(f"{path} has an invalid constant index: {arg}")
            stack.append(normalize(code.co_consts[arg]))
        elif op == "BUILD_MAP":
            stack.append({})
        elif op == "DUP_TOP":
            stack.append(stack[-1])
        elif op in ("BUILD_TUPLE", "BUILD_LIST"):
            values = stack[-arg:] if arg else []
            if arg:
                del stack[-arg:]
            stack.append(tuple(values) if op == "BUILD_TUPLE" else list(values))
        elif op == "ROT_THREE":
            stack[-3:] = [stack[-1], stack[-3], stack[-2]]
        elif op == "STORE_SUBSCR":
            key, container, value = stack.pop(), stack.pop(), stack.pop()
            container[key] = value
        elif op == "DELETE_SUBSCR":
            key, container = stack.pop(), stack.pop()
            del container[key]
        elif op == "STORE_NAME":
            namespace[instruction.argval] = stack.pop()
        elif op == "RETURN_VALUE":
            if stack.pop() is not None or stack:
                raise RuntimeError(f"invalid registry return stack in {path}")
        else:
            raise RuntimeError(f"{path} is not a constant registry: {op}")
        if len(stack) > code.co_stacksize:
            raise RuntimeError(f"{path} registry needs stack {len(stack)}, has {code.co_stacksize}")
    return namespace


def read_source_dictionary(
    path: pathlib.Path, dictionary: str, *, source_bytes: bytes | None = None,
) -> dict[int, tuple[object, ...]]:
    """Read literal source data without importing or executing the module."""
    if source_bytes is None:
        source_bytes = path.read_bytes()
    tree = ast.parse(source_bytes.decode("gbk"), filename=str(path))
    value = None
    for statement in tree.body:
        if isinstance(statement, ast.Assign) and any(
            isinstance(target, ast.Name) and target.id == dictionary
            for target in statement.targets
        ):
            # Check keys before literal_eval can collapse True/1 or 1.0/1.
            if isinstance(statement.value, ast.Dict):
                for key in statement.value.keys:
                    item_id = ast.literal_eval(key) if key is not None else None
                    if type(item_id) is not int or not 0 <= item_id <= 0x7FFFFFFF:
                        raise RuntimeError(f"{path} has an invalid item ID: {item_id!r}")
            value = ast.literal_eval(statement.value)
    if not isinstance(value, dict) or not value:
        raise RuntimeError(f"{path} has no non-empty literal {dictionary}")
    return value


def rewrite_final_dictionary_rows(
    path: pathlib.Path, dictionary: str, before: dict[str, object],
    rows: dict[int, tuple[object, ...]], original: bytes,
    source_snapshot: tuple[pathlib.Path, bytes] | None = None,
    *, remove_ids=(),
) -> None:
    """Validate one prepared final binding before replacing one unchanged PYC."""
    from xdis.bytecode import Bytecode
    from xdis.load import load_module
    from xdis.op_imports import get_opcode_module

    for item_id, row in rows.items():
        if type(item_id) is not int or not 0 <= item_id <= 0x7FFFFFFF:
            raise RuntimeError(f"{path} has an invalid item ID: {item_id!r}")
        if not isinstance(row, tuple) or any(type(field) not in (int, bytes) for field in row):
            raise RuntimeError(f"{path} item {item_id} has unsupported non-constant fields")
        for field in (item_id,) + row:
            marshal_value(field)
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError(f"{path} uses Python {version}, expected Python 2.3")
    opcode = get_opcode_module(version)
    stores = [instruction for instruction in Bytecode(code, opcode)
              if instruction.opname == "STORE_NAME" and instruction.argval == dictionary]
    if not stores:
        raise RuntimeError(f"{path} has no final {dictionary} assignment")
    remove_ids = tuple(remove_ids)
    if any(type(key) is not int or key not in before[dictionary] or key in rows for key in remove_ids):
        raise RuntimeError(f"{path} has an invalid reviewed removal")
    required_stack = max([4] + [len(row) + 3 for row in rows.values()])
    if code.co_stacksize < required_stack:
        raise RuntimeError(f"{path} needs stack {required_stack}, has {code.co_stacksize}")
    inserted, constants = bytearray(), []
    for item_id, row in sorted(rows.items()):
        start = len(code.co_consts) + len(constants)
        constants.extend((item_id,) + row)
        inserted.extend(emit(opcode.opmap, "DUP_TOP"))
        for index in range(start, start + 1 + len(row)):
            inserted.extend(emit(opcode.opmap, "LOAD_CONST", index))
        inserted.extend(emit(opcode.opmap, "BUILD_TUPLE", len(row)))
        inserted.extend(emit(opcode.opmap, "ROT_THREE"))
        inserted.extend(emit(opcode.opmap, "STORE_SUBSCR"))
    for item_id in sorted(remove_ids):
        inserted.extend(emit(opcode.opmap, "DUP_TOP"))
        inserted.extend(emit(opcode.opmap, "LOAD_CONST", len(code.co_consts) + len(constants)))
        constants.append(item_id)
        inserted.extend(emit(opcode.opmap, "DELETE_SUBSCR"))
    expected = dict(before)
    expected[dictionary] = dict(before[dictionary])
    expected[dictionary].update(rows)
    for item_id in remove_ids:
        del expected[dictionary][item_id]
    with tempfile.TemporaryDirectory(prefix=".registry-sync-", dir=path.parent) as temporary:
        prepared = pathlib.Path(temporary) / path.name
        shutil.copy2(path, prepared)
        rewrite_python23_module(prepared, stores[-1].offset, bytes(inserted), tuple(constants))
        # Also validates every executed stack depth against the prepared header.
        if read_python23_data(prepared) != expected:
            raise RuntimeError(f"{path} rewrite changed other registry data")
        if source_snapshot is not None:
            source, source_original = source_snapshot
            if source.read_bytes() != source_original:
                raise RuntimeError(f"{source} changed while preparing registry synchronization")
        if path.read_bytes() != original:
            raise RuntimeError(f"{path} changed while preparing registry synchronization")
        os.replace(prepared, path)


def sync_dictionary_pyc(
    path: pathlib.Path, source: pathlib.Path, dictionary: str, check: bool,
) -> int:
    """Add missing source rows to the final binding, preserving compiled overrides."""
    original = path.read_bytes()
    before = read_python23_data(path)
    actual = before.get(dictionary)
    if not isinstance(actual, dict):
        raise RuntimeError(f"{path} has no {dictionary}")
    source_original = source.read_bytes()
    source_rows = read_source_dictionary(source, dictionary, source_bytes=source_original)
    missing = {}
    for item_id, row in source_rows.items():
        if type(item_id) is not int or not 0 <= item_id <= 0x7FFFFFFF:
            raise RuntimeError(f"{source} has an invalid item ID: {item_id!r}")
        if item_id in actual:
            continue
        if not isinstance(row, tuple):
            raise RuntimeError(f"{source} item {item_id} is not a tuple")
        fields = tuple(field.encode("gbk") if isinstance(field, str) else field for field in row)
        if any(type(field) not in (int, bytes) for field in fields):
            raise RuntimeError(f"{source} item {item_id} has unsupported non-constant fields")
        for field in (item_id,) + fields:
            marshal_value(field)
        missing[item_id] = fields
    if not missing:
        return 0
    if check:
        raise RuntimeError(f"{path} effective {dictionary} is missing {len(missing)} source rows")
    rewrite_final_dictionary_rows(path, dictionary, before, missing, original, (source, source_original))
    return len(missing)


def sync_bubble_bonus_pyc(
    path: pathlib.Path, dictionary: str, entries: dict[int, tuple[object, ...]], check: bool,
) -> bool:
    original = path.read_bytes()
    before = read_python23_data(path)
    actual = before.get(dictionary)
    if not isinstance(actual, dict):
        raise RuntimeError(f"{path} has no {dictionary}")
    desired = {
        item_id: tuple(field.encode("gbk") if isinstance(field, str) else field for field in entry)
        for item_id, entry in entries.items()
    }
    mismatched = {}
    for item_id, value in desired.items():
        previous = actual.get(item_id)
        # Older retail pyc files omit some modern source entries entirely.
        # Only this explicitly reviewed set may be added from the registry.
        if previous is not None and (not isinstance(previous, tuple) or previous[:2] + previous[4:] != value[:2] + value[4:]):
            raise RuntimeError(f"{path} bubble {item_id} has conflicting non-display properties")
        if previous != value:
            mismatched[item_id] = value
    if not mismatched:
        return False
    if check:
        raise RuntimeError(f"{path} effective bubble bonuses are stale: {sorted(mismatched)}")
    rewrite_final_dictionary_rows(path, dictionary, before, mismatched, original)
    return True


def recipe_book_entries(path: pathlib.Path) -> dict[int, tuple[object, ...]]:
    catalog = json.loads(path.read_text(encoding="utf-8"))
    if catalog.get("version") != 110:
        raise RuntimeError(f"unsupported combine catalog version in {path}")
    entries = {}
    for recipe in catalog["recipes"]:
        book_id = int(recipe["book_item_id"])
        if book_id in entries or not 24000 < book_id < 25000:
            raise RuntimeError(f"invalid or duplicate recipe book {book_id}")
        name = recipe["name"] + "合成书"
        description = "学习后可以制作" + recipe["name"] + "。" + recipe["description"]
        # The original installer contains res/uiRes/icon/item/item240xx.img
        # for every v110 recipe. Resource IDs are the BOOK, not its product.
        entries[book_id] = ("item", book_id, name, description, "", 0)
    return entries


def sync_recipe_books(client_root: pathlib.Path, check: bool) -> bool:
    books = recipe_book_entries(DEFAULT_COMBINE_CATALOG)
    changed = False
    for filename, dictionary, fields in (("itemCFG", "itemList", 6), ("commodityCFG", "commodityList", 4)):
        source = client_root / "object" / (filename + ".py")
        text, existing = parse_python_dictionary_source(source)
        before = read_python23_data(source.with_suffix(".pyc"))
        cached = before[dictionary]
        desired = {key: value[:fields] for key, value in books.items()}
        missing = []
        for book_id, entry in sorted(desired.items()):
            icon = client_root / "res" / "uiRes" / "icon" / "item" / ("item%d.img" % book_id)
            if not icon.is_file():
                raise RuntimeError(f"original recipe-book artwork missing: {icon}")
            if book_id in existing and existing[book_id] != entry:
                raise RuntimeError(f"{source} recipe book {book_id} conflicts with existing registry")
            encoded = tuple(field.encode("gbk") if isinstance(field, str) else field for field in entry)
            if book_id in cached and cached[book_id] != encoded:
                raise RuntimeError(f"{source.with_suffix('.pyc')} recipe book {book_id} conflicts with existing registry")
            if book_id not in existing:
                missing.append((book_id, entry))
        if missing:
            if check:
                raise RuntimeError(f"{source} is missing recipe books {[key for key, _ in missing]}")
            closing = text.rfind("}")
            if closing < 0:
                raise RuntimeError(f"{source} has no dictionary closing brace")
            line_start = text.rfind("\n", 0, closing) + 1
            newline = "\r\n" if "\r\n" in text else "\n"
            injection = "".join(f"\t\t{key}:{entry!r},{newline}" for key, entry in missing)
            source.write_bytes((text[:line_start] + injection + text[line_start:]).encode("gbk"))
            changed = True
        # Compare complete values. An unrelated LOAD_CONST with the same ID
        # must not masquerade as a correctly registered native shop row.
        for book_id, entry in sorted(desired.items()):
            encoded = tuple(field.encode("gbk") if isinstance(field, str) else field for field in entry)
            current = cached.get(book_id)
            if current is not None and current != encoded:
                raise RuntimeError(f"{source.with_suffix('.pyc')} recipe book {book_id} conflicts with existing registry")
            if current == encoded:
                continue
            changed |= patch_dictionary_pyc(source.with_suffix(".pyc"), dictionary, book_id, encoded, check, overwrite=True)
        expected = dict(before)
        expected[dictionary] = dict(cached)
        expected[dictionary].update({key: tuple(field.encode("gbk") if isinstance(field, str) else field for field in entry) for key, entry in desired.items()})
        if read_python23_data(source.with_suffix(".pyc")) != expected:
            raise RuntimeError(f"{source} book registry rewrite changed unrelated data")
    return changed


def sync_seven_day_love_card_source(path: pathlib.Path, check: bool) -> bool:
    text, entries = parse_python_dictionary_source(path)
    if entries.get(LOVE_CARD_SEVEN_DAY_ID) == LOVE_CARD_SEVEN_DAY_ENTRY:
        return False
    if LOVE_CARD_SEVEN_DAY_ID in entries:
        raise RuntimeError(f"{path} item {LOVE_CARD_SEVEN_DAY_ID} is already assigned")
    if check:
        raise RuntimeError(f"{path} is missing the seven-day love card")
    closing = text.rfind("}")
    if closing < 0:
        raise RuntimeError(f"{path} has no dictionary closing brace")
    line_start = text.rfind("\n", 0, closing) + 1
    newline = "\r\n" if "\r\n" in text else "\n"
    entry = f"\t\t{LOVE_CARD_SEVEN_DAY_ID}:{LOVE_CARD_SEVEN_DAY_ENTRY!r},{newline}"
    path.write_bytes((text[:line_start] + entry + text[line_start:]).encode("gbk"))
    return True


def sync_stock_source(path: pathlib.Path, stock_entries: dict[int, tuple[object, ...]], check: bool) -> bool:
    text, entries = parse_python_dictionary_source(path)
    missing = []
    for item_id, expected in stock_entries.items():
        existing = entries.get(item_id)
        if existing == expected:
            continue
        if existing is not None:
            raise RuntimeError(f"{path} item {item_id} is already assigned")
        missing.append((item_id, expected))
    if not missing:
        return False
    if check:
        raise RuntimeError(f"{path} is missing stock items {[item_id for item_id, _ in missing]}")
    closing = text.rfind("}")
    if closing < 0:
        raise RuntimeError(f"{path} has no dictionary closing brace")
    line_start = text.rfind("\n", 0, closing) + 1
    newline = "\r\n" if "\r\n" in text else "\n"
    injection = "".join(f"\t\t{item_id}:{entry!r},{newline}" for item_id, entry in missing)
    path.write_bytes((text[:line_start] + injection + text[line_start:]).encode("gbk"))
    return True


def sync_vip_stock_source(path: pathlib.Path, check: bool) -> bool:
    return sync_stock_source(path, VIP_STOCK_ENTRIES, check)


def sync_pet_card_source(
    path: pathlib.Path,
    plan: dict[int, dict[str, object]],
    check: bool,
    require_complete: bool,
    pet_card_icons: bool = False,
) -> tuple[bool, dict[int, tuple[object, ...]]]:
    text, entries = parse_python_dictionary_source(path)
    selected = {item_id: value for item_id, value in entries.items() if item_id in plan and value and value[0] == "petcard"}
    missing: list[int] = []
    if require_complete:
        missing = sorted(set(plan) - set(selected))
        occupied = [item_id for item_id in missing if item_id in entries]
        if occupied:
            raise RuntimeError(f"{path} planned pet-card IDs already have another category: {occupied}")
        unsupported_missing = sorted(set(missing) - PET_CARD_EXTENSION_IDS)
        if unsupported_missing:
            raise RuntimeError(f"{path} is missing baseline pet-card items: {unsupported_missing}")
        if check and missing:
            raise RuntimeError(f"{path} is missing planned pet-card items: {missing}")

    desired: dict[int, tuple[object, ...]] = {}
    mismatched: list[int] = []
    for item_id, value in selected.items():
        if len(value) < 4:
            raise RuntimeError(f"{path} pet-card item {item_id} has an invalid tuple")
        fields = list(value)
        if pet_card_icons:
            fields[1] = item_id
        fields[2] = plan[item_id]["name"]
        fields[3] = plan[item_id]["description"]
        desired[item_id] = tuple(fields)
        if value != desired[item_id]:
            mismatched.append(item_id)
    for item_id in missing:
        desired[item_id] = (
            "petcard",
            item_id if pet_card_icons else 1,
            plan[item_id]["name"],
            plan[item_id]["description"],
            "",
            0,
        )
    if check and mismatched:
        raise RuntimeError(f"{path} pet-card display data differs from the reviewed plan: {mismatched}")
    updated_entries = dict(entries)
    updated_entries.update(desired)
    if not mismatched and not missing:
        return False, updated_entries

    def replace(match: re.Match[str]) -> str:
        item_id = int(match.group("item_id"))
        value = desired.get(item_id)
        if value is None:
            return match.group(0)
        return f"{match.group('indent')}{item_id}:{value!r}{match.group('comma')}{match.group('trailing')}{match.group('carriage')}"

    rewritten = SOURCE_ENTRY_PATTERN.sub(replace, text)
    if missing:
        closing = rewritten.rfind("}")
        if closing < 0:
            raise RuntimeError(f"{path} has no dictionary closing brace")
        line_start = rewritten.rfind("\n", 0, closing) + 1
        line_ending = "\r\n" if "\r\n" in rewritten else "\n"
        entry_indent = next(
            (
                match.group("indent")
                for match in SOURCE_ENTRY_PATTERN.finditer(rewritten)
                if int(match.group("item_id")) in selected
            ),
            "\t\t",
        )
        rows = "".join(f"{entry_indent}{item_id}:{desired[item_id]!r},{line_ending}" for item_id in missing)
        rewritten = rewritten[:line_start] + rows + rewritten[line_start:]
    path.write_bytes(rewritten.encode("gbk"))
    return True, updated_entries


def talent_skill_description(name: str) -> str:
    match = PET_TALENT_PATTERN.fullmatch(name)
    if not match:
        return "宠物固有天赋。"
    target, kind = match.group(1), match.group(2)
    percent = int(re.search(r"-?\d+", name).group(0))
    if kind == "闪耀":
        return f"宠物固有天赋，每次获得{target}时有{percent}%概率获得双倍。"
    if percent < 0:
        return f"宠物固有天赋，使获得的{target}减少{abs(percent)}%。"
    return f"宠物固有天赋，使获得的{target}增加{percent}%。"


def description_talent_names(description: str) -> list[str]:
    marker = "天赋："
    if marker not in description:
        return []
    text = description.split(marker, 1)[1]
    text = re.split(r"[。；;]", text, maxsplit=1)[0]
    return [part.strip() for part in re.split(r"[，,、]", text) if part.strip()]


def sync_pet_talent_skills(
    path: pathlib.Path,
    plan: dict[int, dict[str, object]],
    item_entries: dict[int, tuple[object, ...]],
    check: bool,
) -> bool:
    text = path.read_bytes().decode("gbk")
    name_section_start = text.index("[SkillName]")
    description_section_start = text.index("[SkillDescription]")
    original_name_section = text[name_section_start:description_section_start]
    names = {
        int(skill_id): value.strip()
        for skill_id, value in re.findall(r"(?im)^[ \t]*skill(\d+)[ \t]*=[ \t]*(.*?)[ \t]*$", original_name_section)
        if int(skill_id) <= 48
    }
    if len(names) != 48 or set(names) != set(range(1, 49)):
        raise RuntimeError(f"{path} does not contain the complete innate skill1..skill48 table")

    required: dict[str, int] = {}
    for item_id, entry in plan.items():
        counts: dict[str, int] = {}
        for talent in entry["talents"]:
            counts[talent] = counts.get(talent, 0) + 1
        for talent, count in counts.items():
            required[talent] = max(required.get(talent, 0), count)
    for item_id, value in item_entries.items():
        if item_id in plan or not value or value[0] != "petcard" or len(value) < 4:
            continue
        counts: dict[str, int] = {}
        for talent_name in description_talent_names(str(value[3])):
            counts[talent_name] = counts.get(talent_name, 0) + 1
        for talent_name, count in counts.items():
            required[talent_name] = max(required.get(talent_name, 0), count)
    if sum(required.values()) > 48:
        raise RuntimeError(f"pet talents require {sum(required.values())} innate slots, only 48 are available")

    assigned: dict[int, str] = {}
    remaining = dict(required)
    for skill_id in range(1, 49):
        name = names[skill_id]
        if remaining.get(name, 0) > 0:
            assigned[skill_id] = name
            remaining[name] -= 1
    free_ids = [skill_id for skill_id in range(1, 49) if skill_id not in assigned]
    missing = [name for name in sorted(remaining) for _ in range(remaining[name])]
    for skill_id, name in zip(free_ids, missing):
        assigned[skill_id] = name
    desired_names = dict(names)
    desired_names.update(assigned)

    changed = False
    for skill_id, desired_name in desired_names.items():
        name_pattern = re.compile(rf"(?im)^([ \t]*skill{skill_id}[ \t]*=[ \t]*).*?([ \t]*)$")
        description_pattern = re.compile(rf"(?im)^([ \t]*skill{skill_id}[ \t]*=[ \t]*).*?([ \t]*)$")
        name_section_start = text.index("[SkillName]")
        description_section_start = text.index("[SkillDescription]")
        name_section = text[name_section_start:description_section_start]
        description_section = text[description_section_start:]
        current_name_match = name_pattern.search(name_section)
        current_description_match = description_pattern.search(description_section)
        if current_name_match is None or current_description_match is None:
            raise RuntimeError(f"{path} is missing skill{skill_id} name or description")
        current_name = current_name_match.group(0).split("=", 1)[1].strip()
        current_description = current_description_match.group(0).split("=", 1)[1].strip()
        name_changed = current_name != desired_name
        desired_description = talent_skill_description(desired_name) if name_changed else current_description
        if name_changed:
            changed = True
        if name_changed and current_description != desired_description:
            changed = True
        name_section = name_pattern.sub(lambda match: f"{match.group(1)}{desired_name}{match.group(2)}", name_section, count=1)
        if name_changed:
            description_section = description_pattern.sub(lambda match: f"{match.group(1)}{desired_description}{match.group(2)}", description_section, count=1)
        text = text[:name_section_start] + name_section + description_section
    if check and changed:
        raise RuntimeError(f"{path} innate pet talents differ from the reviewed card plan")
    if changed:
        path.write_bytes(text.encode("gbk"))
    return changed


def rewrite_python23_module(path: pathlib.Path, store_offset: int, inserted_code: bytes, values: tuple[object, ...], *, replace_size: int = 0) -> None:
    from xdis.load import load_module

    original = path.read_bytes()
    scanner = Marshal23Scanner(original)
    if len(original) < 30 or original[8:9] != b"c":
        raise RuntimeError(f"{path} is not a Python 2.3 module code object")
    code_object_offset = 8 + 1 + 16
    if original[code_object_offset : code_object_offset + 1] != b"s":
        raise RuntimeError(f"{path} co_code is not a marshalled string")
    code_size = scanner.int32(code_object_offset + 1)
    code_data_offset = code_object_offset + 5
    code_end = code_data_offset + code_size
    constants_offset = code_end
    if original[constants_offset : constants_offset + 1] != b"(":
        raise RuntimeError(f"{path} co_consts is not a marshalled tuple")
    constants_count = scanner.int32(constants_offset + 1)
    constants_end = scanner.skip(constants_offset)
    if constants_count > 0xFFFF - len(values):
        raise RuntimeError(f"{path} has too many constants for Python 2.3 wordcode")

    if replace_size and replace_size != len(inserted_code):
        raise RuntimeError("bytecode replacement must preserve instruction offsets")
    patched_code = (
        original[code_data_offset : code_data_offset + store_offset]
        + inserted_code
        + original[code_data_offset + store_offset + replace_size : code_end]
    )
    patched_constants = (
        b"("
        + struct.pack("<i", constants_count + len(values))
        + original[constants_offset + 5 : constants_end]
        + b"".join(marshal_value(value) for value in values)
    )
    rewritten = (
        original[:code_object_offset]
        + b"s"
        + struct.pack("<i", len(patched_code))
        + patched_code
        + patched_constants
        + original[constants_end:]
    )
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_bytes(rewritten)
    try:
        version, _timestamp, _magic, verified, *_rest = load_module(str(temporary))
        if version != (2, 3) or len(verified.co_code) != len(patched_code):
            raise RuntimeError(f"rewritten bytecode verification failed: {temporary}")
        os.replace(temporary, path)
    finally:
        if temporary.exists():
            temporary.unlink()


def constants_equal(actual: object, expected: object) -> bool:
    if isinstance(expected, str):
        expected = expected.encode("ascii")
    if isinstance(actual, str):
        actual = actual.encode("latin1")
    return actual == expected


def has_dictionary_assignment(instructions: list[object], item_id: int, tuple_values: tuple[object, ...]) -> bool:
    for index, instruction in enumerate(instructions):
        if instruction.opname != "LOAD_CONST" or instruction.argval != item_id or index == 0:
            continue
        if instructions[index - 1].opname != "DUP_TOP":
            continue
        cursor = index + 1
        matched = True
        for expected in tuple_values:
            if cursor >= len(instructions) or instructions[cursor].opname != "LOAD_CONST" or not constants_equal(instructions[cursor].argval, expected):
                matched = False
                break
            cursor += 1
        if not matched or cursor + 2 >= len(instructions):
            continue
        if (
            instructions[cursor].opname == "BUILD_TUPLE"
            and instructions[cursor].argval == len(tuple_values)
            and instructions[cursor + 1].opname == "ROT_THREE"
            and instructions[cursor + 2].opname == "STORE_SUBSCR"
        ):
            return True
    return False


def python23_tuple_values(value: tuple[object, ...]) -> tuple[object, ...]:
    return tuple(field.encode("gbk") if isinstance(field, str) and not field.isascii() else field for field in value)


def patch_dictionary_pyc(
    path: pathlib.Path,
    dictionary_name: str,
    item_id: int,
    tuple_values: tuple[object, ...],
    check: bool,
    overwrite: bool = False,
) -> bool:
    original = path.read_bytes()
    before = read_python23_data(path)
    actual = before.get(dictionary_name)
    if not isinstance(actual, dict):
        raise RuntimeError(f"{path} has no {dictionary_name}")
    desired = tuple(field.encode("gbk") if isinstance(field, str) else field for field in tuple_values)
    if item_id in actual and (not overwrite or actual[item_id] == desired):
        return False
    if check:
        raise RuntimeError(f"{path} effective {dictionary_name} is missing or has stale item {item_id}")
    rewrite_final_dictionary_rows(path, dictionary_name, before, {item_id: desired}, original)
    return True


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--client-root", required=True, type=pathlib.Path)
    parser.add_argument("--xdis-root", type=pathlib.Path)
    parser.add_argument("--pet-plan", type=pathlib.Path, default=DEFAULT_PET_CARD_PLAN)
    parser.add_argument("--bubble-plan", type=pathlib.Path, default=DEFAULT_BUBBLE_BONUS_PLAN)
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--pet-card-icons", action="store_true", help="use locally rendered species portraits after official resource restoration")
    args = parser.parse_args()
    client_root = args.client_root.resolve()
    xdis_root = args.xdis_root.resolve() if args.xdis_root else client_root.parent / "pytools"
    configure_xdis(xdis_root)
    import authored_item_registry
    authored_changed = authored_item_registry.sync(sys.modules[__name__], client_root, args.check)
    import rainbow_crystal_registry
    rainbow_changed = rainbow_crystal_registry.sync(sys.modules[__name__], client_root, args.check)
    import jie_prince_registry
    jie_prince_changed = jie_prince_registry.sync(sys.modules[__name__], client_root, args.check)
    import weekly_background_registry
    weekly_background_changed = weekly_background_registry.sync(sys.modules[__name__], client_root, args.check)
    pet_plan = load_pet_card_plan(args.pet_plan.resolve())
    bubble_plan = load_bubble_bonus_plan(args.bubble_plan.resolve())

    name = SOLO_BOSS_NAME.encode("gbk")
    description = SOLO_BOSS_DESCRIPTION.encode("gbk")
    legacy_solo_boss_descriptions = tuple(value.encode("gbk") for value in SOLO_BOSS_LEGACY_DESCRIPTIONS)
    ai_name = COMPETITIVE_AI_NAME.encode("gbk")
    ai_description = COMPETITIVE_AI_DESCRIPTION.encode("gbk")
    legacy_ai_descriptions = tuple(value.encode("gbk") for value in COMPETITIVE_AI_LEGACY_DESCRIPTIONS)
    changes = [authored_changed, rainbow_changed, jie_prince_changed, weekly_background_changed]
    for registry in (client_root / "object" / "itemCFG.pyc", client_root / "object" / "commodityCFG.pyc"):
        changes.append(migrate_marshaled_string(registry, legacy_solo_boss_descriptions, description, args.check))
        changes.append(migrate_marshaled_string(registry, legacy_ai_descriptions, ai_description, args.check))
    entries = (
        (SOLO_BOSS_ID, name, description),
        (COMPETITIVE_AI_ID, ai_name, ai_description),
    )
    for item_id, item_name, item_description in entries:
        changes.append(
            patch_dictionary_pyc(
                client_root / "object" / "itemCFG.pyc",
                "itemList",
                item_id,
                ("item", SOLO_BOSS_RESOURCE_ID, item_name, item_description, "", 0),
                args.check,
            )
        )
        changes.append(
            patch_dictionary_pyc(
                client_root / "object" / "commodityCFG.pyc",
                "commodityList",
                item_id,
                ("item", SOLO_BOSS_RESOURCE_ID, item_name, item_description),
                args.check,
            )
        )
    item_source = client_root / "object" / "itemCFG.py"
    commodity_source = client_root / "object" / "commodityCFG.py"
    for source, dictionary in ((item_source, "itemList"), (commodity_source, "commodityList")):
        changed, bubble_entries = sync_bubble_bonus_source(source, bubble_plan, args.check)
        changes.append(changed)
        changes.append(sync_bubble_bonus_pyc(source.with_suffix(".pyc"), dictionary, bubble_entries, args.check))
    changes.append(sync_seven_day_love_card_source(item_source, args.check))
    changes.append(sync_vip_stock_source(item_source, args.check))
    changes.append(sync_stock_source(item_source, PURPLE_STOCK_ENTRIES, args.check))
    changes.append(sync_stock_source(commodity_source, PURPLE_STOCK_COMMODITIES, args.check))
    changes.append(sync_vip_experience_text(client_root, args.check))
    changes.append(sync_recipe_books(client_root, args.check))
    changes.append(patch_dictionary_pyc(
        client_root / "object" / "itemCFG.pyc", "itemList", LOVE_CARD_SEVEN_DAY_ID,
        python23_tuple_values(LOVE_CARD_SEVEN_DAY_ENTRY), args.check,
    ))
    for item_id, entry in VIP_STOCK_ENTRIES.items():
        changes.append(patch_dictionary_pyc(
            client_root / "object" / "itemCFG.pyc", "itemList", item_id,
            python23_tuple_values(entry), args.check,
        ))
    for item_id, entry in PURPLE_STOCK_ENTRIES.items():
        changes.append(patch_dictionary_pyc(
            client_root / "object" / "itemCFG.pyc", "itemList", item_id,
            python23_tuple_values(entry), args.check,
        ))
    for commodity_id, entry in PURPLE_STOCK_COMMODITIES.items():
        changes.append(patch_dictionary_pyc(
            client_root / "object" / "commodityCFG.pyc", "commodityList", commodity_id,
            python23_tuple_values(entry), args.check,
        ))
    source_changed, item_entries = sync_pet_card_source(item_source, pet_plan, args.check, require_complete=True, pet_card_icons=args.pet_card_icons)
    changes.append(source_changed)
    source_changed, commodity_entries = sync_pet_card_source(commodity_source, pet_plan, args.check, require_complete=False, pet_card_icons=args.pet_card_icons)
    changes.append(source_changed)
    changes.append(sync_pet_talent_skills(client_root / "config" / "PetCfg.ini", pet_plan, item_entries, args.check))
    for item_id in pet_plan:
        tuple_values = item_entries[item_id]
        changes.append(
            patch_dictionary_pyc(
                client_root / "object" / "itemCFG.pyc",
                "itemList",
                item_id,
                python23_tuple_values(tuple_values),
                args.check,
                overwrite=True,
            )
        )
        commodity_value = commodity_entries.get(item_id)
        if commodity_value is not None and commodity_value[0] == "petcard":
            changes.append(
                patch_dictionary_pyc(
                    client_root / "object" / "commodityCFG.pyc",
                    "commodityList",
                    item_id,
                    python23_tuple_values(commodity_value),
                    args.check,
                    overwrite=True,
                )
            )
    changes.append(
        patch_dictionary_pyc(
            client_root / "object" / "commodityCFG.pyc",
            "commodityList",
            PURPLE_CRYSTAL_BUNDLE_ID,
            (
                "forge",
                PURPLE_CRYSTAL_RESOURCE_ID,
                PURPLE_CRYSTAL_BUNDLE_NAME.encode("gbk"),
                PURPLE_CRYSTAL_DESCRIPTION.encode("gbk"),
            ),
            args.check,
        )
    )
    for source, dictionary in ((item_source, "itemList"), (commodity_source, "commodityList")):
        added = sync_dictionary_pyc(source.with_suffix(".pyc"), source, dictionary, args.check)
        changes.append(bool(added))
        if added:
            print(f"{source.stem}: added {added} missing source rows")
    import cosmetic_equipment_registry
    changes.append(cosmetic_equipment_registry.sync(sys.modules[__name__], client_root, args.check))
    if not args.check:
        print(f"patched Python 2.3 item registries: {sum(changes)} file(s) changed")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
