import argparse
import json
from pathlib import Path
import subprocess

parser = argparse.ArgumentParser()
parser.add_argument('--test-exe', type=Path, required=True)
parser.add_argument('--fixtures', type=Path, required=True)
args = parser.parse_args()
fixture = json.loads(args.fixtures.read_text(encoding='utf8'))
names = ('login_key', 'offer', 'offer_plaintext', 'ack', 'ready', 'offer_peer3', 'ack_peer3', 'ready_peer3', 'offer_nat')
result = subprocess.run([str(args.test_exe)], input='\n'.join(fixture[name] for name in names)+'\n', text=True, encoding='ascii', capture_output=True, timeout=25)
print(result.stdout, end='')
if result.stderr:
    print(result.stderr, end='')
raise SystemExit(result.returncode)
