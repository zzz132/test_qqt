"""Add only daily-mode and room-preview capabilities to the selected local CPP."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

ROOT=Path(__file__).resolve().parents[1]
def main():
    p=argparse.ArgumentParser();p.add_argument('--base-ref',required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
    base=subprocess.check_output(['git','show',a.base_ref+':native/qqt-features-adapted/features.cpp'],cwd=ROOT)
    assert b'"today_competitive_ready"' not in base and b'"room_preview_ready"' not in base
    anchor=b'    {"today_adventure_ready", adventureNoticeReady, 1, "Install the receiver supporting the server\'s daily adventure route."},'
    assert base.count(anchor)==1
    addition=b'\n    {"today_competitive_ready", adventureNoticeReady, 1, "Receive the server\'s current GM-selected competitive mode."},\n    {"room_preview_ready", adventureNoticeReady, 1, "Receive read-only map difficulty for visible lobby rooms."},'
    candidate=base.replace(anchor,anchor+addition,1)
    assert candidate.replace(anchor+addition,anchor,1)==base and b'runtime_admission' not in candidate
    assert not a.output.exists();a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(candidate)
    print(json.dumps({'base_ref':a.base_ref,'base_cpp_sha256':hashlib.sha256(base).hexdigest(),'candidate_cpp_sha256':hashlib.sha256(candidate).hexdigest(),'only_added_two_capabilities':True,'runtime_admission_present':False,'output':str(a.output)}))

if __name__=='__main__':main()
