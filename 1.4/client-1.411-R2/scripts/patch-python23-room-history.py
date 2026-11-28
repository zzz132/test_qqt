#!/usr/bin/env python3
"""Remove only the room chat history write from a supplied client UI copy.

Requires xdis. Keeps bytecode lengths, jump offsets and line tables unchanged.
Unknown layouts are rejected rather than patched by approximate offsets.
"""
from __future__ import annotations

import argparse
import pathlib
import struct
import sys


def patch(path: pathlib.Path, check: bool = False) -> bool:
    from xdis.bytecode import Bytecode
    from xdis.load import load_module
    from xdis.op_imports import get_opcode_module

    version, _, _, root, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError("expected Python 2.3 bytecode")
    op = get_opcode_module(version)
    targets = []

    def visit(code):
        if code.co_name == "OnClick" and "SendUserChatInRoom" in code.co_names:
            targets.append(code)
        for value in code.co_consts:
            if hasattr(value, "co_code"):
                visit(value)

    visit(root)
    if len(targets) != 1:
        raise RuntimeError("expected one room send handler")
    code = targets[0]
    # Python 2.3 has no NOP; loading and discarding None is stack-neutral.
    none_index = code.co_consts.index(None)
    padding_unit = bytes([op.opmap["LOAD_CONST"]]) + struct.pack("<H", none_index) + bytes([op.opmap["POP_TOP"]])
    instructions = list(Bytecode(code, op))
    matches = []
    for i in range(len(instructions) - 5):
        seq = instructions[i:i + 6]
        if ([x.opname for x in seq] == ["LOAD_GLOBAL", "LOAD_CONST", "LOAD_FAST",
                                             "LOAD_GLOBAL", "CALL_FUNCTION", "POP_TOP"]
                and seq[0].argval == "Win_SetText"
                and seq[1].argval == "UI.room.chatArea.chatEdit"
                and seq[2].argval == "txt"
                and seq[3].argval == "value_channel_edithistory"
                and seq[4].arg == 3):
            matches.append((seq[0].offset, seq[-1].offset + 1))
    if not matches:
        if padding_unit * 4 in code.co_code:
            return False
        raise RuntimeError("unknown room history layout")
    if len(matches) != 1:
        raise RuntimeError("ambiguous room history layout")
    start, end = matches[0]
    if any(x.is_jump_target for x in instructions if start < x.offset < end):
        raise RuntimeError("history call has an incoming branch")
    original = path.read_bytes()
    marker = b"s" + struct.pack("<i", len(code.co_code)) + code.co_code
    if original.count(marker) != 1:
        raise RuntimeError("cannot uniquely locate marshalled handler")
    if check:
        return True
    if end - start != 16:
        raise RuntimeError("unexpected history call size")
    replacement = code.co_code[:start] + padding_unit * 4 + code.co_code[end:]
    rewritten = original.replace(marker, marker[:5] + replacement, 1)
    temporary = path.with_suffix(path.suffix + ".tmp")
    try:
        temporary.write_bytes(rewritten)
        load_module(str(temporary))
        temporary.replace(path)
    finally:
        temporary.unlink(missing_ok=True)
    return True


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("path", type=pathlib.Path)
    parser.add_argument("--pytools", type=pathlib.Path)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    if args.pytools:
        sys.path.insert(0, str(args.pytools))
    if args.check:
        if patch(args.path, True):
            raise SystemExit("room history suppression is not installed")
        print("verified")
    else:
        print("patched" if patch(args.path) else "already patched")
