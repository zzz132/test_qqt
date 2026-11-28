#!/usr/bin/env python3
"""Pure Linux/host C++ validation only; never a Win32/real-caller claim."""
import argparse, hashlib, json, platform, subprocess, time
from pathlib import Path

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--compiler',default='g++')
    parser.add_argument('--output',required=True)
    args=parser.parse_args()
    root=Path(__file__).resolve().parents[1]
    output=Path(args.output).resolve();output.mkdir(parents=True,exist_ok=False)
    binary=output/('staged_sample_tests.exe' if platform.system()=='Windows' else 'staged_sample_tests')
    compile_args=[args.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-pthread',
        '-I'+str(root/'candidate/native/qqt-features'),'-I'+str(root/'tests/dependencies'),
        str(root/'tests/staged_sample_tests.cpp'),'-o',str(binary)]
    commands=[]
    def run(label,argv):
        started=time.monotonic()
        result=subprocess.run(argv,capture_output=True,text=True,timeout=60)
        (output/(label+'.stdout.txt')).write_text(result.stdout,encoding='utf8')
        (output/(label+'.stderr.txt')).write_text(result.stderr,encoding='utf8')
        commands.append({'label':label,'argv':argv,'exit':result.returncode,'seconds':time.monotonic()-started})
        return result
    compiled=run('compile',compile_args)
    ran=None
    if compiled.returncode==0:ran=run('run',[str(binary)])
    passed=compiled.returncode==0 and ran is not None and ran.returncode==0 and ran.stdout.strip()=='checks=37895 failures=0'
    inputs={}
    for p in [root/'candidate/native/qqt-features/memory_window_v2.h',root/'candidate/native/qqt-features/memory_cold_epoch.h',
              root/'tests/dependencies/memory_profile_v2.h',root/'tests/reference_sample_original.inc',root/'tests/staged_sample_tests.cpp']:
        inputs[str(p.relative_to(root))]=hashlib.sha256(p.read_bytes()).hexdigest()
    receipt={'platform':platform.platform(),'scope':'PURE_SAMPLE_AND_EPOCH_ONLY','commands':commands,'inputs':inputs,
             'passed':passed,'assertions':37895 if passed else None,'differential_scenarios':468,'attach_cancel_races':200,'retirement_wake_cycles':200,
             'windows_x86':'NOT_RUN','actual_A12_cold_owner_11_cases':'NOT_RUN','production_application':False}
    (output/'result.json').write_text(json.dumps(receipt,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
    print(json.dumps({'passed':passed,'assertions':receipt['assertions'],'receipt':str(output/'result.json')}))
    return 0 if passed else 1

if __name__=='__main__':raise SystemExit(main())
