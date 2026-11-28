"""Check exact retail placement-audio ABI with owned x86 native-code execution.

No client process is started and no audio device is called. The final native
sound-device endpoint is substituted; this is not an audible listening test.
"""
from pathlib import Path
import argparse
import hashlib
import json
import subprocess
import pefile
from capstone import Cs, CS_ARCH_X86, CS_MODE_32

p = argparse.ArgumentParser(description=__doc__)
p.add_argument('--compiler', required=True)
p.add_argument('--client', type=Path, required=True)
p.add_argument('--work', type=Path, required=True)
p.add_argument('--native-root', type=Path)
a = p.parse_args()
root = Path(__file__).resolve().parents[1]
native = a.native_root.resolve() if a.native_root else root/'native/qqt-features-adapted'
a.work.mkdir(parents=True, exist_ok=True)
raw = a.client.read_bytes()
sha = hashlib.sha256(raw).hexdigest()
assert sha == 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
pe = pefile.PE(data=raw, fast_load=True)
mapped = pe.get_memory_mapped_image()
binary = a.work/'retail-image.bin'
binary.write_bytes(mapped)
md = Cs(CS_ARCH_X86, CS_MODE_32)
blocks = []
for va, length in [(0x5a0ce5, 44), (0x5a0dba, 23), (0x5b0a11, 17), (0x610d94, 17)]:
    data = pe.get_data(va-0x400000, length)
    instructions = [dict(address=hex(i.address), bytes=i.bytes.hex(), mnemonic=i.mnemonic,
                         operands=i.op_str) for i in md.disasm(data, va)]
    blocks.append(dict(address=hex(va), bytes=data.hex(), instructions=instructions))
# A full image reference scan proves that the reviewed filename has exactly
# these two native immediate references. Audio engine API has other callers;
# the production patch touches only these two placement calls.
needle = (0x7f2ef4).to_bytes(4, 'little')
refs = []
start = 0
while True:
    at = raw.find(needle, start)
    if at < 0:
        break
    refs.append(pe.get_rva_from_offset(at)+0x400000)
    start = at+1
assert set(refs) == {0x5b0a12, 0x610d95}, refs
exe = a.work/'production-bubble-sound.exe'
commands = [[a.compiler, '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
             '-Wl,--image-base,0x10000000', '-Wl,--disable-dynamicbase', '-I', str(native),
             str(native/'practice_bubble_sound_test.cpp'), '-o', str(exe), '-luser32'],
            [str(exe), str(binary.resolve())]]
results = []
for cmd in commands:
    result = subprocess.run(cmd, capture_output=True, text=True)
    results.append(dict(command=cmd, exit_code=result.returncode,
                        stdout=result.stdout, stderr=result.stderr))
    if result.returncode:
        break
receipt = dict(client_sha256=sha, name='x09_01.wav', name_va='0x7f2ef4',
               name_immediate_references=[hex(x) for x in refs], abi_blocks=blocks,
               source_sha256={f: hashlib.sha256((native/f).read_bytes()).hexdigest()
                              for f in ['practice_bubble_sound.h', 'practice_bubble_sound_test.cpp']},
               execution_scope='Owned mapped retail sound getter/body and two placement blocks; '
                               'absolute name/singleton operands relocated into that owned mapping; '
                               'final sound-device endpoint substituted; no Client.exe process or audible listening test',
               results=results, passed=len(results)==2 and all(r['exit_code']==0 for r in results))
(a.work/'REVIEW.json').write_text(json.dumps(receipt, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps(receipt, ensure_ascii=False, indent=2))
raise SystemExit(0 if receipt['passed'] else 1)
