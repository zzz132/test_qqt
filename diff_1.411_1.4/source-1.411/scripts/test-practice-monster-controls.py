"""Run exact production practice-control hooks on a private mapped retail-code fixture.
No Client.exe process, account, rendering, network or formal install writes.
"""
from pathlib import Path
import argparse,hashlib,json,subprocess
import pefile
p=argparse.ArgumentParser(description=__doc__)
p.add_argument('--compiler',required=True)
p.add_argument('--client',type=Path,required=True)
p.add_argument('--work',type=Path,required=True)
p.add_argument('--native-root',type=Path)
a=p.parse_args();root=Path(__file__).resolve().parents[1]
native=a.native_root.resolve() if a.native_root else root/'native/qqt-features-adapted'
a.work.mkdir(parents=True,exist_ok=True)
blob=a.client.read_bytes();client_sha=hashlib.sha256(blob).hexdigest()
assert client_sha=='dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
pe=pefile.PE(data=blob,fast_load=True);mapped=pe.get_memory_mapped_image();(a.work/'retail-image.bin').write_bytes(mapped)
text=(native/'features.cpp').read_text(encoding='utf-8-sig')
start=text.index('static bool practiceMonsterActor(void* actor) {')
end=text.index('\nstatic void installPracticeMonsterControls()',start)
scope=text[start:end]
fixture=(root/'native/qqt-features-adapted/practice_monster_controls_test.cpp').read_text(encoding='utf-8-sig')
fixture=fixture.replace('// QQT_SCOPE_EXTRACT_BEGIN\n// QQT_SCOPE_EXTRACT_END',scope)
cpp=a.work/'production-monster-controls.cpp';cpp.write_text(fixture,encoding='utf-8')
exe=a.work/'production-monster-controls.exe'
# Match all decoded CALL sites against production whitelist, independently of
# the header constant. Capstone's operand decoding excludes byte-pattern junk.
from capstone import Cs,CS_ARCH_X86,CS_MODE_32
md=Cs(CS_ARCH_X86,CS_MODE_32)
callers=set()
for sec in pe.sections:
 if not sec.Characteristics & 0x20000000:continue
 for ins in md.disasm(sec.get_data(),pe.OPTIONAL_HEADER.ImageBase+sec.VirtualAddress):
  if ins.mnemonic=='call' and ins.op_str=='0x5ad322':callers.add(ins.address+ins.size)
import re
header=(native/'practice_monster_controls.h').read_text(encoding='utf-8-sig')
region=header.split('constexpr uintptr_t calls[] = {',1)[1].split('};',1)[0]
whitelist={int(x,16) for x in re.findall('0x[0-9a-fA-F]+',region)}
# Linear disassembly over protected EXE code may stop at an undecodable island;
# all whitelist entries are individually decoded as complete CALL instructions.
for ret in whitelist:
 offset=pe.get_offset_from_rva(ret-5-pe.OPTIONAL_HEADER.ImageBase)
 ins=list(md.disasm(blob[offset:offset+5],ret-5))
 assert len(ins)==1 and ins[0].mnemonic=='call' and ins[0].op_str=='0x5ad322'
assert callers <= whitelist,(callers-whitelist)
results=[]
for cmd in [[a.compiler,'-std=c++17','-O2','-Wall','-Wextra','-Werror','-DQQT_POSITION_WRITER_WITNESS=1','-static','-Wl,--image-base,0x10000000','-Wl,--disable-dynamicbase','-I',str(native),str(cpp),'-o',str(exe),'-luser32'],[str(exe),str((a.work/'retail-image.bin').resolve())]]:
 r=subprocess.run(cmd,capture_output=True,text=True);results.append(dict(command=cmd,exit_code=r.returncode,stdout=r.stdout,stderr=r.stderr))
 if r.returncode:break
receipt=dict(client_sha256=client_sha,native_header_sha256=hashlib.sha256((native/'practice_monster_controls.h').read_bytes()).hexdigest(),extracted_scope_sha256=hashlib.sha256(scope.encode()).hexdigest(),retail_position_callers=len(whitelist),execution_scope='Owned x86 mapped retail prefix/body with engine-dependent tail replaced by balanced epilogue, production install/gates, real scope extracted verbatim, skill target substituted; no Client.exe process',results=results,passed=len(results)==2 and all(x['exit_code']==0 for x in results))
(a.work/'REVIEW.json').write_text(json.dumps(receipt,ensure_ascii=False,indent=2),encoding='utf-8');print(json.dumps(receipt,ensure_ascii=False,indent=2));raise SystemExit(0 if receipt['passed'] else 1)
