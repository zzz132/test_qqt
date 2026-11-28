"""Prove why malformed batch envelopes must be rejected before native relay.

Reuses the hash-pinned, bounded QQTPPP receiver oracle. No PE initializer,
socket, game process, cheat module, gameplay callback or renderer is executed.
PASS means the original receiver rejects the outer tail but hands off the
compact inner tail; the corresponding Go test must prevent either relay.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-dir', type=Path, required=True)
    parser.add_argument('--crt', type=Path, default=Path('C:/Windows/SysWOW64/msvcrt.dll'))
    parser.add_argument('--fixtures', type=Path, required=True)
    parser.add_argument('--control-fixtures', type=Path, required=True)
    parser.add_argument('--report', type=Path, required=True)
    args = parser.parse_args()
    spec = importlib.util.spec_from_file_location('qqt4_receiver_oracle', Path(__file__).with_name('verify-native-room-peer-receive.py'))
    oracle = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(oracle)
    raw = args.fixtures.read_bytes()
    cases = json.loads(raw)
    if {c['name'] for c in cases} != {'batch_trailing_byte', 'compact_trailing_byte'} or len(cases) != 2:
        raise ValueError('Expected exactly the two synthetic envelope fixtures')
    controls_raw = args.control_fixtures.read_bytes()
    controls = json.loads(controls_raw)
    if len(controls) != 7 or any(not c['name'].startswith('game_') for c in controls):
        raise ValueError('Expected the seven existing native GameID/ACK controls')
    expected_delivery = {'batch_trailing_byte': False, 'compact_trailing_byte': True}
    results = []
    cases = controls + cases
    for case in cases:
        # Preserve the existing oracle's registered-peer fixture exactly. It
        # proves envelope delivery, not actor identity or scene application.
        data = oracle.wrap_batch(bytes.fromhex(case['batch']))
        native = oracle.NativeReceiver(args.client_dir / 'QQTPPP.dll', args.crt, data, case['game_id'])
        try:
            native.receive(bytes(data))
        except Exception as exc:
            print(json.dumps(dict(case=case['name'], error=str(exc), recent=list(native.recent),
                                  deliveries=native.deliveries)))
            raise
        expected = expected_delivery.get(case['name'], True)
        reached = len(native.deliveries) == 1 and native.deliveries[0]['compact'] == case['compact']
        if (expected and not reached) or (not expected and native.deliveries):
            raise AssertionError(f"{case['name']}: native delivery differs from bounded receiver contract")
        results.append(dict(name=case['name'], reached_gameplay_sink=reached, instructions=native.instructions))
    report = dict(passed=True, purpose='original_native_receiver_requires_pre_relay_envelope_guard',
                  fixtures_sha256=hashlib.sha256(raw).hexdigest(), qqtppp_sha256=oracle.PPP_SHA,
                  controls_sha256=hashlib.sha256(controls_raw).hexdigest(),
                  crt_sha256=oracle.CRT_SHA, cases=results,
                  limitations='Offline bounded original receive instructions only; gameplay sink records bytes. No scene event execution, GUI, crash, public server, or original cheat run.')
    with args.report.open('x', encoding='utf-8') as stream:
        json.dump(report, stream, ensure_ascii=False, indent=2)
        stream.write('\n')
    print(json.dumps(report, ensure_ascii=False))


if __name__ == '__main__':
    main()
