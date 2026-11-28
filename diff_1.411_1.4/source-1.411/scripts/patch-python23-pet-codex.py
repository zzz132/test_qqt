#!/usr/bin/env python3
"""Replace only the codex region in a staged uiMain.pyc, retaining all other UI fixes."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import struct
import sys

REGIONS = {
    "uiMain": (b"qqtPetCodexPrefix = ", b"qqtPracticePage = 0"),
    "uiSelRoom": (b"def qqtPetCodexBroadcast(", b"NotifyBroadcast = qqtPetCodexBroadcast"),
    "uiRoom": (b"def qqtRoomMessage(", b"def qqtSetColorText("),
}


def region(payload, module="uiMain"):
    start_marker, end_marker = REGIONS[module]
    if payload.count(start_marker) != 1:
        raise ValueError("codex start is missing or ambiguous")
    start = payload.index(start_marker)
    end = payload.find(end_marker, start)
    if end < 0:
        raise ValueError("unsupported codex region; no file was changed")
    if module == "uiMain" and b"UI.children.playerInfoDlg.children.qqtPetCodexButton" not in payload[start:end]:
        raise ValueError("unsupported codex widget binding")
    return start, end


def payload(code):
    candidates = []
    for value in code.co_consts:
        if isinstance(value, str):
            value = value.encode("latin1")
        if isinstance(value, bytes) and b"QQT_FEATURE_UI_V1" in value:
            candidates.append(value)
    if len(candidates) != 1:
        raise ValueError("feature UI payload is missing or ambiguous")
    return candidates[0]


def reviewed_region(module):
    source_dir = Path(__file__).resolve().parent
    spec = importlib.util.spec_from_file_location("feature_patch", source_dir / "patch-python23-feature-ui.py")
    helper = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helper)
    data = helper.payload_for(source_dir / "feature-ui" / (module + ".py"))
    start, end = region(data, module)
    return data[start:end]


def quiet_reply_region(old_region, module):
    # Keep the installed callback's other feature hooks, even when newer main
    # contains hooks requiring client fragments that are not installed here.
    indent, argument = ("        ", "msg") if module == "uiSelRoom" else ("    ", "message")
    old_line = (indent + "qqtUpdatePetCodexMessage(" + argument + ")\n").encode("ascii")
    new_lines = indent + "if qqtUpdatePetCodexMessage(" + argument + "): return\n"
    new_lines += indent + "if " + argument + ".startswith('宠物图鉴|'): return\n"
    encoded = new_lines.encode("gbk")
    replacement = "".join(chr(byte) if byte < 128 else "\\x%02x" % byte for byte in encoded).encode("ascii")
    if old_region.count(replacement) == 1:
        return old_region
    if old_region.count(old_line) != 1:
        raise ValueError("unsupported codex callback; no file was changed")
    return old_region.replace(old_line, replacement, 1)


def patch(path, check=False):
    from xdis.load import load_module
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise ValueError("requires retail Python 2.3 bytecode")
    module = path.stem
    if module not in REGIONS:
        raise ValueError("requires uiMain, uiSelRoom or uiRoom")
    old = payload(code)
    start, end = region(old, module)
    if module == "uiMain":
        new_region = reviewed_region(module)
    else:
        new_region = quiet_reply_region(old[start:end], module)
    if b"qqtSendFeatureCommand(" in new_region and b"def qqtSendFeatureCommand(" not in old:
        raise ValueError("codex controls require the complete paired feature UI/native update; no file was changed")
    new = old[:start] + new_region + old[end:]
    if check:
        if old[start:end] != new_region:
            raise ValueError("installed codex does not match the reviewed plan")
        return {"verified": True, "sha256": hashlib.sha256(path.read_bytes()).hexdigest()}
    original = path.read_bytes()
    serialized = b"s" + struct.pack("<i", len(old)) + old
    replacement = b"s" + struct.pack("<i", len(new)) + new
    if original.count(serialized) != 1:
        raise ValueError("feature payload cannot be located uniquely")
    updated = original.replace(serialized, replacement, 1)
    if updated != original:
        temporary = path.with_name(path.name + ".pet-codex.tmp")
        if temporary.exists():
            raise ValueError("temporary patch file already exists")
        try:
            temporary.write_bytes(updated)
            checked_version, _, _, checked, *_ = load_module(str(temporary))
            if checked_version != (2, 3) or checked.co_code != code.co_code or payload(checked) != new:
                raise ValueError("patched bytecode verification failed")
            os.replace(temporary, path)
        finally:
            if temporary.exists():
                temporary.unlink()
    assert new[:start] == old[:start] and new[start+len(new_region):] == old[end:]
    return {"before_sha256": hashlib.sha256(original).hexdigest(),
            "after_sha256": hashlib.sha256(updated).hexdigest(),
            "other_feature_ui_retained": True, "native_bytecode_retained": True}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pyc", type=Path)
    parser.add_argument("--pytools", type=Path, required=True)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools))
    print(json.dumps(patch(args.pyc, args.check)))
