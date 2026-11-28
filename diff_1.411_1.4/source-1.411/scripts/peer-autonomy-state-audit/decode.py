"""Pure decoders for the frozen V2 ``real_turn::autonomyEntries[256]`` array.

The ABI used here is *not* reconstructed by hand.  Every offset/type comes from
``audit/root-autonomy-entry-abi-r1/LAYOUT.json``, which Root produced with the
actual x86 compiler AST dump of the complete frozen V2 ``features.cpp``
translation unit (``sizeof=184``, ``alignof=8``, array count 256).  This module
only re-validates that file for self-consistency (bounds, natural alignment,
no overlap, exact field set) and decodes bytes with the offsets stored there.

No Win32, no process handle, no writes: this file is importable and testable
with plain bytes.  Raw game/entity/sprite/controller addresses are decoded for
identity comparison but are never exported by :func:`public_row`.
"""
from __future__ import annotations

import hashlib
import json
import math
import struct
from pathlib import Path

TREE = Path(r'E:/QQ堂/工作区/辅机持续优化-20261114')
LAYOUT_PATH = TREE / 'audit' / 'root-autonomy-entry-abi-r1' / 'LAYOUT.json'
ROOT_LAYOUT_SHA256 = 'e93e8fce40ff6f1c985a0e85c02a6990cd88845a579f39793923277fe6969d21'

# Pins taken from the工单: the only pyd this observer understands is the frozen
# V2 61da24d0... module, and the only ABI proof is the two source hashes below.
PINNED_PYD_SHA256 = (
    '61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819')
PINNED_SOURCE_SHA256 = {
    'features.cpp': 'e1c2bb5e0e85bb3be91df4836d400f0c6f4cea92affe4085574eee2f2ef42931',
    'turn_autonomy.h': '8dfa7e005925b0ab27e08b9f230cfea3186d81cf2fc07e90ed5f04a601667dc4',
}
EXPECTED_SIZEOF = 184
EXPECTED_ALIGNOF = 8
EXPECTED_COUNT = 256
EXPECTED_SYMBOL = 'real_turn::autonomyEntries'

# ``enum class AutonomyReason : unsigned`` in the frozen turn_autonomy.h.
REASON_NAMES = (
    'Moving', 'Stopped', 'AtTarget', 'NoPath', 'NoTarget', 'BadSpeed', 'Stale',
    'ClockGap', 'Explicit', 'StopGrace', 'SpatialStop', 'StopBoundary')

# Scalar width of each type name as printed by the compiler AST dump.
TYPE_SIZES = {
    'uintptr_t': 4, 'unsigned int': 4, 'uint32_t': 4, 'int': 4,
    'uint64_t': 8, 'unsigned char': 1, 'AutonomyReason': 4,
}
TYPE_FORMATS = {
    'uintptr_t': '<I', 'unsigned int': '<I', 'uint32_t': '<I', 'int': '<i',
    'uint64_t': '<Q', 'unsigned char': '<B', 'AutonomyReason': '<I',
}

# Exact field set of the proved ABI.  Offsets stay in LAYOUT.json; this tuple
# only rejects a substituted/partial layout.
ABI_FIELDS = (
    'game', 'entity', 'sprite', 'controller', 'id', 'clock', 'nativeTick',
    'authorityTick', 'revision', 'failedAt', 'x', 'y', 'nextX', 'nextY',
    'extraSpeed', 'travelCarry', 'publishedX', 'publishedY', 'publishedCarry',
    'regionSignature', 'failedRow', 'failedCol', 'stopTargetRow', 'stopTargetCol',
    'finderCalls', 'modeChanges', 'active', 'moving', 'correcting', 'edge',
    'direction', 'failed', 'drawAxis', 'drawDirection', 'regionKnown',
    'stopOwner', 'lastNativeX', 'lastNativeY', 'lastNativeClock',
    'regionMinCol', 'regionMaxCol', 'regionMinRow', 'regionMaxRow',
    'outsideRow', 'outsideCol', 'nativeGoalX', 'nativeGoalY',
    'regionBoundsKnown', 'targetOutside', 'nativeEdge', 'nativePending',
    'nativeProved', 'native44', 'reason',
)
POINTER_FIELDS = ('game', 'entity', 'sprite', 'controller')
BOOL_FIELDS = (
    'active', 'moving', 'correcting', 'edge', 'failed', 'regionKnown',
    'stopOwner', 'regionBoundsKnown', 'targetOutside', 'nativeEdge',
    'nativePending', 'nativeProved', 'native44')
# Fields that survive into the JSONL: scalars plus the observer-only token.
PUBLIC_FIELDS = (
    'id', 'clock', 'nativeTick', 'authorityTick', 'revision', 'failedAt',
    'x', 'y', 'nextX', 'nextY', 'extraSpeed', 'travelCarry',
    'publishedX', 'publishedY', 'publishedCarry', 'failedRow', 'failedCol',
    'stopTargetRow', 'stopTargetCol', 'finderCalls', 'modeChanges',
    'moving', 'correcting', 'stopOwner', 'native44', 'edge', 'failed',
    'direction', 'drawAxis', 'drawDirection', 'regionKnown',
    'lastNativeX', 'lastNativeY', 'lastNativeClock',
    'regionMinCol', 'regionMaxCol', 'regionMinRow', 'regionMaxRow',
    'outsideRow', 'outsideCol', 'nativeGoalX', 'nativeGoalY',
    'regionBoundsKnown', 'targetOutside', 'nativeEdge', 'nativePending',
    'nativeProved', 'reason',
)
REGION_FIELDS = ('regionMinCol', 'regionMaxCol', 'regionMinRow', 'regionMaxRow')
X86_MIN_POINTER = 0x10000
X86_MAX_POINTER = 0x100000000
MAP_LIMIT = 1600.0


class DecodeError(ValueError):
    """Rejected bytes or ABI description; never a partial decode."""


def load_abi(path=LAYOUT_PATH):
    """Load and strictly validate the Root compiler-AST layout proof."""
    path = Path(path)
    if not path.is_file():
        raise DecodeError('ABI layout proof is missing: %s' % path)
    if path.resolve() == LAYOUT_PATH.resolve():
        if hashlib.sha256(path.read_bytes()).hexdigest() != ROOT_LAYOUT_SHA256:
            raise DecodeError('Root ABI proof digest changed')
    with path.open('r', encoding='utf-8') as stream:
        value = json.load(stream)
    if not isinstance(value, dict):
        raise DecodeError('ABI layout proof must be a JSON object')
    if int(value.get('sizeof', -1)) != EXPECTED_SIZEOF:
        raise DecodeError('ABI sizeof is %r, expected %d'
                          % (value.get('sizeof'), EXPECTED_SIZEOF))
    if int(value.get('alignof', -1)) != EXPECTED_ALIGNOF:
        raise DecodeError('ABI alignof is %r, expected %d'
                          % (value.get('alignof'), EXPECTED_ALIGNOF))
    if int(value.get('array_count', -1)) != EXPECTED_COUNT:
        raise DecodeError('ABI array_count is %r, expected %d'
                          % (value.get('array_count'), EXPECTED_COUNT))
    if value.get('symbol') != EXPECTED_SYMBOL:
        raise DecodeError('ABI symbol is %r, expected %s'
                          % (value.get('symbol'), EXPECTED_SYMBOL))
    source = value.get('source_sha256')
    if not isinstance(source, dict):
        raise DecodeError('ABI proof must record the compiled source hashes')
    for name, digest in PINNED_SOURCE_SHA256.items():
        if source.get(name) != digest:
            raise DecodeError('ABI proof was built from a different %s' % name)
    raw_fields = value.get('fields')
    if not isinstance(raw_fields, dict) or set(raw_fields) != set(ABI_FIELDS):
        missing = sorted(set(ABI_FIELDS) - set(raw_fields or {}))
        extra = sorted(set(raw_fields or {}) - set(ABI_FIELDS))
        raise DecodeError('ABI field set mismatch missing=%s extra=%s'
                          % (missing, extra))
    fields, used = [], []
    for name in ABI_FIELDS:
        item = raw_fields[name]
        if not isinstance(item, dict):
            raise DecodeError('ABI field %s must be an object' % name)
        type_name = item.get('type')
        if type_name not in TYPE_SIZES:
            raise DecodeError('ABI field %s has unsupported type %r'
                              % (name, type_name))
        offset = item.get('offset')
        if not isinstance(offset, int) or isinstance(offset, bool):
            raise DecodeError('ABI field %s offset must be an integer' % name)
        size = TYPE_SIZES[type_name]
        if offset < 0 or offset + size > EXPECTED_SIZEOF:
            raise DecodeError('ABI field %s at %d+%d is outside the record'
                              % (name, offset, size))
        if size > 1 and offset % size:
            raise DecodeError('ABI field %s is not naturally aligned' % name)
        fields.append({
            'name': name, 'offset': offset, 'type': type_name,
            'size': size, 'format': TYPE_FORMATS[type_name]})
        used.append((offset, offset + size, name))
    used.sort()
    end = 0
    for start, stop, name in used:
        if start < end:
            raise DecodeError('ABI field %s overlaps a previous field' % name)
        end = stop
    if end > EXPECTED_SIZEOF:
        raise DecodeError('ABI fields exceed sizeof')
    by_name = {item['name']: item for item in fields}
    return {
        'source': str(path), 'sizeof': EXPECTED_SIZEOF,
        'alignof': EXPECTED_ALIGNOF, 'count': EXPECTED_COUNT,
        'symbol': EXPECTED_SYMBOL, 'fields': fields, 'by_name': by_name,
        'array_bytes': EXPECTED_SIZEOF * EXPECTED_COUNT,
        'reason_offset': by_name['reason']['offset'],
        'reason_size': by_name['reason']['size'],
    }


def decode_entry(raw, abi, slot=None):
    """Decode exactly one 184-byte entry; any other length is a hard error."""
    if not isinstance(raw, (bytes, bytearray, memoryview)):
        raise DecodeError('record must be bytes-like')
    raw = bytes(raw)
    if len(raw) != abi['sizeof']:
        raise DecodeError('record is %d bytes, ABI requires %d'
                          % (len(raw), abi['sizeof']))
    values = {}
    for item in abi['fields']:
        values[item['name']] = struct.unpack_from(item['format'], raw,
                                                  item['offset'])[0]
    flags = entry_flags(values)
    return {'slot': slot, 'values': values, 'flags': flags,
            'all_fields_known': not flags}


def entry_flags(values):
    """Scalar-domain guards; a flagged entry is still reported but not valid."""
    flags = []
    for name in POINTER_FIELDS:
        value = values[name]
        if not X86_MIN_POINTER <= value < X86_MAX_POINTER:
            flags.append('bad_pointer:' + name)
    if values['id'] > 0xffff:
        flags.append('id_out_of_u16')
    elif values['id'] < 20000:
        flags.append('id_out_of_npc_range')
    for name in BOOL_FIELDS:
        if values[name] not in (0, 1):
            flags.append('non_bool:' + name)
    if values['direction'] > 3:
        flags.append('invalid_direction')
    if values['drawAxis'] > 3:
        flags.append('invalid_drawAxis')
    if values['drawDirection'] > 4:
        flags.append('invalid_drawDirection')
    if values['reason'] >= len(REASON_NAMES):
        flags.append('invalid_reason')
    return flags


def reason_name(value):
    if 0 <= value < len(REASON_NAMES):
        return REASON_NAMES[value]
    return None


def tick_age(clock, tick):
    """Asynchronous age of a tick against the entry clock; no wrap guessing."""
    if clock >= tick:
        return clock - tick
    return None


def decode_array(raw, abi, expected_game=None, max_slots=None):
    """Decode the whole fixed array and return active-entry rows plus counts."""
    if not isinstance(raw, (bytes, bytearray, memoryview)):
        raise DecodeError('array must be bytes-like')
    raw = bytes(raw)
    if len(raw) != abi['array_bytes']:
        raise DecodeError('array is %d bytes, ABI requires %d'
                          % (len(raw), abi['array_bytes']))
    limit = abi['count'] if max_slots is None else min(int(max_slots), abi['count'])
    rows, stats = [], {
        'slots_scanned': limit, 'inactive': 0, 'active': 0,
        'wrong_scene': 0, 'invalid': 0, 'emitted': 0}
    for slot in range(limit):
        chunk = raw[slot * abi['sizeof']:(slot + 1) * abi['sizeof']]
        entry = decode_entry(chunk, abi, slot)
        values = entry['values']
        if values['active'] != 1:
            stats['inactive'] += 1
            continue
        stats['active'] += 1
        if expected_game is not None and values['game'] != expected_game:
            stats['wrong_scene'] += 1
            entry['flags'].append('wrong_scene')
            continue
        if entry['flags']:
            stats['invalid'] += 1
        stats['emitted'] += 1
        rows.append(entry)
    return rows, stats


def token_for(values):
    """Observer-only identity token; not a real entity lifetime identifier."""
    packed = struct.pack('<IIIII', values['game'] & 0xffffffff,
                         values['entity'] & 0xffffffff,
                         values['sprite'] & 0xffffffff,
                         values['controller'] & 0xffffffff,
                         values['id'] & 0xffffffff)
    import hashlib
    return 'tok_' + hashlib.sha256(packed).hexdigest()[:16]


def public_row(entry, abi, elapsed_s, native=None, native_note=None):
    """Exportable scalars only: no game/entity/sprite/controller addresses."""
    values = entry['values']
    direction = values['direction'] if values['direction'] <= 3 else None
    row = {
        's': round(elapsed_s, 4), 'slot': entry['slot'],
        'tok': token_for(values), 'relation': 'asynchronous_readonly_native_state',
    }
    for name in PUBLIC_FIELDS:
        if name == 'direction':
            row[name] = direction
        elif name == 'reason':
            row[name] = reason_name(values['reason'])
        else:
            row[name] = values[name]
    row['authorityAgeMs'] = tick_age(values['clock'], values['authorityTick'])
    row['nativeAgeMs'] = tick_age(values['clock'], values['nativeTick'])
    row['lastNativeAgeMs'] = tick_age(values['clock'], values['lastNativeClock'])
    row['regionAabb'] = [values['regionMinCol'], values['regionMaxCol'],
                         values['regionMinRow'], values['regionMaxRow']]
    row['native'] = native
    if native_note:
        row['nativeNote'] = native_note
    if entry['flags']:
        row['flags'] = list(entry['flags'])
    return row


def native_pose(raw):
    """Decode the entity+0x338/+0x33C float pair; ``None`` if unusable."""
    if raw is None or len(raw) != 8:
        return None, 'unreadable'
    x, y = struct.unpack('<ff', raw)
    if not (math.isfinite(x) and math.isfinite(y)):
        return None, 'non_finite'
    if not (0.0 <= x < MAP_LIMIT and 0.0 <= y < MAP_LIMIT):
        return None, 'out_of_map'
    return (x, y), None


def pose_jump_ok(previous, current, limit):
    """Reject an implausible one-interval jump instead of trusting it."""
    if previous is None or current is None:
        return True
    return math.hypot(current[0] - previous[0], current[1] - previous[1]) <= limit
