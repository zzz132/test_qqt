#!/usr/bin/env python3
"""Extract exact candidate decision code; run owned host IO counts, not Win32."""
import argparse, hashlib, json, platform, subprocess, time
from pathlib import Path

def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--compiler',default='g++')
    parser.add_argument('--output',required=True)
    args=parser.parse_args()
    root=Path(__file__).resolve().parents[1]
    output=Path(args.output).resolve();output.mkdir(parents=True,exist_ok=False)
    source=root/'candidate/native/qqt-features/integrity15.h'
    text=source.read_text(encoding='utf8')
    begin=text.index('inline bool SameFileVersion(')
    end=text.index('\n} // namespace QqtIntegrity15',begin)
    extracted=output/'module_cache_under_test.inc'
    extracted.write_text(text[begin:end]+'\n',encoding='utf8')
    test=root/'tests/module_cache_failure_tests.cpp'
    binary=output/'module_cache_failure_tests'
    commands=[]
    def run(label,argv):
        started=time.monotonic()
        result=subprocess.run(argv,capture_output=True,text=True,timeout=60)
        (output/(label+'.stdout.txt')).write_text(result.stdout,encoding='utf8')
        (output/(label+'.stderr.txt')).write_text(result.stderr,encoding='utf8')
        commands.append({'label':label,'argv':argv,'exit':result.returncode,'seconds':time.monotonic()-started})
        return result
    compiled=run('compile',[args.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-I'+str(output),str(test),'-lcrypto','-o',str(binary)])
    observed=None
    if compiled.returncode==0:
        ran=run('run',[str(binary),str(output/'owned-files')])
        if ran.returncode==0:observed=json.loads(ran.stdout)
    passed=observed is not None and observed['failures']==0 and len(observed['cases'])==27
    receipt={'platform':platform.platform(),'scope':'EXACT_PRODUCTION_MODULECACHE_DECISIONS_HOST_POSIX_OPENSSL_ADAPTERS',
             'production_source_sha256':sha(source),'extracted_body_sha256':sha(extracted),'test_sha256':sha(test),
             'runner_sha256':sha(Path(__file__).resolve()),'commands':commands,'passed':passed,'observed':observed,
             'limits':['KnownHeaders and Win32 types are host adapters, not actual PE/Win32 APIs.',
                       'FileFacts uses real POSIX stat; the twelve separate Win32 field changes are injected test observations.',
                       'Owned files are actually replaced at the same path; file inode changes are asserted.',
                       'SHA256 uses real OpenSSL and counted 64 KiB reads/EOF, not Win32 CNG.',
                       'Windows x86 L0, actual A12 owner timer and raw v2 eleven cases remain NOT_RUN.']}
    (output/'result.json').write_text(json.dumps(receipt,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
    print(json.dumps({'passed':passed,'checks':observed['checks'] if observed else None,'cases':len(observed['cases']) if observed else None,
                      'receipt':str(output/'result.json')}))
    return 0 if passed else 1

if __name__=='__main__':raise SystemExit(main())
