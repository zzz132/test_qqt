"""Bounded read-only frame/scene/UI-thread timing for two reviewed clients.

No injection, process/thread writes, suspension, input, focus or networking.
Reads named scalars only; never searches the heap or saves packet contents,
account files, match-start nonces or a general memory dump. Local captures
must not be committed. --inspect verifies on-disk inputs without a process.
"""
import argparse
import ctypes as C
from ctypes import wintypes as W
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import struct
import sys
import time


SUPPORTED = {
    '4d9900692560d8aa45b687605d222d4bcd9bd99828417751d92c09ff7cb1301e': 'formal-C17-C9',
    '31cf6c7cb1f35e1365a2b06c940608fd3d6f05ff62fcbd50c445d82826d501cc': 'QA-C16',
}
# Same x86 compiler + actual frozen headers: offsetof constants, not a guessed
# Python/host ABI. In particular this toolchain's std::string is 12 bytes.
FRAME_BYTES = 64
FRAME_LAYOUT = dict(enabled=0, uiThread=4, frameMs=12, frequency=24, fps=40)
MATCH_LAYOUT = dict(game=12, map=16, phase=20)
HEADER_PINS = {
    'qqt-features-adapted/practice_frame_timing.h': '13cd6ad5bd31801b9af45ba7e890fcd3149ea4ed019e836931b26e04d025525e',
    'qqt-features/match_start.h': 'b6a55ff0a252879fdd3315af46cbfcb69a9d4aa161140254d1d051d5fef6f7ae',
}
SYMBOLS = {
    'frame': ('qqt_practice_frame_timing::state', FRAME_BYTES),
    'frame_start': ('__ZN25qqt_practice_frame_timing10frameStartEv@0', 1),
    'frame_end': ('qqt_practice_frame_timing::frameEnd()', 1),
    'client_tick': ('__ZN25qqt_practice_frame_timing10clientTickEv@0', 1),
    'frame_active': ('_qqtPracticeFrameActive', 1),
    'match': ('QqtMatchStart::state', 24),
    'fa4': ('practiceChannels (.3)', 4),
    'fa5': ('practiceChannels (.4)', 4),
    'pending_count': ('qqt_bubble_fallback::pendingCount', 4),
    'pending': ('qqt_bubble_fallback::pending', 4096),
    'seen_count': ('qqt_bubble_fallback::seenCount', 4),
    'delivering': ('qqt_bubble_fallback::delivering', 1),
}
SCHEMA = 'qqt-client-scene-timing-v1'


def load(name):
    spec = importlib.util.spec_from_file_location(name.replace('-', '_'),
                                                Path(__file__).with_name(name + '.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def exact(read, at, size):
    if not (0x10000 <= at < at + size <= 0x100000000 and 0 < size <= 4096):
        raise ValueError('Scalar read is outside the x86/size bound')
    data = read(at, size)
    if data is None or len(data) != size:
        raise ValueError('Scalar is unreadable')
    return data


def uint(read, at):
    return struct.unpack('<I', exact(read, at, 4))[0]


def decode_frame(data):
    if len(data) != FRAME_BYTES:
        raise ValueError('Wrong frame-state prefix size')
    enabled = data[FRAME_LAYOUT['enabled']]
    thread = struct.unpack_from('<I', data, FRAME_LAYOUT['uiThread'])[0]
    frequency = struct.unpack_from('<q', data, FRAME_LAYOUT['frequency'])[0]
    fps = struct.unpack_from('<I', data, FRAME_LAYOUT['fps'])[0]
    if enabled != 1 or not thread or frequency <= 0 or fps not in (64, 128, 256):
        raise ValueError('High resolution timing state is inactive or invalid')
    return dict(ui_thread=thread, frame_ms=struct.unpack_from('<I', data, 12)[0],
                qpc_frequency=frequency, fps=fps)


def resolve_symbols(text, image_base, image_size):
    result = {}
    for key, (name, length) in SYMBOLS.items():
        found = [int(m.group(1), 16) - image_base for line in text.splitlines()
                 if (m := re.fullmatch(r'\s*([0-9a-fA-F]+)\s+[a-zA-Z]\s+'
                                      + re.escape(name) + r'\s*', line))]
        if len(found) != 1 or not 0 <= found[0] <= image_size - length:
            raise ValueError('Missing/ambiguous/out-of-bounds symbol: ' + name)
        result[key] = found[0]
    return result


def verify_frame_hooks(read, base, addresses):
    proof = []
    for at, opcode, size, tail, key in (
            (0x4321ff, 0xe8, 6, b'\x90', 'frame_start'),
            (0x432625, 0xe9, 7, b'\x90\x90', 'frame_end')):
        code = exact(read, at, size)
        target = (at + 5 + struct.unpack_from('<i', code, 1)[0]) & 0xffffffff
        if code[0] != opcode or code[5:] != tail or target != base + addresses[key]:
            raise ValueError('Installed frame hook differs: ' + key)
        proof.append(dict(site=at, target_rva=addresses[key]))
    if uint(read, 0x861f04) != base + addresses['client_tick']:
        raise ValueError('Native clock IAT is not the reviewed clientTick')
    return proof


def scene_sample(read, game_slot):
    """Two matching scene identities, never a claimed atomic engine snapshot."""
    try:
        game = uint(read, game_slot)
        if not game:
            return dict(status='no_scene')
        identity = exact(read, game + 0x14, 8)
        game_id, map_id = struct.unpack('<II', identity)
        result = dict(status='sampled_async', scene=game, game_id=game_id, map_id=map_id,
                      scene_clock_ms=uint(read, game + 0x4b48),
                      scene_state=uint(read, game + 8))
        player = uint(read, game + 0x4b34)
        result['has_local_player'] = bool(player)
        if player:
            x, y = struct.unpack('<ff', exact(read, player + 0x338, 8))
            if not (0 <= x < 1600 and 0 <= y < 1600):
                raise ValueError('Local position is outside the reviewed map bounds')
            result['local_xy'] = [x, y]
        # Pinned FB1 handler 602B03 writes these two host-actor fields. This
        # identity is an in-scene short ID, never an account/UIN or packet.
        host_id = exact(read, game + 0x4b3c, 2)
        host = uint(read, game + 0x4b40)
        result.update(host_actor_id=struct.unpack('<H', host_id)[0], host_actor=host)
        if host:
            x, y = struct.unpack('<ff', exact(read, host + 0x338, 8))
            if not (0 <= x < 1600 and 0 <= y < 1600):
                raise ValueError('Host position is outside the reviewed map bounds')
            result['host_xy'] = [x, y]
        if uint(read, game_slot) != game or exact(read, game + 0x14, 8) != identity:
            raise ValueError('Scene identity changed while sampling')
        if uint(read, game + 0x4b34) != player:
            raise ValueError('Local actor changed while sampling')
        if exact(read, game + 0x4b3c, 2) != host_id or uint(read, game + 0x4b40) != host:
            raise ValueError('Host identity changed while sampling')
        return result
    except (ValueError, struct.error):
        return dict(status='changed_or_unreadable')


def pending_sample(read, addresses, wall_ms):
    try:
        count = uint(read, addresses['pending_count'])
        if count > 256:
            raise ValueError('Invalid pending count')
        first = exact(read, addresses['pending'], 4096)
        second = exact(read, addresses['pending'], 4096)
        if first != second or uint(read, addresses['pending_count']) != count:
            raise ValueError('Pending table changed')
        ages = []
        for at in range(0, 4096, 16):
            active = first[at + 12]
            if active not in (0, 1):
                raise ValueError('Invalid pending active byte')
            if active:
                age = (wall_ms - struct.unpack_from('<I', first, at + 8)[0]) & 0xffffffff
                if age >= 0x80000000:
                    raise ValueError('Pending observation belongs to a later wall sample')
                ages.append(age)
        if len(ages) != count:
            raise ValueError('Pending count and active slots differ')
        return dict(status='double_read_equal_async', count=count,
                    oldest_wall_age_ms=max(ages, default=0),
                    aged_at_least_4000_ms=sum(age >= 4000 for age in ages))
    except (ValueError, struct.error):
        return dict(status='changed_or_unreadable')


class CpuTimes:
    """Only process/UI-thread query handles; never thread control rights."""
    def __init__(self, process, pid, tid):
        self.k, self.thread = process.k, None
        self.k.OpenThread.argtypes = [W.DWORD, W.BOOL, W.DWORD]
        self.k.OpenThread.restype = W.HANDLE
        self.k.GetProcessIdOfThread.argtypes = [W.HANDLE]
        self.k.GetProcessIdOfThread.restype = W.DWORD
        self.k.GetThreadTimes.argtypes = [W.HANDLE] + [C.POINTER(W.FILETIME)] * 4
        self.k.GetTickCount.argtypes = []
        self.k.GetTickCount.restype = W.DWORD
        self.thread = self.k.OpenThread(0x0800, False, tid)  # QUERY_LIMITED_INFORMATION
        if not self.thread:
            raise C.WinError(C.get_last_error())
        if self.k.GetProcessIdOfThread(self.thread) != pid:
            self.close()
            raise ValueError('Timing UI thread belongs to another process')

    def close(self):
        if self.thread:
            self.k.CloseHandle(self.thread)
            self.thread = None

    def sample(self, process):
        values = {}
        for key, handle, function in (
                ('ui_thread', self.thread, self.k.GetThreadTimes),
                ('process', process.handle, self.k.GetProcessTimes)):
            fields = [W.FILETIME() for _ in range(4)]
            if not function(handle, *[C.byref(v) for v in fields]):
                raise C.WinError(C.get_last_error())
            ticks = lambda v: (v.dwHighDateTime << 32) | v.dwLowDateTime
            values[key + '_created_filetime'] = ticks(fields[0])
            values[key + '_exit_filetime'] = ticks(fields[1])
            values[key + '_cpu_ms'] = (ticks(fields[2]) + ticks(fields[3])) / 10000.0
        return values


def capture(args, reader, layout):
    process = reader.load_diagnostics().WindowsProcess(args.pid)
    cpu = None
    try:
        root = args.client_root.resolve(strict=True)
        if process.path != (root / 'Client.exe').resolve(strict=True):
            raise ValueError('PID is not Client.exe in the exact selected root')
        created = process.created_filetime
        if getattr(args, 'created_filetime', None) is not None and args.created_filetime != created:
            raise ValueError('Selected Client process creation identity changed')
        modules = process.modules()
        if [base for path, base, _ in modules if path == process.path] != [0x400000]:
            raise ValueError('Frame-hook proof requires the pinned fixed Client base')
        bound = [(base, size) for path, base, size in modules if path == Path(layout['module'])]
        if len(bound) != 1 or bound[0][1] != layout['image_size']:
            raise ValueError('Loaded feature module differs from the pinned PE')
        base = bound[0][0]
        if not reader.normalized_header_matches(process.read(base, layout['header_probe_bytes']), base, layout):
            raise ValueError('Loaded feature-module header differs')
        code = reader.verify_runtime_code(process.read, base, layout)
        game_slot, native_hooks = reader.native_binding(root, modules, process.read, base, layout)
        frame_hooks = verify_frame_hooks(process.read, base, layout['scene_symbols'])
        addresses = {key: base + value for key, value in layout['scene_symbols'].items()}
        initial = decode_frame(exact(process.read, addresses['frame'], FRAME_BYTES))
        cpu = CpuTimes(process, args.pid, initial['ui_thread'])
        if hashlib.sha256(Path(layout['module']).read_bytes()).hexdigest() != args.sha256:
            raise ValueError('Feature module changed during binding')
        args.output.parent.mkdir(parents=True, exist_ok=True)
        begin, reason, samples, failure = time.monotonic(), 'duration_reached', 0, None
        with args.output.open('xb') as raw:
            out = reader.BoundedOutput(raw, 16 * 1024 * 1024)
            out.emit(dict(event='start', schema=SCHEMA, utc=reader.utc(),
                          pid=args.pid, variant=SUPPORTED[args.sha256], layout=layout,
                          process_created_filetime=created,
                          seconds=args.seconds, interval=args.interval,
                          process_access=0x0410, thread_access=0x0800,
                          runtime_code=code, native_hooks=native_hooks, frame_hooks=frame_hooks,
                          limitation='Asynchronous scalars, not a receive trace or actual Present. FA4/FA5 count entry, not completion. FA7 is not recorded. No function-level stall attribution.'))
            try:
                while time.monotonic() - begin < args.seconds:
                    stop_file = getattr(args, 'stop_file', None)
                    if stop_file and stop_file.is_file():
                        reason = 'stop_requested'
                        break
                    if not process.alive():
                        reason = 'process_exited'
                        break
                    wall = cpu.k.GetTickCount()
                    row = dict(event='sample', seconds=round(time.monotonic() - begin, 6),
                               utc_ns=time.time_ns(), wall_clock_ms=wall, **cpu.sample(process))
                    try:
                        frame = decode_frame(exact(process.read, addresses['frame'], FRAME_BYTES))
                        if frame['ui_thread'] != initial['ui_thread']:
                            raise ValueError('Timing UI thread changed')
                        row.update(frame_status='sampled_async', **frame)
                    except ValueError:
                        row['frame_status'] = 'changed_or_unreadable'
                    row['scene'] = scene_sample(process.read, game_slot)
                    row['peer_pending'] = pending_sample(process.read, addresses, wall)
                    header = process.read(base + layout['symbol_rva'], reader.HEADER.size)
                    if header and len(header) == reader.HEADER.size:
                        row['npc_counters_async'] = dict(zip(reader.HEADER_NAMES, reader.HEADER.unpack(header)))
                    for key in ('fa4', 'fa5', 'seen_count', 'delivering', 'frame_active'):
                        size = SYMBOLS[key][1]
                        data = process.read(addresses[key], size)
                        row[key] = int.from_bytes(data, 'little') if data and len(data) == size else None
                    # Only the scalar suffix: never read/copy the nonce string.
                    match = process.read(addresses['match'] + MATCH_LAYOUT['game'], 9)
                    if (match and len(match) == 9 and
                            process.read(addresses['match'] + MATCH_LAYOUT['game'], 9) == match):
                        game, map_id, phase = struct.unpack('<IIB', match)
                        row['match_start'] = dict(game=game, map=map_id,
                            phase=chr(phase) if phase in b'AKRC' else None,
                            status='double_read_equal_async')
                    if not out.emit(row):
                        reason = 'output_byte_limit'
                        break
                    samples += 1
                    raw.flush()
                    if row['ui_thread_exit_filetime']:
                        reason = 'ui_thread_exited'
                        break
                    remaining = args.seconds - (time.monotonic() - begin)
                    if remaining > 0:
                        time.sleep(min(args.interval, remaining))
            except KeyboardInterrupt:
                reason = 'operator_stopped'
            except Exception as error:
                reason, failure = 'collector_error', error
            end = dict(event='end', schema=SCHEMA, utc=reader.utc(), reason=reason,
                       samples=samples, seconds=round(time.monotonic() - begin, 6))
            if failure:
                end['error_type'] = type(failure).__name__
            if not out.emit(end, final=True):
                raise RuntimeError('Reserved final summary space exhausted')
        print(json.dumps(dict(output=str(args.output.resolve()), **end), ensure_ascii=False))
        if failure:
            raise RuntimeError('Read-only collector failed') from failure
    finally:
        if cpu:
            cpu.close()
        process.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--sha256', required=True, choices=tuple(SUPPORTED))
    parser.add_argument('--nm', required=True, type=Path)
    parser.add_argument('--deps', required=True, type=Path)
    parser.add_argument('--inspect', action='store_true')
    parser.add_argument('--pid', type=int)
    parser.add_argument('--created-filetime', type=int,
                        help='Optional exact Windows process creation identity from the watcher')
    parser.add_argument('--output', type=Path)
    parser.add_argument('--seconds', type=float, default=120)
    parser.add_argument('--interval', type=float, default=.025)
    parser.add_argument('--stop-file', type=Path,
                        help='Optional local marker; existence ends capture without touching the game')
    args = parser.parse_args()
    if not (0 < args.seconds <= 120 and .01 <= args.interval <= .1):
        parser.error('seconds must be (0,120], interval [0.01,0.1]')
    if args.created_filetime is not None and not 0 < args.created_filetime < (1 << 64):
        parser.error('--created-filetime must be a positive uint64')
    if not args.inspect and (not args.pid or args.pid <= 0 or not args.output):
        parser.error('Capture requires --pid > 0 and --output')
    sys.path.insert(0, str(args.deps.resolve(strict=True)))
    reader = load('capture-secondary-autonomy')
    layout = reader.pinned_layout(args.client_root, args.sha256, args.nm)
    import subprocess
    symbols = subprocess.run([str(args.nm.resolve(strict=True)), '--defined-only', '--demangle',
                              layout['module']], check=True, capture_output=True, text=True, timeout=15).stdout
    layout['scene_symbols'] = resolve_symbols(symbols, layout['image_base'], layout['image_size'])
    layout['frame_layout'] = FRAME_LAYOUT
    layout['match_layout'] = MATCH_LAYOUT
    layout['source_header_pins'] = HEADER_PINS
    if args.inspect:
        print(json.dumps(layout, ensure_ascii=False))
    else:
        capture(args, reader, layout)


if __name__ == '__main__':
    main()
