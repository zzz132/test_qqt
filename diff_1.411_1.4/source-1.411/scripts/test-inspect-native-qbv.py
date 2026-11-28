#!/usr/bin/env python3
"""Independent test for scripts/inspect-native-qbv.py.

Two things are checked separately:
  1. The inspector parses all three shipped samples and consumes every byte.
  2. A second, independently written minimal reader (different code, no reuse
     of the inspector's Reader) walks the same layout and must agree on entry
     counts, first/last time and message-id histogram. Agreement of two
     implementations plus exact full consumption is what rules out "the header
     happened to line up".

Negative cases craft modified files (truncated zlib, truncated payload,
version 2, wrong magic, absurd counts) and require an explicit rejection.

Usage:
  python scripts/test-inspect-native-qbv.py --samples <dir with Tutorial*.qbv>
Exit codes: 0 = all checks pass, 1 = failure, 3 = usage problem.
"""
import argparse
import collections
import hashlib
import importlib.util
import json
import os
import struct
import sys
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
checks = 0
failures = 0


def need(condition, label):
    global checks, failures
    checks += 1
    if not condition:
        failures += 1
        print('FAIL %s' % label)


def load_inspector():
    spec = importlib.util.spec_from_file_location('qbv_inspector', ROOT / 'scripts' / 'inspect-native-qbv.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


# --- independent re-implementation of the audited read order --------------
def independent_parse(raw):
    pos = 0

    def take(n):
        nonlocal pos
        if pos + n > len(raw):
            raise ValueError('truncated at %d' % pos)
        chunk = raw[pos:pos + n]
        pos += n
        return chunk

    def u32():
        return struct.unpack('<I', take(4))[0]

    def u16():
        return struct.unpack('<H', take(2))[0]

    magic, version = u32(), u32()
    if magic != 0x71716176 or version != 1:
        raise ValueError('bad magic/version')
    header = [u32() for _ in range(4)]
    ids = []
    lengths = []
    for _ in range(2 + header[3]):
        length = u32()
        ident = u32()
        take(length)
        ids.append(ident)
        lengths.append(length)
    count = u32()
    times = []
    msg_ids = []
    for _ in range(count):
        times.append(u32())
        msg_ids.append(u16())
        blob = u16()
        take(blob)
        take(12)
    if pos != len(raw):
        raise ValueError('leftover %d' % (len(raw) - pos))
    return {'header': header, 'block_ids': ids, 'block_lengths': lengths,
            'count': count, 'times': times, 'ids': msg_ids}


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--samples', type=Path, required=True)
    args = parser.parse_args()
    files = sorted(args.samples.glob('Tutorial*.qbv'))
    need(len(files) == 3, 'three Tutorial samples present')
    if len(files) != 3:
        print('{"checks":%d,"failures":%d}' % (checks, failures))
        return 1

    # Measured independently on 2026-10-30; the test fails if a sample changes.
    expected = {
        'Tutorial1.qbv': {'disk': 37539, 'raw': 108196, 'count': 2169,
                          'sha256': 'd256b7a4770a5a5bd88e30275df76e2ecf9e54930e4a3145b25d31f4ffde10a4',
                          'first_time': 3000, 'last_time': 92953, 'id_4002': 1887},
        'Tutorial2.qbv': {'disk': 30925, 'raw': 91224, 'count': 1819,
                          'sha256': 'e5eaafa5d8f29b72a03b9cb45972a0fe2c3cae51ff92c35a8341c05143159593',
                          'first_time': 2922, 'last_time': 94328, 'id_4002': 1625},
        'Tutorial3.qbv': {'disk': 56144, 'raw': 156229, 'count': 3018,
                          'sha256': '16404ed6d9b210f49f90d0b32c9bc438bf49b3ebd15be3750d247f62f20c9ab7',
                          'first_time': 3000, 'last_time': 131422, 'id_4002': 2662},
    }

    inspector = load_inspector()
    summaries = {}
    for path in files:
        name = path.name
        want = expected[name]
        report = inspector.inspect(path)
        need(report['status'] == 'complete', '%s complete' % name)
        need(report['leftover'] == 0, '%s consumes every byte' % name)
        need(report['disk_bytes'] == want['disk'], '%s disk size' % name)
        need(report['raw_bytes'] == want['raw'], '%s raw size' % name)
        need(report['disk_sha256'] == want['sha256'], '%s sha256' % name)
        need(report['directory_count'] == want['count'], '%s entry count' % name)
        need(len(report['blocks']) == 4, '%s four fixed blocks' % name)
        need([b['second_raw'] for b in report['blocks']] == [4001, 4027, 1066, 1066],
             '%s block ids are 4001/4027/1066/1066' % name)
        entries = report['entries']
        need(entries[0]['timestamp_candidate'] == want['first_time'], '%s first timestamp' % name)
        need(entries[-1]['timestamp_candidate'] == want['last_time'], '%s last timestamp' % name)
        histogram = collections.Counter(entry['field1'] for entry in entries)
        need(histogram[4002] == want['id_4002'], '%s 4002 count' % name)
        max_blob = max(entry['blob_length'] for entry in entries)
        need(all(entry['blob_length'] <= 0xffff for entry in entries),
             '%s entry blobs fit the u16 length field' % name)
        need(max_blob < 4096, '%s largest entry blob stays below one page' % name)
        # Times must be non-decreasing, otherwise the field is not a clock.
        need(all(entries[i]['timestamp_candidate'] <= entries[i + 1]['timestamp_candidate']
                 for i in range(len(entries) - 1)), '%s timestamps are monotonic' % name)

        raw = zlib.decompress(path.read_bytes())
        independent = independent_parse(raw)
        need(independent['count'] == want['count'], '%s independent count' % name)
        need(independent['block_ids'] == [4001, 4027, 1066, 1066],
             '%s independent block ids' % name)
        need(independent['times'][0] == want['first_time'], '%s independent first time' % name)
        need(independent['times'][-1] == want['last_time'], '%s independent last time' % name)
        need(collections.Counter(independent['ids'])[4002] == want['id_4002'],
             '%s independent 4002 count' % name)
        summaries[name] = {
            'disk': report['disk_bytes'], 'raw': report['raw_bytes'],
            'entries': report['directory_count'],
            'first_time': entries[0]['timestamp_candidate'],
            'last_time': entries[-1]['timestamp_candidate'],
            'top_ids': dict(collections.Counter(entry['field1'] for entry in entries).most_common(5)),
            'game_begin': {
                'second_raw': report['blocks'][0]['second_raw'],
                'length': report['blocks'][0]['length'],
                'payload_offset': report['blocks'][0]['payload_offset'],
            },
        }

    # --- negative cases: the inspector must reject, not explain ------------
    sample = files[0]
    disk = sample.read_bytes()
    raw = zlib.decompress(disk)
    workdir = ROOT / 'out' / 'practice-replay' / 'qbv-negative'
    workdir.mkdir(parents=True, exist_ok=True)

    def check_reject(label, data):
        path = workdir / (label + '.qbv')
        path.write_bytes(data)
        report = inspector.inspect(path)
        need(report['status'] == 'rejected', 'reject %s' % label)
        need('error' in report, 'reject %s has a reason' % label)

    check_reject('truncated-zlib', disk[:len(disk) - 20])
    check_reject('trailing-byte', disk + b'\x00')
    check_reject('empty', b'')
    check_reject('oversized', b'\x00' * ((8 << 20) + 1))

    def recompress(payload):
        return zlib.compress(payload, 6)

    check_reject('truncated-raw', recompress(raw[:len(raw) - 4]))
    bad_version = bytearray(raw)
    bad_version[4] = 2
    check_reject('version-2', recompress(bytes(bad_version)))
    bad_magic = bytearray(raw)
    bad_magic[0] = ord('x')
    check_reject('bad-magic', recompress(bytes(bad_magic)))
    bad_count = bytearray(raw)
    # directory count sits right after the four blocks; locate it by parsing.
    parsed = independent_parse(raw)
    need(parsed['count'] > 1, 'sample has a directory')
    offset = len(raw) - sum(20 + 0 for _ in range(0))  # placeholder, real offset below
    # Recompute the directory-count offset from the layout deterministically.
    position = 8 + 16
    for block in range(4):
        length = struct.unpack_from('<I', raw, position)[0]
        position += 8 + length
    need(struct.unpack_from('<I', raw, position)[0] == parsed['count'], 'directory count offset')
    struct.pack_into('<I', bad_count, position, 0x7fffffff)
    check_reject('absurd-count', recompress(bytes(bad_count)))

    # --- zip bomb: output must be refused by the output limit, not by luck ---
    bomb_raw = bytes(32 << 20)
    bomb = zlib.compress(bomb_raw, 9)
    bomb_path = workdir / 'bomb.qbv'
    bomb_path.write_bytes(bomb)
    tight = inspector.inspect_limit(bomb_path, max_compressed=1 << 20, max_raw=1 << 20)
    need(tight['status'] == 'rejected', 'zip bomb rejected under a 1MiB cap')
    need('inflated size exceeds' in tight.get('error', '') or
         'inflated output exceeds' in tight.get('error', ''),
         'zip bomb rejected for inflation, not for truncation')
    need(tight.get('raw_bytes', 0) <= (1 << 20) + 1, 'zip bomb output never exceeded cap+1')
    ratio = len(bomb_raw) // max(1, len(bomb))
    need(ratio > 100, 'bomb ratio is really high (%d:1)' % ratio)
    default_bomb = inspector.inspect(bomb_path)
    need(default_bomb['status'] == 'rejected', 'bomb also rejected at the default cap')
    need(default_bomb.get('raw_bytes', 0) <= (64 << 20) + 1, 'default cap bounded too')

    print(json.dumps({'checks': checks, 'failures': failures, 'samples': summaries},
                     ensure_ascii=False, sort_keys=True))
    return 1 if failures else 0


if __name__ == '__main__':
    sys.exit(main())
