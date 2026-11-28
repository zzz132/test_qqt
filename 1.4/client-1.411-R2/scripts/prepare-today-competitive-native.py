"""Prepare the capability addition on a reviewed local feature translation unit."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

ROOT=Path(__file__).resolve().parents[1]

def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--base-ref',required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
    base=subprocess.check_output(['git','show',a.base_ref+':native/qqt-features-adapted/features.cpp'],cwd=ROOT)
    assert b'"today_competitive_ready"' not in base,'capability already present'
    anchor=b'    {"today_adventure_ready", adventureNoticeReady, 1, "Install the receiver supporting the server\'s daily adventure route."},'
    assert base.count(anchor)==1,'review the local feature translation unit'
    addition=b'\n    {"today_competitive_ready", adventureNoticeReady, 1, "Receive the server\'s current GM-selected competitive mode."},'
    candidate=base.replace(anchor,anchor+addition,1)
    assert candidate.replace(anchor+addition,anchor,1)==base
    assert not a.output.exists(),'preserve previous output'
    a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(candidate)
    print(json.dumps({'base_ref':a.base_ref,'base_cpp_sha256':hashlib.sha256(base).hexdigest(),'candidate_cpp_sha256':hashlib.sha256(candidate).hexdigest(),
                      'only_added_capability':True,'runtime_admission_present':b'runtime_admission' in candidate,'output':str(a.output)}))

if __name__=='__main__':main()
