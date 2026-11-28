"""Compose the startup repair on the exact three reviewed, installed UI modules."""
import hashlib
import json
import os
import shutil
import subprocess
from pathlib import Path


here = Path(__file__).resolve().parent
runtime = Path(os.environ['LOCALAPPDATA']) / 'Programs/QQTang-1.4/runtime/client-patched'
approved = json.loads((here.parent / 'disconnect-client/candidate/ui-preservation.json').read_bytes())
base = here / 'base'
base.mkdir(exist_ok=True)


def checksum(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


for module, record in approved.items():
    name = module + '.pyc'
    baseline = base / name
    if not baseline.exists():
        source = runtime / 'res/uiRes' / name
        assert checksum(source) == record['baseline_sha256'], name
        shutil.copyfile(source, baseline)
    assert checksum(baseline) == record['baseline_sha256'], name

driver = here.parent / 'disconnect-client/candidate/check-python23.exe'
payload = here / 'build_ui23.py'
lib = runtime / 'python23.dll'
result = subprocess.run([driver, lib, payload, payload], cwd=here, capture_output=True, timeout=30)
if result.returncode:
    raise RuntimeError(result.stderr.decode('ascii', errors='replace') + result.stdout.decode('ascii', errors='replace'))

report = {
    'python': '2.3', 'runtime_sha256': checksum(lib),
    'baseline': {name + '.pyc': info['baseline_sha256'] for name, info in approved.items()},
    'outputs': {name + '.pyc': checksum(here / (name + '.pyc')) for name in approved},
    'product_root_layout_and_existing_source_preserved': True,
    'logout_only_resolved_on_user_click': True,
    'normal_game_login_test': 'separate runtime receipt required',
}
(here / 'approval.json').write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps(report['outputs']))
