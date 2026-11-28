#!/usr/bin/env python3
"""Stage the profile-badge animation flag in a shipped Python 2.3 UI module.

Only the adventure profile icon fragment inside uiMain is touched: the
marshal string that the installed module exec's at import is rewritten with the
three frame attributes added, and every other byte of the PYC (module code,
constants, imports, the practice controls and the rest of the feature payload)
is preserved.  Writes a new candidate directory; never installs in place.
"""
import argparse
import hashlib
import inspect
import json
import struct
from pathlib import Path
import sys

MODULE = 'uiMain'
ANCHOR = (b'class QQTAdventureProfileIcon(TStatic, Static):\n'
          b'    rect = (38, 0, 25, 25)\n'
          b"    bkimage = ''\n")
FRAMES = (b'    # Same declared animation contract as the adventure HUD badge.\n'
          b'    framescheme = [(0, 99, 0, 99, 0, 99, 0, 99)]\n'
          b'    framespeed = 0.15\n'
          b'    loopspeed = 4.0\n')
ADDED = ANCHOR + FRAMES
MARKER = b'framescheme = [(0, 99, 0, 99, 0, 99, 0, 99)]\n    framespeed = 0.15'


def opcode(version):
    from xdis.op_imports import get_opcode_module
    if 'implementation' in inspect.signature(get_opcode_module).parameters:
        from xdis.version_info import PythonImplementation
        return get_opcode_module(version, PythonImplementation.CPython)
    return get_opcode_module(version)


def read_payload(path):
    from xdis.bytecode import Bytecode
    from xdis.load import load_module
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise ValueError('Requires installed Python 2.3 UI: %s' % path.name)
    tail = list(Bytecode(code, opcode(version)))[-6:]
    if [item.opname for item in tail] != [
            'LOAD_CONST', 'LOAD_CONST', 'DUP_TOP', 'EXEC_STMT',
            'LOAD_CONST', 'RETURN_VALUE']:
        raise ValueError('Unknown feature UI suffix: %s' % path.name)
    value = tail[0].argval
    if isinstance(value, str):
        value = value.encode('latin1')
    if b'QQT_FEATURE_UI_V1' not in value:
        raise ValueError('Missing feature UI source marker')
    return value


def animate(payload):
    """Add the frame attributes once; a second pass is a byte-identical no-op."""
    if payload.count(ANCHOR) != 1:
        raise ValueError('Ambiguous adventure profile icon fragment')
    if ADDED in payload:
        return payload
    if payload.count(MARKER) != 0:
        raise ValueError('Unexpected partial animation fragment; keep it for review')
    return payload.replace(ANCHOR, ADDED, 1)


def build(ui_directory, output):
    path = ui_directory / (MODULE + '.pyc')
    original = path.read_bytes()
    payload = read_payload(path)
    updated = animate(payload)
    marker = b's' + struct.pack('<I', len(payload)) + payload
    if original.count(marker) != 1:
        raise ValueError('Ambiguous marshalled feature source: %s' % path.name)
    if output.exists():
        raise ValueError('Choose a new candidate output directory')
    raw = original.replace(marker, b's' + struct.pack('<I', len(updated)) + updated, 1)
    output.mkdir(parents=True)
    (output / (MODULE + '.pyc')).write_bytes(raw)
    if read_payload(output / (MODULE + '.pyc')) != updated:
        raise ValueError('Staged Python 2.3 payload did not round-trip')
    if animate(updated) != updated:
        raise ValueError('Profile frame patch is not idempotent')
    manifest = dict(
        scope='adventure profile icon frame attributes only',
        module=MODULE,
        input=str(path.resolve()),
        before_sha256=hashlib.sha256(original).hexdigest(),
        after_sha256=hashlib.sha256(raw).hexdigest(),
        payload_before=len(payload),
        payload_after=len(updated),
        added_bytes=len(updated) - len(payload),
        preserved_outside_fragment=(
            original.replace(marker, b'', 1) == raw.replace(
                b's' + struct.pack('<I', len(updated)) + updated, b'', 1)),
        installs_into_input=False,
    )
    (output / 'manifest.json').write_text(
        json.dumps(manifest, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print('staged %s.pyc: payload %d -> %d bytes, everything outside the '
          'fragment preserved' % (MODULE, len(payload), len(updated)))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ui_directory', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--pytools', type=Path, required=True)
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools))
    build(args.ui_directory, args.output)


if __name__ == '__main__':
    main()
