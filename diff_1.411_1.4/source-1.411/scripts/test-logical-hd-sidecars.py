"""Exercise every unique staged original plane through the HD GFX adapter."""
import argparse
import hashlib
import importlib.util
import json
import shutil
import struct
import subprocess
from pathlib import Path

import numpy as np
from PIL import Image

p = argparse.ArgumentParser()
p.add_argument('--staging', type=Path, required=True)
p.add_argument('--output', type=Path, required=True)
p.add_argument('--client', type=Path, required=True)
p.add_argument('--capture-proxy', type=Path, required=True)
p.add_argument('--compiler', type=Path, required=True)
p.add_argument('--runtime', action='store_true', help='Use the production factory opt-in loader in the test-only proxy')
a = p.parse_args()
repo = Path(__file__).resolve().parents[1]
client = a.client.resolve(strict=True)
out = a.output.resolve()
assert not out.exists()
for source_root in (client, a.staging.resolve(strict=True)):
    assert source_root != out and source_root not in out.parents and out not in source_root.parents
report = json.loads((a.staging / 'verification.json').read_text(encoding='utf-8'))
assert report['unresolved_conflict_keys'] == 0
spec = importlib.util.spec_from_file_location('native_dimg', repo/'scripts/test-client-dimg-loader.py')
parser = importlib.util.module_from_spec(spec)
spec.loader.exec_module(parser)
out.mkdir(parents=True)
for relative in ['GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp']:
    target = out/relative
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(client/relative, target)
shutil.copy2(a.capture_proxy, out/'d3d8.dll')
assert hashlib.sha256((out/'GFX.dll').read_bytes()).hexdigest() == 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386'
if not a.runtime:
    assert hashlib.sha256((out/'d3d8.dll').read_bytes()).hexdigest() == 'a17fc186df393cf5a55e912cec318907302b7e6a2b47ad1d4bf31bd36ea7b3f1'
(out/'config').mkdir()
shutil.copy2(repo/'assets/client-config/GFX.ini', out/'config/GFX.ini')
if a.runtime:
    (out/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n', encoding='ascii')
shutil.copytree(a.staging/'payload/res/qqt-hd', out/'res/qqt-hd')
(out/'inputs').mkdir()
groups = {}
for row in report['frames']:
    if row.get('mapping_status', '').startswith('keep_'):
        continue
    groups.setdefault(row['source_key'], []).append(row)
assert len(groups) == report['index_records']
rows = []
cache = {}
with (out/'jobs.bin').open('wb') as jobs:
    jobs.write(b'QQTHDG02'+struct.pack('<I', len(groups)))
    for number, (key, variants) in enumerate(sorted(groups.items())):
        row = variants[0]
        resource = row['resource']
        if resource not in cache:
            path = a.staging/'payload'/resource
            assert hashlib.sha256(path.read_bytes()).hexdigest() == report['original_files'][resource]['sha256']
            cache[resource] = parser.parse_direct(path.read_bytes())
        frame = cache[resource]['frames'][row['frame']]
        mode, ow, oh = frame['mode'], frame['width'], frame['height']
        plane = frame['planes']['packed'] if mode in (8, 16) else frame['planes']['rgb565']+frame['planes']['alpha32']
        assert hashlib.sha256(b'QQTHDS01'+struct.pack('<3I', mode, ow, oh)+plane).hexdigest() == key
        blob = (out/'res/qqt-hd/pixels'/(row['mapped_hd_file_sha256']+'.bin')).read_bytes()
        assert hashlib.sha256(blob).hexdigest() == row['mapped_hd_file_sha256']
        w, h = struct.unpack_from('<2I', blob, 8)
        assert (w, h) == (ow*2, oh*2)
        rgba = np.frombuffer(blob, np.uint8, offset=16).reshape(h, w, 4)[:, :, [2, 1, 0, 3]]
        hd_path = out/'inputs'/f'{number:04}-hd.png'
        Image.fromarray(rgba).save(hd_path)
        vertices = [[-392, 292-oh, 1, 0, oh+.5], [-392, 292, 1, 0, 0],
                    [-392+ow, 292, 1, ow+.5, 0], [-392+ow, 292-oh, 1, ow+.5, oh+.5]]
        jobs.write(struct.pack('<6I', ow, oh, mode, 0, 0xffffffff, 0))
        jobs.write(struct.pack('<20f', *(v for vertex in vertices for v in vertex)))
        jobs.write(plane)
        rows.append(dict(number=number, source_key=key, resource=resource, frame=row['frame'], mode=mode,
                         aliases=[dict(resource=v['resource'], frame=v['frame']) for v in variants],
                         width=w, height=h, original_width=ow, original_height=oh,
                         path=str(hd_path), hd_file_sha256=row['mapped_hd_file_sha256']))
(out/'inputs.json').write_text(json.dumps(rows, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
header = repo/'native/qqt-scale/hd_image_adapter.h'
compiler = a.compiler.resolve(strict=True)
subprocess.run([str(compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
                '-I', str(repo/'native/qqt-scale'), str(repo/'native/qqt-scale/gfx_hd_sidecar_test.cpp'),
                '-luser32', '-lole32', '-luuid', '-lbcrypt', '-o', str(out/'gfx-hd-adapter-real-planes.exe')], check=True)
(out/'provenance.json').write_text(json.dumps(dict(staging=str(a.staging.resolve()),
    staging_report_sha256=hashlib.sha256((a.staging/'verification.json').read_bytes()).hexdigest(),
    prototype_header_sha256=hashlib.sha256(header.read_bytes()).hexdigest(),
    probe_source_sha256=hashlib.sha256((repo/'native/qqt-scale/gfx_hd_sidecar_test.cpp').read_bytes()).hexdigest(),
    logical_frames=sum(len(rows) for rows in groups.values()),
    reviewed_frames=report['active_frames'], unique_uploads=len(rows), installed=False,
    production_factory_wiring=a.runtime, capture_proxy_sha256=hashlib.sha256((out/'d3d8.dll').read_bytes()).hexdigest()), indent=2)+'\n', encoding='utf-8')
with (out/'engine.log').open('w', encoding='utf-8') as log:
    process = subprocess.run([str(out/'gfx-hd-adapter-real-planes.exe')] + (['--runtime'] if a.runtime else []), cwd=out,
                             stdout=log, stderr=subprocess.STDOUT, timeout=600)
print(json.dumps(dict(returncode=process.returncode, uploads=len(rows), output=str(out))))
if process.returncode:
    print((out/'engine.log').read_text(encoding='utf-8')[-5000:])
    raise SystemExit(process.returncode)
