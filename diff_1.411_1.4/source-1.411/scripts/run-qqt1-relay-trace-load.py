"""Opt-in, isolated, same-ciphertext loopback relay measurement.

Runs opt-in ordinary frozen trace fixtures. The original route comparison uses
Python client sockets and bounded UDP ingress; --codec-comparison uses Go client
and server processes and the resolver/relay without the ingress queue. Neither
mode changes an installed executable, real account database, external address,
DIRECT setting or version. Requires Windows.

The rollback flag comparison measures existing route compaction, NOT new direct
offload. When production source is unchanged, main/candidate have zero additional
byte savings. Receiver natural-second peaks are not server NIC peaks.
"""
import argparse
import base64
import collections
import ctypes
from ctypes import wintypes
import datetime as dt
import hashlib
import json
import math
import os
from pathlib import Path
import re
import select
import socket
import struct
import subprocess
import sys
import threading
import time

ROOT = Path(__file__).resolve().parent.parent
RELAYS = ('internal/server/probe/room_peer_udp.go', 'internal/server/probe/udp_ingress.go',
          'internal/protocol/game/room_peer_udp.go')
PATTERN = re.compile(r'target_player_\d+_packets_(\d+)_bytes_(\d+)')


def sha(path):
    with Path(path).open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def save(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')


def utc():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def legacy_checksum(data):
    # Native checksum sums little-endian words; an odd final byte is low-order.
    total = sum(data[i]+(data[i+1] << 8) for i in range(0, len(data)-1, 2))
    if len(data)%2:
        total += data[-1]
    total = (total & 0xffff)+(total >> 16)
    total = (total & 0xffff)+(total >> 16)
    return (~total) & 0xffff


class ProcessReader:
    """100 ns Windows process user/kernel ticks; parent client CPU is excluded."""
    class Memory(ctypes.Structure):
        _fields_ = [('cb', wintypes.DWORD), ('PageFaultCount', wintypes.DWORD),
                    ('PeakWorkingSetSize', ctypes.c_size_t), ('WorkingSetSize', ctypes.c_size_t),
                    ('QuotaPeakPagedPoolUsage', ctypes.c_size_t), ('QuotaPagedPoolUsage', ctypes.c_size_t),
                    ('QuotaPeakNonPagedPoolUsage', ctypes.c_size_t), ('QuotaNonPagedPoolUsage', ctypes.c_size_t),
                    ('PagefileUsage', ctypes.c_size_t), ('PeakPagefileUsage', ctypes.c_size_t),
                    ('PrivateUsage', ctypes.c_size_t)]

    def __init__(self, process):
        self.handle = wintypes.HANDLE(int(process._handle))
        self.kernel = ctypes.WinDLL('kernel32', use_last_error=True)
        self.kernel.GetProcessTimes.argtypes = [wintypes.HANDLE]+[ctypes.POINTER(wintypes.FILETIME)]*4
        self.kernel.GetProcessTimes.restype = wintypes.BOOL
        self.psapi = ctypes.WinDLL('psapi', use_last_error=True)
        self.psapi.GetProcessMemoryInfo.argtypes = [wintypes.HANDLE, ctypes.POINTER(self.Memory), wintypes.DWORD]
        self.psapi.GetProcessMemoryInfo.restype = wintypes.BOOL

    def sample(self):
        values = [wintypes.FILETIME() for _ in range(4)]
        if not self.kernel.GetProcessTimes(self.handle, *(ctypes.byref(v) for v in values)):
            raise ctypes.WinError(ctypes.get_last_error())
        def seconds(v):
            return ((v.dwHighDateTime << 32) | v.dwLowDateTime)/10_000_000
        memory = self.Memory()
        memory.cb = ctypes.sizeof(memory)
        if not self.psapi.GetProcessMemoryInfo(self.handle, ctypes.byref(memory), memory.cb):
            raise ctypes.WinError(ctypes.get_last_error())
        return {'kernel_seconds': seconds(values[2]), 'user_seconds': seconds(values[3]),
                'working_set_bytes': memory.WorkingSetSize, 'peak_working_set_bytes': memory.PeakWorkingSetSize,
                'private_bytes': memory.PrivateUsage, 'wall_monotonic': time.perf_counter(), 'utc': utc()}


class Receivers:
    def __init__(self, indexes, clients, entries, participants, compact, endpoint):
        self.indexes, self.clients = indexes, clients
        self.entries, self.participants = entries, participants
        self.compact, self.endpoint = compact, endpoint
        self.count = self.payload_bytes = self.errors = 0
        self.first_errors = []
        self.seconds = collections.defaultdict(lambda: [0, 0])
        self.kinds = collections.Counter()
        self.cursors = collections.Counter()
        self.digests = {}
        self.last_received = 0.0
        self.stopping = threading.Event()
        self.thread = threading.Thread(target=self.run, daemon=True)
        self.socket_index = {clients[i]: i for i in indexes}

    def bad(self, text):
        self.errors += 1
        if len(self.first_errors) < 10:
            self.first_errors.append(text)

    def packet(self, receiver, data, address):
        self.count += 1
        self.payload_bytes += len(data)
        second = int(time.time())
        self.seconds[second][0] += len(data)
        self.seconds[second][1] += 1
        self.last_received = time.perf_counter()
        if address != self.endpoint or len(data) < 25 or struct.unpack_from('>H', data)[0] != len(data) or legacy_checksum(data) != 0:
            self.bad('wrong server endpoint/length/checksum')
            return
        sequence, player, uin, kind = struct.unpack_from('>IHIH', data, 3)
        source = uin-2_000_000
        if kind != 2 or not 0 <= source < self.participants or source == receiver or source//8 != receiver//8 or player != source%8+1:
            self.bad('wrong sender or room fanout')
            return
        cursor = self.cursors[receiver, source]
        index = cursor*self.participants+source
        if index >= len(self.entries):
            self.bad('extra copy beyond expected native input/retries')
            return
        entry = self.entries[index]
        original = entry['decoded']
        routes = data[17]
        if routes != (6 if self.compact else 42):
            self.bad('wrong recipient table size')
            return
        if self.compact:
            target, target_uin = struct.unpack_from('>HI', data, 18)
            if target != receiver%8+1 or target_uin != 2_000_000+receiver:
                self.bad('wrong compact recipient')
                return
        elif data[18:60] != original[18:60]:
            self.bad('full recipient table changed')
            return
        if data[2:15] != original[2:15] or data[18+routes:] != original[18+original[17]:]:
            self.bad(f'header/native payload/order changed: receiver={receiver}, source={source}, step={cursor}, seq={sequence}')
            return
        self.cursors[receiver, source] += 1
        self.kinds[entry['kind']] += 1
        digest = self.digests.setdefault((receiver, source), hashlib.sha256())
        digest.update(data[2:15])
        digest.update(data[18+routes:])

    def run(self):
        sockets = list(self.socket_index)
        try:
            while not self.stopping.is_set():
                readable, _, _ = select.select(sockets, [], [], 0.05)
                for current in readable:
                    for _ in range(64):
                        try:
                            data, address = current.recvfrom(2048)
                        except BlockingIOError:
                            break
                        self.packet(self.socket_index[current], data, address)
        except Exception as error:
            self.bad(type(error).__name__+': '+str(error))


def wait_file(path, process, seconds):
    deadline = time.monotonic()+seconds
    while time.monotonic() < deadline:
        if path.exists():
            return json.loads(path.read_text(encoding='utf-8'))
        if process.poll() is not None:
            raise RuntimeError('fixture exited before '+path.name+'; inspect go-test.log')
        time.sleep(0.01)
    raise TimeoutError(path.name)


def counter_totals(directory, server):
    packets = payload = inputs = input_bytes = repeats = write_errors = 0
    compressed_packets = compression_saved = 0
    legacy_packets = legacy_bytes = partial_peak = 0
    windows = []
    output_seconds = collections.defaultdict(lambda: [0, 0])
    bins_complete = True
    def merge_bins(report):
        nonlocal bins_complete
        bins_complete = bins_complete and report.get('output_utc_second_bins_complete') is True
        for value in report.get('output_utc_second_bins', {}).get('adventure_udp_relay', []):
            output_seconds[value['utc_second']][0] += value['output_payload_bytes']
            output_seconds[value['utc_second']][1] += value['output_writes']
    with (directory/'server.jsonl').open(encoding='utf-8') as stream:
        for line in stream:
            event = json.loads(line)
            if event['event'] == 'room_peer_udp_multicast_routed_summary':
                match = PATTERN.fullmatch(event['result'])
                if not match:
                    raise ValueError('malformed actual relay diagnostic')
                legacy_packets += int(match[1])
                legacy_bytes += int(match[2])
            elif event['event'] == 'room_peer_udp_bandwidth_summary':
                report = event['room_peer_bandwidth']
                packets += report['datagrams']
                payload += report['payload_bytes']
                inputs += report['source_datagrams']
                input_bytes += report['input_bytes']
                write_errors += report['write_errors']
                compressed_packets += report.get('compressed_datagrams', 0)
                compression_saved += report.get('compression_bytes_saved', 0)
                windows.append({'emitted_at_utc': event['time'], 'window_ms': report['window_ms']})
            elif event['event'] == 'transport_traffic_summary':
                merge_bins(event['transport_traffic'])
                report = event['transport_traffic']['lanes'].get('adventure_udp_relay', {})
                repeats += report.get('repeated_native_outer_sequences', 0)
                partial_peak = max(partial_peak, report.get('peak_utc_second_output_payload_bytes', 0))
    tail = server['room_peer_counter_tail']
    lane = server['adventure_lane_tail']
    merge_bins(server)
    output = {'physical_output_datagrams': packets+tail['datagrams'], 'physical_output_payload_bytes': payload+tail['payload_bytes'],
            'physical_input_datagrams': inputs+tail['source_datagrams'], 'physical_input_payload_bytes': input_bytes+tail['input_bytes'],
            'write_errors': write_errors+tail['write_errors'], 'repeated_outer_sequences_not_suppressed': repeats+lane['repeated_native_outer_sequences'],
            'compressed_output_datagrams': compressed_packets+tail.get('compressed_datagrams', 0),
            'compression_payload_bytes_saved': compression_saved+tail.get('compression_bytes_saved', 0),
            'legacy_packets_N_sum': legacy_packets, 'legacy_bytes_N_sum': legacy_bytes,
            'legacy_tail_packets': server['legacy_diagnostic_unreported_tail_packets'],
            'legacy_tail_bytes': server['legacy_diagnostic_unreported_tail_bytes'],
            'global_report_windows': windows,
            'actual_output_utc_second_bins': dict(sorted(output_seconds.items())),
            'actual_output_utc_second_bins_complete': bins_complete,
            'observed_server_output_payload_peak_calendar_second_mbps': max((v[0] for v in output_seconds.values()), default=0)*8/1e6,
            'observed_server_output_peak_calendar_second_writes': max((v[1] for v in output_seconds.values()), default=0),
            'server_report_partial_utc_second_peak_bytes': max(partial_peak, lane['peak_utc_second_output_payload_bytes']),
            'peak_limit': 'new complete disjoint bins can join reporting boundaries for successful local payload writes; selected first/last seconds partial; this is not NIC peak, legacy maxima alone cannot join boundaries'}
    if sum(v[0] for v in output_seconds.values()) != output['physical_output_payload_bytes'] or sum(v[1] for v in output_seconds.values()) != output['physical_output_datagrams']:
        output['actual_output_utc_second_bins_complete'] = False
    return output


def run_case(binary, output, participants, steps, duration_ms, mode, repetition):
    directory = output/f'{participants}-{mode}-r{repetition}'
    directory.mkdir()  # Never silently overwrite a previous measurement.
    trace_path = output/f'frozen-{participants}-{steps}-{duration_ms}.json'
    clients = []
    process = None
    groups = []
    phase = 'client_socket_setup'
    sent_entries = 0
    before = after = None
    command = [str(binary), '-test.run=^TestQQT1RelayFrozenTraceLoad$', '-test.v', '-test.timeout=12m']
    try:
        for _ in range(participants):
            current = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            clients.append(current)
            current.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 512*1024)
            current.bind(('127.0.0.1', 0))
        config_path = directory/'config.json'
        save(config_path, {'client_ports': [s.getsockname()[1] for s in clients], 'steps': steps, 'duration_ms': duration_ms,
                           'full_routes': mode == 'legacy_full_routes', 'trace_path': str(trace_path), 'output_dir': str(directory)})
        env = os.environ.copy()
        env['QQT1_RELAY_TRACE_CONFIG'] = str(config_path)
        phase = 'fixture_start_and_ready'
        with (directory/'go-test.log').open('wb') as log:
            process = subprocess.Popen(command, cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT, creationflags=subprocess.CREATE_NO_WINDOW)
            reader = ProcessReader(process)
            ready = wait_file(directory/'ready.json', process, 45)
            if ready['direct_enabled'] or ready['probe_enabled'] or not ready['queue_enabled']:
                raise RuntimeError('fixture violated default relay-only scope')
            if (ready.get('world_room_phase') != 'in_match' or ready.get('world_active_game_id') != 77
                    or ready.get('world_rooms_in_match') != participants//8):
                raise RuntimeError('fixture room world did not enter the declared match')
            address, port = ready['udp_address'].rsplit(':', 1)
            endpoint = address, int(port)
            trace = json.loads(trace_path.read_text(encoding='utf-8'))
            if sha(trace_path) != ready['trace_sha256']:
                raise RuntimeError('frozen trace hash differs')
            entries = trace['entries']
            for entry in entries:
                entry['decoded'] = base64.b64decode(entry['data'], validate=True)
                if legacy_checksum(entry['decoded']) != 0:
                    raise RuntimeError('frozen original checksum invalid')
            corrupt = bytearray(entries[0]['decoded'])
            corrupt[15] ^= 1
            if legacy_checksum(corrupt) == 0:
                raise RuntimeError('checksum negative control incorrectly accepted corruption')
            for current in clients:
                current.settimeout(2)
                ack, source = current.recvfrom(2048)
                if source != endpoint or struct.unpack_from('>H', ack, 13)[0] != 1:
                    raise RuntimeError('presence setup acknowledgment differs')
                current.setblocking(False)
            for first in range(0, participants, 64):
                group = Receivers(range(first, min(first+64, participants)), clients, entries, participants,
                                  mode != 'legacy_full_routes', endpoint)
                groups.append(group)
                group.thread.start()
            # Both modes begin at the same UTC-second phase. This avoids making
            # a different calendar-second alignment look like a peak saving.
            phase = 'aligned_replay'
            planned_start_epoch = math.floor(time.time())+1+0.125
            time.sleep(max(0, planned_start_epoch-time.time()))
            before = reader.sample()
            started = time.perf_counter()
            actual_start_epoch = time.time()
            send_seconds = collections.defaultdict(lambda: [0, 0])
            max_lateness = 0.0
            send_failures = 0
            kinds = collections.Counter()
            for entry in entries:
                target = started+entry['offset_us']/1e6
                wait = target-time.perf_counter()
                if wait > 0:
                    time.sleep(wait)
                max_lateness = max(max_lateness, time.perf_counter()-target)
                original = entry['decoded']
                sent = clients[entry['source']].sendto(original, endpoint)
                sent_entries += 1
                if sent != len(original):
                    send_failures += 1
                second = int(time.time())
                send_seconds[second][0] += sent
                send_seconds[second][1] += 1
                kinds[entry['kind']] += 1
            last_send = time.perf_counter()
            phase = 'real_receiver_drain'
            expected = len(entries)*7
            drain_deadline = time.monotonic()+10
            while sum(g.count for g in groups) < expected and time.monotonic() < drain_deadline:
                time.sleep(0.01)
            for group in groups:
                group.stopping.set()
            for group in groups:
                group.thread.join(2)
                if group.thread.is_alive():
                    raise RuntimeError('receiver did not terminate')
            (directory/'finish').write_text(utc(), encoding='utf-8')
            phase = 'server_counter_and_cpu_sampling'
            server = wait_file(directory/'server-result.json', process, 10)
            after = reader.sample()
            (directory/'cpu-sampled').write_text(utc(), encoding='utf-8')
            exit_code = process.wait(timeout=10)
        receive_seconds = collections.defaultdict(lambda: [0, 0])
        delivered_kinds = collections.Counter()
        stream_digests = []
        for group in groups:
            delivered_kinds.update(group.kinds)
            for second, (size, count) in group.seconds.items():
                receive_seconds[second][0] += size
                receive_seconds[second][1] += count
            stream_digests.extend((receiver, source, digest.hexdigest(), group.cursors[receiver, source])
                                  for (receiver, source), digest in group.digests.items())
        stream_sha = hashlib.sha256(json.dumps(sorted(stream_digests), separators=(',', ':')).encode()).hexdigest()
        receiver = {'physical_received_datagrams': sum(g.count for g in groups), 'physical_received_payload_bytes': sum(g.payload_bytes for g in groups),
                    'validation_errors': sum(g.errors for g in groups), 'first_errors': [error for g in groups for error in g.first_errors][:20],
                    'delivered_kinds': dict(delivered_kinds), 'per_sender_receiver_streams_sha256': stream_sha,
                    'expected_streams': participants*7, 'actual_streams': len(stream_digests)}
        save(directory/'receiver.json', receiver)
        with (directory/'physical-second-bins.jsonl').open('w', encoding='utf-8') as stream:
            for second in sorted(set(send_seconds)|set(receive_seconds)):
                stream.write(json.dumps({'utc_second': dt.datetime.fromtimestamp(second, dt.timezone.utc).isoformat(),
                                         'actual_client_sent_payload_bytes': send_seconds[second][0], 'actual_client_sent_datagrams': send_seconds[second][1],
                                         'actual_received_relay_payload_bytes': receive_seconds[second][0], 'actual_received_relay_datagrams': receive_seconds[second][1]})+'\n')
        counters = counter_totals(directory, server)
        input_bytes = sum(len(e['decoded']) for e in entries)
        output_bytes = sum((len(e['decoded'])-(36 if mode != 'legacy_full_routes' else 0))*7 for e in entries)
        elapsed = max(g.last_received for g in groups)-started
        cpu_wall = after['wall_monotonic']-before['wall_monotonic']
        cpu_kernel = after['kernel_seconds']-before['kernel_seconds']
        cpu_user = after['user_seconds']-before['user_seconds']
        actual_peak = max((v[0] for v in receive_seconds.values()), default=0)
        checks = {
            'world_rooms_remain_in_match_before_and_after_replay': server.get('world_rooms_still_in_match') == participants//8 and server.get('world_active_game_id') == 77,
            'all_expected_real_udp_copies': receiver['physical_received_datagrams'] == expected,
            'headers_native_bytes_retries_order_and_room_fanout': receiver['validation_errors'] == 0 and receiver['actual_streams'] == participants*7,
            'every_kind_including_ack_and_native_retry': dict(delivered_kinds) == {key: value*7 for key, value in kinds.items()},
            'received_bytes_equal_frozen_expected': receiver['physical_received_payload_bytes'] == output_bytes,
            'actual_write_counter_equals_receiver': counters['physical_output_payload_bytes'] == receiver['physical_received_payload_bytes'] and counters['physical_output_datagrams'] == expected,
            'global_source_input_exact': counters['physical_input_datagrams'] == len(entries) and counters['physical_input_payload_bytes'] == input_bytes,
            'legacy_aggregate_plus_explicit_unemitted_tail_equals_writes': counters['legacy_bytes_N_sum']+counters['legacy_tail_bytes'] == output_bytes and counters['legacy_packets_N_sum']+counters['legacy_tail_packets'] == expected,
            'complete_actual_output_second_bins_match_writes': counters['actual_output_utc_second_bins_complete'],
            'emitted_global_summary_exercised_when_run_exceeds_21s': bool(counters['global_report_windows']) if duration_ms >= 21000 else True,
            'no_write_or_send_error': counters['write_errors'] == 0 and send_failures == 0,
            'fixture_exit_zero': exit_code == 0,
        }
        result = {'participants': participants, 'rooms': participants//8, 'mode': mode, 'repetition': repetition, 'trace_sha256': ready['trace_sha256'],
                  'world_room_phase': ready['world_room_phase'], 'world_active_game_id': ready['world_active_game_id'],
                  'world_rooms_in_match_before': ready['world_rooms_in_match'], 'world_rooms_in_match_after': server['world_rooms_still_in_match'],
                  'planned_duration_ms': duration_ms, 'physical_replay_send_elapsed_seconds': last_send-started, 'last_actual_receive_elapsed_seconds': elapsed,
                  'planned_replay_start_epoch': planned_start_epoch, 'actual_replay_start_epoch': actual_start_epoch,
                  'observed_server_output_payload_peak_calendar_second_mbps': counters['observed_server_output_payload_peak_calendar_second_mbps'],
                  'max_generator_schedule_lateness_ms': max_lateness*1000, 'source_event_kinds': dict(kinds),
                  'actual_received_relay_payload_peak_calendar_second_mbps': actual_peak*8/1e6,
                  'actual_received_relay_peak_calendar_second_datagrams': max(v[1] for v in receive_seconds.values()),
                  'actual_received_relay_payload_average_mbps': receiver['physical_received_payload_bytes']*8/elapsed/1e6,
                  'estimated_ipv4_udp_output_average_mbps': (receiver['physical_received_payload_bytes']+28*expected)*8/elapsed/1e6,
                  'isolated_go_process_cpu': {'kernel_seconds': cpu_kernel, 'user_seconds': cpu_user, 'total_seconds': cpu_kernel+cpu_user,
                      'sample_wall_seconds': cpu_wall, 'one_core_percent': (cpu_kernel+cpu_user)*100/cpu_wall,
                      'machine_percent': (cpu_kernel+cpu_user)*100/cpu_wall/(os.cpu_count() or 1), 'logical_cpus': os.cpu_count(),
                      'before': before, 'after': after, 'scope': 'real Go ingress/relay plus fixture counter/report activity; synthetic setup, compilation and Python client CPU excluded'},
                  'receiver': receiver, 'counters': counters, 'server': server, 'checks': checks, 'passed': all(checks.values()),
                  'actual_command': command, 'exit_code': exit_code,
                  'limits': 'synthetic eight-player rooms and frozen event mix on loopback; UDP payload bytes, not NIC capacity/public RTT/real gameplay/render/settlement; natural-second received peak may differ from server emission peak; first/last second partial; no DIRECT or probe enabled'}
        save(directory/'measurement.json', result)
        result['evidence_sha256'] = {p.name: sha(p) for p in directory.iterdir() if p.is_file() and p.name != 'config.json.tmp'}
        save(directory/'evidence.json', result['evidence_sha256'])
        print(json.dumps({k: result[k] for k in ('participants', 'mode', 'repetition', 'passed', 'actual_received_relay_payload_peak_calendar_second_mbps')})+
              ' cpu_seconds='+str(cpu_kernel+cpu_user), flush=True)
        return result
    except Exception as error:
        failure = {'participants': participants, 'mode': mode, 'repetition': repetition, 'passed': False, 'phase': phase,
                   'failed_utc': utc(), 'error': type(error).__name__+': '+str(error), 'actual_command': command,
                   'pid': process.pid if process else None, 'exit_code_at_failure': process.poll() if process else None,
                   'physically_sent_entries_before_failure': sent_entries, 'process_cpu_before': before, 'process_cpu_after': after,
                   'received_datagrams_before_failure': sum(g.count for g in groups), 'validation_errors_before_failure': sum(g.errors for g in groups),
                   'receiver_threads_alive': sum(g.thread.is_alive() for g in groups), 'cleanup_scope': 'only this synthetic child and owned loopback client sockets'}
        save(directory/'measurement-failed.json', failure)
        raise
    finally:
        for group in groups:
            group.stopping.set()
            group.thread.join(2)
        for current in clients:
            current.close()
        if process and process.poll() is None:
            process.terminate()  # This exact synthetic test child only.
            process.wait(timeout=5)


def verify_copy_latency_samples(directory, case):
    """Independently check the persisted actual samples, including their order."""
    latency = case.get('observed_copy_latency', {})
    name = latency.get('samples_file')
    if name != 'copy-latencies.ns64':
        return False
    data = (directory/name).read_bytes()
    if hashlib.sha256(data).hexdigest() != latency.get('samples_sha256') or len(data) % 8:
        return False
    samples = [value for (value,) in struct.iter_unpack('<q', data)]
    if not samples or len(samples) != latency.get('samples') or any(b < a for a, b in zip(samples, samples[1:])):
        return False
    if samples[0] < 0:
        return False
    return all(math.isclose(samples[(len(samples)*percent+99)//100-1]/1e6,
                            latency.get('p'+str(percent)+'_ms', -1), rel_tol=0, abs_tol=1e-9)
               for percent in (50, 95, 99))


def run_codec_comparison(args):
    """Measure the already implemented authenticated codec, not the old route rollback.

    Both server and receivers are separate Go processes. Source provenance is
    captured before compilation and checked after every measured run. Physical
    successful writes, packets_N_bytes_N and actual receivers must agree. A load
    failure is retained; it is never relabelled as a capacity or gameplay pass.
    """
    if args.duration_ms > 22000:
        raise ValueError('codec fixture duration is bounded to 22 seconds')
    if args.test_binary:
        raise ValueError('codec measurements require a fresh local build; arbitrary supplied binaries have no source provenance')
    label = args.codec_run_label
    if label and not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,63}', label):
        raise ValueError('codec run label must be a bounded filename component')
    suffix, prefix = ('-'+label, label+'-') if label else ('', '')
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=bool(label))
    result_path = output/('result'+suffix+'.json')
    binary = output/('qqt1-relay-load'+suffix+'.test.exe')
    if result_path.exists() or binary.exists() or list(output.glob(prefix+'*/measurement.json')):
        raise ValueError('run label already exists; original experiments are never overwritten')
    production = RELAYS+('internal/server/probe/room_peer_compression.go',
                         'internal/server/probe/room_peer_bandwidth.go',
                         'internal/protocol/game/relay_compression.go',
                         'internal/protocol/game/relay_codec.go')
    measured = production+('internal/server/probe/qqt1_relay_codec_load_windows_test.go',
                           'internal/server/probe/qqt1_relay_trace_load_test.go',
                           'scripts/run-qqt1-relay-trace-load.py')
    snapshot = {name: sha(ROOT/name) for name in measured}
    revision = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT).decode().strip()
    command = [str(binary), '-test.run=^TestQQT1RelayCodecCapacity$', '-test.v', '-test.timeout=12m']
    build = ['go', 'test', '-c', '-o', str(binary), './internal/server/probe']
    if args.codec_race:
        build.insert(2, '-race')
    receipt = {'started_utc': utc(), 'source_revision': revision, 'source_sha256': snapshot,
               'command': command, 'build_command': build if not args.test_binary else None,
               'cases': [], 'passed': False, 'installed': False, 'deployed': False,
               'production_measurement': False, 'direct_enabled': False,
               'additional_qqt1_production_optimization': False,
               'scope': 'ordinary main authenticated relay compression; synthetic separate-process UDP load, not NIC/full scene/public capacity'}
    receipt['cpu_profile_enabled'] = os.environ.get('QQT1_CODEC_LOAD_PROFILE') == '1'
    receipt['race_requested'] = args.codec_race
    receipt['race_instrumented'] = False
    receipt['race_executed'] = False
    receipt['performance_comparable'] = False
    receipt['build_environment'] = {name: os.environ.get(name) for name in ('CGO_ENABLED', 'CC', 'GOOS', 'GOARCH')}
    receipt['run_label'] = label
    try:
        # Canonical Git equality permits the existing CRLF working tree.
        for name in production:
            current = subprocess.check_output(['git', 'hash-object', '--path='+name, name], cwd=ROOT).decode().strip()
            committed = subprocess.check_output(['git', 'rev-parse', revision+':'+name], cwd=ROOT).decode().strip()
            if current != committed:
                raise RuntimeError('production transport has uncommitted changes: '+name)
        if not args.test_binary:
            with (output/('compile'+suffix+'.log')).open('xb') as stream:
                p = subprocess.run(build, cwd=ROOT, stdout=stream, stderr=subprocess.STDOUT)
            receipt['build_exit_code'] = p.returncode
            if p.returncode:
                raise RuntimeError('scoped load fixture compilation failed')
        receipt['test_binary_sha256'] = sha(binary)
        receipt['race_instrumented'] = args.codec_race
        env = os.environ.copy()
        env.update(QQT1_CODEC_LOAD_DIR=str(output), QQT1_CODEC_LOAD_PARTICIPANTS=','.join(map(str, args.participants)),
                   QQT1_CODEC_LOAD_STEPS=str(args.steps), QQT1_CODEC_LOAD_DURATION_MS=str(args.duration_ms),
                   QQT1_CODEC_LOAD_REPEAT=str(args.repeat), QQT1_CODEC_LOAD_LABEL=label)
        save(result_path, receipt)
        with (output/('paced-load'+suffix+'.log')).open('xb') as stream:
            p = subprocess.run(command, cwd=ROOT, env=env, stdout=stream, stderr=subprocess.STDOUT,
                               creationflags=subprocess.CREATE_NO_WINDOW)
        receipt['test_exit_code'] = p.returncode
        receipt['race_executed'] = args.codec_race
        for path in sorted(output.glob(prefix+'*/measurement.json')):
            case = json.loads(path.read_text(encoding='utf-8'))
            counters = counter_totals(path.parent, case['server'])
            case['counters'] = counters
            checks = case['checks']
            checks.update(
                actual_latency_samples_hash_order_and_percentiles=verify_copy_latency_samples(path.parent, case),
                actual_successful_writes_equal_real_receivers=counters['physical_output_datagrams'] == case['received_packets'] and counters['physical_output_payload_bytes'] == case['received_payload_bytes'],
                legacy_packets_N_bytes_N_plus_tail_equal_real_writes=counters['legacy_packets_N_sum']+counters['legacy_tail_packets'] == case['received_packets'] and counters['legacy_bytes_N_sum']+counters['legacy_tail_bytes'] == case['received_payload_bytes'],
                global_source_input_exact=counters['physical_input_datagrams'] == case['source_packets'] and counters['physical_input_payload_bytes'] == case['source_payload_bytes'],
                compression_counters_equal_real_receivers=counters['compressed_output_datagrams'] == case['received_compressed_packets'] and counters['compression_payload_bytes_saved'] == case['restored_native_payload_bytes']-case['received_payload_bytes'],
                actual_output_bins_complete=counters['actual_output_utc_second_bins_complete'],
                no_server_write_error=counters['write_errors'] == 0)
            case['passed'] = case['passed'] and all(checks.values())
            receipt['cases'].append(case)
        comparisons = []
        for count in args.participants:
            current = [c for c in receipt['cases'] if c['participants'] == count]
            raw = [c for c in current if c['mode'] == 'raw']
            compressed = [c for c in current if c['mode'] == 'compressed']
            complete = len(raw) == len(compressed) == args.repeat
            equal_trace = len({c['trace_sha256'] for c in current}) == 1
            equal_native = len({c['native_streams_sha256'] for c in current}) == 1
            comparison = {'participants': count, 'all_requested_runs_present': complete,
                          'same_frozen_input': equal_trace, 'identical_native_streams': equal_native,
                          'physical_integrity_passed': complete and equal_trace and equal_native and all(c['passed'] for c in current),
                          'offered_load_sustained_in_every_run': complete and all(c.get('all_offered_load_sustained', False) for c in current),
                          'cpu_reduction_claimed': False, 'public_capacity_claimed': False,
                          'race_instrumented': args.codec_race, 'performance_comparable': False,
                          'additional_direct_offloaded_bytes': 0}
            if complete and comparison['physical_integrity_passed']:
                for key in ('received_payload_bytes', 'outbound_payload_including_control_bytes', 'bidirectional_payload_including_control_bytes'):
                    values = [next(iter({c[key] for c in group})) if len({c[key] for c in group}) == 1 else None for group in (raw, compressed)]
                    comparison[key] = values
                    if None not in values:
                        comparison[key+'_reduction_percent'] = (values[0]-values[1])*100/values[0]
            comparison['server_cpu_seconds_by_mode'] = {mode: [c['server']['server_replay_cpu_seconds'] for c in current if c['mode'] == mode] for mode in ('raw', 'compressed')}
            comparison['send_seconds_by_mode'] = {mode: [c['replay_send_seconds'] for c in current if c['mode'] == mode] for mode in ('raw', 'compressed')}
            comparison['receive_complete_seconds_by_mode'] = {mode: [c['replay_receive_complete_seconds'] for c in current if c['mode'] == mode] for mode in ('raw', 'compressed')}
            comparison['copy_latency_by_mode'] = {mode: [c.get('observed_copy_latency') for c in current if c['mode'] == mode] for mode in ('raw', 'compressed')}
            comparisons.append(comparison)
        receipt['comparisons'] = comparisons
        receipt['source_sha256_after'] = {name: sha(ROOT/name) for name in measured}
        receipt['passed'] = p.returncode == 0 and bool(comparisons) and all(c['physical_integrity_passed'] for c in comparisons) and snapshot == receipt['source_sha256_after']
        for comparison in comparisons:
            comparison['performance_comparable'] = (not args.codec_race and comparison['physical_integrity_passed']
                                                     and snapshot == receipt['source_sha256_after'])
        receipt['performance_comparable'] = not args.codec_race and receipt['passed']
    except Exception as error:
        receipt['error'] = type(error).__name__+': '+str(error)
        raise
    finally:
        receipt['finished_utc'] = utc()
        receipt['evidence_sha256'] = {str(p.relative_to(output)): sha(p) for p in output.rglob('*') if p.is_file() and p != result_path}
        save(result_path, receipt)
    if not receipt['passed']:
        raise SystemExit('codec load failed; original failures/counts/logs retained')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--participants', type=int, nargs='+', default=[400, 1200])
    parser.add_argument('--steps', type=int, default=64)
    parser.add_argument('--duration-ms', type=int, default=22000)
    parser.add_argument('--repeat', type=int, default=3)
    parser.add_argument('--test-binary', type=Path)
    parser.add_argument('--reference-revision', help='Full local commit SHA already verified as main by the coordinator')
    parser.add_argument('--codec-comparison', action='store_true', help='Compare main raw relay versus authenticated compression using separate Go server/client processes')
    parser.add_argument('--codec-run-label', default='', help='Append a new labelled codec run inside an existing experiment directory without overwriting history')
    parser.add_argument('--codec-race', action='store_true', help='Build both codec test processes with Go race instrumentation; timing is not a performance result')
    args = parser.parse_args()
    if sys.platform != 'win32':
        parser.error('requires Windows process CPU sampling; no wall time substituted for CPU')
    if not 1 <= args.repeat <= 10 or not 8 <= args.steps <= 1024 or not 1000 <= args.duration_ms <= 600000 or any(p < 8 or p > 1200 or p%8 for p in args.participants):
        parser.error('invalid bounded synthetic load')
    if args.codec_comparison:
        run_codec_comparison(args)
        return
    if args.codec_race or args.codec_run_label:
        parser.error('--codec-race and --codec-run-label require --codec-comparison')
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    binary = args.test_binary.resolve() if args.test_binary else output/'qqt1-relay-load.test.exe'
    build_command = ['go', 'test', '-c', '-o', str(binary), './internal/server/probe']
    receipt = {'started_utc': utc(), 'phase': 'source_and_compile', 'test_binary': str(binary),
               'build_command': build_command if not args.test_binary else None, 'cases': [], 'production_measurement': False,
               'paused_work_resumed': False, 'direct_enabled': False, 'installed': False, 'deployed': False}
    save(output/'result.json', receipt)
    try:
        revision = subprocess.run(['git', 'rev-parse', 'HEAD'], cwd=ROOT, capture_output=True, text=True, check=True).stdout.strip()
        reference = args.reference_revision or revision
        if not re.fullmatch(r'[0-9a-f]{40}', reference):
            raise ValueError('reference must be a full existing local commit SHA')
        source_before = {name: sha(ROOT/name) for name in RELAYS}
        reference_hashes = {}
        reference_blobs = {}
        worktree_blobs = {}
        for name in RELAYS:
            original = subprocess.run(['git', 'show', reference+':'+name], cwd=ROOT, capture_output=True, check=True).stdout
            reference_hashes[name] = hashlib.sha256(original).hexdigest()
            reference_blobs[name] = subprocess.check_output(['git', 'rev-parse', reference+':'+name], cwd=ROOT).decode().strip()
            worktree_blobs[name] = subprocess.check_output(['git', 'hash-object', '--path='+name, name], cwd=ROOT).decode().strip()
        receipt.update(source_revision=revision, reference_main_revision=reference, reference_relay_sha256=reference_hashes,
                       source_relay_sha256=source_before, reference_main_relay_matches_source=reference_blobs == worktree_blobs,
                       reference_relay_git_blob=reference_blobs, worktree_relay_clean_git_blob=worktree_blobs,
                       reference_main_relay_raw_bytes_identical=reference_hashes == source_before,
                       source_comparison_meaning='Git clean-filter blob equality; raw SHA separately retained because existing checkout may use CRLF',
                       reference_main_status='caller-verified main revision; local Git object verified, not a fresh remote query by this runner',
                       measurement_source_sha256={name: sha(ROOT/name) for name in ('internal/server/probe/transport_traffic.go', 'internal/server/probe/qqt1_relay_trace_load_test.go', 'scripts/run-qqt1-relay-trace-load.py')})
        if reference_blobs != worktree_blobs:
            raise RuntimeError('unchanged-main relay comparison rejected: production relay differs from reference')
        if not args.test_binary:
            with (output/'compile.log').open('wb') as stream:
                built = subprocess.run(build_command, cwd=ROOT, stdout=stream, stderr=subprocess.STDOUT)
            receipt['build_exit_code'] = built.returncode
            if built.returncode:
                raise RuntimeError('scoped test compilation failed; inspect compile.log')
        receipt['test_binary_sha256'] = sha(binary)
        receipt['phase'] = 'physical_relay_measurement'
        save(output/'result.json', receipt)
        for participants in args.participants:
            for repetition in range(1, args.repeat+1):
                # Alternate order to expose warm-up/load noise rather than assign
                # every cold run to the rollback baseline.
                modes = ['legacy_full_routes', 'enabled_main']
                if repetition%2 == 0:
                    modes.reverse()
                for mode in modes:
                    receipt['cases'].append(run_case(binary, output, participants, args.steps, args.duration_ms, mode, repetition))
                    save(output/'result.json', receipt)
        comparisons = []
        for participants in args.participants:
            current = [c for c in receipt['cases'] if c['participants'] == participants]
            trace_hashes = {c['trace_sha256'] for c in current}
            stream_hashes = {c['receiver']['per_sender_receiver_streams_sha256'] for c in current}
            full = next(c for c in current if c['mode'] == 'legacy_full_routes')['receiver']['physical_received_payload_bytes']
            compact = next(c for c in current if c['mode'] == 'enabled_main')['receiver']['physical_received_payload_bytes']
            comparisons.append({'participants': participants, 'frozen_input_sha_identical': len(trace_hashes) == 1,
                                'all_native_streams_identical_across_modes_and_repetitions': len(stream_hashes) == 1,
                                'full_route_payload_bytes': full, 'enabled_main_payload_bytes': compact,
                                'existing_compaction_payload_savings_fraction': (full-compact)/full,
                                'per_physical_copy_route_bytes_saved': 36,
                                'additional_candidate_vs_same_main_relay_savings_bytes': 0,
                                'meaning': 'rollback flag vs already-enabled main mechanism; this dispatch changes measurement only, not a newly enabled DIRECT path'})
        receipt['comparisons'] = comparisons
        receipt['source_relay_sha256_after'] = {name: sha(ROOT/name) for name in RELAYS}
        receipt['passed'] = all(c['passed'] for c in receipt['cases']) and all(c['frozen_input_sha_identical'] and c['all_native_streams_identical_across_modes_and_repetitions'] for c in comparisons) and source_before == receipt['source_relay_sha256_after']
    except Exception as error:
        receipt['passed'] = False
        receipt['error'] = type(error).__name__+': '+str(error)
        receipt['failed_case_receipts'] = [str(p.relative_to(output)) for p in output.rglob('measurement-failed.json')]
        raise
    finally:
        receipt['finished_utc'] = utc()
        receipt['evidence_sha256'] = {str(p.relative_to(output)): sha(p) for p in output.rglob('*') if p.is_file() and p.name != 'result.json'}
        save(output/'result.json', receipt)
    if not receipt['passed']:
        raise SystemExit('measurement failed; failed counts/logs retained')


if __name__ == '__main__':
    main()
