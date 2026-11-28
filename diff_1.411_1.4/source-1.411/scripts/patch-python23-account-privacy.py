#!/usr/bin/env python3
"""Remove account-number presentation without altering native account routing."""
import argparse
import pathlib
import struct
import sys
import tempfile
import os


def codes(root):
    yield root
    for value in root.co_consts:
        if hasattr(value, 'co_code'):
            yield from codes(value)


def inspect(path):
    from xdis.load import load_module
    from xdis.bytecode import Bytecode
    from xdis.op_imports import get_opcode_module
    version, _, _, root, *_ = load_module(str(path))
    if version != (2, 3):
        raise RuntimeError('account privacy requires Python 2.3')
    op = get_opcode_module(version)
    patches = []
    for code in codes(root):
        instructions = list(Bytecode(code, op))
        ranges = []
        # These legacy double-click handlers copy the sender's account number
        # to the editable chat box. Ordinary click/private-chat stays intact.
        if (code.co_name == 'OnDBClick' and 'Win_FocusOnInsert' in code.co_names
                and ('uin' in code.co_varnames or 'uinbuf' in code.co_names)):
            end = instructions[-2].offset
            if instructions[-2].opname != 'LOAD_CONST' or instructions[-2].argval is not None:
                raise RuntimeError('unknown account-copy handler return')
            replacement = bytes([op.opmap['JUMP_FORWARD']]) + struct.pack('<H', end - 3)
            if code.co_code[:3] != replacement:
                patches.append((code.co_code, replacement + code.co_code[3:]))
            continue
        for i, instruction in enumerate(instructions):
            if instruction.opname != 'LOAD_CONST' or instruction.argval != '[':
                continue
            # Only nickname + '[' + str(UIN) + ']' display expressions qualify.
            for j in range(i + 5, min(i + 12, len(instructions))):
                closing = instructions[j]
                if closing.opname != 'LOAD_CONST' or closing.argval not in (']', ']:\n'):
                    continue
                middle = instructions[i+1:j]
                if (middle[0].opname != 'BINARY_ADD' or middle[-1].opname != 'BINARY_ADD'
                        or not any(x.opname == 'LOAD_GLOBAL' and x.argval == 'str' for x in middle)
                        or not any(x.argval in ('uin', 'm_dwUin') for x in middle)):
                    continue
                end = instructions[j+2].offset if closing.argval == ']' else closing.offset
                if any(x.is_jump_target for x in instructions if instruction.offset < x.offset < end):
                    raise RuntimeError('branch enters account display expression')
                ranges.append((instruction.offset, end))
                break
        if ranges:
            updated = bytearray(code.co_code)
            for start, end in ranges:
                # The nickname is already on the evaluation stack. Jump over
                # its account suffix, keeping code length and all jump targets.
                updated[start:start+3] = bytes([op.opmap['JUMP_FORWARD']]) + struct.pack('<H', end-start-3)
            patches.append((code.co_code, bytes(updated)))
    return patches


def patch(path, check=False):
    data = path.read_bytes()
    updated = data
    patches = inspect(path)
    for old, new in patches:
        marker = b's' + struct.pack('<i', len(old)) + old
        if updated.count(marker) != 1:
            raise RuntimeError('ambiguous account display bytecode')
        updated = updated.replace(marker, marker[:5] + new, 1)
    # Preserve the format argument count, but render the UIN with zero width.
    # These exact strings occur only in the public clan removal confirmation.
    for old, new in ((b'\xc4\xfa\xc8\xb7\xb6\xa8\xd2\xaa\xbf\xaa\xb3\xfd%s[%d]\xc2\xf0?',
                      b'\xc4\xfa\xc8\xb7\xb6\xa8\xd2\xaa\xbf\xaa\xb3\xfd%s%.0s\xc2\xf0?'),
                     (b']:\n', b':\n')):
        marker = b's' + struct.pack('<i', len(old)) + old
        replacement = b's' + struct.pack('<i', len(new)) + new
        updated = updated.replace(marker, replacement)
    changed = updated != data
    if check:
        if changed:
            raise RuntimeError('account-number display is not suppressed')
        return
    if changed:
        temporary = path.with_suffix('.privacy.tmp')
        try:
            temporary.write_bytes(updated)
            if inspect(temporary):
                raise RuntimeError('account display patch did not verify')
            temporary.replace(path)
        finally:
            temporary.unlink(missing_ok=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ui_directory', type=pathlib.Path)
    parser.add_argument('--pytools', type=pathlib.Path, required=True)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    sys.path.insert(0, str(args.pytools))
    names = ('uiMain', 'uiRoom', 'uiSelRoom')
    if args.check:
        for name in names:
            patch(args.ui_directory / (name + '.pyc'), True)
            print('verified', name, 'account privacy')
    else:
        # Verify every input before installing any module, then roll back the
        # whole set if a file replacement fails.
        with tempfile.TemporaryDirectory(prefix='qqt-privacy-', dir=args.ui_directory) as directory:
            prepared = pathlib.Path(directory)
            originals = {}
            for name in names:
                filename = name + '.pyc'
                originals[filename] = (args.ui_directory / filename).read_bytes()
                (prepared / filename).write_bytes(originals[filename])
                patch(prepared / filename)
                patch(prepared / filename, True)
            replaced = []
            try:
                for name in names:
                    filename = name + '.pyc'
                    os.replace(prepared / filename, args.ui_directory / filename)
                    replaced.append(filename)
            except OSError:
                for filename in replaced:
                    (args.ui_directory / filename).write_bytes(originals[filename])
                raise
            for name in names:
                print('patched', name, 'account privacy')
