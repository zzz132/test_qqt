#!/usr/bin/env python3
"""Stage the chat-only fix in shipped Python 2.3 UI modules.

Preserves the installed feature payload outside its adventure icon fragment,
including the client's existing capability command and native API generation.
Writes a new candidate directory, never installs into the input directory.
"""
import argparse
import hashlib
import inspect
import json
from pathlib import Path
import struct
import sys

MODULES = ('uiMain', 'uiSelRoom', 'uiRoom', 'uiGame')
START = b'qqtAdventureIconBase = 1700000000'
END = b'qqtInstallAdventureIconCallbacks(__builtin__.__dict__)'
HELLO = b'def qqtAdventureIconsHello(inRoom=0):\n'
ENTRY = b'    qqtInstallAdventureChatPresentation()\n'
OLD_SUB = b"        if qqtAdventureIconLevel(point) >= 0: return ''"
NEW_SUB = (b'        level = qqtAdventureIconLevel(point)\n'
           b'        if level >= 0: return qqtAdventureChatRibbonPath(level)')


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


def repaired_payload(payload, helpers):
    if payload.count(START) != 1:
        raise ValueError('Ambiguous adventure icon fragment')
    start = payload.index(START)
    stop = payload.find(END, start)
    if stop < 0:
        raise ValueError('Incomplete adventure icon callback installer')
    stop += len(END)
    fragment = payload[start:stop]
    if b'def qqtAdventureChatLine' in fragment:
        if helpers not in fragment or NEW_SUB not in fragment or HELLO + ENTRY not in fragment:
            raise ValueError('Unknown pre-existing chat patch; preserve it for review')
        return payload
    if fragment.count(HELLO) != 1 or fragment.count(OLD_SUB) != 1:
        raise ValueError('Unknown installed adventure icon implementation')
    repaired = fragment.replace(HELLO, helpers + HELLO + ENTRY, 1)
    repaired = repaired.replace(OLD_SUB, NEW_SUB, 1)
    # No wholesale feature update: room controls, maps, rendering and the
    # installed legacy/native command transport retain their original bytes.
    return payload[:start] + repaired + payload[stop:]


def build(ui_directory, output, helpers):
    if output.resolve() == ui_directory.resolve() or output.exists():
        raise ValueError('Choose a new candidate output directory')
    staged = {}
    records = []
    for name in MODULES:
        path = ui_directory / (name + '.pyc')
        original = path.read_bytes()
        payload = read_payload(path)
        updated = repaired_payload(payload, helpers)
        marker = b's' + struct.pack('<I', len(payload)) + payload
        replacement = b's' + struct.pack('<I', len(updated)) + updated
        if original.count(marker) != 1:
            raise ValueError('Ambiguous marshalled feature source: %s' % name)
        raw = original.replace(marker, replacement, 1)
        # Replacing that one marshal string leaves the original module code,
        # every other constant, imports, names and file header unchanged.
        staged[name] = (raw, updated)
        records.append(dict(module=name,
                            before_sha256=hashlib.sha256(original).hexdigest(),
                            after_sha256=hashlib.sha256(raw).hexdigest(),
                            changed=raw != original))
    output.mkdir(parents=True)
    for name, (raw, expected) in staged.items():
        path = output / (name + '.pyc')
        path.write_bytes(raw)
        if read_payload(path) != expected:
            raise ValueError('Staged Python 2.3 payload did not round-trip')
        if repaired_payload(expected, helpers) != expected:
            raise ValueError('Chat patch is not idempotent')
    manifest = dict(scope='client chat presentation only', modules=records,
                    helpers_sha256=hashlib.sha256(helpers).hexdigest(),
                    source_directory=str(ui_directory.resolve()),
                    installs_into_input=False)
    (output / 'manifest.json').write_text(
        json.dumps(manifest, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print('Staged 4 chat UI modules; preserved installed transport and other features')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ui_directory', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--pytools', type=Path, required=True)
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools))
    source = Path(__file__).with_name('feature-ui') / 'adventure_icons_fragment.py'
    text = source.read_text(encoding='utf-8')
    helpers = text[text.index('def qqtAdventureChatRibbonPath('):text.index('def qqtAdventureIconsHello(')].encode('ascii')
    build(args.ui_directory, args.output, helpers)


if __name__ == '__main__':
    main()
