"""Test shipped Windows server using isolated disposable state and real resources."""
from pathlib import Path
import argparse
import ctypes
import json
import socket
import subprocess
import tempfile
import time

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('root', type=Path, help='release to check, never the live server')
parser.add_argument('--scratch-parent', type=Path, default=Path(tempfile.gettempdir()))
args = parser.parse_args()
root = args.root.resolve(strict=True)
scratch = Path(tempfile.mkdtemp(prefix='qqt-distribution-smoke-', dir=args.scratch_parent))
config = json.loads((root/'configs/server-directory-local-ui.json').read_text(encoding='utf-8-sig'))
def absolute_paths(node):
    if isinstance(node, dict):
        for k,v in node.items():
            if isinstance(v,str) and v and (k.endswith('_path') or k == 'client_root'):
                node[k] = str((root/'configs'/v).resolve())
            else:
                absolute_paths(v)
    elif isinstance(node,list):
        for child in node: absolute_paths(child)
absolute_paths(config)
config['capture_root'] = str(scratch/'captures')
config['log_file'] = str(scratch/'server.jsonl')
config['database_path'] = str(scratch/'test.sqlite')
config['gm_auth_path'] = str(scratch/'gm-auth.json')
config['gm_settings_path'] = str(scratch/'gm-settings.json')
# Do not load deployed endpoints or contend with any running local game.
config['network_settings_path'] = ''
config['gm_http_address'] = '127.0.0.1:0'
ports, reservations = {}, []
try:
    for listener in config['listeners']:
        old_port = int(listener['address'].rsplit(':', 1)[1])
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM if listener['network'] == 'udp' else socket.SOCK_STREAM)
        reservations.append(sock)
        sock.bind(('127.0.0.1', ports.get(old_port, 0)))
        ports[old_port] = sock.getsockname()[1]
        listener['address'] = '127.0.0.1:%d' % ports[old_port]
    for key, value in config['directory_hall'].items():
        if key.endswith('_port') and value in ports:
            config['directory_hall'][key] = ports[value]
finally:
    for sock in reservations: sock.close()
config['competitive_ai']['shared_library_path'] = str(root/'runtime/onnxruntime/windows-amd64/onnxruntime.dll')
assert Path(config['competitive_ai']['shared_library_path']).is_file()
(scratch/'config.json').write_text(json.dumps(config),encoding='utf-8')
with (scratch/'stdout.txt').open('w') as out, (scratch/'stderr.txt').open('w') as err:
    proc = subprocess.Popen([str(root/'runtime/bin/qqt-server-local.exe'), '-config', str(scratch/'config.json')], cwd=root, stdout=out,stderr=err,creationflags=subprocess.CREATE_NO_WINDOW)
    ready = False
    try:
        for _ in range(100):
            output = (scratch/'stdout.txt').read_text(encoding='utf-8')
            if 'server_ready' in output:
                report = next(json.loads(line) for line in output.splitlines() if 'server_ready' in line)
                for address in report['addresses']:
                    if address['network'] == 'tcp':
                        host, port = address['address'].rsplit(':', 1)
                        with socket.create_connection((host, int(port)), timeout=3): pass
                ready = True
                break
            if proc.poll() is not None: break
            time.sleep(0.1)
    finally:
        if proc.poll() is None:
            kernel = ctypes.WinDLL('kernel32',use_last_error=True)
            kernel.OpenEventW.argtypes=[ctypes.c_uint32,ctypes.c_int,ctypes.c_wchar_p]
            kernel.OpenEventW.restype=ctypes.c_void_p
            kernel.SetEvent.argtypes=[ctypes.c_void_p]
            kernel.CloseHandle.argtypes=[ctypes.c_void_p]
            handle=kernel.OpenEventW(2,False,f'Local\\QQTangLocalServerStop-{proc.pid}')
            if handle:
                kernel.SetEvent(handle)
                kernel.CloseHandle(handle)
            try: proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                proc.terminate()
                proc.wait()
print('Evidence:',scratch)
print('READY:',ready,'EXIT:',proc.returncode)
print((scratch/'stderr.txt').read_text(encoding='utf-8'))
assert ready and proc.returncode==0
