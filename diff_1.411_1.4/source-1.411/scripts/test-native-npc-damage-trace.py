"""Exercise passive damage diagnostics against private copies of retail x86 bytes."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client',type=Path,required=True)
    p.add_argument('--compiler',type=Path,required=True)
    p.add_argument('--output',type=Path,required=True)
    p.add_argument('--native-root',type=Path)
    args=p.parse_args()
    root=Path(__file__).resolve().parents[1]
    native=args.native_root or root/'native/qqt-features'
    sha=lambda path:hashlib.sha256(path.read_bytes()).hexdigest()
    assert sha(args.client)=='dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
    args.output.mkdir(parents=True,exist_ok=True)
    exe=args.output/'native-npc-damage-trace-test.exe'
    command=[str(args.compiler),'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static','-municode',
             '-Wl,--image-base,0x10000000',str(native/'npc_damage_trace_test.cpp'),'-o',str(exe),'-lbcrypt']
    result=subprocess.run(command,capture_output=True,timeout=100)
    (args.output/'compile.log').write_bytes(result.stdout+result.stderr)
    if result.returncode:print((result.stdout+result.stderr).decode('utf-8','replace'))
    result.check_returncode()
    attempts=[]
    for attempt in range(6):
        tested=subprocess.run([str(exe),str(args.client)],capture_output=True,timeout=30)
        attempts.append(dict(exit_code=tested.returncode,output=(tested.stdout+tested.stderr).decode('utf-8','replace')))
        if tested.returncode!=86:break
        assert b'FIXTURE_ADDRESS_CONFLICT' in tested.stderr
    message=(tested.stdout+tested.stderr).decode('utf-8','replace')
    (args.output/'native.log').write_text(message,'utf-8')
    receipt=dict(passed=tested.returncode==0,result=message,exit_code=tested.returncode,attempts=attempts,
                 source_sha256={str(path.relative_to(native.parent)):sha(path) for path in
                    (native/'npc_damage_trace_test.cpp',native/'npc_damage_trace.h',native/'adventure_damage_attribution.h')},
                 client_sha256=sha(args.client),game_started=False,server_started=False,
                 scope='Actual retail popup arithmetic/setter instructions in owned x86 fixture; not gameplay or rendering acceptance')
    (args.output/'receipt.json').write_text(json.dumps(receipt,indent=2)+'\n','utf-8')
    print(message,end='');tested.check_returncode()

if __name__=='__main__':main()
