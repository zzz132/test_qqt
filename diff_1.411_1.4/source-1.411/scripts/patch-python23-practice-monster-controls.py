"""Update only the reviewed practice fragment in a copied retail Python 2.3 UI.

The installed feature payload must contain the complete previous journal
fragment exactly once. Replace that fragment and its practice correction button,
and preserve every byte outside the unique serialized feature string.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import struct

from xdis.load import load_module

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('qqt_practice_ui_source', HERE / 'patch-python23-feature-ui.py')
ui_source = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ui_source)


def payload(code):
    values = [v.encode('latin1') if isinstance(v, str) else v for v in code.co_consts
              if isinstance(v, (str, bytes))]
    matches = [v for v in values if b'QQT_FEATURE_UI_V1' in v]
    if len(matches) != 1:
        raise ValueError('Expected exactly one feature payload')
    return matches[0]


def replace_buffer(text, current):
    begin = b'# QQT_PRACTICE_BUBBLE_BUFFER_V1_BEGIN'
    end = b'# QQT_PRACTICE_BUBBLE_BUFFER_V1_END'
    if text.count(begin) != 1 or text.count(end) != 1:
        raise ValueError('Expected exactly one retired buffer append')
    start = text.index(begin)
    finish = text.index(end, start)
    if start and text[start - 1:start] != b'\n':
        raise ValueError('Buffer begin marker is not a whole line')
    newline = text.find(b'\n', finish)
    finish = len(text) if newline < 0 else newline + 1
    prefix = b'# coding: ascii\n'
    if text[:start].endswith(prefix):
        start -= len(prefix)
        if start and text[start - 1:start] == b'\n':
            start -= 1
    new_begin = b'# QQT_PRACTICE_BUBBLE_CORRECTION_V1_BEGIN'
    new_end = b'# QQT_PRACTICE_BUBBLE_CORRECTION_V1_END'
    if current.count(new_begin) != 1 or current.count(new_end) != 1:
        raise ValueError('Expected one current correction button fragment')
    after = text[:start] + b'\n' + current.rstrip(b'\n') + b'\n' + text[finish:]
    if begin in after or end in after or after.count(new_begin) != 1 or after.count(new_end) != 1:
        raise ValueError('Correction fragment is not unique')
    return after


def patch(source, destination, previous_fragment, current_fragment, correction_fragment):
    if source.resolve() == destination.resolve() or destination.exists():
        raise ValueError('Use a fresh candidate destination')
    version, _, _, code, *_ = load_module(str(source))
    if version != (2, 3):
        raise ValueError('Retail Python 2.3 module required')
    before = payload(code)
    previous = ui_source.ascii_gbk_source(previous_fragment.read_text('utf-8-sig')).encode('ascii')
    current = ui_source.ascii_gbk_source(current_fragment.read_text('utf-8-sig')).encode('ascii')
    if not previous or previous == current or before.count(previous) != 1:
        raise ValueError('The exact previous practice fragment is missing or ambiguous')
    intermediate = before.replace(previous, current, 1)
    correction = ui_source.ascii_gbk_source(correction_fragment.read_text('utf-8-sig')).encode('ascii')
    after = replace_buffer(intermediate, correction)
    if b'practice_monster_control' not in current or b'practice_monster_status' not in current:
        raise ValueError('New practice controls are not wired')
    if b'practice_bubble_correction_control' not in correction:
        raise ValueError('Correction button is not wired to its dedicated control')
    marker = re.compile(rb'^# QQT_[A-Za-z0-9_]+_(?:BEGIN|END)$', re.M)
    expected = (set(marker.findall(before)) - {
        b'# QQT_PRACTICE_BUBBLE_BUFFER_V1_BEGIN', b'# QQT_PRACTICE_BUBBLE_BUFFER_V1_END'
    }) | set(marker.findall(correction))
    if set(marker.findall(after)) != expected:
        raise ValueError('Unrelated feature marker changed')
    raw = source.read_bytes()
    old_string = b's' + struct.pack('<i', len(before)) + before
    new_string = b's' + struct.pack('<i', len(after)) + after
    if raw.count(old_string) != 1:
        raise ValueError('Feature payload is not uniquely serialized')
    offset = raw.index(old_string)
    rewritten = raw[:offset] + new_string + raw[offset + len(old_string):]
    assert rewritten[:offset] == raw[:offset]
    assert rewritten[offset + len(new_string):] == raw[offset + len(old_string):]
    destination.parent.mkdir(parents=True, exist_ok=True)
    with destination.open('xb') as stream:
        stream.write(rewritten)
    checked_version, _, _, checked, *_ = load_module(str(destination))
    assert checked_version == (2, 3) and payload(checked) == after
    assert checked.co_code == code.co_code and checked.co_names == code.co_names
    assert rewritten[:8] == raw[:8] and destination.read_bytes() == rewritten
    digest = lambda b: hashlib.sha256(b).hexdigest()
    return dict(passed=True, source_sha256=digest(raw), candidate_sha256=digest(rewritten),
                previous_fragment_sha256=digest(previous_fragment.read_bytes()),
                current_fragment_sha256=digest(current_fragment.read_bytes()),
                correction_fragment_sha256=digest(correction_fragment.read_bytes()),
                before_payload_bytes=len(before), after_payload_bytes=len(after),
                outside_feature_string_unchanged=True, bytecode_header_names_unchanged=True,
                correction_button_replaced=True, runtime_python23_compilation_tested=False)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=Path)
    parser.add_argument('destination', type=Path)
    parser.add_argument('--previous-fragment', type=Path, required=True)
    parser.add_argument('--current-fragment', type=Path,
                        default=HERE / 'feature-ui/practice_journal_fragment.py')
    parser.add_argument('--correction-fragment', type=Path,
                        default=HERE / 'feature-ui/practice_bubble_buffer_fragment.py')
    parser.add_argument('--receipt', type=Path)
    args = parser.parse_args()
    report = patch(args.source, args.destination, args.previous_fragment, args.current_fragment,
                   args.correction_fragment)
    if args.receipt:
        with args.receipt.open('x', encoding='utf-8') as stream:
            stream.write(json.dumps(report, ensure_ascii=False, indent=2) + '\n')
    print(json.dumps(report, ensure_ascii=False))
