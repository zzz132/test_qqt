"""Validate C++ bounded reliability against Go wire fixtures and pinned QQTPPP.

No installed client is changed or started. The original x86 receiver is executed
offline; this is not a scene snapshot, full native ACK sender, or public NAT QA.
"""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

from importlib.util import module_from_spec, spec_from_file_location

parser = argparse.ArgumentParser()
parser.add_argument('--test-exe', type=Path, required=True)
parser.add_argument('--fixtures', type=Path, required=True)
parser.add_argument('--client-dir', type=Path, required=True)
parser.add_argument('--report', type=Path, required=True)
args = parser.parse_args()
fixture = json.loads(args.fixtures.read_text(encoding='utf8'))
lines = [fixture[key] for key in ('login_key', 'link_key', 'audit', 'shadow_ack', 'committed_ack')]
lines.append(str(len(fixture['cases'])))
for case in fixture['cases']:
    lines.extend([case['native'], *case['frames']])
run = subprocess.run([str(args.test_exe)], input='\n'.join(lines)+'\n', capture_output=True, text=True, encoding='ascii', timeout=25)
if run.returncode:
    print(run.stdout)
    print(run.stderr)
    raise SystemExit(run.returncode)
outputs = [json.loads(line) for line in run.stdout.splitlines()]
assert len(outputs) == len(fixture['cases'])
spec = spec_from_file_location('qqt_native_receive_probe', Path(__file__).with_name('verify-native-room-peer-receive.py'))
native = module_from_spec(spec)
spec.loader.exec_module(native)
dll, crt = args.client_dir/'QQTPPP.dll', Path('C:/Windows/SysWOW64/msvcrt.dll')
results = []
for case, output in zip(fixture['cases'], outputs):
    original = bytes.fromhex(case['native'])
    assert output['inputs'] == [case['native'], case['native']], 'original native retry suppressed or changed'
    reference = native.NativeReceiver(dll, crt, original, case['game_id'])
    candidate = native.NativeReceiver(dll, crt, original, case['game_id'])
    for data in (original, original):
        reference.receive(data)
    for data in output['inputs']:
        candidate.receive(bytes.fromhex(data))
    assert reference.deliveries == candidate.deliveries
    # Compare the original native module's bounded writable state, not only the
    # gameplay callback. Same byte sequence must preserve native ACK/high water.
    for address, count in ((native.OBJ-16, 0x10000), (native.MAIN, 0x100000)):
        assert bytes(reference.u.mem_read(address, count)) == bytes(candidate.u.mem_read(address, count))
    results.append(dict(name=case['name'], passed=True, native_inputs=2, native_deliveries=len(candidate.deliveries),
                        receiver_state_identical=True, instructions=candidate.instructions))
report = dict(passed=True, cpp_exe_sha256=hashlib.sha256(args.test_exe.read_bytes()).hexdigest(),
              qqtppp_sha256=native.PPP_SHA, crt_sha256=native.CRT_SHA, cases=results,
              coverage='Go/CNG audit format, shadow versus commit receipt, independent peer/server ACK, bounded failure and cross-path same-instance dedup',
              limitations='No production audit sink, native snapshot serialization/injection, actual game process, host migration or public capacity acceptance.')
args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf8')
print(json.dumps(dict(passed=True, cases=len(results), native_original_inputs=sum(c['native_inputs'] for c in results), report=str(args.report)), ensure_ascii=False))
