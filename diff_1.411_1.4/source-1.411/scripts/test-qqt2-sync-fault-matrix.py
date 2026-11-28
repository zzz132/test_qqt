"""Replay production-relay fixtures through the existing pinned native receiver.

This uses the ordinary QQTPPP network receive boundary only. Virtual loss and
delay happen after the real Go loopback writes. No DLL initializer, scene, native
sender/ACK lifecycle, game process or network service runs. --require-complete
is deliberately strict: loss without an exercised retry source must not PASS.
"""
import argparse
from collections import Counter
import hashlib
import importlib.util
import json
from pathlib import Path
import time


def validate_fixture(mode, fixture):
    """Reject empty/ill-bound evidence before loading or executing native code."""
    cases = fixture.get('cases') if isinstance(fixture, dict) else fixture
    if not isinstance(cases, list) or not cases:
        raise ValueError('fixture requires non-empty cases')
    selected = 0
    for case in cases:
        if not isinstance(case, dict) or case.get('players') not in (2, 3, 4, 8):
            raise ValueError('case requires supported players: 2, 3, 4 or 8')
        count = case['players']
        if mode in ('matrix', 'sender'):
            if not isinstance(fixture, dict):
                raise ValueError('matrix/sender fixture requires an object with cases')
            streams = case.get('streams')
            if not isinstance(streams, list) or not streams:
                raise ValueError('case requires non-empty streams')
            pairs = set()
            for stream in streams:
                sender, recipient = stream.get('sender'), stream.get('recipient')
                if not isinstance(sender, int) or not isinstance(recipient, int) or not 1 <= sender <= count or not 1 <= recipient <= count or sender == recipient:
                    raise ValueError('invalid sender/recipient binding')
                if (sender, recipient) in pairs:
                    raise ValueError('duplicate sender/recipient stream')
                pairs.add((sender, recipient))
                packets, schedule = stream.get('packets'), stream.get('schedule')
                if not isinstance(packets, list) or not packets or not isinstance(schedule, list):
                    raise ValueError('stream requires non-empty packets and a schedule list')
                indexes = [p.get('index') for p in packets]
                if any(not isinstance(i, int) or i < 1 for i in indexes) or len(set(indexes)) != len(indexes):
                    raise ValueError('packet indices must be unique positive integers')
                if any(item.get('index') not in indexes for item in schedule):
                    raise ValueError('schedule references an unknown packet')
            if len(pairs) != count*(count-1):
                raise ValueError('fixture must include every directed room-peer stream')
            if case.get('profile') == 'first_packet_lost':
                selected += 1
        else:
            recipient = case.get('recipient')
            if not isinstance(recipient, int) or not 1 <= recipient <= count:
                raise ValueError('invalid recipient binding')
            if mode == 'retry-receive':
                sender = case.get('sender')
                if not isinstance(sender, int) or not 1 <= sender <= count or sender == recipient:
                    raise ValueError('invalid retry sender binding')
    if mode == 'sender' and not selected:
        raise ValueError('sender fixture has no first_packet_lost cases')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--fixtures', type=Path, required=True)
    parser.add_argument('--client-dir', type=Path, required=True)
    parser.add_argument('--crt', type=Path, default=Path('C:/Windows/SysWOW64/msvcrt.dll'))
    parser.add_argument('--report', type=Path, required=True)
    parser.add_argument('--require-complete', action='store_true')
    parser.add_argument('--mode', choices=('matrix', 'stage', 'sender', 'retry-receive'), default='matrix')
    args = parser.parse_args()
    fixture = json.loads(args.fixtures.read_text(encoding='utf8'))
    validate_fixture(args.mode, fixture)
    spec = importlib.util.spec_from_file_location('qqt2_native_receive', Path(__file__).with_name('verify-native-room-peer-receive.py'))
    native = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(native)
    started, cpu_started = time.time(), time.process_time()
    if args.mode != 'matrix':
        return boundary_mode(args, native, fixture)
    results = []
    for case in fixture['cases']:
        streams = []
        for stream in case['streams']:
            packets = {p['index']: p for p in stream['packets']}
            first = packets[min(packets)]
            receiver = native.NativeReceiver(args.client_dir/'QQTPPP.dll', args.crt,
                                             bytes.fromhex(first['datagram']), 77, stream['recipient'])
            for item in stream['schedule']:
                receiver.receive(bytes.fromhex(packets[item['index']]['datagram']))
            wanted = {p['compact']: p for p in packets.values()}
            observed = Counter(d['compact'] for d in receiver.deliveries)
            foreign = set(observed)-set(wanted)
            missing = [p for compact, p in wanted.items() if not observed[compact]]
            duplicate_callbacks = sum(max(0, count-1) for count in observed.values())
            clean_required = case['profile'] in ('clean', 'delay_30ms', 'delay_100ms', 'delay_300ms')
            streams.append(dict(sender=stream['sender'], recipient=stream['recipient'],
                                expected=len(wanted), injected_inputs=len(stream['schedule']),
                                injected_loss=stream['missing'], injected_duplicates=stream['duplicates'],
                                callbacks=len(receiver.deliveries), unique_callbacks=len(observed),
                                missing_indices=[p['index'] for p in missing],
                                missing_by_kind=dict(Counter(p['kind'] for p in missing)),
                                duplicate_callbacks=duplicate_callbacks, foreign_callbacks=len(foreign),
                                all_fixture_events_delivered=not missing and not foreign,
                                last_virtual_delivery_ms=max((x['due_ms'] for x in stream['schedule']), default=None),
                                actual_native_instructions=receiver.instructions,
                                invariant_pass=not foreign and not duplicate_callbacks and (not clean_required or not missing)))
        results.append(dict(players=case['players'], profile=case['profile'], streams=streams,
                            all_fixture_events_delivered=all(s['all_fixture_events_delivered'] for s in streams),
                            invariant_pass=all(s['invariant_pass'] for s in streams)))
        print(json.dumps(dict(players=case['players'], profile=case['profile'],
                              missing=sum(len(s['missing_indices']) for s in streams),
                              duplicate_callbacks=sum(s['duplicate_callbacks'] for s in streams)), ensure_ascii=False), flush=True)
    invariants = all(c['invariant_pass'] for c in results)
    complete = all(c['all_fixture_events_delivered'] for c in results)
    report = dict(scope='pinned ordinary QQTPPP receive boundary, virtual post-loopback fault schedule',
                  fixtures_sha256=hashlib.sha256(args.fixtures.read_bytes()).hexdigest(),
                  qqtppp_sha256=native.PPP_SHA, crt_sha256=native.CRT_SHA,
                  invariant_pass=invariants, all_fixture_events_delivered=complete,
                  full_multiplayer_acceptance='not_proven', native_sender_ack_lifecycle='not_executed',
                  snapshot_injection='not_executed_by_this_harness', direct_fallback='not_executed_by_this_harness',
                  wall_seconds=time.time()-started, process_cpu_seconds=time.process_time()-cpu_started,
                  limits=['No rendered people/NPCs/bubbles or scene-state convergence.',
                          'Loss gaps do not prove the full original client fails: its retry sender and ACK exchange were not run.',
                          'Virtual schedule times are not measured public-network recovery latency.',
                          'Original Go traffic counts represent successful server writes, including intentionally discarded copies.'],
                  cases=results)
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf8')
    return 0 if invariants and (complete or not args.require_complete) else 1


def boundary_mode(args, native, fixture):
    """Explicit limited production boundaries; never an invented retry model."""
    results = []
    if args.mode == 'stage':
        for case in fixture:
            receiver = native.NativeReceiver(args.client_dir/'QQTPPP.dll', args.crt,
                                             bytes.fromhex(case['current']), case['game_id'], case['recipient'])
            receiver.receive(bytes.fromhex(case['current']))
            assert [d['compact'] for d in receiver.deliveries] == [case['current_compact']]
            receiver.receive(bytes.fromhex(case['late_old']))
            results.append(dict(players=case['players'], game_id=case['game_id'], recipient=case['recipient'],
                                current_delivered=True, old_reached_compact_callback=any(d['compact'] == case['old_compact'] for d in receiver.deliveries),
                                callbacks=len(receiver.deliveries)))
        passed = not any(c['old_reached_compact_callback'] for c in results)
        report = dict(boundary='ordinary native token filter before compact callback', strict_old_frame_filter_pass=passed,
                      full_gameplay_game_id_filter='not_executed', cases=results)
    elif args.mode == 'sender':
        spec = importlib.util.spec_from_file_location('qqt2_pending_sender', Path(__file__).with_name('test-native-peer-retransmit.py'))
        pending = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(pending)
        for case in fixture['cases']:
            if case['profile'] != 'first_packet_lost':
                continue
            handled = set()
            for stream in case['streams']:
                if stream['sender'] in handled:
                    continue
                handled.add(stream['sender'])
                first = stream['packets'][0]
                raw = bytes.fromhex(first['datagram'])
                item = dict(game_id=77, compact=first['compact'], batch=raw[18+6*raw[17]:].hex())
                # Original unpatched DLL retry selector: queued pending-record
                # virtual methods and clock remain the existing fixture boundary.
                early = pending.PendingSender(args.client_dir, args.crt, item, 2999)
                early.send()
                assert not early.sent
                sender = pending.PendingSender(args.client_dir, args.crt, item, 3000)
                sender.send()
                assert len(sender.sent) == 1
                results.append(dict(players=case['players'], sender=stream['sender'],
                                    compact=first['compact'], plaintext_retry=sender.sent[0].hex(),
                                    original_retry_at_2999ms=False, original_retry_at_3000ms=True))
        passed = True
        report = dict(boundary='original QQTPPP pending selector and batch serialization',
                      production_250ms_policy='not_executed', native_pending_virtual_methods='fixture',
                      native_ack_lifecycle='not_executed', cases=results)
    else:
        for case in fixture:
            receiver = native.NativeReceiver(args.client_dir/'QQTPPP.dll', args.crt,
                                             bytes.fromhex(case['later']), 77, case['recipient'])
            # First package lost, later package arrives, followed by the actual
            # original DLL retry routed through the actual production Go relay.
            receiver.receive(bytes.fromhex(case['later']))
            assert not any(d['compact'] == case['compact'] for d in receiver.deliveries)
            receiver.receive(bytes.fromhex(case['retry']))
            delivered = sum(d['compact'] == case['compact'] for d in receiver.deliveries)
            results.append(dict(players=case['players'], sender=case['sender'], recipient=case['recipient'],
                                missing_before=1, missing_after=int(delivered == 0), retry_callbacks=delivered))
        passed = all(c['retry_callbacks'] == 1 for c in results)
        report = dict(boundary='original pending selector -> fixture encryption/envelope -> production relay -> original native receiver',
                      passed=passed, full_native_ack_lifecycle='not_executed', rendered_scene='not_executed', cases=results)
    report.update(fixtures_sha256=hashlib.sha256(args.fixtures.read_bytes()).hexdigest(), qqtppp_sha256=native.PPP_SHA, crt_sha256=native.CRT_SHA)
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf8')
    print(json.dumps(dict(mode=args.mode, passed=passed, cases=len(results)), ensure_ascii=False))
    return 0 if passed else 1


if __name__ == '__main__':
    raise SystemExit(main())
