"""Build a small signed APK using official Android Build Tools, no Gradle cache.

Inputs: SDK platform android.jar, Build Tools 36, JDK, public server certificate,
and a task/private APK signing keystore. No server or account secrets enter APKs.
"""
import argparse, base64, hashlib, json, os, pathlib, re, shutil, struct, subprocess, xml.etree.ElementTree as ET, zipfile, zlib

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--sdk', type=pathlib.Path, required=True)
    parser.add_argument('--jdk', type=pathlib.Path, required=True)
    parser.add_argument('--certificate', type=pathlib.Path, required=True)
    parser.add_argument('--keystore', type=pathlib.Path, required=True)
    parser.add_argument('--output', type=pathlib.Path, required=True)
    parser.add_argument('--material-pack', type=pathlib.Path)
    parser.add_argument('--default-endpoint', default='180.188.24.87')
    parser.add_argument('--keystore-password-env', default='QQT_ANDROID_KEYSTORE_PASSWORD')
    args = parser.parse_args()
    # Preserve an ASCII junction path: aapt2 on Windows rejects Unicode paths.
    root = pathlib.Path(os.path.abspath(__file__)).parent
    out = pathlib.Path(os.path.abspath(args.output))
    if out.exists(): raise RuntimeError('Use a new output directory; preserve previous APKs and receipts')
    endpoint=args.default_endpoint.lower().strip()
    if not re.fullmatch(r'[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?(?::[0-9]{1,5})?',endpoint): raise RuntimeError('Invalid default server endpoint')
    parts=endpoint.split(':');host=parts[0]
    if any(not re.fullmatch(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?',label) for label in host.split('.')): raise RuntimeError('Invalid default server name')
    if len(parts)==2 and not 1<=int(parts[1])<=65535: raise RuntimeError('Invalid default server port')
    if re.fullmatch(r'[0-9.]+',host) and (len(host.split('.'))!=4 or any(len(p)>3 or int(p)>255 or (len(p)>1 and p[0]=='0') for p in host.split('.'))): raise RuntimeError('Invalid default server IP')
    if not os.environ.get(args.keystore_password_env): raise RuntimeError('Set the private APK signing password environment variable; never pass it on the command line')
    candidates = [p for p in (args.sdk/'build-tools'/'36.0.0'/'aapt2.exe',args.sdk/'android-16'/'aapt2.exe') if p.is_file()]
    if not candidates: candidates = list(args.sdk.rglob('aapt2.exe'))
    if len(candidates) != 1: raise RuntimeError('exactly one Android Build Tools directory is required')
    tools = candidates[0].parent
    platform = args.sdk/'platforms'/'android-36'/'android.jar'
    if not platform.is_file(): platform=args.sdk/'android-36'/'android.jar'
    if not platform.is_file(): raise RuntimeError('Android 36 platform is required')
    certificate=args.certificate.read_bytes()
    match=re.fullmatch(rb'\s*-----BEGIN CERTIFICATE-----\s+([A-Za-z0-9+/=\r\n]+)-----END CERTIFICATE-----\s*',certificate)
    if not match: raise RuntimeError('Input must contain exactly one public certificate and no private key')
    certificate_der=base64.b64decode(re.sub(rb'\s+',b'',match[1]),validate=True)
    out.mkdir(parents=True)
    classes=out/'classes'; classes.mkdir(exist_ok=True)
    dex=out/'dex';dex.mkdir(exist_ok=True)
    assets=out/'assets'; assets.mkdir(exist_ok=True)
    shutil.copyfile(args.certificate, assets/'server-cert.pem')
    (assets/'connection.properties').write_text('default_endpoint='+endpoint+'\n',encoding='ascii')
    material_count=0
    if args.material_pack:
        keys=(args.material_pack/'index.txt').read_text(encoding='ascii').splitlines()
        if not keys or len(keys)>128 or len(set(keys))!=len(keys):raise RuntimeError('material index bounds')
        target=assets/'scene';target.mkdir(exist_ok=True);decoded=0
        for key in keys:
            if not re.fullmatch('[0-9a-f]{64}',key):raise RuntimeError('invalid material key')
            file=args.material_pack/(key+'.z');encoded=file.read_bytes()
            if len(encoded)>4*1024*1024+4096:raise RuntimeError('compressed material bounds')
            inflater=zlib.decompressobj();raw=inflater.decompress(encoded,4*1024*1024+4097)
            if not inflater.eof or inflater.unused_data or inflater.unconsumed_tail or len(raw)<44:raise RuntimeError('material inflate bounds')
            w,h=struct.unpack_from('<HH',raw,36)
            if raw[:4]!=b'QSA2' or raw[40:44]!=b'RGBA' or not 1<=w<=1024 or not 1<=h<=1024 or len(raw)!=44+w*h*4 or raw[4:36].hex()!=key or hashlib.sha256(raw[36:]).hexdigest()!=key:raise RuntimeError('material content mismatch')
            decoded+=w*h*4
            if decoded>32*1024*1024:raise RuntimeError('decoded material budget')
            shutil.copyfile(file,target/file.name)
        (target/'index.txt').write_bytes((''.join(key+'\n' for key in keys)).encode('ascii'));material_count=len(keys)
    def run(command):
        result=subprocess.run([str(v) for v in command],cwd=root,env={**os.environ,'JAVA_HOME':str(args.jdk)},capture_output=True,text=True,encoding='utf-8',errors='replace')
        if result.returncode: raise RuntimeError(result.stdout+'\n'+result.stderr)
        if result.stdout.strip(): print(result.stdout.strip())
    compiled=out/'resources.zip'
    run([tools/'aapt2.exe','compile','--dir',root/'res','-o',compiled])
    unsigned=out/'unsigned.apk'
    run([tools/'aapt2.exe','link','-o',unsigned,'-I',platform,'--manifest',root/'AndroidManifest.xml','-A',assets,'--auto-add-overlay',compiled])
    run([args.jdk/'bin'/'javac.exe','-encoding','UTF-8','--release','8','-classpath',platform,'-d',classes,*sorted((root/'src').rglob('*.java'))])
    run([args.jdk/'bin'/'java.exe','-cp',tools/'lib'/'d8.jar','com.android.tools.r8.D8','--release','--min-api','26','--lib',platform,'--output',dex,*sorted(classes.rglob('*.class'))])
    with zipfile.ZipFile(unsigned,'a',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as archive:
        archive.write(dex/'classes.dex','classes.dex')
    aligned=out/'aligned.apk'
    run([tools/'zipalign.exe','-f','-p','4',unsigned,aligned])
    args.keystore.parent.mkdir(parents=True,exist_ok=True)
    if not args.keystore.exists():
        run([args.jdk/'bin'/'keytool.exe','-genkeypair','-keystore',args.keystore,'-storepass:env',args.keystore_password_env,'-keypass:env',args.keystore_password_env,'-alias','qqt-spectator','-keyalg','RSA','-keysize','3072','-validity','10000','-dname','CN=QQTang Spectator'])
    apk=out/'QQTang-Spectator.apk'
    run([args.jdk/'bin'/'java.exe','-jar',tools/'lib'/'apksigner.jar','sign','--ks',args.keystore,'--ks-key-alias','qqt-spectator','--ks-pass','env:'+args.keystore_password_env,'--key-pass','env:'+args.keystore_password_env,'--out',apk,aligned])
    run([args.jdk/'bin'/'java.exe','-jar',tools/'lib'/'apksigner.jar','verify','--verbose','--print-certs',apk])
    run([tools/'aapt2.exe','dump','badging',apk])
    with zipfile.ZipFile(apk) as archive:
        assert archive.testzip() is None
        assert archive.read('assets/server-cert.pem')==args.certificate.read_bytes()
        if args.material_pack:
            assert archive.read('assets/scene/index.txt')==(''.join(key+'\n' for key in keys)).encode('ascii')
            for key in keys:assert archive.read('assets/scene/'+key+'.z')==(args.material_pack/(key+'.z')).read_bytes()
        assert not any('key.pem' in n or n.endswith('.jks') for n in archive.namelist())
    manifest=ET.parse(root/'AndroidManifest.xml').getroot();ns='{http://schemas.android.com/apk/res/android}'
    receipt={'apk':str(apk),'bytes':apk.stat().st_size,'sha256':hashlib.sha256(apk.read_bytes()).hexdigest(),'version':manifest.get(ns+'versionName'),'version_code':int(manifest.get(ns+'versionCode')),'fps_limit':'negotiated from server; existing PC/server limit 10','renderer':'scene-2','canvas':'800x600','bundled_materials':material_count,'server_certificate_sha256_pem':hashlib.sha256(certificate).hexdigest(),'server_certificate_sha256_der':hashlib.sha256(certificate_der).hexdigest(),'default_endpoint':endpoint,'minimum_android':26,'target_sdk':36,'production_deployed':False,'real_phone_tested':False}
    (out/'apk-receipt.json').write_text(json.dumps(receipt,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(receipt,ensure_ascii=False,indent=2))

if __name__=='__main__':main()
