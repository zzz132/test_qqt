"""Replace only the spectator fragment, preserving every other installed UI fix."""
from __future__ import annotations
import argparse
import hashlib
import pathlib
import struct
import sys


def fragment_payload(source: pathlib.Path) -> bytes:
    text = source.read_text(encoding="utf-8").replace("coding: utf-8", "coding: ascii")
    return ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in text.encode("gbk")).encode("ascii")


def patch_bytes(original: bytes, fragment: bytes) -> tuple[bytes, dict]:
    from xdis.load import load_module_from_file_object
    import io
    version, _, _, code, *_ = load_module_from_file_object(io.BytesIO(original))
    if version != (2, 3):
        raise RuntimeError("requires an existing Python 2.3 UI module")
    payloads = [c.encode('latin1') if isinstance(c, str) else c for c in code.co_consts
                if isinstance(c, (str, bytes)) and b"QQT_FEATURE_UI_V1" in
                (c.encode('latin1') if isinstance(c, str) else c)]
    if len(payloads) != 1:
        raise RuntimeError("ambiguous installed feature payload")
    old = payloads[0]
    marker = b"# Native 800x600 coordinates follow the renderer's existing input transform."
    if old.count(marker) != 1 or not old.rstrip().endswith(b"UI.children.qqtSpectator = QQTSpectator"):
        raise RuntimeError("unknown spectator fragment; retain the existing UI")
    start = old.rfind(b"# coding:", 0, old.index(marker))
    if start < 0:
        raise RuntimeError("missing spectator fragment boundary")
    prefix = old[:start]
    if b"qqtSendFeatureCommand(" in fragment and b"def qqtSendFeatureCommand(" not in prefix:
        raise RuntimeError("spectator controls require the complete paired feature UI/native update; no file was changed")
    new = prefix + fragment
    serialized = b's' + struct.pack('<i', len(old)) + old
    replacement = b's' + struct.pack('<i', len(new)) + new
    if original.count(serialized) != 1:
        raise RuntimeError("cannot identify the serialized feature payload")
    result = original.replace(serialized, replacement, 1)
    version, _, _, checked, *_ = load_module_from_file_object(io.BytesIO(result))
    if version != (2, 3) or checked.co_code != code.co_code:
        raise RuntimeError("original module bytecode was altered")
    constants = list(code.co_consts)
    constants[constants.index(next(c for c in code.co_consts
        if isinstance(c, (str, bytes)) and (c.encode('latin1') if isinstance(c, str) else c) == old))] = new
    def canonical(value):
        if hasattr(value, 'co_code'):
            return tuple(canonical(getattr(value, name)) for name in (
                'co_argcount', 'co_nlocals', 'co_stacksize', 'co_flags', 'co_code',
                'co_consts', 'co_names', 'co_varnames', 'co_freevars', 'co_cellvars',
                'co_filename', 'co_name', 'co_firstlineno', 'co_lnotab'))
        if isinstance(value, tuple):
            return tuple(canonical(child) for child in value)
        return value.encode('latin1') if isinstance(value, str) else value
    actual = canonical(checked.co_consts)
    expected = canonical(tuple(constants))
    if actual != expected:
        raise RuntimeError("another module constant was changed")
    return result, dict(before_sha256=hashlib.sha256(original).hexdigest(),
                       after_sha256=hashlib.sha256(result).hexdigest(),
                       preserved_feature_prefix_sha256=hashlib.sha256(prefix).hexdigest(),
                       original_module_bytecode_unchanged=True,
                       other_feature_constants_unchanged=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ui-main", type=pathlib.Path, required=True)
    parser.add_argument("--output", type=pathlib.Path, required=True)
    parser.add_argument("--pytools", type=pathlib.Path, required=True)
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools))
    fragment = fragment_payload(pathlib.Path(__file__).parent / "feature-ui/spectator_fragment.py")
    result, evidence = patch_bytes(args.ui_main.read_bytes(), fragment)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(result)
    import json
    args.output.with_suffix('.proof.json').write_text(json.dumps(evidence, indent=2), encoding='utf-8')
    print(json.dumps(evidence))
