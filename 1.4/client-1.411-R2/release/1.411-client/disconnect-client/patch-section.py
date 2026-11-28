"""Build the offline QQTSection pending-only adapter; never opens a process."""
from pathlib import Path
import hashlib, json, struct
import pefile

ROOT=Path(__file__).resolve().parent
SOURCE=Path(r'C:\Users\海豚\AppData\Local\Programs\QQTang-1.4\runtime\client-patched\QQTSection.dll')
data=bytearray(SOURCE.read_bytes())
assert hashlib.sha256(data).hexdigest()=='6fbb39b3debbbab4bf5058e650969304358c3bd8507ce4a2a5faf95114bb2bde'
p=pefile.PE(data=data)
assert p.FILE_HEADER.Machine==0x14c
for name,rva in [(b'GetModuleHandleA',0x77004),(b'GetProcAddress',0x77000)]:
    assert any(i.name==name and i.address-p.OPTIONAL_HEADER.ImageBase==rva for d in p.DIRECTORY_ENTRY_IMPORT for i in d.imports)
align=lambda n,a:(n+a-1)//a*a
last=p.sections[-1]
assert last.Name==b'.qqtrole' and last.Characteristics==0x60000020
rva=last.VirtualAddress+0x600
raw=last.PointerToRawData+0x600
assert last.Misc_VirtualSize==0x500 and not any(data[raw:raw+0x200])
code=bytearray();fixups=[];labels={}
def emit(b):code.extend(bytes.fromhex(b))
def mark(label):labels[label]=len(code)
def jz(label):emit('0f84');fixups.append((len(code),label));code.extend(b'\0'*4)
def lea(label):emit('8d83');fixups.append((len(code),label,'absolute'));code.extend(b'\0'*4)
# Initialize the original EDI and SEH state. Preserve the legacy owner lock and
# original epilogue, including its exact stdcall stack cleanup.
emit('33ff 897dfc')
# Reject other section IDs before publishing a suspicion. Same-section stale
# transport callbacks are only a query trigger, never an offline decision.
emit('668b866242ffff 663b450c');jz('current');emit('e9');fixups.append((len(code),'epilogue'));code.extend(b'\0'*4)
mark('current');emit('60 e800000000')
base=rva+len(code);emit('5b 81eb');code.extend(struct.pack('<I',base))
lea('module');emit('50 ff9304700700 85c0');jz('done')
emit('89c2');lea('export');emit('50 52 ff9300700700 85c0');jz('done')
emit('ff7510 ff750c ffd0 83c408')
mark('done');emit('61 e9');fixups.append((len(code),'epilogue'));code.extend(b'\0'*4)
mark('module');code.extend(b'qqtfeatures.pyd\0')
mark('export');code.extend(b'QqtDistrictTransportPending\0')
for f in fixups:
    off,label,*kind=f
    target=0x24d18 if label=='epilogue' else rva+labels[label]
    value=target if kind else target-(rva+off+4)
    struct.pack_into('<I',code,off,value&0xffffffff)
hook=p.get_offset_from_rva(0x24c59)
assert data[hook]==0xe9
data[hook:hook+11]=b'\xe9'+struct.pack('<i',rva-0x24c59-5)+b'\x90'*6
assert len(code)<0x200
# Use reviewed, zero-filled executable tail space in the existing role section.
# Keep SizeOfImage and timestamp unchanged for the native header identity gate.
data[raw:raw+len(code)]=code
struct.pack_into('<I',data,last.get_field_absolute_offset('Misc_VirtualSize'),0x600+len(code))
struct.pack_into('<I',data,p.OPTIONAL_HEADER.get_field_absolute_offset('CheckSum'),0)
out=ROOT/'candidate';out.mkdir(exist_ok=True)
(out/'QQTSection.dll').write_bytes(data)
(out/'section-build.json').write_text(json.dumps({'source_sha256':hashlib.sha256(SOURCE.read_bytes()).hexdigest(),'sha256':hashlib.sha256(data).hexdigest(),'hook_rva':'0x24c59','pending_rva':hex(rva),'kind':'offline static file patch; normal GetModuleHandle/GetProcAddress export call; no process access','code_hex':code.hex()},indent=2),encoding='utf-8')
print('Built pending-only QQTSection',hashlib.sha256(data).hexdigest())
