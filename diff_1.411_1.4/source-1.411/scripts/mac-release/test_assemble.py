import hashlib
import importlib.util
import io
import json
from pathlib import Path
import plistlib
import tarfile
import tempfile
import unittest
import zipfile

spec = importlib.util.spec_from_file_location('builder', Path(__file__).with_name('assemble.py'))
b = importlib.util.module_from_spec(spec); spec.loader.exec_module(b)


class Tests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(); self.root = Path(self.temp.name)
        self.kit = self.root/'kit'; (self.kit/'payload').mkdir(parents=True); (self.kit/'sources/assets').mkdir(parents=True)
        for name in ('THIRD-PARTY.txt','verification.json','sources/fix-wine-memory-read-v2.py','sources/fix-wine-memory-read.py','sources/wineserver-original','sources/build_fonts.py','sources/assets/OFL.txt'):
            (self.kit/name).write_bytes(b'fixture')
        for archive,entries in [('MacTemplate',{'Contents/MacOS/Launcher':b'oldproduction','Contents/Resources/launch.sh':b'oldproduction','Contents/Info.plist':b'oldproduction','Contents/Resources/Fonts/test.ttf':b'font'}),('Wine',{'Contents/Resources/Wine/bin/wineserver':b'wine'})]:
            with tarfile.open(self.kit/'payload'/(archive+'.tar.gz'),'w:gz') as t:
                for name,data in entries.items():
                    m=tarfile.TarInfo(b.OLD_APP+'/'+name);m.size=len(data);m.mode=0o755;t.addfile(m,io.BytesIO(data))
        env={'runtime':'fixture','wineserver_sha256':hashlib.sha256(b'wine').hexdigest(),'payload_sha256':{str(p.relative_to(self.kit)).replace('\\','/'):b.digest(p) for p in (self.kit/'payload').iterdir()}}
        (self.kit/'environment.json').write_text(json.dumps(env))
        hashes={p.relative_to(self.kit).as_posix():b.digest(p) for p in self.kit.rglob('*') if p.is_file()}
        (self.kit/'SHA256.json').write_text(json.dumps(hashes))
        self.payload=self.root/'Client.zip'
        self.files={'configs/network.json':json.dumps({'server_ip':'152.136.174.65','client_server_ip':'152.136.174.65'}).encode(),'runtime/bin/qqt-launcher-core.exe':b'MZcore','runtime/bin/qqt-launch-local.exe':b'MZlaunch','runtime/bin/qqt-login-immediate.exe':b'MZlogin','runtime/client-patched/中文 文件.bin':b'game'}
        manifest={'source_revision':'a'*40,'product_version':'1.3.0.0','source_dirty':False,'files':[{'path':n,'size':len(v),'sha256':hashlib.sha256(v).hexdigest()} for n,v in self.files.items()]}
        with zipfile.ZipFile(self.payload,'w') as z:
            for n,v in self.files.items():z.writestr('Client/'+n,v)
            z.writestr('Client/release-manifest.json',json.dumps(manifest))
        r={'source':'a'*40,'status':'verified_packaged_not_installed','compatibility_version':7,'display_version':'v1.3','release_channel':'test','artifacts':[{'kind':'Client','format':'portable_zip','sha256':b.digest(self.payload)}]}
        self.receipt=self.root/'receipt.json';self.receipt.write_text(json.dumps(r));self.out=self.root/'candidate.tar.gz'
    def tearDown(self):self.temp.cleanup()
    def build(self):return b.assemble(self.kit,self.payload,self.receipt,self.out,'2026.10.23')
    def test_candidate_preserves_payload_and_modes_and_requires_mac(self):
        self.build()
        with tarfile.open(self.out) as t:
            names=t.getnames();root=names[0].split('/')[0];app=root+'/'+b.APP
            info=plistlib.load(t.extractfile(app+'/Contents/Info.plist'))
            self.assertEqual(info['CFBundleIdentifier'],'com.hjqqt.client.test');self.assertEqual(info['CFBundleShortVersionString'],'1.3')
            self.assertEqual(info['CFBundleVersion'],'2026.10.23')
            self.assertFalse(any('Installer' in n or b.OLD_APP in n for n in names))
            for n,v in self.files.items():self.assertEqual(t.extractfile(app+'/Contents/Resources/ClientPayload/'+n).read(),v)
            self.assertEqual(t.getmember(app+'/Contents/Resources/Wine/bin/wineserver').mode,0o755)
            launcher=t.extractfile(app+'/Contents/MacOS/Launcher').read();self.assertIn(b'not finalized',launcher)
            launch=t.extractfile(app+'/Contents/Resources/launch.sh').read()
            self.assertIn(b'-native-login',launch);self.assertIn(b'-startup-ready',launch);self.assertNotIn(b'QQTangProduction',launch)
            self.assertNotIn(b'@QQT_',launch)
            meta=json.load(t.extractfile(root+'/Build-Info.json'));self.assertFalse(meta['dmg_created']);self.assertFalse(meta['mac_runtime_tested'])
        with self.assertRaisesRegex(ValueError,'already exists'):self.build()
    def test_tampered_engine_rejected(self):
        with (self.kit/'payload/Wine.tar.gz').open('ab') as f:f.write(b'x')
        with self.assertRaisesRegex(ValueError,'checksum mismatch'):self.build()
        self.assertFalse(self.out.exists())
    def test_tampered_windows_zip_rejected(self):
        with self.payload.open('ab') as f:f.write(b'x')
        with self.assertRaisesRegex(ValueError,'checksum mismatch'):self.build()
    def test_wrong_compatibility_rejected(self):
        r=json.loads(self.receipt.read_text());r['compatibility_version']=6;self.receipt.write_text(json.dumps(r))
        with self.assertRaisesRegex(ValueError,'wrong Windows release'):self.build()
    def test_unlisted_zip_file_rejected(self):
        with zipfile.ZipFile(self.payload,'a') as z:z.writestr('Client/extra.exe',b'MZ')
        with zipfile.ZipFile(self.payload) as z:
            with self.assertRaisesRegex(ValueError,'file set mismatch'):b.verify_payload(z,'a'*40)
    def test_zip_case_collision_rejected(self):
        with zipfile.ZipFile(self.payload,'a') as z:z.writestr('Client/CONFIGS/NETWORK.JSON',b'x')
        with zipfile.ZipFile(self.payload) as z:
            with self.assertRaisesRegex(ValueError,'collision'):b.verify_payload(z,'a'*40)
    def test_wrong_source_rejected(self):
        with zipfile.ZipFile(self.payload) as z:
            with self.assertRaisesRegex(ValueError,'source or version'):b.verify_payload(z,'b'*40)
    def test_unsafe_archive_members_and_links_rejected(self):
        for n in ('../x','/x',b.OLD_APP+'/../x',b.OLD_APP+'/Prefix/user.reg','Else.app/file'):
            with self.assertRaises(ValueError):b.validate_member(tarfile.TarInfo(n))
        for kind in (tarfile.SYMTYPE,tarfile.LNKTYPE):
            m=tarfile.TarInfo(b.OLD_APP+'/link');m.type=kind;m.linkname='/outside'
            with self.assertRaises(ValueError):b.validate_member(m)


if __name__=='__main__':unittest.main()
