#!/usr/bin/env python3
"""Remove only the reviewed practice-assist router from a copied Python2.3 UI.

Mirrors the retired practice-assist append tool: the feature payload is
located through xdis, the single BEGIN/END block is cut in the serialized
bytes, and the outer code object, names, .pyc header and every other payload
byte stay as they were. Features appended after the block are kept in place.
The destination must be a new file, so an installed UI cannot be edited in
place.
"""
import argparse
from pathlib import Path
import re
import struct

from xdis.load import load_module

BEGIN = b'# QQT_PRACTICE_BUBBLE_ASSIST_V1_BEGIN'
END = b'# QQT_PRACTICE_BUBBLE_ASSIST_V1_END'
# The append tool wrote "\n" + "# coding: ascii\n" before the fragment. Cut
# that exact prefix too, so re-appending the block reproduces the source bytes.
APPEND_PREFIX = b'# coding: ascii\n'
MARKER = re.compile(rb'^# (QQT_[A-Za-z0-9_]+)_(BEGIN|END)$', re.M)


def payload(code):
    found = []
    for value in code.co_consts:
        if isinstance(value, str): value = value.encode('latin1')
        if isinstance(value, bytes) and b'QQT_FEATURE_UI_V1' in value: found.append(value)
    if len(found) != 1: raise ValueError('Expected exactly one existing feature payload')
    return found[0]


def markers(text):
    return set(MARKER.findall(text))


def block_span(before):
    if BEGIN not in before and END not in before:
        raise ValueError('Assist block is already absent')
    if before.count(BEGIN) != 1 or before.count(END) != 1:
        raise ValueError('Assist BEGIN/END must each appear exactly once')
    begin = before.index(BEGIN)
    end = before.index(END)
    if end < begin: raise ValueError('Assist END precedes BEGIN')
    start = before.rfind(b'\n', 0, begin) + 1
    if not before.startswith(BEGIN, start):
        raise ValueError('Assist BEGIN must start its own line')
    newline = before.find(b'\n', end)
    end = len(before) if newline < 0 else newline + 1
    if before[:start].endswith(APPEND_PREFIX):
        start -= len(APPEND_PREFIX)
        if start and before[start - 1:start] == b'\n': start -= 1
    return start, end


def patch(source, destination):
    if source.resolve() == destination.resolve() or destination.exists():
        raise ValueError('Use a new candidate destination; retain the installed UI')
    version, _, _, original, *_ = load_module(str(source))
    if version != (2, 3): raise ValueError('Retail Python2.3 module required')
    before = payload(original)
    start, end = block_span(before)
    removed = before[start:end]
    after = before[:start] + before[end:]
    if after == before: raise ValueError('Removal did not change the payload')
    if BEGIN in after or END in after: raise ValueError('Assist markers remain after removal')
    if [line for line in removed.split(b'\n') if line in (BEGIN, END)] != [BEGIN, END]:
        raise ValueError('Assist BEGIN/END must each occupy one whole line')
    if after[:start] != before[:start] or after[start:] != before[end:]:
        raise ValueError('Removal changed bytes outside the assist block')
    expected = markers(before) - {(b'QQT_PRACTICE_BUBBLE_ASSIST_V1', b'BEGIN'),
                                  (b'QQT_PRACTICE_BUBBLE_ASSIST_V1', b'END')}
    if markers(after) != expected: raise ValueError('Other feature blocks were cut with the assist')
    if b'QQT_FEATURE_UI_V1' not in after: raise ValueError('Existing feature payload lost')
    raw = source.read_bytes()
    old_string = b's' + struct.pack('<i', len(before)) + before
    if raw.count(old_string) != 1: raise ValueError('Feature string is not uniquely serialized')
    offset = raw.index(old_string)
    new_string = b's' + struct.pack('<i', len(after)) + after
    rewritten = raw[:offset] + new_string + raw[offset + len(old_string):]
    if rewritten == raw: raise ValueError('Removal did not change the module bytes')
    if rewritten[:offset] != raw[:offset] or rewritten[offset + len(new_string):] != raw[offset + len(old_string):]:
        raise ValueError('Bytes outside the feature string changed')
    destination.parent.mkdir(parents=True, exist_ok=True)
    with destination.open('xb') as output: output.write(rewritten)
    result = load_module(str(destination))[3]
    assert result.co_code == original.co_code and result.co_names == original.co_names
    assert len(result.co_consts) == len(original.co_consts)
    for old, new in zip(original.co_consts, result.co_consts):
        if isinstance(old, str): old = old.encode('latin1')
        if isinstance(new, str): new = new.encode('latin1')
        if old == before: continue
        if isinstance(old, (bytes, int, float)) and isinstance(new, (bytes, int, float)) and old != new:
            raise ValueError('Outer constant changed')
    assert payload(result) == after
    assert rewritten[:8] == raw[:8] and destination.read_bytes() == rewritten
    return before, after


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=Path)
    parser.add_argument('destination', type=Path)
    args = parser.parse_args()
    before, after = patch(args.source, args.destination)
    print('PASS removed only the assist block: outer Python2.3 bytecode/header/names preserved, '
          'other feature payloads untouched, payload %d -> %d bytes' % (len(before), len(after)))
