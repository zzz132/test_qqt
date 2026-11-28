"""Offline by default; explicit opt-in adds an owned loopback-only ETW probe.

Uncompiled helpers are reported as skipped. The live probe never targets a game
or a remote machine; it creates its own client and echo servers in a temp folder.
"""
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import threading
import time
import unittest

ROOT = Path(__file__).parent
EXE = next((p for p in (ROOT / 'client_traffic_fix.exe', ROOT / 'client_traffic.exe')
            if p.is_file()), None)


@unittest.skipIf(EXE is None, 'Native helper not compiled; run build-client-traffic.ps1 first')
class ClientTrafficTests(unittest.TestCase):
    def test_synthetic_aggregation_schema(self):
        result = subprocess.run([str(EXE), '--self-test'], capture_output=True,
                                text=True, timeout=10, check=True)
        obj = json.loads(result.stdout)
        self.assertEqual(obj['schema'], 'qqt-client-traffic-v1')
        self.assertEqual(obj['record_sequence'], 1)
        self.assertEqual(obj['status'], 'passed_synthetic_only')
        self.assertIs(obj['etw_started'], False)
        counts = {(r['scope'], r['protocol'], r['ip_version'], r['direction'], r['kind']): r
                  for r in obj['totals']}
        self.assertEqual(counts[('server_game', 'tcp', 4, 'send', 'data')]['bytes'], 100)
        self.assertEqual(counts[('peer_explicit', 'udp', 6, 'receive', 'data')]['bytes'], 243)
        self.assertEqual(counts[('client_other', 'tcp', 4, 'receive', 'data')]['bytes'], 123)
        # Fingerprint matches never remove potentially legitimate events.
        self.assertEqual(counts[('server_game', 'tcp', 4, 'send', 'retransmit')]['events'], 2)
        self.assertEqual(counts[('server_game', 'tcp', 4, 'receive', 'data')]['bytes'], 160)

    def test_missing_arguments_fail_before_capture(self):
        result = subprocess.run([str(EXE)],
                                capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 1)
        self.assertEqual(json.loads(result.stdout)['stage'],
                         'pid_expected_exe_server_out_stop_file_required')

    @unittest.skipUnless(os.environ.get('QQT_TRAFFIC_OWN_LOOPBACK_TEST') == '1',
                         'Explicit opt-in required: only owned loopback sockets and ETW session')
    def test_owned_loopback_real_tcp_udp(self):
        halt = threading.Event()
        with tempfile.TemporaryDirectory(prefix='qqt-traffic-owned-probe-') as temp:
            root = Path(temp).resolve()
            child_exe = root / 'Client.exe'
            shutil.copy2(EXE, child_exe)
            go, finish, stop, output = (root / name for name in ('go', 'finish', 'stop', 'probe.jsonl'))
            with socket.socket() as tcp, socket.socket(type=socket.SOCK_DGRAM) as udp:
                tcp.bind(('127.0.0.1', 0)); port = tcp.getsockname()[1]
                tcp.listen(); tcp.settimeout(2)
                udp.bind(('127.0.0.1', port)); udp.settimeout(0.2)
                def tcp_echo():
                    try:
                        conn, _ = tcp.accept()
                        with conn:
                            conn.settimeout(0.2)
                            while not halt.is_set():
                                try: data = conn.recv(1024)
                                except socket.timeout: continue
                                if not data: break
                                conn.sendall(data)
                    except OSError: pass
                def udp_echo():
                    while not halt.is_set():
                        try:
                            data, addr = udp.recvfrom(1024)
                            udp.sendto(data, addr)
                        except socket.timeout: continue
                        except OSError: break
                workers = [threading.Thread(target=f, daemon=True) for f in (tcp_echo, udp_echo)]
                for worker in workers: worker.start()
                client = capture = None
                try:
                    client = subprocess.Popen([str(child_exe), '--probe-client', str(port),
                        str(go), str(finish)], stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                        text=True, creationflags=getattr(subprocess, 'CREATE_NO_WINDOW', 0))
                    self.assertEqual(json.loads(client.stdout.readline())['probe'], 'ready')
                    capture = subprocess.Popen([str(EXE), '--pid', str(client.pid),
                        '--expected-exe', str(child_exe), '--server', '127.0.0.1',
                        '--server-port', str(port), '--out', str(output), '--stop-file', str(stop)],
                        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                        creationflags=getattr(subprocess, 'CREATE_NO_WINDOW', 0))
                    ready = json.loads(capture.stdout.readline())
                    if ready.get('type') == 'error' and ready.get('win32_code') == 5:
                        self.skipTest('Windows denied ETW access (5); live probe not validated')
                    self.assertEqual(ready['type'], 'ready')
                    time.sleep(0.5)
                    go.touch()
                    payload = json.loads(client.stdout.readline())
                    self.assertEqual(payload['probe'], 'finished')
                    time.sleep(2)
                    stop.touch()
                    tail, errors = capture.communicate(timeout=10)
                    rows = [json.loads(line) for line in output.read_text().splitlines()]
                    final = next(row for row in rows if row['type'] == 'final')
                    data = {(r['protocol'], r['direction']): r for r in final['totals']
                            if r['scope'] == 'server_game' and r['kind'] == 'data'}
                    # Exact known payload sizes distinguish endpoint/size errors.
                    for protocol, expected in [('tcp', 1280), ('udp', 1920)]:
                        for direction in ('send', 'receive'):
                            self.assertIn((protocol, direction), data, final)
                            self.assertEqual(data[(protocol, direction)]['bytes'], expected, final)
                    self.assertEqual(final['events_lost'], 0)
                    self.assertEqual(final['buffers_lost'], 0)
                    self.assertEqual(final['unknown_endpoint_target'], 0)
                    self.assertTrue(final['own_session_stopped'])
                    self.assertEqual(final['consumer_status'], 0)
                    print('OWN_LOOPBACK_RESULT=' + json.dumps({'data': list(data.values()),
                        'coverage': final['coverage'], 'duplicate_candidates': final['duplicate_candidates']}))
                finally:
                    stop.touch(); finish.touch(); halt.set()
                    for process in (capture, client):
                        if process is not None:
                            try: process.communicate(timeout=5)
                            except subprocess.TimeoutExpired:
                                process.terminate(); process.communicate(timeout=5)
                    for worker in workers: worker.join(timeout=2)


if __name__ == '__main__':
    unittest.main()
