"""Build a data-only transactional updater; never modify an installation."""
from pathlib import Path
import hashlib, json, os, subprocess, zipfile

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / 'candidate/client-increment'
AUDIT = ROOT / 'audit/client-increment'
SOURCE = 'f4b528a6c87b991b74a2fb8d65a3853adbda501a'
SEALED = Path(r'E:\QQ堂\工作区\1.4玩家安装包-20261122-15封顶\compact-stage')
MOTHER = Path(r'E:\QQ堂\游戏\QQTang-1.4-Local\Client')



def sha(p):
    with p.open('rb') as f: return hashlib.file_digest(f, 'sha256').hexdigest()

def main():
    repo = ROOT/'src'
    def git(*args):
        return subprocess.check_output(['git',*args],cwd=repo,text=True,encoding='utf-8').strip()
    if git('status','--porcelain'):
        raise RuntimeError('Refusing to build helper from a dirty source tree')
    helper_revision = git('rev-parse','HEAD')
    OUT.mkdir(parents=True, exist_ok=True); AUDIT.mkdir(parents=True, exist_ok=True)
    payload = OUT / 'payload'; payload.mkdir(exist_ok=True)
    changes = json.loads((ROOT/'candidate/egg-hd/changes.json').read_text('utf-8-sig'))
    rows=[]; inputs=[]
    sources={}
    for row in changes['player_changes']:
        sources[row['path']] = ROOT/'candidate/egg-hd/overlay'/row['path']
        allowed=[row['new']['sha256'],row['old']['sha256'] if row['old'] else 'missing']
        rows.append(dict(row['new'],allowed=allowed))
    tickets=ROOT/'audit/tickets/client-candidate-verified'
    for name in ['object/itemCFG.py','object/itemCFG.pyc','object/commodityCFG.py','object/commodityCFG.pyc','config/Commodity.ini']:
        rel='runtime/client-patched/'+name; p=tickets/name; sources[rel]=p
        allowed={sha(p)}
        for base in [SEALED,MOTHER]:
            old=base/rel
            if old.is_file():allowed.add(sha(old))
        rows.append(dict(path=rel,bytes=p.stat().st_size,sha256=sha(p),allowed=sorted(allowed)))
    assert len(rows)==11
    for row in rows:
        src=sources[row['path']];assert sha(src)==row['sha256']
        dest=payload/'files'/row['path'];dest.parent.mkdir(parents=True,exist_ok=True)
        if not dest.exists():os.link(src,dest)
        assert sha(dest)==row['sha256']
        inputs.append(dict(path=row['path'],source=str(src),sha256=row['sha256'],bytes=row['bytes']))
    plan=dict(source_revision=SOURCE,files=rows,obsolete=changes['obsolete'],client_sha256='7c82f5cb8eccc19451b91a525a4a6e4fe8e8eb22616b6510978caca90c27483a',old_index='abfb2dd43043c8c2088a614aab909ec38db124adc48204b4e14817afa9f5bbda',new_index='5442fd585e6500d9c3ce6823bdb80ec4b622372ee602b8ca1b97eda10c61cf44')
    (payload/'plan.json').write_text(json.dumps(plan,ensure_ascii=False,indent=2),encoding='utf-8')
    go = r'C:\Program Files\Go\bin\go.exe'
    build_env = os.environ.copy()
    build_env.update(GOOS='windows',GOARCH='386',CGO_ENABLED='0')
    subprocess.run([go,'build','-trimpath','-buildvcs=true','-ldflags=-s -w',
                    '-o',str(OUT/'apply-client-data.exe'),'./cmd/qqt-player-data-update'],
                   cwd=repo,env=build_env,check=True)
    if git('status','--porcelain') or git('rev-parse','HEAD') != helper_revision:
        raise RuntimeError('Source identity changed during helper build')
    build_info = subprocess.check_output([go,'version','-m',str(OUT/'apply-client-data.exe')],
                                         cwd=repo,text=True,encoding='utf-8')
    if 'vcs.revision='+helper_revision not in build_info or 'vcs.modified=false' not in build_info:
        raise RuntimeError('Helper does not attest the clean Git source revision')
    (AUDIT/'helper-go-version-m.txt').write_text(build_info,encoding='utf-8')
    (AUDIT/'helper-build.json').write_text(json.dumps(dict(
        data_source_revision=SOURCE,helper_source_revision=helper_revision,source_dirty=False,
        GOOS='windows',GOARCH='386',CGO_ENABLED='0',sha256=sha(OUT/'apply-client-data.exe'),
        bytes=(OUT/'apply-client-data.exe').stat().st_size),indent=2),encoding='utf-8')
    (AUDIT/'inputs.json').write_text(json.dumps(dict(source_revision=SOURCE,files=inputs),ensure_ascii=False,indent=2),encoding='utf-8')
    with zipfile.ZipFile(OUT/'QQ堂1.4-门票与蓝黄蛋-审核数据包.zip','w',zipfile.ZIP_DEFLATED,compresslevel=6) as z:
        for p in payload.rglob('*'):
            if p.is_file():z.write(p,p.relative_to(OUT).as_posix())
        z.write(OUT/'apply-client-data.exe','apply-client-data.exe')
    args=[r'E:\QQ堂\工作区\农场制作-20261112\正式1.2源码对照\build-assets\inno-setup\6.7.3\ISCC.exe',
          '/DPayloadDir='+str(payload),'/DHelperExe='+str(OUT/'apply-client-data.exe'),
          '/DArtifactDir='+str(OUT/'compiled'),
          r'/DChineseMessages=E:\QQ堂\工作区\1.4玩家安装包-20261122-15封顶\templates\inno\scripts\ChineseSimplified.isl',
          str(ROOT/'src/scripts/Tickets-Egg-Increment.iss')]
    (AUDIT/'compiler-args.json').write_text(json.dumps(args,ensure_ascii=False,indent=2),encoding='utf-8')
    with (AUDIT/'build.log').open('w',encoding='utf-8') as log:
        subprocess.run(args,stdout=log,stderr=subprocess.STDOUT,check=True)
    products={p.name:dict(bytes=p.stat().st_size,sha256=sha(p)) for p in (OUT/'compiled').glob('*.exe')}
    (AUDIT/'products.json').write_text(json.dumps(products,ensure_ascii=False,indent=2),encoding='utf-8')
    print('Prepared eleven data files, source/hash manifest and standalone transactional updater.')
if __name__=='__main__':main()
