#!/usr/bin/env python3
"""Add four extra item-key disable switches to an existing settings UI.

Keep all installed feature source, original bytecode, DLLs and configuration.
The ordinary complete UI builder also includes this same reviewed fragment.
"""
from __future__ import annotations

import argparse
import importlib.util
import os
from pathlib import Path
import struct
import sys

BEGIN = b"# QQT_ITEM_HOTKEY_PRESET_V1_BEGIN"
END = b"# QQT_ITEM_HOTKEY_PRESET_V1_END"
FEATURE = b"QQT_FEATURE_UI_V1"


def as_bytes(value):
    return value.encode("latin1") if isinstance(value, str) else value


def payload():
    source = (Path(__file__).parent / "feature-ui/item_hotkey_preset_fragment.py").read_text(encoding="utf-8")
    source = source.replace("coding: utf-8", "coding: ascii")
    return "".join(chr(b) if b < 128 else "\\x%02x" % b
                   for b in source.encode("gbk")).encode("ascii")


def load(path):
    from xdis.load import load_module
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError("requires the retail Python 2.3 settings module")
    return code


def check(path):
    from xdis.bytecode import Bytecode
    from xdis.op_imports import get_opcode_module
    code = load(path)
    candidates = [(i, as_bytes(c)) for i, c in enumerate(code.co_consts)
                  if isinstance(c, (str, bytes)) and BEGIN in as_bytes(c)]
    if len(candidates) != 1:
        raise RuntimeError("settings preset source is missing or ambiguous")
    index, installed = candidates[0]
    reviewed = payload()
    block = reviewed[reviewed.index(BEGIN):reviewed.index(END) + len(END)]
    if installed.count(BEGIN) != 1 or installed.count(END) != 1 or block not in installed:
        raise RuntimeError("settings preset does not match reviewed source")
    instructions = list(Bytecode(code, get_opcode_module((2, 3))))
    if not any([x.opname for x in instructions[n:n + 4]] ==
               ["LOAD_CONST", "LOAD_CONST", "DUP_TOP", "EXEC_STMT"] and
               instructions[n].arg == index
               for n in range(len(instructions) - 3)):
        raise RuntimeError("settings preset source is not executed")


def patch(path):
    code = load(path)
    if not {"UI", "KeyLayout", "keyLayout", "uiSetupDlg"}.issubset(code.co_names):
        raise RuntimeError("unknown settings module layout")
    sources = [(i, as_bytes(c)) for i, c in enumerate(code.co_consts)
               if isinstance(c, (str, bytes)) and
               (FEATURE in as_bytes(c) or BEGIN in as_bytes(c))]
    if len(sources) > 1:
        raise RuntimeError("multiple feature/preset sources; keep the client unchanged")
    new = payload()
    original = path.read_bytes()
    if sources:
        _, old = sources[0]
        if BEGIN in old:
            if old.count(BEGIN) != 1 or old.count(END) != 1:
                raise RuntimeError("ambiguous settings preset boundaries")
            begin, end = old.index(BEGIN), old.index(END) + len(END)
            replacement = new[new.index(BEGIN):new.index(END) + len(END)]
            new = old[:begin] + replacement + old[end:]
        else:
            new = old + b"\n" + new
        serialized = b"s" + struct.pack("<i", len(old)) + old
        if original.count(serialized) != 1:
            raise RuntimeError("cannot uniquely locate installed feature source")
        rewritten = original.replace(serialized, b"s" + struct.pack("<i", len(new)) + new, 1)
        temporary = path.with_suffix(path.suffix + ".itemkeys.tmp")
        try:
            temporary.write_bytes(rewritten)
            check(temporary)
            if load(temporary).co_code != code.co_code:
                raise RuntimeError("original UI bytecode changed unexpectedly")
            os.replace(temporary, path)
        finally:
            temporary.unlink(missing_ok=True)
    else:
        from xdis.bytecode import Bytecode
        from xdis.op_imports import get_opcode_module
        helper_path = Path(__file__).with_name("patch-python23-item-registry.py")
        spec = importlib.util.spec_from_file_location("item_patch", helper_path)
        helper = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(helper)
        op = get_opcode_module((2, 3))
        instructions = list(Bytecode(code, op))
        if ([x.opname for x in instructions[-2:]] != ["LOAD_CONST", "RETURN_VALUE"]
                or instructions[-2].argval is not None or code.co_stacksize < 3
                or any(x.is_jump_target for x in instructions[-2:])):
            raise RuntimeError("unknown settings module return layout")
        injected = (helper.emit(op.opmap, "LOAD_CONST", len(code.co_consts))
                    + helper.emit(op.opmap, "LOAD_CONST", instructions[-2].arg)
                    + helper.emit(op.opmap, "DUP_TOP") + helper.emit(op.opmap, "EXEC_STMT"))
        temporary = path.with_suffix(path.suffix + ".itemkeys.tmp")
        try:
            temporary.write_bytes(original)
            helper.rewrite_python23_module(temporary, instructions[-2].offset, injected, (new,))
            check(temporary)
            os.replace(temporary, path)
        finally:
            temporary.unlink(missing_ok=True)
    check(path)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("ui_main", type=Path)
    parser.add_argument("--pytools", type=Path, required=True)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools))
    (check if args.check else patch)(args.ui_main)
    print("verified" if args.check else "patched", args.ui_main)


if __name__ == "__main__":
    main()
