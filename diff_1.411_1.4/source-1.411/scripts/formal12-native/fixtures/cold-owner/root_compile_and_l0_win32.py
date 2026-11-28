#!/usr/bin/env python3
"""Root-only exact 50+4 composition compile + owned L0 test. Does NOT close A14."""
import argparse, datetime, hashlib, json, ntpath, os, re, subprocess, sys, time
from pathlib import Path, PurePosixPath

PIN_PRIOR='cb2d87609648d3f0770288fdbc2fb54862f13b89211e239e58dc5e847d04dbc6'
PIN_DEPENDENCIES='8ff938271a04a0439820e275bed00e74c939a2f628fe4058063d557858682ab9'
PIN_COMPILER='a8b7a614eeadd9105f814be3701a7f312cda4cea51751b75b408c16100c94e85'
BASE=Path(r'E:/QQ堂/工作区/QQ堂4/work/dev13-test-build-20261023')
sha=lambda p:hashlib.sha256(Path(p).read_bytes()).hexdigest()
load=lambda p:json.loads(Path(p).read_text(encoding='utf-8'))

def main():
    args=argparse.ArgumentParser()
    args.add_argument('--prior-result',required=True)
    args.add_argument('--prior-dependency-addendum',required=True)
    args.add_argument('--output',required=True)
    a=args.parse_args();root=Path(__file__).resolve().parents[1];output=Path(a.output).resolve()
    assert os.name=='nt','Windows native execution required; no simulated ABI acceptance'
    assert not output.exists(),'create-only output required'
    assert sha(a.prior_result)==PIN_PRIOR
    assert sha(a.prior_dependency_addendum)==PIN_DEPENDENCIES
    prior=load(a.prior_result);manifest=load(root/'source-manifest.json')
    selected={x['relative_path']:Path(x['path']) for x in prior['composed_files']}
    assert len(selected)==50
    for row in prior['composed_files']:assert sha(row['path'])==row['sha256']
    inputs={str(p):sha(p) for p in selected.values()}
    for row in manifest['files']:
        path=root/row['candidate_path'];assert sha(path)==row['new_raw_sha256']
        old=selected.get(row['relative_path'],BASE/row['relative_path'])
        if row['required_predecessor_sha256'] is None:assert not old.exists()
        else:assert sha(old)==row['required_predecessor_sha256']
        selected[row['relative_path']]=path;inputs[str(path)]=sha(path)
    assert len(selected)==54
    prior_command=next(x for x in prior['commands'] if x['name']=='full-predictor-build-not-loaded')
    assert prior_command['exit']==0
    argv=list(prior_command['argv']);compiler=Path(argv[0]);assert sha(compiler)==PIN_COMPILER
    assert subprocess.check_output(['git','rev-parse','HEAD'],cwd=BASE,text=True).strip()=='0ae9e90911dd9d4936a764273d46fee520acd8b8'
    assert not subprocess.check_output(['git','status','--porcelain'],cwd=BASE).strip()
    output.mkdir();projection=output/'fixture-projection';projection.mkdir();commands=[]
    # Follow only quoted local native text includes; no recursive project copy,
    # account/config tree, original game PE or external process is inspected.
    copied={}
    def copy_header(relative):
        relative=ntpath.normpath(relative).replace('\\','/')
        assert relative.startswith('native/') and not relative.startswith('native/../')
        if relative in copied:return
        assert len(copied)<128,'unexpected include closure'
        source=selected.get(relative,BASE/relative);raw=source.read_bytes();raw.decode('utf-8')
        dest=projection/relative;dest.parent.mkdir(parents=True,exist_ok=True);dest.write_bytes(raw)
        copied[relative]=sha(source);inputs[str(source)]=sha(source)
        for include in re.findall(r'^\s*#\s*include\s+"([^"]+)"',raw.decode('utf-8'),re.M):
            child=ntpath.normpath(str(PurePosixPath(relative).parent/include)).replace('\\','/')
            copy_header(child)
    copy_header('native/qqt-features/integrity15.h')
    copy_header('native/qqt-features/memory_catalog_cold_pipeline_v2.h')
    fixture=root/'tests/cold_worker_l0_win32.cpp';inputs[str(fixture)]=sha(fixture)
    env=dict(os.environ,TEMP=str(output),TMP=str(output))
    def run(name,command,timeout=60):
        stdout=output/(name+'.stdout.txt');stderr=output/(name+'.stderr.txt');started=time.monotonic()
        with stdout.open('xb') as so,stderr.open('xb') as se:
            process=subprocess.Popen([str(x) for x in command],cwd=output,env=env,stdout=so,stderr=se,
                                     creationflags=subprocess.CREATE_NO_WINDOW|subprocess.BELOW_NORMAL_PRIORITY_CLASS)
            try:code=process.wait(timeout=timeout);exception=None
            except subprocess.TimeoutExpired:code=None;exception='OWNED_CHILD_TIMEOUT_NOT_TERMINATED'
        row={'name':name,'argv':[str(x) for x in command],'exit':code,'seconds':time.monotonic()-started,
             'exception':exception,'owned_child_pid':process.pid,'stdout_sha256':sha(stdout),'stderr_sha256':sha(stderr)}
        commands.append(row);(output/'commands-so-far.json').write_text(json.dumps(commands,indent=2)+'\n')
        if code is None:raise RuntimeError('Owned child still running; inspect exact PID before further action')
        return row
    fixture_exe=output/'cold-worker-owned-l0.exe'
    built=run('owned-l0-compile',[compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static',
        '-I',projection/'native/qqt-features',fixture,'-o',fixture_exe,'-lbcrypt','-luser32'])
    if built['exit']==0:run('owned-l0-run',[fixture_exe,sha(fixture_exe)],45)
    overlay=output/'candidate-overlay.json'
    overlay.write_text(json.dumps({'version':0,'case-sensitive':False,'use-external-names':False,'roots':[
        {'type':'file','name':(BASE/rel).as_posix(),'external-contents':path.as_posix()} for rel,path in selected.items()]},ensure_ascii=False,indent=2)+'\n',encoding='utf8')
    artifact=output/'features-predictor-a14-cold-r2.pyd';dependencies=output/'features-predictor.d'
    argv[argv.index('-ivfsoverlay')+1]=str(overlay);argv[argv.index('-o')+1]=str(artifact);argv[argv.index('-MF')+1]=str(dependencies)
    run('full54-predictor-compile-NOT_LOADED',argv,180)
    tokens=set()
    if dependencies.exists():
        text=dependencies.read_text(encoding='utf8').replace('\\\r\n',' ').replace('\\\n',' ')
        tokens={ntpath.normpath(x.replace('\\ ',' ').rstrip(':')).replace('\\','/').lower() for x in re.findall(r'(?:\\ |[^\s])+',text)}
    consumed={row['relative_path']:ntpath.normpath(str(BASE/row['relative_path'])).replace('\\','/').lower() in tokens for row in manifest['files']}
    stable=all(sha(path)==value for path,value in inputs.items())
    assert not subprocess.check_output(['git','status','--porcelain'],cwd=BASE).strip()
    assert subprocess.check_output(['git','rev-parse','HEAD'],cwd=BASE,text=True).strip()=='0ae9e90911dd9d4936a764273d46fee520acd8b8'
    passed=len(commands)==3 and all(x['exit']==0 for x in commands) and all(consumed.values()) and stable
    result={'ticket':'QQT-MEMORY-20261025-S03/A14-r2','status':'PASS_BUILD_AND_L0_ONLY_A14_STILL_OPEN' if passed else 'FAIL_OR_INCOMPLETE',
        'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'commands':commands,'input_hashes':inputs,
        'inputs_stable':stable,'candidate_dependencies_consumed':consumed,'composition_count':54,
        'composed_files':[{'relative_path':rel,'path':str(path),'sha256':sha(path)} for rel,path in selected.items()],
        'full_product_executed':False,'actual_A12_Timer_L1':'NOT_REACHED_BY_THIS_L0_FIXTURE','raw_v2_11_cases':'NOT_RUN',
        'game_install_remote_account_source_changes':False}
    (output/'result.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
    print(json.dumps({'status':result['status'],'sha256':sha(output/'result.json')},ensure_ascii=False))
    return 0 if passed else 1

if __name__=='__main__':raise SystemExit(main())
