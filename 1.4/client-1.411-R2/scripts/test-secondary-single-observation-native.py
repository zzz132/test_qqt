"""Pinned Client tick + compiled production predictor, entirely in Unicorn.

Owned sinks match the established native serial-gap/secondary bridge fixtures:
Win32 self-read/page queries, memory copies, animation/sprite setters, finder
allocation/free. Native queue selection/commit/speed arithmetic run unchanged.
No real process is opened; this is ABI/instruction evidence, not gameplay.
"""
from pathlib import Path
import argparse
import collections
import hashlib
import json
import struct
import sys

parser = argparse.ArgumentParser(description=__doc__)
for argument in ('client', 'crt', 'deps', 'baseline', 'candidate', 'output'):
    parser.add_argument('--' + argument, type=Path, required=True)
parser.add_argument('--retained-baseline', type=Path,
                    help='Optional frozen C13 helper: single-node proof, no retained-pair proof.')
args = parser.parse_args()
sys.path.insert(0, str(args.deps.resolve(strict=True)))
import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import *

CLIENT, CRT = args.client.resolve(strict=True), args.crt.resolve(strict=True)
PIN = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
assert hashlib.sha256(CLIENT.read_bytes()).hexdigest() == PIN
client, crt = pefile.PE(str(CLIENT)), pefile.PE(str(CRT))
crt_exports = {s.name: s.address for s in crt.DIRECTORY_ENTRY_EXPORT.symbols if s.name}
SITES = {0x5d0a54: 'normal_hook', 0x5d0a3a: 'gap_commit_call',
         0x5d0a0f: 'tail_resync_call', 0x5d0a83: 'explicit_scan',
         0x5d1179: 'commit', 0x5d1132: 'resync'}


def run(module, gap, queued=1, event_time_offset=0, explicit=0, initial_serial=100,
        retained=False, prefix_explicit=0, prefix_moving=1, tail_moving=1,
        prefix_direction=0, tail_direction=0, malformed=None, steps=20, candidate_only=False,
        local_target_x=1400, native_endpoint_x=100, event_x=100, observe_plain=False):
    dll = pefile.PE(str(module))
    exports = {s.name.decode(): dll.OPTIONAL_HEADER.ImageBase + s.address
               for s in dll.DIRECTORY_ENTRY_EXPORT.symbols if s.name}
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    for base, pe in ((0x400000, client), (0x50000000, crt), (dll.OPTIONAL_HEADER.ImageBase, dll)):
        image = pe.get_memory_mapped_image()
        u.mem_map(base, (max(len(image), pe.OPTIONAL_HEADER.SizeOfImage) + 4095) & ~4095)
        u.mem_write(base, image)
    for base, size in ((0x20000000, 0x20000), (0x30000000, 0x40000), (0x40000000, 0x10000)):
        u.mem_map(base, size)

    def put(address, fmt, *values):
        u.mem_write(address, struct.pack(fmt, *values))

    def get(address, fmt='<I'):
        return struct.unpack(fmt, u.mem_read(address, struct.calcsize(fmt)))[0]

    imports = {}
    for entry in dll.DIRECTORY_ENTRY_IMPORT:
        for imp in entry.imports:
            if imp.name == b'memcmp':
                # Execute the pinned x86 CRT byte comparison; no open-coded
                # replacement for the production pair stability checks.
                put(imp.address, '<I', 0x50000000 + crt_exports[imp.name])
                continue
            api = 0x40001000 + len(imports) * 16
            imports[api] = imp.name.decode() if imp.name else str(imp.ordinal)
            put(imp.address, '<I', api)
    for entry in client.DIRECTORY_ENTRY_IMPORT:
        if entry.dll.lower() == b'msvcrt.dll':
            for imp in entry.imports:
                if imp.name in (b'_ftol', b'abs'):
                    put(imp.address, '<I', 0x50000000 + crt_exports[imp.name])
    put(0x862198, '<I', 0x50000000 + crt_exports[b'_ftol'])
    game, actor, sprite, ctl, player, stats, finder = [0x30000000 + x for x in (0, 0x10000, 0x11000, 0x12000, 0x13000, 0x14000, 0x15000)]
    head, node, event, roster, vtable = [0x30000000 + x for x in (0x16000, 0x1b000, 0x1c000, 0x16300, 0x16400)]
    polygon, prepared, snapshot, drawout = [0x30000000 + x for x in (0x16600, 0x16700, 0x17000, 0x17100)]
    stack, stop = 0x20018000, 0x400000f0
    put(0x80724c, '<I', game)
    put(game + 0x264c, '<II', roster, roster + 4);put(roster, '<I', actor)
    put(game + 0x4b34, '<I', player);put(player + 0x338, '<ff', local_target_x, 100)
    put(actor + 0x328, '<H', 30300);put(actor + 0x31c, '<I', sprite)
    put(actor + 0x400, '<I', stats);put(stats + 0xe0, '<i', 100 ^ 0x1234)
    put(actor + 0x338, '<ff', 100, 100);put(actor + 0x3b0, '<f', 4)
    put(actor + 0x36c, '<I', 0x30018000)
    put(sprite + 0x260, '<ii', 100, 100)
    put(actor + 0x8f8, '<I', finder);put(finder, '<I', vtable);put(vtable + 4, '<I', 0x5f10d3)
    put(finder + 0x24, '<I', game + 0x1310)
    u.mem_write(polygon, bytes((0, 0, 0, 39, 0, 0, 39, 39, 0, 0, 39, 0)))
    put(actor + 0x91c, '<4I', 0, polygon, polygon + 12, polygon + 12)
    put(ctl + 4, '<I', actor);put(ctl + 0x10, '<II', head, 0)
    put(ctl + 0x1c, '<i', 1);put(ctl + 0x20, '<B', 0)
    put(ctl + 0x24, '<4i', 100, 100, native_endpoint_x, 100);put(ctl + 0x34, '<i', -1)
    put(ctl + 0x38, '<II', 1000, initial_serial)
    put(head, '<II', node, node + (queued - 1) * 0x100)
    # Only the existing real normal callsite is replaced, exactly as in the
    # installed bridge. Gap direct/resync calls stay ORIGINAL instructions.
    target = exports['ReplayReceive']
    u.mem_write(0x5d0a54, b'\xe8' + struct.pack('<I', (target - 0x5d0a59) & 0xffffffff))
    observed_sites = dict(SITES)
    if observe_plain:
        target = exports['ReplayPlain']
        u.mem_write(0x5d0a5b, b'\xe8' + struct.pack('<I', (target - 0x5d0a60) & 0xffffffff))
        observed_sites[0x5d0a5b] = 'plain_advance_call'
    sites = collections.Counter();trace = collections.deque(maxlen=24);allocations = 0

    def ret(clean=0, result=None):
        sp = u.reg_read(UC_X86_REG_ESP)
        if result is not None: u.reg_write(UC_X86_REG_EAX, result)
        ip = get(sp);u.reg_write(UC_X86_REG_ESP, sp + 4 + clean);u.reg_write(UC_X86_REG_EIP, ip)

    def hook(uc, at, size, data):
        nonlocal allocations
        trace.append(hex(at));sp = uc.reg_read(UC_X86_REG_ESP)
        if at in observed_sites: sites[observed_sites[at]] += 1
        if at in imports:
            name = imports[at]
            if name == 'GetCurrentProcess': ret(result=0xffffffff)
            elif name == 'VirtualQuery':
                address, out, length = struct.unpack('<III', uc.mem_read(sp + 4, 12));base = address & ~4095
                executable = 0x400000 <= address < 0x900000 or dll.OPTIONAL_HEADER.ImageBase <= address < dll.OPTIONAL_HEADER.ImageBase + dll.OPTIONAL_HEADER.SizeOfImage
                put(out, '<7I', base, base, 0x40, 4096, 0x1000, 0x40 if executable else 4, 0x20000);ret(12, 28)
            elif name == 'ReadProcessMemory':
                process, address, out, length, copied = struct.unpack('<5I', uc.mem_read(sp + 4, 20))
                uc.mem_write(out, bytes(uc.mem_read(address, length)))
                if copied: put(copied, '<I', length)
                ret(20, 1)
            elif name in ('memcpy', 'memmove'):
                out, source, length = struct.unpack('<III', uc.mem_read(sp + 4, 12));uc.mem_write(out, bytes(uc.mem_read(source, length)));ret(result=out)
            elif name == 'memset':
                out, value, length = struct.unpack('<III', uc.mem_read(sp + 4, 12));uc.mem_write(out, bytes([value & 255]) * length);ret(result=out)
            else: raise AssertionError('Unknown executed import ' + name)
        elif at == 0x5ad322:
            x, y = struct.unpack('<ff', uc.mem_read(sp + 4, 8));owner = uc.reg_read(UC_X86_REG_ECX)
            put(owner + 0x338, '<ff', x, y);put(sprite + 0x260, '<ii', int(x), int(y));ret(8)
        elif at == 0x5c07fe: ret(4)
        elif at in (0x5c07d6, 0x5c81d7, 0x61fe7f): ret()
        elif at == 0x5f10d3:
            source, target, out = struct.unpack('<III', uc.mem_read(sp + 4, 12))
            col, row = struct.unpack('<BB', uc.mem_read(source, 2));tc, tr = struct.unpack('<BB', uc.mem_read(target, 2))
            direction = 0 if col < tc else 2 if col > tc else 1 if row > tr else 3
            alloc = 0x30020000 + allocations % 256 * 16;allocations += 1
            put(alloc, '<BBB', col, row, direction);put(out + 4, '<III', alloc, alloc + 3, alloc + 3);ret(12, 1)
        elif at == 0x5f0c8a:
            source = get(sp + 4);begin, end, capacity = struct.unpack('<III', uc.mem_read(source + 4, 12))
            assert begin and begin <= end <= capacity and end - begin <= 4800
            uc.mem_write(prepared, bytes(uc.mem_read(begin, end - begin)))
            put(uc.reg_read(UC_X86_REG_ECX) + 0x18, '<III', prepared, prepared + end - begin, prepared + end - begin);ret(4)

    u.hook_add(UC_HOOK_CODE, hook)

    def call(name, *args):
        saved = {UC_X86_REG_EBX: 0x13579bdf, UC_X86_REG_ESI: 0x31415926,
                 UC_X86_REG_EDI: 0x27182818, UC_X86_REG_EBP: 0x20002000}
        for reg, value in saved.items(): u.reg_write(reg, value)
        put(stack, '<' + 'I' * (len(args) + 1), stop, *args)
        u.reg_write(UC_X86_REG_ESP, stack);u.reg_write(UC_X86_REG_FPCW, 0x37f)
        try: u.emu_start(exports[name], stop, count=200000)
        except Exception as error: raise RuntimeError((str(error), hex(u.reg_read(UC_X86_REG_EIP)), list(trace))) from error
        assert u.reg_read(UC_X86_REG_EIP) == stop and u.reg_read(UC_X86_REG_ESP) == stack + 4
        assert all(u.reg_read(reg) == value for reg, value in saved.items())
        assert u.reg_read(UC_X86_REG_FPCW) == 0x37f and not u.reg_read(UC_X86_REG_FPSW) & 0x3800

    put(game + 0x4b48, '<I', 1000);call('ReplayInit', game);call('ReplayTick', ctl, 0)
    rows = []
    for now in range(1016, 1016 + steps * 16, 16):
        put(game + 0x4b48, '<I', now);put(ctl + 0x14, '<I', queued)
        # Owned snapshots are rebuilt before each call. Native selector and
        # cleanup operate the real links and retain the selected node; this
        # does not claim to execute a network enqueue or live queue capture.
        put(head, '<II', node, node + (queued - 1) * 0x100)
        before_serial = get(ctl + 0x3c)
        for index in range(queued):
            this_node, this_event = node + index * 0x100, event + index * 0x1000
            put(this_node, '<III', node + (index + 1) * 0x100 if index + 1 < queued else head,
                node + (index - 1) * 0x100 if index else head, this_event)
            is_prefix = retained and index == 0
            serial = before_serial if is_prefix else before_serial + gap + index - int(retained)
            put(this_event, '<IIiiBBH8i', now + event_time_offset, serial & 0xffffffff,
                prefix_moving if is_prefix else tail_moving,
                prefix_explicit if is_prefix else explicit,
                prefix_direction if is_prefix else tail_direction,
                4, 0, event_x, 100, event_x, 100, event_x, 100, event_x, 100)
        if malformed == 'first_previous': put(node + 4, '<I', node + 0x100)
        if malformed == 'tail_previous': put(node + 0x104, '<I', head)
        if malformed == 'alias_event': put(node + 0x108, '<I', event)
        candidate = None
        if 'ReplayCandidate' in exports:
            call('ReplayCandidate', ctl, drawout)
            candidate, legacy_ready, observed_count = struct.unpack('<3i', u.mem_read(drawout, 12))
            assert observed_count == queued
        if candidate_only:
            assert candidate == 0, 'Malformed input must not supply a candidate'
            rows.append(dict(now=now, ordinary_candidate=candidate, native_executed=False))
            continue
        call('ReplayTick', ctl, 16)
        native = [get(actor + 0x338, '<f'), get(actor + 0x33c, '<f')]
        call('ReplayDraw', sprite, drawout);call('ReplaySnapshot', actor, snapshot)
        values = struct.unpack('<9i', u.mem_read(snapshot, 36))
        if observe_plain and not queued:
            assert native_endpoint_x > 100 + steps * 16 * .16
            assert abs(native[0] - (100 + (now - 1000) * .16)) < .01 and native[1] == 100, native
        else:
            expected_x = event_x if gap and not malformed else 100
            assert native == [float(expected_x), 100.0], ('fixed-pose contract changed', native)
        rows.append(dict(now=now, serial=get(ctl + 0x3c), native=native,
                         before_serial=before_serial, queue_after=get(ctl + 0x14),
                         ordinary_candidate=candidate,
                         legacy_ready=legacy_ready if candidate is not None else None,
                         authority_tick=values[0], x=values[1] / 1024, y=values[2] / 1024,
                         reason=values[3], mode_changes=values[4], mode=values[5],
                         moving=values[6], native_tick=values[7], clock=values[8]))
    return dict(module_sha256=hashlib.sha256(module.read_bytes()).hexdigest(), gap=gap, queued=queued,
                event_time_offset_ms=event_time_offset, explicit=explicit, rows=rows, sites=dict(sites),
                retained_prefix=retained, prefix_explicit=prefix_explicit,
                prefix_moving=prefix_moving, tail_moving=tail_moving,
                prefix_direction=prefix_direction, tail_direction=tail_direction,
                malformed=malformed, candidate_only=candidate_only,
                local_target_x=local_target_x, native_endpoint_x=native_endpoint_x,
                event_x=event_x, observe_plain=observe_plain,
                stack_registers_x87_preserved=True)


if __name__ == '__main__':
    results = []
    for module, fixed in ((args.baseline, False), (args.candidate, True)):
        for gap in (1, 2, 3, 6):
            result = run(module, gap)
            fresh = all(row['authority_tick'] == row['now'] for row in result['rows'])
            assert fresh == (fixed or gap == 1), (fixed, gap, result['rows'][-1])
            # Only the historical C12 policy equates expired qualification
            # with Stale. Candidate C15 permits moving without qualification.
            if not fixed: assert (result['rows'][-1]['reason'] == 6) == (gap != 1)
            if gap != 1: assert not result['sites'].get('normal_hook')
            results.append(result)
    for params in (dict(gap=0), dict(gap=0, event_time_offset=100), dict(gap=2, explicit=1), dict(gap=2, queued=2)):
        result = run(args.candidate, **params)
        assert all(row['authority_tick'] == 1000 for row in result['rows']), params
        assert all(not row['ordinary_candidate'] for row in result['rows']), params
        results.append(result)
    # The native selector really consumes this ordinary event despite its
    # different time value. No shared epoch with game+4b48 is assumed.
    result = run(args.candidate, 2, event_time_offset=100)
    assert all(row['authority_tick'] == row['now'] for row in result['rows'])
    result['event_time_interpretation'] = 'ahead_of_local_game_clock_but_native_consumption_completed; not_a_readiness_inference'
    results.append(result)
    for module in ([args.retained_baseline] if args.retained_baseline else []) + [args.candidate]:
        fixed = module == args.candidate
        for gap in (2, 3, 6):
            result = run(module, gap, queued=2, retained=True)
            assert all((row['authority_tick'] == row['now']) == fixed for row in result['rows'])
            assert all(bool(row['ordinary_candidate']) == fixed for row in result['rows'])
            assert all(row['queue_after'] == 1 and row['serial'] == (row['before_serial'] + gap) & 0xffffffff
                       for row in result['rows'])
            assert not result['sites'].get('normal_hook')
            assert result['sites'].get('gap_commit_call' if gap < 5 else 'tail_resync_call')
            results.append(result)
    # These negatives distinguish proof qualification from motion permission.
    # Native can consume some such packets; no claim of ordinary completion
    # is made when the bounded prefix/pair contract is missing.
    negatives = [dict(queued=3, retained=True), dict(queued=2, retained=False),
                 dict(prefix_explicit=1), dict(explicit=1),
                 dict(prefix_moving=0), dict(tail_moving=0),
                 dict(prefix_direction=4), dict(tail_direction=4),
                 dict(malformed='first_previous'), dict(malformed='tail_previous'),
                 dict(malformed='alias_event')]
    for params in negatives:
        candidate_only = bool(params.get('malformed') or params.get('prefix_direction') or params.get('tail_direction'))
        result = run(args.candidate, 2, **(dict(queued=2, retained=True, steps=1,
                                             candidate_only=candidate_only) | params))
        assert all(not row['ordinary_candidate'] for row in result['rows']), params
        if not candidate_only: assert all(row['authority_tick'] == 1000 for row in result['rows']), params
        results.append(result)
    result = run(args.candidate, 2, initial_serial=0xfffffffe)
    assert all(row['authority_tick'] == row['now'] for row in result['rows'])
    results.append(result)
    report = dict(client_sha256=PIN, crt_sha256=hashlib.sha256(CRT.read_bytes()).hexdigest(),
                  baseline_helper_sha256=hashlib.sha256(args.baseline.read_bytes()).hexdigest(),
                  retained_baseline_helper_sha256=(hashlib.sha256(args.retained_baseline.read_bytes()).hexdigest()
                                                  if args.retained_baseline else None),
                  candidate_helper_sha256=hashlib.sha256(args.candidate.read_bytes()).hexdigest(),
                  script_sha256=hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
                  cases=results, count=len(results), instruction_limit_per_call=200000,
                  limitations=['Owned open-map finder; real selector/commit/arithmetic and compiled predictor execute.',
                               'No real process/gameplay; owned queue snapshots, not real network enqueue.',
                               'Only count1 or exact retained-current+sole-new count2 is certified; count>=3 remains unqualified.',
                               'Malformed links/invalid heading controls test the production candidate reader only; native is not executed on corrupt input.',
                               'C15 moving permission uses nativeTick; negative qualification asserts candidate/authorityTick, not Stale.'])
    with args.output.open('x', encoding='utf-8') as file: json.dump(report, file, indent=2);file.write('\n')
    print(json.dumps(dict(passed=True, cases=len(results), output=str(args.output))))
