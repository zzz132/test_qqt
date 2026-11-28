"""Execute the compiled installer against owned pinned-image memory in Unicorn.

writeCode is an explicit fixture sink with deterministic failure injection;
this verifies preflight/rollback, not Windows page protection or game loading.
"""
from pathlib import Path
import argparse,hashlib,json,struct,sys
p=argparse.ArgumentParser(description=__doc__)
for key in ('client','fixture','deps','output'):p.add_argument('--'+key,type=Path,required=True)
a=p.parse_args();sys.path.insert(0,str(a.deps.resolve(strict=True)))
import pefile
from unicorn import Uc,UC_ARCH_X86,UC_MODE_32,UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX,UC_X86_REG_EIP,UC_X86_REG_ESP
sha=lambda f:hashlib.sha256(f.read_bytes()).hexdigest()
assert sha(a.client)=='dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
client=pefile.PE(str(a.client));dll=pefile.PE(str(a.fixture))
entries={s.name.decode():dll.OPTIONAL_HEADER.ImageBase+s.address for s in dll.DIRECTORY_ENTRY_EXPORT.symbols if s.name}
calls=(0x5d0c44,0x5d0d41,0x5d139f);rows=[]
for failure,corrupt in [(0,None)]+[(n,None) for n in (1,2,3)]+[(0,at) for at in (0x5c450f,0x5c452b,0x5f3df5,0x5d0c44,0x5d0d41,0x5d139f,0x5d139a)]:
    u=Uc(UC_ARCH_X86,UC_MODE_32)
    for base,pe in ((0x400000,client),(dll.OPTIONAL_HEADER.ImageBase,dll)):
        data=pe.get_memory_mapped_image();u.mem_map(base,(max(len(data),pe.OPTIONAL_HEADER.SizeOfImage)+4095)&~4095);u.mem_write(base,data)
    u.mem_map(0x30000000,0x4000)
    def put(at,fmt,*v):u.mem_write(at,struct.pack(fmt,*v))
    def get(at,fmt='<I'):return struct.unpack(fmt,u.mem_read(at,struct.calcsize(fmt)))[0]
    api={}
    for entry in dll.DIRECTORY_ENTRY_IMPORT:
        for imp in entry.imports:
            at=0x30001000+len(api)*16;api[at]=imp.name.decode() if imp.name else str(imp.ordinal);put(imp.address,'<I',at)
    def ret(clean=0,value=0):
        sp=u.reg_read(UC_X86_REG_ESP);ip=get(sp);u.reg_write(UC_X86_REG_ESP,sp+4+clean);u.reg_write(UC_X86_REG_EIP,ip);u.reg_write(UC_X86_REG_EAX,value)
    def hook(uc,at,size,unused):
        if at not in api:return
        sp=uc.reg_read(UC_X86_REG_ESP);name=api[at]
        if name=='GetCurrentProcess':ret(value=0xffffffff)
        elif name=='ReadProcessMemory':
            proc,source,out,n,copied=struct.unpack('<5I',uc.mem_read(sp+4,20));uc.mem_write(out,bytes(uc.mem_read(source,n)));put(copied,'<I',n);ret(20,1)
        elif name=='memcpy':
            out,source,n=struct.unpack('<3I',uc.mem_read(sp+4,12));uc.mem_write(out,bytes(uc.mem_read(source,n)));ret(value=out)
        else:raise AssertionError('Unknown import '+name)
    u.hook_add(UC_HOOK_CODE,hook)
    def call(name,*args):
        stack,stop=0x30003000,0x300000f0;put(stack,'<%dI'%(len(args)+1),stop,*args);u.reg_write(UC_X86_REG_ESP,stack)
        u.emu_start(entries[name],stop,count=100000)
        assert u.reg_read(UC_X86_REG_EIP)==stop and u.reg_read(UC_X86_REG_ESP)==stack+4
        return u.reg_read(UC_X86_REG_EAX)
    if corrupt:u.mem_write(corrupt,bytes([get(corrupt,'<B')^1]))
    before={at:bytes(u.mem_read(at,5)) for at in calls}
    installed=call('FixtureInstall',failure);writes=call('FixtureWrites')
    if failure or corrupt:
        assert installed==0 and all(bytes(u.mem_read(at,5))==data for at,data in before.items())
        if corrupt:assert writes==0
    else:
        assert installed==1 and writes==3
        targets=[at+5+get(at+1,'<i') for at in calls];assert len(set(targets))==1
    rows.append(dict(fail_at=failure,corrupt=hex(corrupt) if corrupt else None,installed=bool(installed),writes=writes))
    for table in (0x7a1f54,0x7a1e60,0x7a1d2c,0):
        put(0x30002004,'<I',0x30002100);put(0x30002100,'<I',table)
        assert call('FixtureDecoder',0x30002000)==(0x5c452b if table==0x7a1f54 else 0x5c450f)
    assert call('FixtureDecoder',0)==0x5c450f
report=dict(passed=True,client_sha256=sha(a.client),fixture_sha256=sha(a.fixture),cases=rows,identity_checks=len(rows)*5,
            scope='compiled production installer and selector; owned image/write sink; not gameplay or real protection API')
with a.output.open('x',encoding='utf-8') as f:json.dump(report,f,ensure_ascii=False,indent=2)
print(json.dumps(dict(passed=True,install_cases=len(rows),identity_checks=len(rows)*5)))
