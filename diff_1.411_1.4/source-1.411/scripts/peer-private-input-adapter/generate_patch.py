#!/usr/bin/env python3
"""Generate the QQT_PRIVATE_INPUT_QA patch for the frozen V2 features.cpp.

The generator is deliberately strict:
  * the baseline features.cpp must have the reviewed SHA-256;
  * every insertion anchor must occur exactly once;
  * every inserted segment must be wrapped in QQT_PRIVATE_INPUT_QA;
  * removing the guarded lines must reproduce the baseline byte for byte.

It writes only under --out (default: ./out).  It never edits the frozen
candidate tree, Rootsrc, NativeLab or a formal installation.
"""
from __future__ import annotations

import argparse
import difflib
import hashlib
import json
from pathlib import Path

BASELINE_SHA256 = 'e1c2bb5e0e85bb3be91df4836d400f0c6f4cea92affe4085574eee2f2ef42931'
BASELINE_SIZE = 292107
FEATURES_REL = 'qqt-features-adapted/features.cpp'
HEADER_REL = 'qqt-features-adapted/qqt_private_input_qa.h'
HERE = Path(__file__).resolve().parent
DEFAULT_SOURCE = Path(
    r'E:/QQ堂/工作区/辅机持续优化-20261114/candidate/formal-source-v2'
    '/qqt-features-adapted/features.cpp')
DEFAULT_OUT = HERE / 'out'
GUARD = '#ifdef QQT_PRIVATE_INPUT_QA'


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def read_text(path: Path) -> str:
    return path.read_text(encoding='utf-8')
def verify_baseline(data: bytes) -> str:
    actual = sha256(data)
    if actual != BASELINE_SHA256:
        raise SystemExit(
            f'baseline hash mismatch: {actual} (expected {BASELINE_SHA256})')
    if len(data) != BASELINE_SIZE:
        raise SystemExit(
            f'baseline size mismatch: {len(data)} (expected {BASELINE_SIZE})')
    return actual




def guard_block(text: str, name: str) -> str:
    text = text.strip('\n')
    lines = text.split('\n')
    if not lines or lines[0].strip() != GUARD:
        raise SystemExit(f'{name}: block must start with {GUARD}')
    if lines[-1].strip() != '#endif':
        raise SystemExit(f'{name}: block must end with #endif')
    if any(line.strip() in ('#ifdef', '#ifndef') for line in lines[1:-1]):
        raise SystemExit(f'{name}: nested preprocessor guard is not supported')
    return text + '\n'


def strip_guards(text: str) -> str:
    """Remove the generated QQT_PRIVATE_INPUT_QA blocks and nothing else."""
    out = []
    inside = False
    for line in text.splitlines(keepends=True):
        stripped = line.strip()
        if not inside and stripped == GUARD:
            inside = True
            continue
        if inside:
            if stripped == '#endif':
                inside = False
            continue
        out.append(line)
    if inside:
        raise SystemExit('unterminated QQT_PRIVATE_INPUT_QA block')
    return ''.join(out)


def insert_once(text: str, anchor: str, replacement: str, name: str) -> str:
    count = text.count(anchor)
    if count != 1:
        raise SystemExit(f'{name}: anchor count is {count}, expected 1')
    return text.replace(anchor, replacement, 1)


def build_patch(source_text: str) -> str:
    state = guard_block(read_text(HERE / 'features_qa_state.inc'), 'features_qa_state.inc')
    methods = guard_block(read_text(HERE / 'features_qa_methods.inc'),
                          'features_qa_methods.inc')

    include_anchor = ('#include "../qqt-features/tab_sample_test_native.h"\n'
                      '\n'
                      'struct PyObject;')
    include_block = ('#include "../qqt-features/tab_sample_test_native.h"\n'
                     '#ifdef QQT_PRIVATE_INPUT_QA\n'
                     '#include "qqt_private_input_qa.h"\n'
                     '#endif\n'
                     '\n'
                     'struct PyObject;')

    cancel_anchor = ('    ++g_inputPollCalls;\n'
                     '    if (practice_checkpoint::phase() != '
                     'practice_checkpoint::Phase::Idle &&')
    cancel_block = ('    ++g_inputPollCalls;\n'
                    '#ifdef QQT_PRIVATE_INPUT_QA\n'
                    '    if (inPractice() || practice_checkpoint::phase() != '
                    'practice_checkpoint::Phase::Idle)\n'
                    '        qqt_private_input_qa_native::cancel();\n'
                    '#endif\n'
                    '    if (practice_checkpoint::phase() != '
                    'practice_checkpoint::Phase::Idle &&')

    poll_anchor = ('    std::memset(keys, 0, 256);\n'
                   '    void* device = nullptr;')
    poll_block = ('    std::memset(keys, 0, 256);\n'
                  '#ifdef QQT_PRIVATE_INPUT_QA\n'
                  '    if (!inPractice()) {\n'
                  '        const auto qaAction = qqt_private_input_qa_native::poll(\n'
                  '            manager, keys, codes, codesOk);\n'
                  '        if (qaAction != qqt_private_input_qa::PollAction::Passthrough)\n'
                  '            return 0;\n'
                  '    }\n'
                  '#endif\n'
                  '    void* device = nullptr;')

    tick_anchor = r'''static void __fastcall practiceTick(void* game, void*, int elapsed) {
    practiceTraceVerbosef("tick enter game=%08x elapsed=%d\n", static_cast<unsigned>(reinterpret_cast<uintptr_t>(game)), elapsed);
    practiceCheckpointInit();
'''
    tick_block = tick_anchor + (
        '#ifdef QQT_PRIVATE_INPUT_QA\n'
        '    if (practice_checkpoint::sceneMode() != 1)\n'
        '        qqt_private_input_qa_native::cancel();\n'
        '#endif\n')

    methods_anchor = ('}\n'
                      '\n'
                      'static DWORD practiceCheckpointLastSave = 0;')
    methods_block = ('}\n' + methods + '\n'
                     'static DWORD practiceCheckpointLastSave = 0;')

    table_anchor = 'static PyMethodDef methods[] = {\n'
    table_block = ('static PyMethodDef methods[] = {\n'
                   '#ifdef QQT_PRIVATE_INPUT_QA\n'
                   '    {"arm_direction", qqtPrivateInputQaArmPy, 1, '
                   '"QA-only virtual direction intent; mask 0 releases."},\n'
                   '    {"status", qqtPrivateInputQaStatusPy, 1, '
                   '"QA-only virtual direction adapter status."},\n'
                   '#endif\n')

    text = source_text
    text = insert_once(text, include_anchor, include_block, 'include')
    text = insert_once(
        text,
        '}\n\nstatic void practiceSpaceInputTrace(const char* line) '
        '{ practiceTracef("%s", line); }',
        '}\n' + state + '\nstatic void practiceSpaceInputTrace(const char* line) '
        '{ practiceTracef("%s", line); }',
        'state block')
    text = insert_once(text, tick_anchor, tick_block, 'playback cancel')
    text = insert_once(text, cancel_anchor, cancel_block, 'cancel call')
    text = insert_once(text, poll_anchor, poll_block, 'qa poll call')
    text = insert_once(text, methods_anchor, methods_block, 'python methods')
    text = insert_once(text, table_anchor, table_block, 'method table')
    return text


def check_buildvalue_calls(text: str) -> int:
    """Check every buildValue format count against its top-level arguments."""
    checked = 0
    start = 0
    while True:
        at = text.find('buildValue("', start)
        if at < 0:
            break
        quote = text.find('"', at + len('buildValue('))
        end_quote = text.find('"', quote + 1)
        if quote < 0 or end_quote < 0:
            raise SystemExit('unterminated buildValue format string')
        fmt = text[quote + 1:end_quote]
        call_open = text.find('(', at)
        depth = 0
        in_string = False
        index = call_open
        while index < len(text):
            char = text[index]
            if in_string:
                if char == '\\':
                    index += 2
                    continue
                if char == '"':
                    in_string = False
            else:
                if char == '"':
                    in_string = True
                elif char == '(':
                    depth += 1
                elif char == ')':
                    depth -= 1
                    if depth == 0:
                        break
            index += 1
        if depth != 0:
            raise SystemExit('unterminated buildValue call')
        inner = text[call_open + 1:index]
        after_format = inner[inner.find(',') + 1:]
        arguments = []
        depth = 0
        current = []
        in_string = False
        cursor = 0
        while cursor < len(after_format):
            char = after_format[cursor]
            if in_string:
                current.append(char)
                if char == '\\':
                    if cursor + 1 < len(after_format):
                        current.append(after_format[cursor + 1])
                        cursor += 1
                elif char == '"':
                    in_string = False
            else:
                if char == '"':
                    in_string = True
                if char in '([{':
                    depth += 1
                elif char in ')]}':
                    depth -= 1
                if char == ',' and depth == 0:
                    arguments.append(''.join(current).strip())
                    current = []
                else:
                    current.append(char)
            cursor += 1
        tail = ''.join(current).strip()
        if tail:
            arguments.append(tail)
        specs = sum(1 for char in fmt if char in 'iIKsd')
        if specs != len(arguments):
            raise SystemExit(
                f'buildValue format has {specs} specs but {len(arguments)} arguments: {fmt}')
        checked += 1
        start = index + 1
    return checked


def make_diff(before: str, after: str) -> str:
    lines = difflib.unified_diff(
        before.splitlines(keepends=True), after.splitlines(keepends=True),
        fromfile='a/' + FEATURES_REL, tofile='b/' + FEATURES_REL, n=3)
    return ''.join(lines)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', type=Path, default=DEFAULT_SOURCE)
    parser.add_argument('--out', type=Path, default=DEFAULT_OUT)
    parser.add_argument('--check-only', action='store_true')
    parser.add_argument('--negative-check', action='store_true')
    args = parser.parse_args()

    source_bytes = args.source.read_bytes()
    if args.negative_check:
        mutated = bytearray(source_bytes)
        mutated[0] ^= 1
        try:
            verify_baseline(bytes(mutated))
        except SystemExit as error:
            if 'baseline hash mismatch' not in str(error):
                raise
            print(json.dumps({'negative_check': 'baseline hash mismatch'},
                             ensure_ascii=False, indent=2))
            return 0
        raise SystemExit('negative check did not refuse the mutated baseline')
    actual = verify_baseline(source_bytes)

    source_text = source_bytes.decode('utf-8')
    patched_text = build_patch(source_text)
    patched_bytes = patched_text.encode('utf-8')
    header_bytes = (HERE / 'qqt_private_input_qa.h').read_bytes()

    if strip_guards(patched_text) != source_text:
        raise SystemExit('macro-off stripped text does not match the baseline')

    inserted = []
    matcher = difflib.SequenceMatcher(None, source_text.splitlines(),
                                      patched_text.splitlines())
    for tag, first, _last, new_first, new_last in matcher.get_opcodes():
        if tag != 'insert':
            continue
        segment = patched_text.splitlines()[new_first:new_last]
        while segment and not segment[0].strip():
            segment.pop(0)
        while segment and not segment[-1].strip():
            segment.pop()
        if not segment or segment[0].strip() != GUARD or segment[-1].strip() != '#endif':
            raise SystemExit(f'unexpected unguarded insertion at line {new_first + 1}')
        inserted.append((new_first + 1, new_last))

    if not inserted:
        raise SystemExit('no guarded insertion was produced')
    buildvalue_calls = check_buildvalue_calls(patched_text)

    output = {
        'schema': 'qqt-private-input-qa-patch-v1',
        'baseline': {
            'path': str(args.source),
            'sha256': actual,
            'bytes': len(source_bytes),
            'lines': len(source_text.splitlines()),
        },
        'patched': {
            'sha256': sha256(patched_bytes),
            'bytes': len(patched_bytes),
            'lines': len(patched_text.splitlines()),
        },
        'header': {
            'name': 'qqt_private_input_qa.h',
            'sha256': sha256(header_bytes),
            'bytes': len(header_bytes),
        },
        'insertions': [{'start_line': start, 'end_line': end}
                        for start, end in inserted],
        'macro_off_stripped_equals_baseline': True,
        'all_insertions_guarded': True,
        'buildvalue_signatures_checked': buildvalue_calls,
        'actual_game_acceptance': False,
        'built_pyd_or_core': False,
    }

    if args.check_only:
        print(json.dumps(output, ensure_ascii=False, indent=2))
        return 0

    args.out.mkdir(parents=True, exist_ok=True)
    (args.out / 'features.cpp').write_bytes(patched_bytes)
    (args.out / 'qqt_private_input_qa.h').write_bytes(header_bytes)
    diff = make_diff(source_text, patched_text)
    header_diff = ''.join(difflib.unified_diff(
        [], header_bytes.decode('utf-8').splitlines(keepends=True),
        fromfile='/dev/null', tofile='b/' + HEADER_REL, n=3))
    (args.out / 'changes.patch').write_text(diff + header_diff, encoding='utf-8',
                                             newline='\n')
    output['changes_patch_sha256'] = sha256(
        (args.out / 'changes.patch').read_bytes())
    (args.out / 'RECEIPT.json').write_text(
        json.dumps(output, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(output, ensure_ascii=False, indent=2))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
