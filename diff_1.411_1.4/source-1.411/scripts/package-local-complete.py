"""Archive the repaired combined package, keeping required update state."""
from pathlib import Path
import hashlib
import json
import zipfile
root=Path(r'E:\用户数据\森\Downloads\QQTang-Local')
out=Path(r'E:\用户数据\森\Downloads\QQTang-Local-完整修复版-20260917.zip')
required=['QQTang-Launcher.exe','runtime/client-patched/Client.exe','runtime/client-patched/QQTLiveUpdateLogFile.log','runtime/bin/qqt-server-local.exe','configs/server-directory-local-ui.json']
for rel in required: assert (root/rel).is_file(),rel
assert (root/required[2]).read_text().startswith('state =     0')
manifest=json.loads((root/'release-manifest.json').read_text(encoding='utf-8-sig'))
with zipfile.ZipFile(out,'x',zipfile.ZIP_DEFLATED,compresslevel=6) as z:
    for p in sorted(root.rglob('*')):
        rel=p.relative_to(root).as_posix()
        if rel in {'runtime/client-patched/GFX.log','runtime/client-patched/log.txt'}: continue
        if p.is_dir():
            z.writestr('QQTang-Local/'+rel+'/',b'')
        else:z.write(p,'QQTang-Local/'+rel)
with zipfile.ZipFile(out) as z:
    assert z.testzip() is None
    for rel in required: assert z.read('QQTang-Local/'+rel)==(root/rel).read_bytes()
    for entry in manifest['files']:
        data=z.read('QQTang-Local/'+entry['path'])
        assert len(data)==entry['size'] and hashlib.sha256(data).hexdigest()==entry['sha256'],entry['path']
print(out)
print('size',out.stat().st_size,'sha256',hashlib.sha256(out.read_bytes()).hexdigest())
