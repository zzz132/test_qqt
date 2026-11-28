"""Backport chat-safe feature controls without replacing other UI work.

Always write a separate candidate. The caller owns backups and installation.
The main feature source already performs this fix; this tool handles old PYC
payloads that still query adventure state after every ordinary chat Return or
reset the visible chat channel before querying. A paired native control API is
required; older modules fail closed rather than clearing a player's draft.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import sys


def load(path):
    sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'build-assets/pytools'))
    from xdis.load import load_module
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise ValueError('Requires retail Python 2.3 bytecode')
    values = [value.encode('latin1') if isinstance(value, str) else value
              for value in code.co_consts if isinstance(value, (str, bytes))]
    payloads = [value for value in values if b'QQT_FEATURE_UI_V1' in value]
    if len(payloads) != 1:
        raise ValueError('Requires exactly one existing feature payload')
    return code, payloads[0]


def function_lines(payload, name):
    lines = payload.decode('ascii').splitlines(True)
    starts = [i for i, line in enumerate(lines) if line.startswith('def ' + name + '(') and line.rstrip().endswith('):')]
    if len(starts) != 1:
        raise ValueError('Unexpected callback layout: ' + name)
    start = starts[0]
    end = start + 1
    while end < len(lines) and (not lines[end].strip() or lines[end][0] in ' \t'):
        end += 1
    return lines, start, end


def callback_source(payload):
    lines, start, end = function_lines(payload, 'qqtWelcomeLobbyEnter')
    return ''.join(lines[start:end]).encode('ascii')


def reviewed_source(name):
    source = (Path(__file__).with_name('feature-ui') / name).read_text(encoding='utf-8')
    source = source.replace('coding: utf-8', 'coding: ascii')
    return ''.join(chr(byte) if byte < 128 else '\\x%02x' % byte
                   for byte in source.encode('gbk')).encode('ascii')


def replace_function(payload, name, reviewed, allow_insert=False):
    fresh, start, end = function_lines(reviewed, name)
    replacement = ''.join(fresh[start:end]).rstrip() + '\n\n'
    if allow_insert and not any(line.startswith('def ' + name + '(')
                                for line in payload.decode('ascii').splitlines()):
        return replacement.encode('ascii') + payload
    lines, start, end = function_lines(payload, name)
    lines[start:end] = [replacement]
    return ''.join(lines).encode('ascii')


def patch_payload(old, module_name):
    """Transform source only; usable by regressions without a client binary."""
    removed = tier_updated = sender_updated = 0
    if module_name == 'uiSelRoom.pyc':
        lines, start, end = function_lines(old, 'qqtWelcomeLobbyEnter')
        calls = [i for i in range(start + 1, end) if lines[i].strip() == 'qqtAdventureStateEnter()']
        if len(calls) > 1 or sum('qqtOriginalLobbyEnter()' in line for line in lines[start:end]) != 1:
            raise ValueError('Unexpected legacy Return handler')
        if calls:
            del lines[calls[0]]
            removed = 1
        new = ''.join(lines).encode('ascii')
    elif module_name == 'uiMain.pyc':
        # Replace both the old human-chat sender and the previous backport's
        # destination resets. Always include the shared helper, even when the
        # legacy payload predates it; never inject an undefined function call.
        new = replace_function(old, 'qqtAdventureTierSend',
                               reviewed_source('adventure_tier_fragment.py'))
        tier_updated = int(new != old)
        before_sender = new
        new = replace_function(new, 'qqtSendFeatureCommand',
                               reviewed_source('feature_commands_fragment.py'),
                               allow_insert=True)
        sender_updated = int(new != before_sender)
    else:
        raise ValueError('Only uiMain.pyc and uiSelRoom.pyc are supported')
    return new, dict(changed=(new != old), removed_return_key_sync_calls=removed,
                     updated_tier_sender=tier_updated, updated_shared_feature_sender=sender_updated,
                     inserted_legacy_destination_reset_calls=0)


def patch(source, destination):
    if source.resolve() == destination.resolve():
        raise ValueError('Write a separate candidate; do not modify the input')
    original = source.read_bytes()
    code, old = load(source)
    new, metadata = patch_payload(old, source.name)
    serialized_old = b's' + struct.pack('<i', len(old)) + old
    serialized_new = b's' + struct.pack('<i', len(new)) + new
    if original.count(serialized_old) != 1:
        raise ValueError('Ambiguous serialized feature payload')
    candidate = original.replace(serialized_old, serialized_new, 1)
    if candidate.replace(serialized_new, serialized_old, 1) != original:
        raise ValueError('Unexpected change outside the feature payload')
    destination.parent.mkdir(parents=True, exist_ok=True)
    with destination.open('xb') as handle:
        handle.write(candidate)
    checked, payload = load(destination)
    if checked.co_code != code.co_code or payload != new:
        raise ValueError('Candidate bytecode verification failed')
    return dict(metadata,
                input=str(source), output=str(destination),
                input_sha256=hashlib.sha256(original).hexdigest(),
                output_sha256=hashlib.sha256(candidate).hexdigest(),
                original_native_bytecode_preserved=True,
                only_existing_feature_payload_changed=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--input', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(json.dumps(patch(args.input, args.output), ensure_ascii=True, indent=2))


if __name__ == '__main__':
    main()
