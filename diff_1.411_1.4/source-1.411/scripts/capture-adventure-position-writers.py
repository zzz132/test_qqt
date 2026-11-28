"""Read the bounded position-writer witness without game input or process writes.

The module hash, process creation time and exact client directory are required.
The producer records only this adventure auxiliary's own player. Runtime output
is local investigation evidence; never commit it or upload it with source.
"""
import argparse
from collections import Counter
from datetime import datetime, timezone
import hashlib
import importlib.util
import json
import math
from pathlib import Path
import struct
import subprocess
import time


CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
HEADER = struct.Struct('<8s7I')
RECORD = struct.Struct('<4I6f2I2BHI')
CAPACITY = 512
MAGIC = b'QQTPWIT1'
NAMES = ('sequence', 'clock', 'caller', 'actor_id', 'x', 'y', 'request_x',
         'request_y', 'previous_x', 'previous_y', 'hp', 'pending',
         'state_b7', 'state_b8', 'reserved', 'flags')
SYMBOLS = ('QQT_PositionWitnessV1', 'qqt_aphp_position_calls',
           'qqt_aphp_position_records', 'qqt_aphp_position_lost')
SCHEMA = 'qqt-adventure-position-writers-v1'
MAX_BYTES = 16 * 1024 * 1024


def exact(read, address, length):
    data = read(address, length)
    if data is None or len(data) != length:
        raise RuntimeError('Bounded diagnostic read failed')
    return data


def header(raw):
    magic, schema, width, capacity, version, published, overwritten, lock = HEADER.unpack(raw)
    if (magic, schema, width, capacity) != (MAGIC, 1, RECORD.size, CAPACITY):
        raise ValueError('Unsupported position-witness ABI')
    return dict(version=version, published=published, overwritten=overwritten, lock=lock)


def decode(raw):
    row = dict(zip(NAMES, RECORD.unpack(raw)))
    if (not row['sequence'] or not 0 < row['actor_id'] < 20000 or row['reserved']
            or row['flags'] & ~1 or not all(math.isfinite(row[k]) for k in NAMES[4:10])):
        raise ValueError('Position-witness scalar contract failed')
    if not row['flags'] & 1 and row['hp'] != 0xffffffff:
        raise ValueError('Unread HP must be explicitly marked')
    if not row['flags'] & 1:
        row['hp'] = None
    row['event'] = 'position_request'
    row['distance_px'] = math.hypot(row['request_x'] - row['x'], row['request_y'] - row['y'])
    # The caller is the actual return address, not an inferred network message.
    row['caller_hex'] = '0x%08X' % row['caller']
    return row


class RingReader:
    def __init__(self):
        self.next_sequence = None
        self.previous_published = 0
        self.last_header = None
        self.stats = Counter(polls=0, stable_polls=0, racing_polls=0,
                             records=0, overwritten=0, baseline_omitted=0)

    def poll(self, read, address, cutoff=None):
        self.stats['polls'] += 1
        h1 = header(exact(read, address, HEADER.size))
        if h1['version'] & 1 or h1['lock']:
            self.stats['racing_polls'] += 1
            return []
        one = exact(read, address + HEADER.size, CAPACITY * RECORD.size)
        h2 = header(exact(read, address, HEADER.size))
        two = exact(read, address + HEADER.size, CAPACITY * RECORD.size)
        h3 = header(exact(read, address, HEADER.size))
        if h1 != h2 or h2 != h3 or one != two or h3['version'] & 1 or h3['lock']:
            self.stats['racing_polls'] += 1
            return []
        published = h3['published']
        if published < self.previous_published:
            raise RuntimeError('Position witness reset/wrapped; start a new capture')
        self.previous_published = published
        self.last_header = h3
        self.stats['stable_polls'] += 1
        if self.next_sequence is None:
            self.next_sequence = published + 1
            self.stats['baseline_omitted'] = published
            return []
        first = max(1, published - CAPACITY + 1)
        end = min(published, cutoff) if cutoff is not None else published
        if first > self.next_sequence:
            self.stats['overwritten'] += max(0, min(first, end + 1) - self.next_sequence)
            self.next_sequence = first
        result = []
        while self.next_sequence <= end:
            sequence = self.next_sequence
            offset = (sequence - 1) % CAPACITY * RECORD.size
            row = decode(one[offset:offset + RECORD.size])
            if row['sequence'] != sequence:
                raise RuntimeError('Stable witness slot has the wrong sequence')
            result.append(row)
            self.next_sequence += 1
            self.stats['records'] += 1
        return result


def pinned_layout(root, digest, nm):
    import pefile
    root = root.resolve(strict=True)
    path = (root / 'qqtfeatures.pyd').resolve(strict=True)
    if path.parent != root or hashlib.sha256(path.read_bytes()).hexdigest() != digest:
        raise ValueError('Module pin or directory mismatch')
    raw = path.read_bytes()
    with pefile.PE(data=raw, fast_load=True) as pe:
        if pe.FILE_HEADER.Machine != 0x14c or pe.OPTIONAL_HEADER.Magic != 0x10b:
            raise ValueError('Expected x86 PE32 module')
        base, size = pe.OPTIONAL_HEADER.ImageBase, pe.OPTIONAL_HEADER.SizeOfImage
        output = subprocess.run([str(nm.resolve(strict=True)), '--defined-only', '--demangle', str(path)],
                                check=True, capture_output=True, text=True, timeout=15).stdout
        symbols = {}
        for line in output.splitlines():
            fields = line.split(maxsplit=2)
            if len(fields) != 3:
                continue
            for name in SYMBOLS:
                if fields[2] in (name, '_' + name):
                    if name in symbols:
                        raise ValueError('Duplicate diagnostic symbol')
                    symbols[name] = int(fields[0], 16) - base
        if set(symbols) != set(SYMBOLS):
            raise ValueError('Position-witness symbols are missing')
        for name, rva in symbols.items():
            length = HEADER.size + CAPACITY * RECORD.size if name == SYMBOLS[0] else 4
            sections = [s for s in pe.sections if s.VirtualAddress <= rva
                        and rva + length <= s.VirtualAddress + max(s.Misc_VirtualSize, s.SizeOfRawData)]
            if not 0 < rva < rva + length <= size or len(sections) != 1 or not sections[0].Characteristics & 0x80000000:
                raise ValueError('Witness must fit the module writable section')
        return dict(module=str(path), sha256=digest, image_size=size, symbols=symbols,
                    preferred_base=base, header_prefix=raw[:512],
                    image_base_offset=pe.OPTIONAL_HEADER.get_field_absolute_offset('ImageBase'))


def local_sample(read):
    def get(at, fmt='<I'):
        data = read(at, struct.calcsize(fmt))
        return None if data is None else struct.unpack(fmt, data)[0]
    game = get(0x80724c)
    if not game or get(0x85d97c, '<B') != 0:
        return None
    scene = game + 0x1310
    actor, host, rule = get(scene + 0x3824), get(scene + 0x3830), get(game + 0x4ea4)
    if not actor or not host or actor == host or not rule or get(rule + 8) != 12:
        return None
    if get(scene + 0x37f8) != game or get(actor + 0x3fc) != scene:
        return None
    actor_id = get(actor + 0x328, '<H')
    if actor_id is None or not 0 < actor_id < 20000:
        return None
    stats = get(actor + 0x400)
    hp = get(stats + 0xe0) if stats else None
    row = dict(event='player_sample', clock=get(game + 0x4b48), actor_id=actor_id,
               x=get(actor + 0x338, '<f'), y=get(actor + 0x33c, '<f'),
               previous_x=get(actor + 0x3a8, '<f'), previous_y=get(actor + 0x3ac, '<f'),
               hp=(hp ^ 0x1234) if hp is not None else None,
               pending=get(actor + 0x478), state_b7=get(actor + 0x3b7, '<B'), state_b8=get(actor + 0x3b8, '<B'))
    # Reject a scene transition during the pointer chain rather than joining identities.
    return row if get(0x80724c) == game and get(scene + 0x3824) == actor else None


def main():
    a = argparse.ArgumentParser(description=__doc__)
    a.add_argument('--client-root', type=Path, required=True)
    a.add_argument('--sha256', required=True)
    a.add_argument('--nm', type=Path, required=True)
    a.add_argument('--pid', type=int)
    a.add_argument('--created-filetime', type=int)
    a.add_argument('--seconds', type=float, default=60)
    a.add_argument('--output', type=Path)
    a.add_argument('--inspect', action='store_true')
    args = a.parse_args()
    if not 1 <= args.seconds <= 180:
        a.error('Capture duration must be 1..180 seconds')
    layout = pinned_layout(args.client_root, args.sha256.lower(), args.nm)
    if args.inspect:
        print(json.dumps({k: v for k, v in layout.items() if k != 'header_prefix'}))
        return
    if not args.pid or not args.created_filetime or not args.output:
        a.error('Capture requires pid, created-filetime and a new output file')
    spec = importlib.util.spec_from_file_location('readonly_process', Path(__file__).with_name('diagnose-client-sync.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    process = module.WindowsProcess(args.pid)
    reader = RingReader()
    reason, error, emitted, size = 'duration', None, 0, 0
    start = time.monotonic()
    try:
        root = args.client_root.resolve(strict=True)
        if process.path != root / 'Client.exe' or process.created_filetime != args.created_filetime:
            raise ValueError('Process path or creation time mismatch')
        if hashlib.sha256(process.path.read_bytes()).hexdigest() != CLIENT_SHA:
            raise ValueError('Unsupported Client.exe')
        loaded = [(b, s) for p, b, s in process.modules() if p == root / 'qqtfeatures.pyd']
        if len(loaded) != 1 or loaded[0][1] != layout['image_size']:
            raise ValueError('Pinned module is not loaded')
        base = loaded[0][0]
        prefix = bytearray(exact(process.read, base, 512))
        at = layout['image_base_offset']
        if struct.unpack_from('<I', prefix, at)[0] not in (base, layout['preferred_base']):
            raise ValueError('Unexpected loaded module ImageBase')
        struct.pack_into('<I', prefix, at, layout['preferred_base'])
        if prefix != layout['header_prefix']:
            raise ValueError('Loaded module header differs from the pinned file')
        address = base + layout['symbols'][SYMBOLS[0]]
        # Reject an unsupported/missing ring before creating an output file.
        header(exact(process.read, address, HEADER.size))
        args.output.parent.mkdir(parents=True, exist_ok=True)
        with args.output.open('x', encoding='utf-8') as output:
            def write(row, terminal=False):
                nonlocal size, emitted
                data = json.dumps(row, ensure_ascii=True, allow_nan=False, separators=(',', ':')) + '\n'
                amount = len(data.encode('utf-8'))
                if not terminal and size + amount > MAX_BYTES - 8192:
                    return False
                output.write(data)
                size += amount
                emitted += row.get('event') == 'position_request'
                return True
            write(dict(event='start', schema=SCHEMA, utc=datetime.now(timezone.utc).isoformat(),
                       pid=args.pid, created_filetime=args.created_filetime, pyd_sha256=args.sha256,
                       read_only=True, input_sent=False, record_bytes=RECORD.size,
                       capacity=CAPACITY, poll_ms=20, max_bytes=MAX_BYTES))
            try:
                while time.monotonic() - start < args.seconds:
                    if not process.alive():
                        reason = 'process_exited'
                        break
                    rows = reader.poll(process.read, address)
                    sample = local_sample(process.read)
                    if sample is not None:
                        rows.append(sample)
                    elapsed = time.monotonic() - start
                    if not all(write(dict(row, capture_s=round(elapsed, 6))) for row in rows):
                        reason = 'output_byte_limit'
                        break
                    time.sleep(.02)
                if reason == 'duration':
                    # One fixed cutoff; never extend the capture by chasing new publications.
                    cutoff = header(exact(process.read, address, HEADER.size))['published']
                    deadline = time.monotonic() + .25
                    while reader.next_sequence is not None and reader.next_sequence <= cutoff and time.monotonic() < deadline:
                        if not all(write(dict(row, capture_s=round(time.monotonic() - start, 6)))
                                   for row in reader.poll(process.read, address, cutoff)):
                            reason = 'output_byte_limit'
                            break
                        time.sleep(.005)
                    uncollected = max(0, cutoff + 1 - (reader.next_sequence or cutoff + 1))
                else:
                    cutoff, uncollected = None, None
            except (RuntimeError, ValueError, OSError) as exc:
                reason, error, cutoff, uncollected = 'read_error', str(exc), None, None
            counters = {name: struct.unpack('<I', value)[0] if (value := process.read(base + layout['symbols'][name], 4)) else None
                        for name in SYMBOLS[1:]}
            write(dict(event='end', schema=SCHEMA, reason=reason, error=error,
                       seconds=round(time.monotonic() - start, 6), emitted_records=emitted,
                       reader=dict(reader.stats), last_header=reader.last_header,
                       counters_async=counters, cutoff=cutoff, uncollected_at_cutoff=uncollected), terminal=True)
            output.flush()
        print(json.dumps(dict(output=str(args.output), reason=reason, emitted_records=emitted,
                              uncollected_at_cutoff=uncollected, error=error)))
    finally:
        process.close()


if __name__ == '__main__':
    main()
