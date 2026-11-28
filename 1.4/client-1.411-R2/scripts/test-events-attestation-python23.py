"""Exercise real Python 2.3 event callbacks with dropped/reordered receipts.

Reads a retail interpreter only; widget, transport and native APIs are doubles.
Does not start the game, load a plugin, upload data or modify client files.
"""
import argparse
import importlib.util
import hashlib
import json
import os
from pathlib import Path
import subprocess
import struct
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


CHECKS = r'''
def receipt(body, source=0):
    return qqtReceiveEvent('\xcf\xb5\xcd\xb3',source,'QQT_EVENT|%d|%s'%(account,body))
qqtEventCheckAssets=lambda:''
native_state=(2,2,300,0,0,0)
def status():return native_state
qqtNativeFeatures.contest_status=status
def attest_commands():return [s for s in sent if s.startswith('/qqt events attest ')]
def begin(run):
    global scene
    scene='game';qqtEventResetAccount(account)
    receipt('BEGIN|%s|damage|1650'%run);receipt('FLUSH|'+run)

run='a'*32
if server_ack:
    server_fields=server_ack.split('|')
    assert len(server_fields)==8 and server_fields[4:]==['2','300','0','matched']
    account=long(server_fields[1]);run=server_fields[3]
begin(run);sent[:]=[];qqtEventPump(50)
assert len(attest_commands())==1
# A native send success is deliberately dropped by the control transport.
qqtEventPump(1000)
assert len(attest_commands())==2,'send success incorrectly stopped summary retries'
receipt('ACK|'+run)
qqtEventPump(1000)
assert len(attest_commands())==3,'uncorrelated legacy receipt stopped retries'
receipt('ACK2|%s|1|100|0|matched'%run)
receipt('ACK2|%s|2|300|0|matched'%('b'*32))
receipt('ACK2|%s|2|300|0|matched'%run,source=7)
qqtEventPump(1000)
assert len(attest_commands())==4,'stale, foreign or spoofed receipt stopped retries'
if server_ack:qqtReceiveEvent('\xcf\xb5\xcd\xb3',0,server_ack)
else:receipt('ACK2|%s|2|300|0|matched'%run)
qqtEventPump(1000)
assert len(attest_commands())==4,'exact receipt failed to stop retries'
print 'PASS: dropped send/ACK retries, old summary/wrong run/source rejected, exact ACK2 stops'

# New accepted damage invalidates the previous receipt and needs its own ACK.
native_state=(2,3,450,0,0,0);qqtEventPump(50)
assert len(attest_commands())==5 and attest_commands()[-1].endswith(' 3 450 0')
receipt('ACK2|%s|2|300|0|matched'%run);qqtEventPump(1000)
assert len(attest_commands())==6
receipt('ACK2|%s|3|450|0|matched'%run);qqtEventPump(1000)
assert len(attest_commands())==6
print 'PASS: later damage requires a fresh correlated receipt'

run='c'*32;begin(run);sent[:]=[]
for ignored in range(14):qqtEventPump(1000)
count=len(attest_commands());assert 1<=count<=8
qqtEventPump(1000);assert len(attest_commands())==count,'retry exceeded server drain grace'
receipt('FLUSH|'+run);receipt('BEGIN|%s|damage|1650'%run)
qqtEventPump(1000);assert len(attest_commands())==count,'duplicate lifecycle message renewed retry grace'
receipt('END|%s|quit|5000|0|450|false|false|0|incomplete'%run)
qqtEventPump(1000);assert len(attest_commands())==count
print 'PASS: bounded retry budget and END lifecycle cancel'

run='d'*32;begin(run);sent[:]=[];qqtEventPump(50)
account+=1;qqtEventPump(1000);qqtEventPump(1000)
assert len(attest_commands())==1 and not qqtEventRun,'account change leaked an old summary'
print 'PASS: account change cancels old summary retries'

# An immediate local send failure also retries without spinning each frame.
run='e'*32;begin(run);attempts=[];real_send=feature_module.feature_command
def failed_send(inRoom,value):attempts.append(value);return 0
feature_module.feature_command=failed_send
qqtEventPump(50);qqtEventPump(50)
assert len(attempts)==1
qqtEventPump(1000);assert len(attempts)==2
feature_module.feature_command=real_send
qqtEventPump(1000)
assert attest_commands()[-1].startswith('/qqt events attest '+run)
print 'PASS: immediate send failure is retried with bounded cadence'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output-root', type=Path, required=True)
    parser.add_argument('--events-source', type=Path)
    parser.add_argument('--formal-pyc', type=Path,
                        help='Compile an in-memory events-only replacement in this exact read-only formal PYC')
    parser.add_argument('--server-vectors', type=Path)
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    fixture = load('event_fixture', ROOT / 'scripts/test-events-python23.py')
    patch = load('ui_patch', ROOT / 'scripts/patch-python23-feature-ui.py')
    events_path = args.events_source or ROOT / 'scripts/feature-ui/events_fragment.py'
    events = patch.ascii_gbk_source(events_path.read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii'))
    controls = patch.ascii_gbk_source((ROOT / 'scripts/feature-ui/feature_commands_fragment.py').read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii'))
    report = {}
    script = ''
    if args.formal_pyc:
        sys.path.insert(0, str(ROOT / 'build-assets/pytools'))
        from xdis.load import load_module
        original = args.formal_pyc.read_bytes()
        baseline = hashlib.sha256(original).hexdigest()
        if baseline != 'a09abb6200c49976ffc33a1fc747e1cca6a3353dd21057d11ec9a45c9e18d701':
            raise ValueError('unexpected formal uiMain.pyc hash')
        version, _, _, code, *_ = load_module(str(args.formal_pyc))
        assert version == (2, 3)
        payloads = [(i, v.encode('latin1') if isinstance(v, str) else v)
                    for i, v in enumerate(code.co_consts) if isinstance(v, (str, bytes))
                    and b'QQT_FEATURE_UI_V1' in (v.encode('latin1') if isinstance(v, str) else v)]
        assert len(payloads) == 1
        index, payload = payloads[0]
        start = payload.index(b'# coding: ascii\n# QQT_EVENTS_UI_V2:')
        end = payload.index(b'\n# coding: ascii\n# Display-only namespace.', start)
        replacement = events.encode('ascii').rstrip(b'\r\n') + b'\n'
        candidate = payload[:start] + replacement + payload[end:]
        serialized = b's' + struct.pack('<i', len(payload)) + payload
        updated = b's' + struct.pack('<i', len(candidate)) + candidate
        assert original.count(serialized) == 1
        candidate_pyc = original.replace(serialized, updated, 1)
        assert candidate_pyc.replace(updated, serialized, 1) == original
        assert candidate[:start] == payload[:start] and candidate[start+len(replacement):] == payload[end:]
        function = payload.index(b'def qqtSendFeatureCommand(')
        controls_start = payload.rfind(b'# coding: ascii', 0, function)
        controls_end = payload.index(b'\n# coding:', function)
        controls = payload[controls_start:controls_end].decode('ascii')
        script += 'compile(%r,"formal-uiMain-events-only","exec")\nprint "PASS: exact formal payload with events-only replacement compiled in Python 2.3"\n' % candidate.decode('ascii')
        report = dict(baseline_pyc_sha256=baseline, root_const_index=index,
                      old_event_bounds=[start, end], old_payload_sha256=hashlib.sha256(payload).hexdigest(),
                      candidate_payload_sha256=hashlib.sha256(candidate).hexdigest(),
                      in_memory_candidate_pyc_sha256=hashlib.sha256(candidate_pyc).hexdigest(),
                      outside_fragment_byte_identical=True, exact_inverse_to_baseline=True,
                      actual_client_written=False, original_controls_executed=True)
    server_ack = ''
    if args.server_vectors:
        records = (args.server_vectors / 'wire-ACK2.txt').read_text(encoding='utf-8').splitlines()
        server_ack, = [r for r in records if '|ACK2|' in r]
    script += fixture.FIXTURE + '\nserver_ack=' + repr(server_ack) + '\n'
    for source in (controls, events):
        script += '\nexec ' + repr(source) + '\n'
    script += CHECKS
    output = args.output_root.resolve()
    output.relative_to(Path(r'E:\QQ堂').resolve())
    output.mkdir(parents=True, exist_ok=True)
    powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    with tempfile.TemporaryDirectory(prefix='attest-', dir=output) as directory:
        helper = Path(directory) / 'fixture.py'
        helper.write_bytes(script.encode('ascii'))
        subprocess.run([str(powershell), '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
                        '-File', str(ROOT / 'scripts/run-python23.ps1'), '-PythonDll',
                        str(args.client.resolve() / 'python23.dll'), '-ScriptFile', str(helper)], check=True)
    if args.report:
        report.update(python23_callbacks='passed', actual_server_ACK2_vector_used=bool(server_ack))
        args.report.resolve().relative_to(Path(r'E:\QQ堂').resolve())
        args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
