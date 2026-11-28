"""Assemble a pinned Windows payload and Mac BuildKit; never claim Mac runtime validation."""
import argparse
import copy
import hashlib
import io
import json
from pathlib import Path, PurePosixPath
import plistlib
import re
import stat
import tarfile
import unicodedata
import zipfile

HERE = Path(__file__).resolve().parent
APP = '堂屿旧梦测试服.app'
OLD_APP = 'QQ堂正式版.app'
BUNDLE = 'com.hjqqt.client.test'


def digest(path):
    with Path(path).open('rb') as f:
        return hashlib.file_digest(f, 'sha256').hexdigest()


def read(path):
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def safe(name):
    p = PurePosixPath(name)
    if not p.parts or p.is_absolute() or '..' in p.parts or any(c in name for c in '\\\r\n\0') or ':' in name:
        raise ValueError('Unsafe path: ' + name)
    return p


def validate_member(m):
    p = safe(m.name)
    if p.parts[0] != OLD_APP or not (m.isfile() or m.isdir() or m.issym() or m.islnk()):
        raise ValueError('Unexpected archive member: ' + m.name)
    if m.issym() or m.islnk():
        target = safe(m.linkname)
        if m.islnk() and target.parts[0] != OLD_APP:
            raise ValueError('Hard link escapes App')
    if {'Prefix', 'dosdevices', 'Logs'}.intersection(p.parts) or p.name in ('user.reg', 'system.reg', 'userdef.reg'):
        raise ValueError('Private state in BuildKit: ' + m.name)


def verify_payload(z, revision):
    items = [m for m in z.infolist() if not m.is_dir()]
    names = [m.filename for m in items]
    if len(set(names)) != len(names):
        raise ValueError('Duplicate ZIP path')
    folded = set()
    for m in items:
        safe(m.filename)
        key = unicodedata.normalize('NFD', m.filename).casefold()
        if key in folded or stat.S_ISLNK(m.external_attr >> 16):
            raise ValueError('Mac collision or ZIP symlink: ' + m.filename)
        folded.add(key)
    manifests = [n for n in names if n.endswith('/release-manifest.json')]
    if len(manifests) != 1:
        raise ValueError('Expected one release manifest')
    root = manifests[0].rsplit('/', 1)[0] + '/'
    raw = z.read(manifests[0]); manifest = json.loads(raw)
    if manifest['source_revision'] != revision or manifest['product_version'] != '1.3.0.0' or manifest['source_dirty']:
        raise ValueError('Unexpected source or version')
    expected = {root + f['path'] for f in manifest['files']} | {manifests[0]}
    if len(manifest['files']) + 1 != len(expected) or set(names) != expected:
        raise ValueError('Manifest file set mismatch')
    for f in manifest['files']:
        safe(f['path']); info = z.getinfo(root + f['path'])
        with z.open(info) as stream:
            actual = hashlib.file_digest(stream, 'sha256').hexdigest()
        if info.file_size != f['size'] or actual != f['sha256']:
            raise ValueError('Payload mismatch: ' + f['path'])
    network = json.loads(z.read(root + 'configs/network.json'))
    if network['client_server_ip'] != '152.136.174.65' or network['server_ip'] != '152.136.174.65':
        raise ValueError('Not the test server')
    for required in ('runtime/bin/qqt-launcher-core.exe', 'runtime/bin/qqt-launch-local.exe', 'runtime/bin/qqt-login-immediate.exe'):
        if root + required not in expected:
            raise ValueError('Missing controller/helper')
    return root, manifest, raw


def assemble(kit, payload, receipt, destination, build):
    if not re.fullmatch(r'[1-9][0-9]{0,3}\.[0-9]{1,2}\.[0-9]{1,2}', build):
        raise ValueError('Mac build must have three numeric components, e.g. 2026.10.23')
    if destination.exists() or destination.with_suffix('.partial').exists():
        raise ValueError('Output already exists')
    r = read(receipt)
    if r['compatibility_version'] != 7 or r['display_version'] != 'v1.3' or r['release_channel'] != 'test' or r['status'] != 'verified_packaged_not_installed':
        raise ValueError('Unverified or wrong Windows release')
    artifact = next(a for a in r['artifacts'] if a['kind'] == 'Client' and a['format'] == 'portable_zip')
    if digest(payload) != artifact['sha256']:
        raise ValueError('Windows ZIP checksum mismatch')
    kit_hashes = read(kit / 'SHA256.json')
    for name, expected in kit_hashes.items():
        safe(name)
        if digest(kit / name) != expected:
            raise ValueError('BuildKit checksum mismatch: ' + name)
    engine = read(kit / 'environment.json')
    for name, expected in engine['payload_sha256'].items():
        if kit_hashes[name] != expected:
            raise ValueError('Inconsistent engine manifest')
    with zipfile.ZipFile(payload) as z:
        ziproot, manifest, raw_manifest = verify_payload(z, r['source'])
    root = 'QQTang-Mac-Test-v1.3-' + build
    resource = root + '/' + APP + '/Contents/Resources/'
    build_id = build + '-' + artifact['sha256'][:12]
    meta = {'status': 'assembled_requires_mac_finalization', 'source_revision': r['source'],
            'display_version': 'v1.3', 'compatibility_version': 7, 'server_ip': '152.136.174.65',
            'bundle_id': BUNDLE, 'build_version': build, 'build_id': build_id,
            'payload_sha256': artifact['sha256'], 'payload_manifest_sha256': hashlib.sha256(raw_manifest).hexdigest(),
            'payload_files': len(manifest['files']), 'runtime': engine['runtime'],
            'wineserver_sha256': engine['wineserver_sha256'], 'engine_manifest_sha256': digest(kit/'environment.json'),
            'kit_manifest_sha256': digest(kit/'SHA256.json'), 'source_files': {},
            'mac_compiled': False, 'dmg_created': False, 'signed': False, 'notarized': False, 'mac_runtime_tested': False}
    destination.parent.mkdir(parents=True, exist_ok=True)
    partial = destination.with_suffix('.partial')
    seen = set()
    immutable_checks = []
    def add(out, name, data, mode=0o644):
        safe(name)
        if name in seen: raise ValueError('Duplicate output: ' + name)
        seen.add(name)
        item = tarfile.TarInfo(name); item.size = len(data); item.mode = mode; item.mtime = 1792713600
        out.addfile(item, io.BytesIO(data))
        if not name.endswith('/Contents/MacOS/Launcher'):
            immutable_checks.append(hashlib.sha256(data).hexdigest()+'  '+name[len(root)+1:]+'\n')
    # Preserve POSIX modes and links by streaming from tar to tar, never via NTFS extraction.
    with partial.open('xb') as stream, tarfile.open(fileobj=stream, mode='w:gz', format=tarfile.PAX_FORMAT, compresslevel=3) as out:
        for archive in ('MacTemplate', 'Wine'):
            print('Adding ' + archive, flush=True)
            with tarfile.open(kit / ('payload/' + archive + '.tar.gz'), 'r:gz') as src:
                original_names = set()
                for old in src:
                    validate_member(old)
                    if old.name in original_names: raise ValueError('Duplicate input')
                    original_names.add(old.name)
                    relative = old.name[len(OLD_APP):]
                    if relative in ('/Contents/MacOS/Launcher', '/Contents/Info.plist', '/Contents/Resources/launch.sh') or '/_CodeSignature' in relative or '/Installer' in relative:
                        continue
                    new = copy.copy(old); new.name = root + '/' + APP + relative
                    if new.name in seen: raise ValueError('Duplicate payload: ' + new.name)
                    seen.add(new.name); new.uid = new.gid = 0; new.uname = new.gname = ''; new.pax_headers = {}
                    if new.islnk(): new.linkname = root + '/' + APP + new.linkname[len(OLD_APP):]
                    contents = src.extractfile(old) if new.isfile() else None
                    if contents:
                        data = contents.read(); contents.close()
                        actual_hash = hashlib.sha256(data).hexdigest()
                        if old.name.endswith('/Wine/bin/wineserver') and actual_hash != engine['wineserver_sha256']:
                            raise ValueError('Wine server hash mismatch')
                        immutable_checks.append(actual_hash+'  '+new.name[len(root)+1:]+'\n')
                        contents = io.BytesIO(data)
                    out.addfile(new, contents)
                    if contents: contents.close()
        info = {'CFBundleIdentifier': BUNDLE, 'CFBundleName': '堂屿旧梦测试服', 'CFBundleDisplayName': '堂屿旧梦测试服 v1.3',
                'CFBundleExecutable': 'Launcher', 'CFBundlePackageType': 'APPL', 'CFBundleShortVersionString': '1.3',
                'CFBundleVersion': build, 'CFBundleIconFile': 'Game.icns', 'LSMinimumSystemVersion': '11.0', 'NSHighResolutionCapable': True}
        add(out, root+'/'+APP+'/Contents/Info.plist', plistlib.dumps(info))
        # Never ship the template's compiled production launcher with a test label.
        placeholder = b'#!/bin/bash\n/usr/bin/osascript -e \'display alert "Mac build not finalized" message "Run Finalize-On-Mac.command beside this App first."\'\nexit 78\n'
        add(out, root+'/'+APP+'/Contents/MacOS/Launcher', placeholder, 0o755)
        with zipfile.ZipFile(payload) as z:
            checks = []
            for member in z.infolist():
                if member.is_dir(): continue
                relative = member.filename[len(ziproot):]; data = z.read(member)
                add(out, resource+'ClientPayload/'+relative, data)
                checks.append(hashlib.sha256(data).hexdigest()+'  '+relative+'\n')
            add(out, resource+'client-files.sha256', ''.join(checks).encode('utf-8'))
        replacements = {'@QQT_BUILD_ID@': build_id, '@QQT_PAYLOAD_BYTES@': str(sum(x['size'] for x in manifest['files']))}
        for name, target, mode in [('launch.sh',resource+'launch.sh',0o755),('Launcher.m',root+'/Sources/Launcher.m',0o644),
                                  ('finalize-mac.sh',root+'/Finalize-On-Mac.command',0o755),('README.txt',root+'/安装与打包说明.txt',0o644)]:
            data = (HERE/name).read_text(encoding='utf-8')
            for key, value in replacements.items(): data = data.replace(key,value)
            encoded = data.encode('utf-8'); add(out,target,encoded,mode)
            meta['source_files'][target[len(root)+1:]] = hashlib.sha256(encoded).hexdigest()
        add(out, resource+'Build-Info.json', json.dumps(meta,ensure_ascii=False,indent=2).encode('utf-8'))
        for name in ('THIRD-PARTY.txt','environment.json','verification.json'):
            add(out,root+'/BuildKit-Provenance/'+name,(kit/name).read_bytes())
        for name in ('fix-wine-memory-read-v2.py','fix-wine-memory-read.py','wineserver-original','build_fonts.py','assets/OFL.txt'):
            add(out,root+'/BuildKit-Provenance/sources/'+name,(kit/'sources'/name).read_bytes())
        add(out,root+'/Build-Info.json',json.dumps(meta,ensure_ascii=False,indent=2).encode('utf-8'))
        add(out,root+'/immutable-inputs.sha256',''.join(immutable_checks).encode('utf-8'))
    partial.rename(destination)
    meta['archive_sha256'] = digest(destination); meta['archive_bytes'] = destination.stat().st_size
    destination.with_name(destination.name+'.sha256').write_text(meta['archive_sha256']+'  '+destination.name+'\n',encoding='utf-8')
    destination.with_name(destination.name+'.receipt.json').write_text(json.dumps(meta,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(json.dumps({'archive':str(destination),'sha256':meta['archive_sha256'],'status':meta['status']},ensure_ascii=False),flush=True)
    return destination


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    for name in ('kit','payload','receipt','output'): p.add_argument('--'+name,type=Path,required=True)
    p.add_argument('--build',required=True)
    a = p.parse_args()
    assemble(a.kit,a.payload,a.receipt,a.output,a.build)
