"""Read-only validation of a Mac assembly archive; does not imply macOS execution."""
import hashlib
import json
from pathlib import Path, PurePosixPath
import plistlib
import sys
import tarfile


def check(value, message):
    if not value: raise ValueError(message)


def verify(path):
    path = Path(path)
    receipt = json.loads(path.with_name(path.name+'.receipt.json').read_text(encoding='utf-8'))
    with path.open('rb') as f: actual = hashlib.file_digest(f,'sha256').hexdigest()
    check(actual == receipt['archive_sha256'], 'Archive checksum mismatch')
    names=set(); hashes={}; modes={}; texts={}; links={}; sizes={}
    with tarfile.open(path,'r:gz') as archive:
        for m in archive:
            p=PurePosixPath(m.name)
            check(not p.is_absolute() and '..' not in p.parts and '\\' not in m.name,'Unsafe path')
            check(p.parts[0] == path.name[:-7],'Archive root differs from filename')
            check(m.name not in names,'Duplicate path');names.add(m.name)
            check(not {'Prefix','dosdevices','Logs','Installer'}.intersection(p.parts),'Private state or old installer')
            check(p.name not in ('user.reg','system.reg','userdef.reg'),'Personal registry')
            modes[m.name]=m.mode
            if m.issym() or m.islnk():
                target=PurePosixPath(m.linkname)
                check(not target.is_absolute() and '..' not in target.parts,'Unsafe link');links[m.name]=m.linkname
            elif m.isfile():
                with archive.extractfile(m) as f:
                    if p.name in ('Build-Info.json','Info.plist','release-manifest.json','immutable-inputs.sha256','client-files.sha256','launch.sh','Launcher','Launcher.m','Finalize-On-Mac.command'):
                        data=f.read();texts[m.name]=data;hashes[m.name]=hashlib.sha256(data).hexdigest()
                    else:hashes[m.name]=hashlib.file_digest(f,'sha256').hexdigest()
                sizes[m.name]=m.size
            else:check(m.isdir(),'Unsupported archive entry')
    root=path.name[:-7];app=root+'/堂屿旧梦测试服.app';resources=app+'/Contents/Resources/'
    meta=json.loads(texts[root+'/Build-Info.json'])
    check(meta['status']=='assembled_requires_mac_finalization','Incorrect status')
    check(meta['display_version']=='v1.3' and meta['compatibility_version']==7 and meta['server_ip']=='152.136.174.65','Wrong release')
    check(not any(meta[k] for k in ('mac_compiled','dmg_created','signed','notarized','mac_runtime_tested')),'Unsupported verification claim')
    check(meta==json.loads(texts[resources+'Build-Info.json']),'App build info differs')
    info=plistlib.loads(texts[app+'/Contents/Info.plist'])
    check(info['CFBundleIdentifier']=='com.hjqqt.client.test' and info['CFBundleShortVersionString']=='1.3','Wrong App metadata')
    check(info['CFBundleVersion']==meta['build_version'],'Wrong Mac build')
    expected={}
    for line in texts[root+'/immutable-inputs.sha256'].decode('utf-8').splitlines():
        h,n=line.split('  ',1); key=root+'/'+n
        check(key not in expected,'Duplicate hash entry');expected[key]=h
    excluded={root+'/immutable-inputs.sha256',app+'/Contents/MacOS/Launcher'}
    check(set(expected)==set(hashes)-excluded,'Unlisted or missing input files')
    check(all(hashes.get(n)==h for n,h in expected.items()),'Immutable input hash mismatch')
    payload=resources+'ClientPayload/'
    manifest=json.loads(texts[payload+'release-manifest.json'])
    check(manifest['source_revision']==meta['source_revision'] and manifest['product_version']=='1.3.0.0','Wrong Windows source')
    check(len(manifest['files'])==meta['payload_files'],'Wrong payload count')
    for f in manifest['files']:
        check(hashes.get(payload+f['path'])==f['sha256'] and sizes[payload+f['path']]==f['size'],'Changed client: '+f['path'])
    payload_checks={}
    for line in texts[resources+'client-files.sha256'].decode('utf-8').splitlines():
        h,n=line.split('  ',1);payload_checks[payload+n]=h
    check(payload_checks=={n:h for n,h in hashes.items() if n.startswith(payload)},'Client hash list differs')
    check(hashes[resources+'Wine/bin/wineserver']==meta['wineserver_sha256'],'Changed Wine engine')
    for name in (app+'/Contents/MacOS/Launcher',resources+'launch.sh',resources+'Wine/bin/wine',resources+'Wine/bin/wineserver',root+'/Finalize-On-Mac.command'):
        check(modes[name]&0o111==0o111,'Missing executable mode')
    check(b'not finalized' in texts[app+'/Contents/MacOS/Launcher'],'Candidate incorrectly presents compiled launcher')
    launch=texts[resources+'launch.sh']
    check(b'-native-login' in launch and b'-startup-ready' in launch and b'-startup-cancel' in launch,'Missing controller integration')
    check(b'QQTangProduction' not in launch and b'@QQT_' not in launch,'Old channel or unresolved placeholders')
    for n,h in meta['source_files'].items():check(hashes[root+'/'+n]==h,'Changed launcher source')
    report={'status':'archive_verified_requires_mac_finalization','archive_sha256':actual,'archive_bytes':path.stat().st_size,
            'file_count':len(hashes),'client_manifest_files':len(manifest['files']),'wine_sha256':meta['wineserver_sha256'],
            'executable_modes_verified':True,'source_revision':meta['source_revision'],'mac_runtime_tested':False,'dmg_created':False}
    path.with_name(path.name+'.verification.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(json.dumps(report,ensure_ascii=False))


if __name__=='__main__':verify(sys.argv[1])
