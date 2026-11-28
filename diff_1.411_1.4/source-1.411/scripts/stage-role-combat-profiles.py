#!/usr/bin/env python3
"""Stage the canonical role profiles in Client.exe and the Python 2.3 room UI."""
import argparse
import hashlib
import json
from pathlib import Path
import runpy
import struct
import sys

ROOT = Path(__file__).resolve().parents[1]
TABLE_RVA = 0x3F2680
SHRIMP_ROLE = 200
SHRIMP_NATIVE_SLOT = 12
ROW = struct.Struct("<6I")
FIELDS = (
    "bomb_capacity", "max_bomb_capacity", "bomb_power", "max_bomb_power",
    "speed_rate", "max_speed_rate",
)


def load_profiles():
    path = ROOT / "internal/game/rolecatalog/combat_profiles.json"
    source = json.loads(path.read_text(encoding="utf-8"))
    # Only these complete player models use independently tunable native rows.
    roles = (set(range(1, 23)) - {SHRIMP_NATIVE_SLOT, 17}) | {SHRIMP_ROLE}
    if source.keys() != {str(role) for role in roles}:
        raise ValueError("combat profiles must cover the supported native player roles")
    profiles = {}
    for role, fields in source.items():
        if fields.keys() != set(FIELDS):
            raise ValueError(f"RoleID {role} must have exactly the six combat attributes")
        row = tuple(fields[key] for key in FIELDS)
        if any(type(v) is not int or not 1 <= v <= 10 for v in row) or any(
            row[i] > row[i + 1] for i in (0, 2, 4)
        ):
            raise ValueError(f"RoleID {role}: expected 1 <= initial <= maximum <= 10")
        profiles[int(role)] = row
    return profiles


def native_image(path, profiles, check):
    import pefile

    original = path.read_bytes()
    pe = pefile.PE(data=original, fast_load=True)
    # The constructor multiplies RoleID by 24 and reads the first DWORD
    # from VA 0x7f2680. Validate the actual reader before editing the rows.
    reader = bytes.fromhex("8d34768d4f04c1e603516a018b8680267f00")
    if (pe.FILE_HEADER.Machine != 0x14C or pe.OPTIONAL_HEADER.ImageBase != 0x400000
            or pe.get_data(0x1AA796, len(reader)) != reader):
        raise ValueError("unsupported Client.exe role table reader")
    table = pe.get_offset_from_rva(TABLE_RVA)
    updated = bytearray(original)
    for role, row in profiles.items():
        slot = SHRIMP_NATIVE_SLOT if role == SHRIMP_ROLE else role
        ROW.pack_into(updated, table + slot * ROW.size, *(v ^ 0x1234 for v in row))
    if updated == original:
        return None
    if check:
        raise ValueError("Client.exe combat attributes differ from the source table")
    metadata_path = path.with_name("Client.tp-free.json")
    metadata = json.loads(metadata_path.read_text(encoding="utf-8-sig"))
    if hashlib.sha256(original).hexdigest() != metadata["sha256"]:
        raise ValueError("Client.exe does not match its staged TP-free metadata")
    metadata["sha256"] = hashlib.sha256(updated).hexdigest()
    return updated, metadata


def constant_assignment(instructions, name):
    """Read a legacy module-level literal, keeping its LOAD_CONST locations."""
    stores = ("STORE_NAME", "STORE_GLOBAL")
    end, = [i for i, ins in enumerate(instructions) if ins.opname in stores and ins.argval == name]
    start = max(i for i, ins in enumerate(instructions[:end]) if ins.opname in stores) + 1
    stack = []
    for ins in instructions[start:end]:
        if ins.opname == "LOAD_CONST" and type(ins.argval) is int:
            stack.append(ins)
        elif ins.opname in ("BUILD_LIST", "BUILD_TUPLE") and 0 < ins.arg <= len(stack):
            values = stack[-ins.arg:]
            del stack[-ins.arg:]
            stack.append(values)
        else:
            raise ValueError(f"unsupported bytecode in {name}: {ins.opname}")
    if len(stack) != 1:
        raise ValueError(f"unsupported literal layout for {name}")
    return stack[0], instructions[start].offset, instructions[end].offset


def room_patch(path, profiles, check):
    from xdis.bytecode import Bytecode
    from xdis.load import load_module
    from xdis.op_imports import get_opcode_module

    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise ValueError("room UI must be Python 2.3")
    instructions = list(Bytecode(code, get_opcode_module(version)))
    role_groups, _, _ = constant_assignment(instructions, "RoleIDList")
    attributes, start, end = constant_assignment(instructions, "RoleAbility")
    # Preserve the slot order and all original instruction offsets. Only the
    # constant operands in the six-value rows change.
    replacements = []
    for roles, rows in zip(role_groups, attributes, strict=True):
        for role, row in zip(roles, rows, strict=True):
            if role.argval == 23:  # Random-selection placeholder.
                continue
            for ins, value in zip(row, profiles[role.argval], strict=True):
                if ins.argval != value:
                    replacements.append((ins.offset + 1 - start, value))
    if not replacements:
        return None
    if check:
        raise ValueError("uiRoom.pyc RoleAbility differs from the source table")

    block = bytearray(code.co_code[start:end])
    indexes = {v: i for i, v in enumerate(code.co_consts) if type(v) is int}
    added = []
    for offset, value in replacements:
        if value not in indexes:
            indexes[value] = len(code.co_consts) + len(added)
            added.append(value)
        struct.pack_into("<H", block, offset, indexes[value])
    return start, bytes(block), tuple(added)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client_root", type=Path)
    parser.add_argument("--pytools", type=Path, required=True)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools.resolve()))
    profiles = load_profiles()
    native = args.client_root / "Client.exe"
    room = args.client_root / "res/uiRes/uiRoom.pyc"
    image = native_image(native, profiles, args.check)
    patch = room_patch(room, profiles, args.check)
    if patch is not None:
        helper = runpy.run_path(str(Path(__file__).with_name("patch-python23-item-registry.py")))
        start, block, constants = patch
        helper["rewrite_python23_module"](room, start, block, constants, replace_size=len(block))
    if image is not None:
        binary, metadata = image
        native.write_bytes(binary)
        native.with_name("Client.tp-free.json").write_text(
            json.dumps(metadata, indent=2) + "\n", encoding="utf-8"
        )
    print("Combat profiles agree in Client.exe and uiRoom.pyc" if args.check
          else "Staged combat profiles in Client.exe and uiRoom.pyc")


if __name__ == "__main__":
    main()
