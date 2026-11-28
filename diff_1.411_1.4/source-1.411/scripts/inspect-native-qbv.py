#!/usr/bin/env python3
"""Inspect a native QQTang .qbv recording without guessing its layout.

The layout below is not inferred from the samples; it is the exact read order
of the retail loader/disassembled at these addresses in the audited
Client.exe (base 0x400000):

  0x5caca7  parser: fread(8), check dword0 == 0x71716176 ("vaqq"),
            dword1 == 1; fread(0x10) into object+4 (0x5c505b copies exactly
            16 bytes); then two 0x5f2fca blocks; then header u32[3] repeats;
            then fread(4) directory count; then 0x5f2ea3 per entry.
  0x5f2fca  block reader: fread(4) -> +8 (payload length), fread(4) -> +4
            (second dword; see the naming note below), fread(length) -> payload.
  0x5f2ea3  directory entry reader: u32, u16, u16 blobLen, blobLen bytes,
            u32, u32, u32.

File bytes are therefore:
  "vaqq" u32 version
  u32 h0, h1, h2, h3              (16-byte fixed header)
  block  {u32 len, u32 time, len bytes}      x2
  block  {u32 len, u32 time, len bytes}      x h3
  u32 directoryCount
  entry  {u32, u16, u16 blobLen, blob, u32, u32, u32} x directoryCount

Naming note: the block's second dword holds 4001/4027/1066/1066 in the shipped
samples, i.e. values that look like protocol message ids, while a directory
entry's first dword is monotonically increasing (3000..131422) and looks like
milliseconds. No instruction has been captured that reads either field with a
proven meaning, so the report calls them `second_raw` and `timestamp_candidate`
instead of asserting "time" or "msgid".

Anything left after that is reported as unparsed bytes instead of being
explained away, and every read is bounds checked. The script never writes to
the sample and never touches the game.

Usage:
  python scripts/inspect-native-qbv.py <dir-or-file> [...] [--json]
Exit codes: 0 = every file parsed and fully consumed, 2 = parsed with leftover
or rejected, 3 = usage/IO problem.
"""
import argparse
import glob
import hashlib
import json
import os
import struct
import sys
import zlib

MAGIC = 0x71716176  # 'vaqq' little endian
MAX_COMPRESSED = 8 << 20
MAX_RAW = 64 << 20


class Reject(Exception):
    pass


class Reader:
    def __init__(self, data):
        self.data = data
        self.at = 0

    def take(self, count):
        if count < 0 or self.at + count > len(self.data):
            raise Reject('truncated: need %d bytes at 0x%x of %d' % (count, self.at, len(self.data)))
        start = self.at
        self.at += count
        return self.data[start:self.at]

    def u16(self):
        return struct.unpack('<H', self.take(2))[0]

    def u32(self):
        return struct.unpack('<I', self.take(4))[0]

    def left(self):
        return len(self.data) - self.at


def inflate(path, max_compressed=MAX_COMPRESSED, max_raw=MAX_RAW):
    """Bounded inflate.

    The previous version called decompress() without max_length and then
    flush(), which allocates the whole output before any limit is checked - a
    zip bomb would exhaust memory first and be rejected afterwards. Here the
    compressed bytes are read with a hard +1 sentinel, the inflater is asked
    for at most max_raw + 1 bytes, flush() is never called, and eof /
    unconsumed_tail decide the rejection. Peak output is therefore bounded by
    max_raw + 1 no matter what the stream claims.
    """
    with open(path, 'rb') as handle:
        disk = handle.read(max_compressed + 1)
    if not disk:
        raise Reject('empty file')
    if len(disk) > max_compressed:
        raise Reject('compressed size exceeds %d' % max_compressed)
    inflater = zlib.decompressobj()
    raw = inflater.decompress(disk, max_raw + 1)
    if len(raw) > max_raw:
        error = Reject('inflated size exceeds %d' % max_raw)
        error.raw_bytes = len(raw)
        raise error
    if not inflater.eof:
        # Either the output limit was reached or the stream is incomplete.
        if inflater.unconsumed_tail:
            error = Reject('inflated output exceeds %d' % max_raw)
            error.raw_bytes = len(raw)
            raise error
        raise Reject('truncated zlib stream')
    if inflater.unused_data:
        raise Reject('trailing bytes after the zlib stream')
    return disk, raw


def read_block(reader, label):
    offset = reader.at
    length = reader.u32()
    second_raw = reader.u32()
    if length > MAX_RAW:
        raise Reject('%s length %d exceeds %d' % (label, length, MAX_RAW))
    payload_at = reader.at
    payload = reader.take(length)
    return {
        'offset': offset,
        'payload_offset': payload_at,
        'length': length,
        'second_raw': second_raw,
        'payload_sha256': hashlib.sha256(payload).hexdigest(),
        'payload_head': payload[:32].hex(),
    }


def parse(raw):
    reader = Reader(raw)
    magic = reader.u32()
    version = reader.u32()
    if magic != MAGIC:
        raise Reject('magic 0x%08x is not vaqq' % magic)
    if version != 1:
        raise Reject('version %d is not 1' % version)
    header = [reader.u32() for _ in range(4)]
    blocks = [read_block(reader, 'fixed block 1'), read_block(reader, 'fixed block 2')]
    repeat = header[3]
    if repeat > 4096:
        raise Reject('header repeat %d exceeds 4096' % repeat)
    for index in range(repeat):
        blocks.append(read_block(reader, 'repeated block %d' % index))
    directory_count = reader.u32()
    if directory_count > 65536:
        raise Reject('directory count %d exceeds 65536' % directory_count)
    entries = []
    for index in range(directory_count):
        offset = reader.at
        timestamp_candidate = reader.u32()
        second = reader.u16()
        blob_length = reader.u16()
        if blob_length > MAX_RAW:
            raise Reject('entry %d blob %d exceeds %d' % (index, blob_length, MAX_RAW))
        blob_at = reader.at
        blob = reader.take(blob_length)
        entries.append({
            'offset': offset,
            'timestamp_candidate': timestamp_candidate,
            'field1': second,
            'blob_length': blob_length,
            'blob_offset': blob_at,
            'blob_head': blob[:24].hex(),
            'field2': reader.u32(),
            'field3': reader.u32(),
            'field4': reader.u32(),
        })
    leftover = reader.left()
    tail = raw[reader.at:reader.at + 32].hex() if leftover else ''
    return {
        'version': version,
        'header': [hex(value) if value >= 0x10000 else value for value in header],
        'header_raw': header,
        'blocks': blocks,
        'directory_count': directory_count,
        'entries': entries,
        'consumed': reader.at,
        'leftover': leftover,
        'leftover_head': tail,
        'complete': leftover == 0,
    }


def inspect(path, max_compressed=MAX_COMPRESSED, max_raw=MAX_RAW):
    report = {'file': os.path.basename(path), 'path': os.path.abspath(path),
              'max_compressed': max_compressed, 'max_raw': max_raw}
    try:
        disk, raw = inflate(path, max_compressed, max_raw)
        report.update({
            'disk_bytes': len(disk),
            'raw_bytes': len(raw),
            'disk_sha256': hashlib.sha256(disk).hexdigest(),
        })
        report.update(parse(raw))
        report['status'] = 'complete' if report['complete'] else 'leftover'
    except Reject as error:
        report['status'] = 'rejected'
        report['error'] = str(error)
        if getattr(error, 'raw_bytes', None) is not None:
            report['raw_bytes'] = error.raw_bytes
    except (OSError, zlib.error) as error:
        report['status'] = 'rejected'
        report['error'] = '%s: %s' % (type(error).__name__, error)
    return report


def inspect_limit(path, max_compressed, max_raw):
    """Inspection with explicit caps, used to prove the output limit is real."""
    return inspect(path, max_compressed, max_raw)


def expand(paths):
    files = []
    for path in paths:
        if os.path.isdir(path):
            files.extend(sorted(glob.glob(os.path.join(path, '*.qbv'))))
        else:
            files.append(path)
    return files


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('paths', nargs='+')
    parser.add_argument('--json', action='store_true', help='one JSON object per file')
    args = parser.parse_args()
    files = expand(args.paths)
    if not files:
        print('no .qbv files found', file=sys.stderr)
        return 3
    worst = 0
    for path in files:
        report = inspect(path)
        if args.json:
            print(json.dumps(report, ensure_ascii=False, sort_keys=True))
            continue
        print('%s: %s (%d disk / %d raw)' % (
            report['file'], report['status'], report.get('disk_bytes', 0), report.get('raw_bytes', 0)))
        if 'error' in report:
            print('  rejected: %s' % report['error'])
        else:
            print('  header: %s' % report['header'])
            for index, block in enumerate(report['blocks']):
                print('  block %d @0x%x len=%d second_raw=%d payload@0x%x' % (
                    index, block['offset'], block['length'], block['second_raw'],
                    block['payload_offset']))
            print('  directory: %d entries' % report['directory_count'])
            for index, entry in enumerate(report['entries']):
                print('    [%d] @0x%x f0=%d f1=%d blob=%d@0x%x f2=%d f3=%d f4=%d' % (
                    index, entry['offset'], entry['field0'], entry['field1'],
                    entry['blob_length'], entry['blob_offset'], entry['field2'],
                    entry['field3'], entry['field4']))
            print('  consumed %d/%d, leftover %d %s' % (
                report['consumed'], report['raw_bytes'], report['leftover'], report['leftover_head']))
        if report['status'] != 'complete':
            worst = 2
    return worst


if __name__ == '__main__':
    sys.exit(main())
