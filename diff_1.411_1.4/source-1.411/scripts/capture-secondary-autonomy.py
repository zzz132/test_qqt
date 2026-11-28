"""Bounded read-only C5 autonomy diagnostics; no process writes or game input.

Capture: --pid PID --client-root DIR --sha256 HEX --nm NM --output FILE
Inspect the pinned PE/symbol without opening a process: --inspect plus the
same client-root, sha256 and nm. Summarize one or more captures:
--summarize FILE [FILE ...] [--summary-output FILE] [--policy sample-driven].
Capture defaults to legacy-c9; summaries use the recorded policy, with
unlabelled old traces defaulting to legacy-c9 unless explicitly overridden.
Runtime captures are local
QA evidence and must not be committed or uploaded.
"""
import argparse
from collections import Counter
from datetime import datetime, timezone
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import struct
import subprocess
import sys
import time


Q = 1024
CAPACITY = 512
HEADER = struct.Struct('<8I')
RECORD = struct.Struct('<9I6i9I')
HEADER_NAMES = ('published', 'ticks', 'draws', 'entered', 'released', 'blocked',
                'unsupported', 'resets')
NAMES = ('sequence', 'kind', 'id', 'serial', 'game', 'entity', 'sprite',
         'controller', 'tick', 'native_x', 'native_y', 'x', 'y', 'next_x',
         'next_y', 'mode', 'reason', 'direction', 'moving', 'extra_speed',
         'native_tick', 'revision', 'finder_calls', 'mode_changes')
REASONS = ('moving', 'stopped', 'at_target', 'no_path', 'no_target', 'bad_speed',
           'stale', 'clock_gap', 'explicit', 'stop_grace', 'spatial_stop', 'stop_boundary')
SCHEMA = 'qqt-secondary-autonomy-v1'
TOTAL_SIZE = HEADER.size + CAPACITY * RECORD.size
SYMBOL = 'real_turn::autonomyDiagnostics'
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
POLICIES = ('legacy-c9', 'sample-driven')
LEGACY_POLICY = POLICIES[0]
# A normal duration stop can leave records published between the first and
# third header read of the last poll. Freeze one published cutoff and drain
# only that fixed tail. This is a short monotonic budget, not a second capture
# duration; newer publications are counted, never chased.
FINAL_DRAIN_SECONDS = 0.25
FINAL_DRAIN_POLL_SECONDS = 0.005
FINAL_DRAIN_MAX_ATTEMPTS = 32


def utc():
    return datetime.now(timezone.utc).isoformat()


def load_diagnostics():
    spec = importlib.util.spec_from_file_location(
        'readonly_client', Path(__file__).with_name('diagnose-client-sync.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def pinned_layout(root, digest, nm):
    """Use the supplied PE's preferred VA and section bounds, never scan RAM."""
    import pefile
    root = root.resolve(strict=True)
    path = (root / 'qqtfeatures.pyd').resolve(strict=True)
    if path.parent != root:
        raise ValueError('qqtfeatures.pyd must resolve inside the pinned root')
    if hashlib.sha256(path.read_bytes()).hexdigest() != digest:
        raise ValueError('Pinned qqtfeatures.pyd SHA256 mismatch')
    with pefile.PE(str(path), fast_load=True) as pe:
        if pe.FILE_HEADER.Machine != 0x14c or pe.OPTIONAL_HEADER.Magic != 0x10b:
            raise ValueError('Requires an x86 PE32 module')
        image_base = pe.OPTIONAL_HEADER.ImageBase
        image_size = pe.OPTIONAL_HEADER.SizeOfImage
        header_size = min(pe.OPTIONAL_HEADER.SizeOfHeaders, 4096)
        if header_size < 256:
            raise ValueError('PE headers are unexpectedly short')
        header_digest = hashlib.sha256(path.read_bytes()[:header_size]).hexdigest()
        image_base_field = pe.OPTIONAL_HEADER.get_field_absolute_offset('ImageBase')
        symbols = subprocess.run([str(nm.resolve(strict=True)), '--defined-only',
                                  '--demangle', str(path)], check=True,
                                 capture_output=True, text=True, timeout=15).stdout
        matches = [int(m.group(1), 16) for line in symbols.splitlines()
                   if (m := re.fullmatch(r'\s*([0-9a-fA-F]+)\s+[a-zA-Z]\s+'
                                        + re.escape(SYMBOL) + r'\s*', line))]
        if len(matches) != 1:
            raise ValueError('Expected exactly one C5 autonomyDiagnostics symbol')
        bridges = {}
        for name in ('realSecondaryTick', 'realSecondaryReceiveTurn',
                     'realSecondaryPlainAdvance', 'realSecondaryAlignment'):
            found = [int(line.split()[0], 16) - image_base
                     for line in symbols.splitlines() if name in line]
            if len(found) != 1:
                raise ValueError('Expected exactly one bridge symbol: ' + name)
            bridges[name] = found[0]
        rva = matches[0] - image_base
        sections = [section for section in pe.sections
                    if section.VirtualAddress <= rva
                    and rva + TOTAL_SIZE <= section.VirtualAddress
                    + max(section.Misc_VirtualSize, section.SizeOfRawData)]
        if (rva < 0 or rva + TOTAL_SIZE > image_size or len(sections) != 1
                or not sections[0].Characteristics & 0x40000000
                or not sections[0].Characteristics & 0x80000000):
            raise ValueError('Diagnostics must fit a readable/writable PE section')
    return dict(module=str(path), sha256=digest, image_base=image_base,
                image_size=image_size, symbol=SYMBOL, symbol_rva=rva,
                header_probe_bytes=header_size, header_probe_sha256=header_digest,
                image_base_field_offset=image_base_field, bridge_rvas=bridges,
                header_bytes=HEADER.size, record_bytes=RECORD.size,
                capacity=CAPACITY, total_bytes=TOTAL_SIZE, q=Q)


def decode_record(raw):
    row = dict(zip(NAMES, RECORD.unpack(raw)))
    if (not row['sequence'] or row['kind'] not in (0, 1)
            or not 20000 <= row['id'] <= 65535
            or row['mode'] not in (0, 1) or row['moving'] not in (0, 1)
            or row['reason'] >= len(REASONS) or row['direction'] >= 4
            or row['extra_speed'] > 100 * Q
            or not 0 <= row['native_x'] < 1600 * Q
            or not 0 <= row['native_y'] < 1600 * Q):
        raise ValueError('Stable record violates the pinned scalar ABI')
    row['event'] = 'record'
    row['kind_name'] = ('tick', 'draw')[row['kind']]
    row['reason_name'] = REASONS[row['reason']]
    return row


class RingReader:
    """Two copies must match, with matching sequence and publication bounds.

    A sequence is invalidated to zero before reuse by the producer. Merely
    seeing its old sequence in one large read does not prove its body stable.
    Do not advance over an incomplete record: retry it until stable or lost
    to a counted overwrite. Header counters other than published are async.
    A final duration stop may freeze one published cutoff and drain only that
    fixed tail; newer publications are counted as post-cutoff, not chased.
    """
    def __init__(self):
        self.next_sequence = None
        self.previous_published = 0
        self.pending = set()
        self.stats = Counter(polls=0, stable_records=0, overwritten=0,
                             incomplete_attempts=0, incomplete_records=0,
                             incomplete_overwritten=0, invalid_records=0,
                             baseline_omitted=0)
        self.initial_published = None
        self.last_header = None
        self.final_cutoff = None
        self.drain_attempts = 0
        self.drain_elapsed = 0.0
        self.drain_status = None

    def poll(self, read, address, cutoff=None):
        def exact(at, length):
            data = read(at, length)
            if data is None or len(data) != length:
                raise RuntimeError('Bounded diagnostic ReadProcessMemory failed')
            return data
        h1 = HEADER.unpack(exact(address, HEADER.size))
        b1 = exact(address + HEADER.size, CAPACITY * RECORD.size)
        h2 = HEADER.unpack(exact(address, HEADER.size))
        b2 = exact(address + HEADER.size, CAPACITY * RECORD.size)
        h3 = HEADER.unpack(exact(address, HEADER.size))
        if not self.previous_published <= h1[0] <= h2[0] <= h3[0]:
            raise RuntimeError('Published sequence reset/wrap/race; stop this capture')
        self.previous_published = h3[0]
        self.last_header = dict(zip(HEADER_NAMES, h3))
        self.stats['polls'] += 1
        if self.next_sequence is None:
            self.initial_published = h1[0]
            self.next_sequence = max(1, h1[0] - CAPACITY + 1)
            self.stats['baseline_omitted'] = self.next_sequence - 1
        limit = h1[0] if cutoff is None else min(h1[0], cutoff)
        lower = max(1, h3[0] - CAPACITY + 1)
        events = []
        if self.next_sequence < lower:
            # During a frozen final drain, a producer advancing beyond the
            # cutoff is not capture loss; only the frozen window is counted.
            lost_end = lower if cutoff is None else min(lower, cutoff + 1)
            lost = max(0, lost_end - self.next_sequence)
            if lost:
                self.stats['overwritten'] += lost
                expired = {seq for seq in self.pending if seq < lost_end}
                self.stats['incomplete_overwritten'] += len(expired)
                self.pending -= expired
                events.append(dict(event='gap', reason='overwritten',
                                   first_sequence=self.next_sequence,
                                   last_sequence=lost_end - 1, count=lost))
            self.next_sequence = max(self.next_sequence, lower)
        if cutoff is not None:
            # Pending work newer than the fixed window is outside this capture.
            self.pending -= {seq for seq in self.pending if seq > cutoff}
        while self.next_sequence <= limit:
            seq = self.next_sequence
            at = (seq - 1) % CAPACITY * RECORD.size
            first, second = b1[at:at + RECORD.size], b2[at:at + RECORD.size]
            if (first != second or struct.unpack_from('<I', first)[0] != seq
                    or struct.unpack_from('<I', second)[0] != seq):
                self.stats['incomplete_attempts'] += 1
                if seq not in self.pending:
                    self.stats['incomplete_records'] += 1
                self.pending.add(seq)
                break
            try:
                row = decode_record(second)
            except ValueError as error:
                self.stats['invalid_records'] += 1
                events.append(dict(event='gap', reason='invalid_scalar_record',
                                   first_sequence=seq, last_sequence=seq,
                                   count=1, detail=str(error)))
            else:
                events.append(row)
                self.stats['stable_records'] += 1
            self.pending.discard(seq)
            self.next_sequence += 1
        return events

    def freeze(self, read, address):
        """Fix one published cutoff after a normal duration stop.

        Header-only monotonic triple read; it never consumes records. The
        returned h3 includes records published during this read. A later
        publication is outside the capture window and is counted, not chased.
        """
        def exact(at, length):
            data = read(at, length)
            if data is None or len(data) != length:
                raise RuntimeError('Bounded diagnostic ReadProcessMemory failed')
            return data
        h1 = HEADER.unpack(exact(address, HEADER.size))
        h2 = HEADER.unpack(exact(address, HEADER.size))
        h3 = HEADER.unpack(exact(address, HEADER.size))
        if not self.previous_published <= h1[0] <= h2[0] <= h3[0]:
            raise RuntimeError('Published sequence reset/wrap/race; stop this capture')
        self.previous_published = h3[0]
        self.last_header = dict(zip(HEADER_NAMES, h3))
        if self.next_sequence is None:
            self.initial_published = h1[0]
            self.next_sequence = max(1, h1[0] - CAPACITY + 1)
            self.stats['baseline_omitted'] = self.next_sequence - 1
        self.final_cutoff = h3[0]
        return h3[0]

    def drain(self, read, address, cutoff, deadline, sleep=None, stop=None):
        """Consume only the frozen tail up to cutoff within a monotonic cap.

        The cutoff never moves, so a producer that keeps publishing cannot
        extend or restart this drain. `stop` may return stop_requested or
        process_exited before an attempt; a caller-supplied optional deadline
        is honored as well. Read errors, rollback, overwrite, invalid records
        and unresolved instability remain visible in the normal counters. A
        deadline or attempt limit leaves the cursor short, so a caller cannot
        turn a read-but-not-emitted tail into a successful capture.
        """
        if cutoff is None or cutoff < 0:
            raise ValueError('A non-negative final drain cutoff is required')
        if deadline is None:
            raise ValueError('A monotonic final drain deadline is required')
        self.final_cutoff = cutoff
        self.drain_status = None
        start = time.monotonic()
        attempts = 0
        events = []
        sleeper = sleep or time.sleep
        try:
            while True:
                if stop is not None:
                    reason = stop()
                    if reason:
                        self.drain_status = reason
                        break
                # No poll when the frozen tail is already accounted for; an
                # empty or already-complete tail must not read memory again.
                if self.next_sequence is not None and self.next_sequence > cutoff:
                    self.drain_status = 'complete'
                    break
                now = time.monotonic()
                if now >= deadline:
                    self.drain_status = 'deadline'
                    break
                attempts += 1
                events.extend(self.poll(read, address, cutoff=cutoff))
                now = time.monotonic()
                # A poll that crossed the budget is an explicit deadline
                # failure even if it happened to collect the whole tail. The
                # real counters above remain intact for the evidence record.
                if now >= deadline:
                    self.drain_status = 'deadline'
                    break
                if self.next_sequence is not None and self.next_sequence > cutoff:
                    self.drain_status = 'complete'
                    break
                if attempts >= FINAL_DRAIN_MAX_ATTEMPTS:
                    self.drain_status = 'attempt_limit'
                    break
                sleeper(min(FINAL_DRAIN_POLL_SECONDS, max(0.0, deadline - now)))
        except Exception:
            self.drain_status = 'error'
            raise
        finally:
            self.drain_attempts = attempts
            self.drain_elapsed = time.monotonic() - start
        return events

    def summary(self):
        latest = self.previous_published
        next_sequence = self.next_sequence or 1
        if self.final_cutoff is None:
            # Preserve the original formula for old traces and for a capture
            # that stops before its normal duration end.
            uncollected = max(0, latest - next_sequence + 1)
            end_sequence = next_sequence - 1
            published_after_cutoff = 0
        else:
            # Only records at or below the frozen cutoff are this capture's
            # responsibility. Newer publications are explicitly separate.
            uncollected = max(0, min(latest, self.final_cutoff)
                              - next_sequence + 1)
            end_sequence = max(0, min(self.final_cutoff, next_sequence - 1))
            published_after_cutoff = max(0, latest - self.final_cutoff)
        return dict(self.stats, initial_published=self.initial_published,
                    final_published=latest,
                    next_sequence=self.next_sequence,
                    unresolved_incomplete=len(self.pending),
                    uncollected_at_end=uncollected,
                    capture_cutoff=self.final_cutoff,
                    end_sequence=end_sequence,
                    published_after_cutoff=published_after_cutoff,
                    final_drain=dict(status=self.drain_status,
                                     attempts=self.drain_attempts,
                                     seconds=round(self.drain_elapsed, 6)),
                    final_header=self.last_header)


class BoundedOutput:
    def __init__(self, file, max_bytes):
        self.file, self.max_bytes, self.written = file, max_bytes, 0

    def emit(self, row, final=False):
        data = (json.dumps(row, ensure_ascii=False, separators=(',', ':'))
                + '\n').encode('utf-8')
        # Reserve enough space for the final counters even when capture fills.
        if self.written + len(data) > self.max_bytes - (0 if final else 16384):
            return False
        self.file.write(data)
        self.written += len(data)
        return True


def normalized_header_matches(header, base, layout):
    if header is None or len(header) != layout['header_probe_bytes']:
        return False
    offset = layout['image_base_field_offset']
    if offset + 4 > len(header):
        return False
    # Observed Win32 loader behavior: only OptionalHeader.ImageBase changes
    # from the preferred base to the actual ASLR base (PID4852, 2026-11-12).
    # No other header byte is ignored; unexpected values fail closed.
    value = struct.unpack_from('<I', header, offset)[0]
    if value not in (layout['image_base'], base):
        return False
    normalized = bytearray(header)
    struct.pack_into('<I', normalized, offset, layout['image_base'])
    return hashlib.sha256(normalized).hexdigest() == layout['header_probe_sha256']


def relocate_executable(expected, rva, relocations, delta):
    result, count = bytearray(expected), 0
    for kind, at in relocations:
        if rva <= at < rva + len(result):
            if kind != 3 or at + 4 > rva + len(result):
                raise ValueError('Unsupported executable-section relocation')
            old = struct.unpack_from('<I', result, at - rva)[0]
            struct.pack_into('<I', result, at - rva, (old + delta) & 0xffffffff)
            count += 1
    return result, count


def verify_runtime_code(read, base, layout):
    """Compare every initialized executable byte, applying exact HIGHLOW relocs.

    Only pinned module code sections are read, bounded to 16MiB total. Code
    bytes are compared in memory and never exported as a dump or payload.
    """
    import pefile
    raw = Path(layout['module']).read_bytes()
    if hashlib.sha256(raw).hexdigest() != layout['sha256']:
        raise ValueError('Pinned module changed before runtime code validation')
    result, total = [], 0
    delta = base - layout['image_base']
    with pefile.PE(data=raw) as pe:
        relocations = [(entry.type, entry.rva)
                       for block in getattr(pe, 'DIRECTORY_ENTRY_BASERELOC', [])
                       for entry in block.entries if entry.type]
        if delta and not relocations:
            raise ValueError('Relocated PE has no relocation evidence')
        for section in pe.sections:
            if not section.Characteristics & 0x20000000:
                continue
            length = min(section.Misc_VirtualSize, section.SizeOfRawData)
            if not length:
                continue
            total += length
            if total > 16 * 1024 * 1024:
                raise ValueError('Pinned executable sections exceed 16MiB bound')
            rva = section.VirtualAddress
            expected = pe.get_data(rva, length)
            if len(expected) != length:
                raise ValueError('Truncated pinned executable section')
            expected, count = relocate_executable(expected, rva, relocations, delta)
            actual = read(base + rva, length)
            if actual is None or actual != expected:
                raise ValueError('Runtime executable section differs from pinned relocated PE: '
                                 + section.Name.rstrip(b'\0').decode('ascii', errors='replace'))
            result.append(dict(section=section.Name.rstrip(b'\0').decode('ascii'),
                               rva=rva, bytes=length, highlow_relocations=count,
                               runtime_sha256=hashlib.sha256(actual).hexdigest()))
    if not result:
        raise ValueError('No executable-section identity proof')
    return result


def native_binding(root, modules, read, module_base, layout):
    """Bind all four installed native callsites to the pinned relocated code."""
    import pefile
    client = (root / 'Client.exe').resolve(strict=True)
    data = client.read_bytes()
    if hashlib.sha256(data).hexdigest() != CLIENT_SHA:
        raise ValueError('Runtime binding requires the instruction-verified Client.exe SHA256')
    matches = [(base, size) for path, base, size in modules if path == client]
    if len(matches) != 1:
        raise ValueError('Runtime binding requires exactly the pinned Client module')
    base, size = matches[0]
    with pefile.PE(data=data, fast_load=True) as pe:
        header_size = min(pe.OPTIONAL_HEADER.SizeOfHeaders, 4096)
        if (pe.FILE_HEADER.Machine != 0x14c
                or pe.OPTIONAL_HEADER.ImageBase != 0x400000
                or pe.OPTIONAL_HEADER.SizeOfImage != size
                or read(base, header_size) != data[:header_size]):
            raise ValueError('Runtime Client PE identity mismatch')
    hooks = []
    for address, bridge in ((0x5d0a54, 'realSecondaryReceiveTurn'),
                            (0x5abfb7, 'realSecondaryTick'),
                            (0x5d0a5b, 'realSecondaryPlainAdvance'),
                            (0x5d09ed, 'realSecondaryAlignment')):
        call = base + address - 0x400000
        code = read(call, 5)
        target = ((call + 5 + struct.unpack_from('<i', code, 1)[0]) & 0xffffffff
                  if code is not None and len(code) == 5 and code[0] == 0xe8 else None)
        expected = module_base + layout['bridge_rvas'][bridge]
        if target != expected:
            raise ValueError('Installed native callsite does not target pinned bridge: ' + bridge)
        hooks.append(dict(native_rva=address - 0x400000, bridge=bridge,
                          module_target_rva=layout['bridge_rvas'][bridge]))
    return base + 0x80724c - 0x400000, hooks


def read_context(read, current_game_address, record):
    """Small allowlisted fields, independently guarded; never a callback sample.

    Both identity/membership/clock guards and scalar copies must match. This
    still cannot establish native callback provenance or synchronize with the
    earlier diagnostic record, and the output states that explicitly.
    """
    event = dict(event='context', record_sequence=record['sequence'],
                 record_tick=record['tick'], id=record['id'],
                 relation='asynchronous_after_diagnostic_record',
                 status='identity_changed_or_unreadable')

    def exact(address, size):
        if address < 0x10000 or address + size > 0x100000000 or size > 1024:
            raise ValueError('Context address outside allowlisted x86 field bounds')
        data = read(address, size)
        if data is None or len(data) != size:
            raise ValueError('Context field unreadable')
        return data

    def uint(address):
        return struct.unpack('<I', exact(address, 4))[0]

    def guard():
        game, entity, sprite, controller = (record[name] for name in
                                              ('game', 'entity', 'sprite', 'controller'))
        if (uint(current_game_address) != game or uint(controller + 4) != entity
                or uint(entity + 0x31c) != sprite
                or struct.unpack('<H', exact(entity + 0x328, 2))[0] != record['id']):
            raise ValueError('Context identity changed')
        stats = uint(entity + 0x400)
        health = struct.unpack('<i', exact(stats + 0xe0, 4))[0]
        if (health ^ 0x1234) <= 0:
            raise ValueError('Context entity no longer alive')
        begin, end = struct.unpack('<II', exact(game + 0x264c, 8))
        if not begin or end < begin or not 4 <= end - begin <= 1024 or (end - begin) % 4:
            raise ValueError('Context membership list invalid')
        membership = exact(begin, end - begin)
        if entity not in struct.unpack('<' + 'I' * ((end - begin) // 4), membership):
            raise ValueError('Context entity not in current scene')
        return (game, sprite, stats, health, begin, end, membership,
                uint(game + 0x4b48), uint(controller + 0x3c))

    def scalars():
        entity, controller = record['entity'], record['controller']
        return (exact(controller + 0x1c, 4), exact(controller + 0x20, 1),
                exact(controller + 0x44, 4), exact(entity + 0x338, 8),
                exact(controller + 0x14, 4))

    try:
        before = guard()
        first, second = scalars(), scalars()
        after = guard()
        if first != second or before != after:
            event['status'] = 'unstable_context'
            return event
        clock, serial = after[-2:]
        age = (clock - record['tick']) & 0xffffffff
        if age > 250:
            event['status'] = 'diagnostic_record_not_current'
            return event
        moving = struct.unpack('<i', second[0])[0]
        heading = second[1][0]
        native44 = struct.unpack('<i', second[2])[0]
        x, y = struct.unpack('<ff', second[3])
        queue_count = struct.unpack('<I', second[4])[0]
        if heading >= 4 or moving not in (0, 1) or not (0 <= x < 1600 and 0 <= y < 1600):
            event['status'] = 'invalid_context_scalar'
            return event
        event.update(status='sampled_async', context_game_tick=clock,
                     context_age_ms=age, context_serial=serial,
                     context_native_heading=heading, context_moving=moving,
                     context_native44=native44,
                     context_queue_count=queue_count,
                     context_native_x=x, context_native_y=y,
                     context_native_bits=struct.unpack('<II', second[3]),
                     diagnostic_direction=record['direction'],
                     diagnostic_mode=record['mode'])
        return event
    except (ValueError, struct.error):
        return event


def read_target_context(read, current_game_address, record):
    """Optional async local target/HP and an explicitly rectangular NPC region.

    HP is the pinned Client5aa8e8..5aa90e getter's stats+e0 XOR1234 field;
    this does not classify animations, cast state, or every native AI rule.
    """
    event = dict(event='target_context', record_sequence=record['sequence'],
                 record_tick=record['tick'], id=record['id'],
                 relation='asynchronous_after_diagnostic_record',
                 status='identity_changed_or_unreadable')

    def exact(at, size):
        if at < 0x10000 or at + size > 0x100000000 or not 0 < size <= 1024:
            raise ValueError('Target context field bound')
        data = read(at, size)
        if data is None or len(data) != size:
            raise ValueError('Target context field unreadable')
        return data

    def uint(at):
        return struct.unpack('<I', exact(at, 4))[0]

    def snapshot():
        game = record['game']
        if uint(current_game_address) != game:
            raise ValueError('Target context scene changed')
        clock, player = uint(game + 0x4b48), uint(game + 0x4b34)
        stats, sprite = uint(player + 0x400), uint(player + 0x31c)
        world, health = exact(player + 0x338, 8), exact(stats + 0xe0, 4)
        header = exact(record['entity'] + 0x91c, 16)
        _, begin, end, capacity = struct.unpack('<4I', header)
        if not begin or not begin < end <= capacity or (end - begin) % 3 or end - begin > 1024:
            raise ValueError('Target context polygon unavailable/beyond bound')
        points = exact(begin, end - begin)
        return clock, player, stats, sprite, world, health, header, points

    try:
        if read_context(read, current_game_address, record)['status'] != 'sampled_async':
            return event
        first, second = snapshot(), snapshot()
        final = read_context(read, current_game_address, record)
        if first != second or final.get('context_game_tick') != second[0]:
            event['status'] = 'unstable_target_context'
            return event
        clock, _, _, _, world, health, _, points = second
        x, y = struct.unpack('<ff', world)
        hp = struct.unpack('<i', health)[0] ^ 0x1234
        if not (0 <= x < 1600 and 0 <= y < 1600 and 0 <= hp <= 1000000):
            event['status'] = 'invalid_target_scalar'
            return event
        point = [int(x) // 40, int(y) // 40]
        nodes = [tuple(points[i:i + 2]) for i in range(0, len(points), 3)]
        contains, bounds = None, None
        if len(nodes) == 4:
            lo_x, hi_x = min(p[0] for p in nodes), max(p[0] for p in nodes)
            lo_y, hi_y = min(p[1] for p in nodes), max(p[1] for p in nodes)
            rectangle = {(lo_x, lo_y), (hi_x, lo_y), (hi_x, hi_y), (lo_x, hi_y)}
            axis_edges = all(a[0] == b[0] or a[1] == b[1]
                             for a, b in zip(nodes, nodes[1:] + nodes[:1]))
            if set(nodes) == rectangle and len(rectangle) == 4 and axis_edges:
                bounds = [lo_x, lo_y, hi_x, hi_y]
                contains = lo_x <= point[0] <= hi_x and lo_y <= point[1] <= hi_y
        event.update(status='sampled_async', context_game_tick=clock,
                     context_age_ms=(clock - record['tick']) & 0xffffffff,
                     target_xy=[x, y], target_grid=point, target_health=hp,
                     target_hp_positive=hp > 0, target_region_contains=contains,
                     region_bounds=bounds, region_node_count=len(nodes),
                     region_source='entity+0x91c',
                     region_classification='axis_aligned_rectangle' if bounds else 'unclassified')
        return event
    except (ValueError, struct.error):
        return event


def capture(args, layout):
    diag = load_diagnostics()
    process = diag.WindowsProcess(args.pid)
    try:
        root = args.client_root.resolve(strict=True)
        expected_client = (root / 'Client.exe').resolve(strict=True)
        if expected_client.parent != root or process.path != expected_client:
            raise ValueError('PID must be Client.exe in the exact pinned directory')
        created = process.created_filetime
        if getattr(args, 'created_filetime', None) is not None and args.created_filetime != created:
            raise ValueError('Selected Client process creation identity changed')
        loaded = process.modules()
        modules = [(p, b, s) for p, b, s in loaded
                   if p == Path(layout['module'])]
        if len(modules) != 1:
            raise ValueError('Exactly the pinned qqtfeatures.pyd must be loaded')
        _, base, size = modules[0]
        if size != layout['image_size']:
            raise ValueError('Loaded module SizeOfImage does not match the pinned PE')
        runtime_header = process.read(base, layout['header_probe_bytes'])
        if not normalized_header_matches(runtime_header, base, layout):
            raise ValueError('Loaded PE headers do not match the pinned on-disk module')
        code_proof = verify_runtime_code(process.read, base, layout)
        # Check the digest again after enumerating the actual loaded path.
        if hashlib.sha256(Path(layout['module']).read_bytes()).hexdigest() != args.sha256:
            raise ValueError('Module changed while binding')
        address = base + layout['symbol_rva']
        if address < 0x10000 or address + TOTAL_SIZE > 0x100000000:
            raise ValueError('Diagnostic address is outside x86 address space')
        game_address, hook_proof = native_binding(root, loaded, process.read, base, layout)
        args.output.parent.mkdir(parents=True, exist_ok=True)
        reader = RingReader()
        begin, next_header, next_context = time.monotonic(), 0.0, 0.0
        stopped, failure, emitted_records = 'duration_reached', None, 0
        with args.output.open('xb') as raw:
            out = BoundedOutput(raw, args.max_bytes)
            out.emit(dict(event='start', schema=SCHEMA, utc=utc(), pid=args.pid,
                          process_created_filetime=created,
                          policy=args.policy,
                          executable=str(process.path), client_root=str(root),
                          layout=layout, module_base=base,
                          seconds=args.seconds, interval=args.interval,
                          max_bytes=args.max_bytes, max_records=args.max_records,
                          optional_async_context=args.context,
                          context_queue_count_relation='asynchronous_controller_scalar_not_same_callback' if args.context else None,
                          optional_target_context=args.target_context,
                          context_client_sha256=CLIENT_SHA if args.context else None,
                          native_client_sha256=CLIENT_SHA,
                          runtime_executable_sections=code_proof, installed_hook_proof=hook_proof,
                          header_policy='only_preferred_or_actual_ImageBase_normalized; all_other_bytes_exact',
                          access_mask=diag.READ_ACCESS,
                          stability='two_equal_record_copies_and_publication_window',
                          final_drain_policy=(
                              'duration_reached_only; frozen_published_cutoff; '
                              'same_copy_seq_window_checks; monotonic_cap_s=%.2f; '
                              'stop_exit_budget_aware' % FINAL_DRAIN_SECONDS),
                          limitation='Native reference is truncated to Q10; exact threshold near 30px is indeterminate. No callback source/host heading is recorded.'))
            try:
                while time.monotonic() - begin < args.seconds:
                    stop_file = getattr(args, 'stop_file', None)
                    if stop_file and stop_file.is_file():
                        stopped = 'stop_requested'
                        break
                    if not process.alive():
                        stopped = 'process_exited'
                        break
                    events = reader.poll(process.read, address)
                    for event in events:
                        event['capture_s'] = round(time.monotonic() - begin, 6)
                        if not out.emit(event):
                            stopped = 'output_byte_limit'
                            break
                        if event['event'] == 'record':
                            emitted_records += 1
                            if emitted_records >= args.max_records:
                                stopped = 'output_record_limit'
                                break
                    if stopped != 'duration_reached':
                        break
                    elapsed = time.monotonic() - begin
                    if args.context and elapsed >= next_context:
                        identities = set()
                        for event in reversed(events):
                            if event['event'] != 'record':
                                continue
                            identity = tuple(event[key] for key in ('game', 'entity', 'controller', 'id'))
                            if identity in identities:
                                continue
                            identities.add(identity)
                            context = read_context(process.read, game_address, event)
                            context['capture_s'] = round(time.monotonic() - begin, 6)
                            if not out.emit(context):
                                stopped = 'output_byte_limit'
                                break
                            if args.target_context:
                                target = read_target_context(process.read, game_address, event)
                                target['capture_s'] = round(time.monotonic() - begin, 6)
                                if not out.emit(target):
                                    stopped = 'output_byte_limit'
                                    break
                            if len(identities) >= 8:
                                break
                        next_context = elapsed + .1
                    if stopped != 'duration_reached':
                        break
                    if elapsed >= next_header:
                        if not out.emit(dict(event='header', capture_s=round(elapsed, 6),
                                             non_atomic_counters=reader.last_header,
                                             reader=reader.summary())):
                            stopped = 'output_byte_limit'
                            break
                        raw.flush()
                        next_header = elapsed + 1
                    remaining = args.seconds - (time.monotonic() - begin)
                    if remaining > 0:
                        time.sleep(min(args.interval, remaining))
            except KeyboardInterrupt:
                stopped = 'operator_stopped'
            except Exception as error:
                stopped, failure = 'collector_error', error
            budget = getattr(args, 'final_drain_seconds', FINAL_DRAIN_SECONDS)
            try:
                budget = float(budget)
            except (TypeError, ValueError):
                budget = FINAL_DRAIN_SECONDS
            if not 0 < budget <= FINAL_DRAIN_SECONDS:
                budget = FINAL_DRAIN_SECONDS
            drain = dict(budget_s=round(budget, 6), cutoff=None, status=None,
                         attempts=0, seconds=0.0, freeze_seconds=0.0,
                         emitted_records=0, published_after_cutoff=0)
            stop_file = getattr(args, 'stop_file', None)
            hard_deadline = getattr(args, 'deadline_monotonic', None)
            if stopped == 'duration_reached':
                # Establish the absolute finalization deadline before any
                # cutoff freeze or tail read. It is min(now + short budget,
                # optional harness hard deadline), never reset, and includes
                # the freeze. Existing stop/exit/expiry prevents every read.
                drain_start = time.monotonic()
                deadline = drain_start + budget
                if hard_deadline is not None:
                    deadline = min(deadline, hard_deadline)
                try:
                    if stop_file and stop_file.is_file():
                        stopped = 'stop_requested'
                        drain['status'] = 'stop_requested'
                    elif not process.alive():
                        stopped = 'process_exited'
                        drain['status'] = 'process_exited'
                    elif time.monotonic() >= deadline:
                        stopped = 'final_drain_deadline'
                        drain['status'] = 'deadline'
                    else:
                        freeze_start = time.monotonic()
                        cutoff = reader.freeze(process.read, address)
                        drain['freeze_seconds'] = round(
                            time.monotonic() - freeze_start, 6)
                        drain['cutoff'] = cutoff
                        # The same deadline check after freeze catches a slow
                        # cutoff read; no tail poll starts from an expired
                        # budget.
                        if stop_file and stop_file.is_file():
                            stopped = 'stop_requested'
                            drain['status'] = 'stop_requested'
                        elif not process.alive():
                            stopped = 'process_exited'
                            drain['status'] = 'process_exited'
                        elif time.monotonic() >= deadline:
                            stopped = 'final_drain_deadline'
                            drain['status'] = 'deadline'
                        else:
                            def stop_reason():
                                if stop_file and stop_file.is_file():
                                    return 'stop_requested'
                                if not process.alive():
                                    return 'process_exited'
                                if (hard_deadline is not None
                                        and time.monotonic() >= hard_deadline):
                                    return 'deadline'
                                return None

                            events = reader.drain(process.read, address, cutoff,
                                                  deadline, stop=stop_reason)
                            drain.update(status=reader.drain_status,
                                         attempts=reader.drain_attempts,
                                         published_after_cutoff=max(
                                             0, reader.previous_published - cutoff))
                            for event in events:
                                event['capture_s'] = round(time.monotonic() - begin, 6)
                                event['final_drain'] = True
                                if not out.emit(event):
                                    stopped = 'output_byte_limit'
                                    break
                                if event['event'] == 'record':
                                    emitted_records += 1
                                    drain['emitted_records'] += 1
                                    if emitted_records >= args.max_records:
                                        stopped = 'output_record_limit'
                                        break
                            if stopped == 'duration_reached':
                                status = reader.drain_status
                                if status != 'complete':
                                    if status in ('stop_requested', 'process_exited'):
                                        stopped = status
                                    elif status == 'deadline':
                                        stopped = 'final_drain_deadline'
                                    elif status == 'attempt_limit':
                                        stopped = 'final_drain_attempt_limit'
                                    else:
                                        stopped = 'final_drain_incomplete'
                except Exception as error:
                    stopped, failure = 'final_drain_error', error
                    drain.update(status='error',
                                 attempts=reader.drain_attempts,
                                 error_type=type(error).__name__,
                                 detail=str(error))
                    if not drain.get('freeze_seconds'):
                        drain['freeze_seconds'] = round(
                            time.monotonic() - drain_start, 6)
                    if drain['cutoff'] is not None:
                        drain['published_after_cutoff'] = max(
                            0, reader.previous_published - drain['cutoff'])
                drain['seconds'] = round(time.monotonic() - drain_start, 6)
            end = dict(event='end', schema=SCHEMA, utc=utc(), reason=stopped,
                       seconds=round(time.monotonic() - begin, 6),
                       emitted_records=emitted_records, final_drain=drain,
                       reader=reader.summary())
            if failure:
                end.update(error_type=type(failure).__name__, detail=str(failure))
            if not out.emit(end, final=True):
                raise RuntimeError('Reserved final summary space exhausted')
        print(json.dumps(dict(output=str(args.output.resolve()), **end),
                         ensure_ascii=False))
        if failure:
            raise RuntimeError(str(failure)) from failure
    finally:
        process.close()


def band(row):
    """Conservative exact integer interval for the truncated native reference."""
    delta = [row['native_x'] - row['x'], row['native_y'] - row['y']]
    minimum = sum((value if value >= 0 else -value - 1) ** 2 for value in delta)
    maximum = sum((value + 1 if value >= 0 else -value) ** 2 for value in delta)
    radius = (30 * Q) ** 2
    return 'within' if maximum <= radius else 'outside' if minimum > radius else 'boundary'


def analyze_file(path, policy=None):
    if policy is not None and policy not in POLICIES:
        raise ValueError('Unsupported analysis policy: ' + str(policy))
    selected_policy, recorded_policy, policy_source = policy or LEGACY_POLICY, None, 'override' if policy else 'legacy_default'
    counts, reasons, violations, examples = Counter(), Counter(), Counter(), []
    last, last_draw, start, end = {}, {}, None, None
    expected_sequence = None
    stop_start, grace_seen = {}, set()
    gaps = 0
    with path.open(encoding='utf-8') as file:
        for number, line in enumerate(file, 1):
            try:
                row = json.loads(line)
            except (ValueError, TypeError):
                raise ValueError(f'{path}:{number}: invalid/incomplete JSONL') from None
            event = row.get('event')
            if event == 'start':
                if start is not None or row.get('schema') != SCHEMA:
                    raise ValueError(f'{path}:{number}: invalid/duplicate start schema')
                start = row
                recorded_policy = row.get('policy')
                if 'policy' in row and recorded_policy not in POLICIES:
                    raise ValueError(f'{path}:{number}: unsupported recorded policy')
                if policy is None:
                    selected_policy = recorded_policy or LEGACY_POLICY
                    policy_source = 'metadata' if recorded_policy else 'legacy_default'
            elif event == 'end':
                if end is not None or row.get('schema') != SCHEMA:
                    raise ValueError(f'{path}:{number}: invalid/duplicate end schema')
                end = row
            elif event == 'gap':
                gaps += row.get('count', 0)
                last.clear()
                last_draw.clear()
                stop_start.clear()
                grace_seen.clear()
                expected_sequence = None
            elif event == 'context':
                counts['async_context_attempts'] += 1
                if row.get('status') == 'sampled_async':
                    counts['async_context_samples'] += 1
                    if row['context_native_heading'] != row['diagnostic_direction']:
                        counts['async_conflicting_heading_samples'] += 1
            elif event == 'target_context':
                counts['async_target_context_attempts'] += 1
                if row.get('status') == 'sampled_async':
                    counts['async_target_context_samples'] += 1
                    counts['async_target_hp_positive' if row['target_hp_positive'] else 'async_target_zero_hp'] += 1
                    if row.get('target_region_contains') is not None:
                        counts['async_target_inside_region' if row['target_region_contains'] else 'async_target_outside_region'] += 1
            elif event == 'record':
                if start is None or end is not None:
                    raise ValueError(f'{path}:{number}: record outside capture')
                # Validate imported scalar evidence as strictly as live records.
                decode_record(RECORD.pack(*(row[name] for name in NAMES)))
                if expected_sequence is not None and row['sequence'] != expected_sequence:
                    gaps += max(1, row['sequence'] - expected_sequence)
                    last.clear()
                    last_draw.clear()
                    stop_start.clear()
                    grace_seen.clear()
                expected_sequence = row['sequence'] + 1
                counts['records'] += 1
                kind, reason = ('tick', 'draw')[row['kind']], REASONS[row['reason']]
                counts[kind + '_records'] += 1
                reasons[kind + ':' + reason] += 1
                region = band(row)
                counts[region + '_records'] += 1
                if kind == 'draw' and row['moving']:
                    counts[region + '_moving_draws'] += 1
                sample_outside = (selected_policy == 'sample-driven' and region == 'outside'
                                  and row['moving'] and not row['mode'])
                if sample_outside:
                    counts['sample_driven_outside_mode0_records'] += 1
                    counts['sample_driven_outside_mode0_' + kind + '_records'] += 1
                if (region != 'boundary' and bool(row['mode']) != (region == 'outside')
                        and not sample_outside):
                    violations['mode_band_mismatch'] += 1
                    if len(examples) < 8:
                        examples.append(dict(check='mode_band_mismatch', sequence=row['sequence'],
                                             id=row['id'], kind=kind, band=region,
                                             mode=row['mode'], tick=row['tick']))
                identity = tuple(row[name] for name in ('game', 'entity', 'sprite', 'controller', 'id'))
                prior_record = last.get(identity)
                if not row['moving']:
                    counts['native_stopped_' + kind + '_records'] += 1
                    if row['mode']:
                        counts['native_stopped_correction_' + kind + '_records'] += 1
                if row['moving'] or row['reason'] == 8:
                    stop_start.pop(identity, None)
                    grace_seen.discard(identity)
                else:
                    if identity not in stop_start:
                        stop_start[identity] = row['tick'] if prior_record and prior_record['moving'] else None
                    if prior_record and not prior_record['moving'] and row['serial'] != prior_record['serial']:
                        counts['native_stopped_serial_change_records'] += 1
                if row['reason'] == 9:
                    grace_seen.add(identity)
                    counts['stop_grace_' + kind + '_records'] += 1
                    if row['moving'] or row['mode'] or row['extra_speed']:
                        violations['stop_grace_invalid_flags'] += 1
                        if len(examples) < 8:
                            examples.append(dict(check='stop_grace_invalid_flags', sequence=row['sequence'],
                                                 moving=row['moving'], mode=row['mode'], extra_speed=row['extra_speed']))
                elif row['reason'] in (10, 11):
                    counts[reason + '_' + kind + '_records'] += 1
                    if row['moving'] or row['mode']:
                        violations['spatial_stop_invalid_flags'] += 1
                        if len(examples) < 8:
                            examples.append(dict(check='spatial_stop_invalid_flags', sequence=row['sequence'],
                                                 reason=reason, moving=row['moving'], mode=row['mode']))
                if kind == 'draw':
                    previous_draw = last_draw.get(identity)
                    if previous_draw is not None:
                        draw_dt = (row['tick'] - previous_draw['tick']) & 0xffffffff
                        if 0 < draw_dt < 0x80000000:
                            counts['draw_motion_pairs'] += 1
                            if row['moving'] and (row['x'], row['y']) == (previous_draw['x'], previous_draw['y']):
                                counts['stationary_moving_draws'] += 1
                                counts['stationary_moving_draw_reason:' + reason] += 1
                            if not row['moving'] and not previous_draw['moving']:
                                distance = abs(row['x'] - previous_draw['x']) + abs(row['y'] - previous_draw['y'])
                                if distance:
                                    counts['native_stopped_private_motion_draw_pairs'] += 1
                                    if row['reason'] == 9 or previous_draw['reason'] == 9:
                                        counts['stop_grace_private_motion_draw_pairs'] += 1
                                        counts['stop_grace_private_travel_q_l1'] += distance
                                    if row['reason'] in (10, 11) or previous_draw['reason'] in (10, 11):
                                        counts['spatial_stop_private_motion_draw_pairs'] += 1
                                        counts['spatial_stop_private_travel_q_l1'] += distance
                                elif row['reason'] == previous_draw['reason'] == 11:
                                    counts['stop_boundary_frozen_draw_pairs'] += 1
                                    counts['stop_boundary_frozen_observed_ms'] += draw_dt
                                elif (row['reason'] == previous_draw['reason'] == 1 and
                                      identity in grace_seen and stop_start.get(identity) is not None and
                                      32 <= ((previous_draw['tick'] - stop_start[identity]) & 0xffffffff) < 0x80000000):
                                    counts['post_grace_deadline_frozen_draw_pairs'] += 1
                                    counts['post_grace_deadline_frozen_observed_ms'] += draw_dt
                    last_draw[identity] = row
                previous = last.get(identity)
                if previous is not None:
                    dt = (row['tick'] - previous['tick']) & 0xffffffff
                    reset = (dt > 0x7fffffff or row['reason'] == 8
                             or row['finder_calls'] < previous['finder_calls']
                             or row['mode_changes'] < previous['mode_changes'])
                    if not reset:
                        if row['mode'] != previous['mode']:
                            counts['correction_entries' if row['mode'] else 'correction_releases'] += 1
                        counts['finder_calls_observed'] += row['finder_calls'] - previous['finder_calls']
                        if not previous['moving'] and not row['moving'] and dt > 0:
                            counts['native_stopped_pairs'] += 1
                            counts['native_stopped_ms_observed'] += dt
                        if (previous['reason'] == 1 and row['reason'] == 1
                                and not previous['moving'] and not row['moving'] and dt > 0):
                            counts['stopped_pairs'] += 1
                            counts['stopped_ms_observed'] += dt
                            if (row['x'], row['y']) != (previous['x'], previous['y']):
                                violations['stopped_position_changed'] += 1
                        if (region == 'within' and band(previous) == 'within'
                                and previous['moving'] and row['moving'] and dt > 0):
                            counts['within_motion_pairs'] += 1
                            if row['serial'] != previous['serial']:
                                counts['within_serial_change_pairs'] += 1
                last[identity] = row
    problems = []
    if start is None:
        problems.append('missing_start')
    if end is None:
        problems.append('missing_end')
    else:
        reader = end.get('reader', {})
        if end.get('reason') not in ('duration_reached', 'operator_stopped'):
            problems.append('capture_ended_' + str(end.get('reason')))
        for key in ('overwritten', 'invalid_records', 'unresolved_incomplete', 'uncollected_at_end'):
            if reader.get(key, 0):
                problems.append(key + '=' + str(reader[key]))
        if end.get('emitted_records') != counts['records']:
            problems.append('record_count_mismatch')
    if gaps:
        problems.append('record_gaps=' + str(gaps))
    return dict(path=str(path.resolve()), policy=selected_policy, recorded_policy=recorded_policy,
                policy_source=policy_source, counts=dict(counts), stop_reasons=dict(reasons),
                violations=dict(violations), examples=examples,
                evidence_problems=problems,
                sha256=start.get('layout', {}).get('sha256') if start else None,
                end=end)


def summarize(paths, policy=None):
    files = [analyze_file(path, policy=policy) for path in paths]
    counts, reasons, violations = Counter(), Counter(), Counter()
    problems = []
    for file in files:
        counts.update(file['counts'])
        reasons.update(file['stop_reasons'])
        violations.update(file['violations'])
        problems.extend(f"{file['path']}: {item}" for item in file['evidence_problems'])
    digests = sorted({file['sha256'] for file in files if file['sha256']})
    if len(digests) != 1:
        problems.append('captures_must_share_one_pinned_module_digest')
    policies = sorted({file['policy'] for file in files})
    if len(policies) != 1:
        problems.append('captures_must_share_one_analysis_policy')
    requirements = ('tick_records', 'draw_records', 'within_moving_draws',
                    'outside_moving_draws', 'correction_entries',
                    'correction_releases', 'native_stopped_pairs')
    missing = [key for key in requirements if not counts[key]]
    status = ('failed' if violations else 'insufficient_data' if problems or missing
              else 'observed_checks_pass')
    limitations = [
        'Checks describe only observed scalar records, not overall game acceptance.',
        'Boundary records cannot resolve exact binary32 30px classification from truncated Q10 native points.',
        'Mode 0 shows the private owner was not in correction; callback source and retained host heading are absent.',
        'SpatialStop/StopBoundary retain native moving=0 and allow residual extra speed; C9 has no32ms expiry or skill classification.',
        'Spatial Stop travel is bounded by the current native30px ball, not by total distance; native-reference movement can enable bounded correction.',
        'No data, gaps, missing required scenarios, or mixed module digests never count as a pass.',
        'Reason Moving with repeated private positions can include subpixel timing or waiting to publish a safe turn; it does not prove a skill stop.']
    if 'sample-driven' in policies:
        limitations.extend([
            'Sample-driven moving outside/mode0 records are permitted between qualifying observations and counted separately; they do not prove that any correction entry was eligible.',
            'The96B ring has no same-callback source/before pose or private authorityTick: it cannot verify each correction startup qualification or the250ms authority-observation freshness gate.'])
    return dict(schema=SCHEMA, status=status, policy=policies[0] if len(policies) == 1 else None,
                policies=policies, policy_override=policy, counts=dict(counts),
                stop_reasons=dict(reasons), violations=dict(violations),
                missing_coverage=missing, evidence_problems=problems,
                module_sha256=digests, files=files,
                limitations=limitations)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--pid', type=int)
    parser.add_argument('--created-filetime', type=int,
                        help='Optional exact Windows process creation identity from the watcher')
    parser.add_argument('--client-root', type=Path)
    parser.add_argument('--sha256')
    parser.add_argument('--nm', type=Path)
    parser.add_argument('--output', type=Path)
    parser.add_argument('--seconds', type=float, default=10)
    parser.add_argument('--interval', type=float, default=.01)
    parser.add_argument('--stop-file', type=Path,
                        help='Optional local marker; existence ends capture without touching the game')
    parser.add_argument('--max-bytes', type=int, default=64 * 1024 * 1024)
    parser.add_argument('--max-records', type=int, default=250000)
    parser.add_argument('--final-drain-seconds', type=float,
                        default=FINAL_DRAIN_SECONDS,
                        help='Strict monotonic cap for the normal-duration tail drain '
                             '(default: %(default)s, max: '
                             + format(FINAL_DRAIN_SECONDS, '.2f') + ')')
    parser.add_argument('--context', action='store_true',
                        help='Optional bounded asynchronous entity context; additionally pins verified Client SHA256')
    parser.add_argument('--target-context', action='store_true',
                        help='Also sample guarded async local-target coordinates/HP and rectangular NPC region')
    parser.add_argument('--inspect', action='store_true')
    parser.add_argument('--summarize', nargs='+', type=Path)
    parser.add_argument('--summary-output', type=Path)
    parser.add_argument('--policy', choices=POLICIES,
                        help='Capture label (default: legacy-c9); summary override, otherwise use metadata or legacy-c9 for unlabelled traces')
    args = parser.parse_args()
    if args.created_filetime is not None and not 0 < args.created_filetime < (1 << 64):
        parser.error('--created-filetime must be a positive uint64')
    if args.target_context:
        args.context = True
    if args.summarize:
        if args.inspect or args.pid is not None:
            parser.error('--summarize cannot be combined with --inspect or --pid')
        result = summarize(args.summarize, policy=args.policy)
        encoded = json.dumps(result, ensure_ascii=False, indent=2)
        if args.summary_output:
            args.summary_output.parent.mkdir(parents=True, exist_ok=True)
            with args.summary_output.open('x', encoding='utf-8') as output:
                output.write(encoded + '\n')
        print(encoded)
        return 0 if result['status'] == 'observed_checks_pass' else 2
    if not all((args.client_root, args.sha256, args.nm)):
        parser.error('--client-root, --sha256 and --nm are required')
    args.sha256 = args.sha256.lower()
    if not re.fullmatch('[0-9a-f]{64}', args.sha256):
        parser.error('--sha256 must be a full 64-character hexadecimal digest')
    if not (0 < args.seconds <= 60 and .001 <= args.interval <= .1
            and 65536 <= args.max_bytes <= 256 * 1024 * 1024
            and 1 <= args.max_records <= 1000000
            and 0 < args.final_drain_seconds <= FINAL_DRAIN_SECONDS):
        parser.error('seconds (0,60], interval [.001,.1], max-bytes [64KiB,256MiB], '
                     'max-records [1,1000000], final-drain-seconds (0, %.2f]'
                     % FINAL_DRAIN_SECONDS)
    layout = pinned_layout(args.client_root, args.sha256, args.nm)
    if args.inspect:
        print(json.dumps(dict(mode='offline_pe_symbol_inspection', **layout), ensure_ascii=False))
        return 0
    if not args.pid or args.pid <= 0 or not args.output:
        parser.error('Capture requires --pid > 0 and --output')
    args.policy = args.policy or LEGACY_POLICY
    capture(args, layout)
    return 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, RuntimeError, OSError, subprocess.SubprocessError) as error:
        print(json.dumps(dict(status='error', error_type=type(error).__name__,
                              detail=str(error)), ensure_ascii=False), file=sys.stderr)
        sys.exit(1)
