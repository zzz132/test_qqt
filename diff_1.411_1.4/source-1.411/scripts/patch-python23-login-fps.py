#!/usr/bin/env python3
"""Replace only the embedded uiLogin QQT_FEATURE_UI_V1 payload.

The surrounding Python 2.3 code object, header and all other UI modules are
left untouched. The output is a copy; the input PYC is never modified.
"""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import pathlib
import struct
import sys


def load_feature_module():
    path = pathlib.Path(__file__).with_name("patch-python23-feature-ui.py")
    spec = importlib.util.spec_from_file_location("feature_ui_patch", path)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module


def serialized(payload: bytes) -> bytes:
    return b"s" + struct.pack("<i", len(payload)) + payload


def payload_from_pyc(path: pathlib.Path) -> bytes:
    from xdis.load import load_module

    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError("requires a Python 2.3 PYC")
    installed = [
        c for c in code.co_consts
        if isinstance(c, (str, bytes)) and "QQT_FEATURE_UI_V1" in
        (c.decode("latin1") if isinstance(c, bytes) else c)
    ]
    if len(installed) != 1:
        raise RuntimeError("expected exactly one feature UI payload")
    return installed[0].encode("latin1") if isinstance(installed[0], str) else installed[0]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("input", type=pathlib.Path, help="current uiLogin.pyc")
    parser.add_argument("output", type=pathlib.Path, help="new uiLogin.pyc")
    parser.add_argument("--pytools", required=True, type=pathlib.Path)
    parser.add_argument("--receipt", type=pathlib.Path)
    args = parser.parse_args()

    sys.path.insert(0, str(args.pytools.resolve()))
    feature = load_feature_module()
    source = pathlib.Path(__file__).with_name("feature-ui") / "uiLogin.py"
    original = args.input.read_bytes()
    old_payload = payload_from_pyc(args.input)
    new_payload = feature.payload_for(source)

    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(original)
    feature.patch(args.output, source)
    feature.verify(args.output, source)

    old_serialized = serialized(old_payload)
    new_serialized = serialized(new_payload)
    if original.count(old_serialized) != 1:
        raise RuntimeError("old payload serialization is not unique")
    updated = args.output.read_bytes()
    if updated.count(new_serialized) != 1:
        raise RuntimeError("new payload serialization is not unique")
    old_at = original.index(old_serialized)
    new_at = updated.index(new_serialized)
    prefix_equal = original[:old_at] == updated[:new_at]
    suffix_equal = original[old_at + len(old_serialized):] == updated[new_at + len(new_serialized):]
    if not prefix_equal or not suffix_equal:
        raise RuntimeError("bytes outside the uiLogin payload changed")
    if len(updated) - len(original) != len(new_payload) - len(old_payload):
        raise RuntimeError("unexpected file length change")

    receipt = {
        "input": str(args.input),
        "output": str(args.output),
        "input_sha256": hashlib.sha256(original).hexdigest(),
        "output_sha256": hashlib.sha256(updated).hexdigest(),
        "old_payload_bytes": len(old_payload),
        "new_payload_bytes": len(new_payload),
        "old_payload_sha256": hashlib.sha256(old_payload).hexdigest(),
        "new_payload_sha256": hashlib.sha256(new_payload).hexdigest(),
        "prefix_equal": prefix_equal,
        "suffix_equal": suffix_equal,
        "file_length_delta": len(updated) - len(original),
    }
    if args.receipt:
        args.receipt.parent.mkdir(parents=True, exist_ok=True)
        args.receipt.write_text(json.dumps(receipt, indent=2), encoding="utf-8")
    print(json.dumps(receipt, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
