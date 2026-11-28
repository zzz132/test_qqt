from pathlib import Path
import subprocess,hashlib,json,os,shutil
root=Path(__file__).resolve().parents[2]; audit=root/'audit/client-increment'; out=root/'candidate/client-increment'; payload=out/'payload'; plan=json.loads((payload/'plan.json').read_text('utf-8'))
source=Path(r'E:\QQ堂\工作区\1.4玩家安装包-20261122-15封顶\compact-stage'); target=audit/('fixture-verified-'+str(os.getpid()))
def sha(p):
 with p.open('rb') as f:return hashlib.file_digest(f,'sha256').hexdigest()
def snap():return {p.relative_to(target).as_posix():sha(p) for p in target.rglob('*') if p.is_file()}
def replace(p,data):
 p.parent.mkdir(parents=True,exist_ok=True);t=p.with_name(p.name+'.testnew');t.write_bytes(data);os.replace(t,p)
assert not target.exists();target.mkdir()
for p in source.rglob('*'):
 if p.is_file():d=target/p.relative_to(source);d.parent.mkdir(parents=True,exist_ok=True);os.link(p,d)
for row in plan['files']:
 if not (target/row['path']).exists() and 'missing' not in row['allowed']:
  src=Path(r'E:\QQ堂\游戏\QQTang-1.4-Local\Client')/row['path'];assert sha(src) in row['allowed'];replace(target/row['path'],src.read_bytes())
# Synthetic sentinels only; never read player accounts from an installation.
replace(target/'runtime/client-patched/config/HDUI.ini',b'[Renderer]\r\nhdEnabled=0\r\ncustomPreference=preserve-me\r\n')
for name in ['runtime/client-patched/config/GameCFG.ini','synthetic-private-account-sentinel.txt']:
 replace(target/name,b'synthetic preference/account sentinel\r\nhd=0\r\n')
m=json.loads((target/'release-manifest.json').read_text('utf-8-sig'));m['large_integer_sentinel']=9007199254740993;replace(target/'release-manifest.json',json.dumps(m,ensure_ascii=False).encode())
oldplane=plan['obsolete'][0];candidate=Path(r'E:\QQ堂\游戏\QQTang-1.4-Local\Client')/oldplane['path']
if candidate.exists():assert sha(candidate)==oldplane['sha256'];replace(target/oldplane['path'],candidate.read_bytes())
before=snap();check=[str(out/'apply-client-data.exe'),'-root',str(target),'-payload',str(payload)]
# Unknown archive must reject with an identical target snapshot.
p=target/'runtime/client-patched/data/object.pkg';original=p.read_bytes();replace(p,b'unknown-version')
unknown=snap();r=subprocess.run(check+['-apply'],capture_output=True,text=True);assert r.returncode!=0 and snap()==unknown;replace(p,original)
print('PASS unknown object.pkg rejected before data/metadata mutation',flush=True)
# An exact target executable path blocks. Terminate only our recorded child PID.
blocker=target/'fixture-blocker.exe';shutil.copyfile(Path(os.environ['WINDIR'])/'System32/cmd.exe',blocker)
child=subprocess.Popen([str(blocker),'/d','/k'],stdin=subprocess.PIPE,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,creationflags=subprocess.CREATE_NO_WINDOW)
try:
 r=subprocess.run(check,capture_output=True,text=True);assert r.returncode!=0;print('PASS target-running rejection; own exact PID='+str(child.pid),flush=True)
finally:child.terminate();child.wait(timeout=10);blocker.unlink()
exe=next((out/'compiled').glob('*.exe'))
for attempt in [1,2]:
 args=[str(exe),'/VERYSILENT','/SUPPRESSMSGBOXES','/NORESTART','/SP-','/DIR='+str(target),'/LOG='+str(audit/f'setup-verified-{attempt}.log')]
 r=subprocess.run(args,capture_output=True,timeout=90);assert r.returncode==0,(r.returncode,r.stdout,r.stderr)
 now=snap()
 if attempt==1:after=now
 else:assert now==after,'replay changed bytes'
 print(f'PASS real silent setup attempt={attempt}',flush=True)
for row in plan['files']:assert sha(target/row['path'])==row['sha256']
for row in plan['obsolete']:assert not (target/row['path']).exists()
allowed={r['path'] for r in plan['files']}|{r['path'] for r in plan['obsolete']}|{'release-manifest.json','runtime/patches/dot-hd-assets.json','runtime/patches/client-clear-scale.json'}
changed={p for p in before.keys()&after.keys() if before[p]!=after[p]};added=set(after)-set(before);removed=set(before)-set(after)
assert (changed|added|removed)<=allowed,(changed|added|removed)-allowed
m2=json.loads((target/'release-manifest.json').read_text('utf-8'));assert m2['large_integer_sentinel']==9007199254740993
assert m2['source_revision']==m['source_revision'];assert m2.get('login_art')==m.get('login_art')
assert m2['display_art_profile']['master_index_sha256']==plan['new_index']
for name in ['runtime/patches/dot-hd-assets.json','runtime/patches/client-clear-scale.json']:
 a=json.loads((source/name).read_text('utf-8-sig'));b=json.loads((target/name).read_text('utf-8'));assert a['source_revision']==b['source_revision'];assert a.get('login_art')==b.get('login_art');assert a.get('source_index_sha256')==b.get('source_index_sha256')
report=dict(ok=True,actual_silent_setup=True,replay_byte_identical=True,unknown_archive_rejected=True,target_running_rejected=True,preferences_preserved=True,other_files_unchanged=True,large_integer_preserved=True,source_provenance_preserved=True,changed=sorted(changed),added=sorted(added),removed=sorted(removed),exe_sha256=sha(exe),exe_bytes=exe.stat().st_size)
(audit/'verified.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf-8');print(json.dumps(report,ensure_ascii=True))