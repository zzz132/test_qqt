"""Append only the reviewed practice-bubble-buffer lease to a copied Python2.3 UI.

Preserves the existing feature payload and original bytecode. The destination
must be a new file, so this tool cannot edit a running installation in place.
"""
import argparse
from pathlib import Path
import struct
from xdis.load import load_module

MARKER = b'QQT_PRACTICE_BUBBLE_BUFFER_V1_BEGIN'


def payload(code):
    found = []
    for value in code.co_consts:
        if isinstance(value, str): value = value.encode('latin1')
        if isinstance(value, bytes) and b'QQT_FEATURE_UI_V1' in value: found.append(value)
    if len(found) != 1: raise ValueError('Expected exactly one existing feature payload')
    return found[0]


def patch(source, destination):
    if source.resolve() == destination.resolve() or destination.exists():
        raise ValueError('Use a new candidate destination; retain the installed UI')
    version, _, _, original, *_ = load_module(str(source))
    if version != (2, 3): raise ValueError('Retail Python2.3 module required')
    before = payload(original)
    if MARKER in before: raise ValueError('Bubble-buffer lease already present; review before replacing it')
    fragment = Path(__file__).with_name('feature-ui') / 'practice_bubble_buffer_fragment.py'
    addition = fragment.read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii').encode('ascii')
    after = before + b'\n' + addition
    raw = source.read_bytes()
    old_string = b's' + struct.pack('<i', len(before)) + before
    if raw.count(old_string) != 1: raise ValueError('Feature string is not uniquely serialized')
    rewritten = raw.replace(old_string, b's' + struct.pack('<i', len(after)) + after, 1)
    destination.parent.mkdir(parents=True, exist_ok=True)
    with destination.open('xb') as output: output.write(rewritten)
    result = load_module(str(destination))[3]
    assert result.co_code == original.co_code and result.co_names == original.co_names
    assert payload(result) == after and after.startswith(before)
    assert rewritten[:8] == raw[:8]
    return after


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=Path)
    parser.add_argument('destination', type=Path)
    args = parser.parse_args()
    combined = patch(args.source, args.destination)
    print('PASS original Python2.3 bytecode/header/names and all prior feature source preserved; bubble-buffer lease appended, bytes=%d' % len(combined))
