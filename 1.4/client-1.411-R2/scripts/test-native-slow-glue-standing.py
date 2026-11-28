"""Execute the retail pickup listener in an isolated x86 fixture, never a game."""
import argparse,hashlib,json,os,subprocess
from pathlib import Path

def sha(p):
    with p.open('rb') as f:return hashlib.file_digest(f,'sha256').hexdigest()
def main():
    p=argparse.ArgumentParser(description=__doc__)
    for name in ('client','compiler','output'):p.add_argument('--'+name,required=True,type=Path)
    a=p.parse_args();root=Path(__file__).resolve().parents[1]
    # Also pin the repository's TP-free build input; the fixture copies only
    # its retail pickup listener and CRT thunk, never launches Client.exe.
    reviewed={'400729e4f37fd64acd4584b9a835f148dd63fdc62f4ca3116509fcd0d4570027','dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68',
              'c9a8fa4f39963b59932f9832c529602cd458f80ef1271bed61d6bf8ab0af82ef'}
    client_hash=sha(a.client);assert client_hash in reviewed,'Unreviewed native Client image'
    a.output.mkdir(parents=True,exist_ok=True)
    executable=a.output/'slow-glue-standing-x86.exe'
    sources=[root/'native/qqt-features/competitive_contacts.h',root/'native/qqt-features/slow_glue_standing_native_test.cpp',
             root/'native/qqt-features/pickup_retry_policy.h',root/'native/qqt-features/golden_prince_native.h',
             root/'native/qqt-features/activity_pickups.h',root/'native/qqt-features/prince_equipment_native.h']
    before={str(f.relative_to(root)):sha(f)for f in sources}
    commands=[('compile',[a.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static','-municode','-Wl,--image-base,0x370000,--disable-dynamicbase',sources[1],'-o',executable]),('native',[executable,a.client])]
    results=[];outcome=None
    for name,args in commands:
        flags={'creationflags':subprocess.CREATE_NO_WINDOW}if os.name=='nt'else{}
        done=subprocess.run(list(map(str,args)),capture_output=True,timeout=90,**flags)
        (a.output/(name+'.stdout.log')).write_bytes(done.stdout);(a.output/(name+'.stderr.log')).write_bytes(done.stderr)
        results.append(dict(name=name,exit_code=done.returncode))
        if done.returncode:break
        if name=='native':outcome=json.loads(done.stdout.decode('utf8').splitlines()[-1])
    drift=before!={str(f.relative_to(root)):sha(f)for f in sources}
    result=dict(passed=bool(outcome and outcome['status']=='PASS'and not drift),client_sha256=client_hash,source_inputs=before,commands=results,native_result=outcome,source_drift=drift,live_game_tested=False,limitations=['retail pickup-listener code and original CRT executed; scene factory, recorder/network and inventory effects are explicit fixture endpoints'])
    (a.output/'verified.json').write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding='utf8')
    print(json.dumps(result,ensure_ascii=False));raise SystemExit(0 if result['passed']else 1)
if __name__=='__main__':main()
