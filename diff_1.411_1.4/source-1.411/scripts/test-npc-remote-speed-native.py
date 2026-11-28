"""Run pinned Client x86 decoder/receive/alignment instructions and product bridge.

The animation, sprite setter, process self-read/page queries and queue free
are owned sinks. No Client process, real network or game collision runs here.
"""
from pathlib import Path
import argparse,collections,hashlib,json,struct,subprocess,sys

p=argparse.ArgumentParser(description=__doc__)
for key in ('client','crt','baseline','candidate','nm','output'):p.add_argument('--'+key,type=Path,required=True)
p.add_argument('--deps',type=Path)
a=p.parse_args()
if a.deps:sys.path.insert(0,str(a.deps.resolve(strict=True)))
import pefile
from unicorn import Uc,UC_ARCH_X86,UC_MODE_32,UC_HOOK_CODE
from unicorn.x86_const import (UC_X86_REG_EAX,UC_X86_REG_EBP,UC_X86_REG_EBX,
    UC_X86_REG_ECX,UC_X86_REG_EDI,UC_X86_REG_EIP,UC_X86_REG_ESI,UC_X86_REG_ESP,
    UC_X86_REG_FPCW,UC_X86_REG_FPSW)
sha=lambda f:hashlib.sha256(f.read_bytes()).hexdigest()
PIN='dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
assert sha(a.client)==PIN
client=pefile.PE(str(a.client));crt=pefile.PE(str(a.crt))
exports={s.name:s.address for s in crt.DIRECTORY_ENTRY_EXPORT.symbols if s.name}
player=struct.unpack('<11f',client.get_data(0x7f495c-0x400000,44))
npc=struct.unpack('<11f',client.get_data(0x7f4988-0x400000,44))
CALLS=(0x5d0c44,0x5d0d41,0x5d139f)
modules={}
for fixed,path in ((False,a.baseline),(True,a.candidate)):
    dll=pefile.PE(str(path));bridge=None
    if fixed:
        lines=subprocess.check_output([str(a.nm),'--defined-only','--demangle',str(path)],text=True)
        found=[int(line.split()[0],16) for line in lines.splitlines() if 'remoteNPCSpeedBridge()' in line]
        assert len(found)==1,found
        bridge=found[0]
    modules[fixed]=(dll,bridge)

def run(fixed,role,grade,path,direction=0):
    dll,bridge=modules[fixed];u=Uc(UC_ARCH_X86,UC_MODE_32)
    for base,pe in ((0x400000,client),(0x50000000,crt),(dll.OPTIONAL_HEADER.ImageBase,dll)):
        data=pe.get_memory_mapped_image();u.mem_map(base,(max(len(data),pe.OPTIONAL_HEADER.SizeOfImage)+4095)&~4095);u.mem_write(base,data)
    for base,size in ((0x20000000,0x20000),(0x30000000,0x30000),(0x40000000,0x10000)):u.mem_map(base,size)
    def put(at,fmt,*v):u.mem_write(at,struct.pack(fmt,*v))
    def get(at,fmt='<I'):return struct.unpack(fmt,u.mem_read(at,struct.calcsize(fmt)))[0]
    imports={}
    for entry in dll.DIRECTORY_ENTRY_IMPORT:
        for imp in entry.imports:
            at=0x40001000+len(imports)*16;imports[at]=imp.name.decode() if imp.name else str(imp.ordinal);put(imp.address,'<I',at)
    for entry in client.DIRECTORY_ENTRY_IMPORT:
        if entry.dll.lower()==b'msvcrt.dll':
            for imp in entry.imports:
                if imp.name in (b'_ftol',b'abs'):put(imp.address,'<I',0x50000000+exports[imp.name])
    put(0x862198,'<I',0x50000000+exports[b'_ftol'])
    actor,ctl,event,head=0x30000000,0x30010000,0x30011000,0x30012000
    vtable={'npc':0x7a1f54,'player':0x7a1e60,'competitive_boss':0x7a1d2c,'unknown':0x7a0000}[role]
    put(actor,'<I',vtable);put(actor+0x338,'<ff',100,100)
    put(actor+0x3b0,'<f',npc[grade] if fixed and role=='npc' else player[grade])
    put(actor+0x36c,'<I',actor+0x1000)
    put(ctl+4,'<I',actor);put(ctl+0x10,'<II',head,0);put(head,'<II',head,head)
    put(ctl+0x1c,'<i',0 if path=='align_stopped' else 1);put(ctl+0x20,'<BB',direction,grade)
    put(ctl+0x24,'<4i',1000,100,1000,100);put(ctl+0x34,'<i',-1)
    put(event,'<IIii',1000,1,1,0);put(event+0x10,'<BB',direction,grade)
    put(event+0x14,'<8i',120,100,1000,100,1000,100,1000,100)
    if path=='align_moving':put(event+0x14,'<8i',80,100,1000,100,1000,100,1000,100)
    if path=='align_stopped':put(event+0x14,'<8i',100,120,100,1000,100,1000,100,1000)
    if direction==2:put(event+0x1c,'<6i',20,100,20,100,20,100)
    if fixed:
        for at in CALLS:
            assert get(at,'<B')==0xe8 and at+5+get(at+1,'<i')==0x5c450f
            u.mem_write(at,b'\xe8'+struct.pack('<I',(bridge-at-5)&0xffffffff))
    seen=collections.Counter();trace=collections.deque(maxlen=24)
    def ret(clean=0,value=None):
        sp=u.reg_read(UC_X86_REG_ESP);ip=get(sp)
        if value is not None:u.reg_write(UC_X86_REG_EAX,value)
        u.reg_write(UC_X86_REG_ESP,sp+4+clean);u.reg_write(UC_X86_REG_EIP,ip)
    def hook(uc,at,size,unused):
        trace.append(hex(at));sp=uc.reg_read(UC_X86_REG_ESP)
        if at in CALLS or at in (0x5c450f,0x5c452b,0x5d13c2,0x5d0f2b):seen[hex(at)]+=1
        if at in imports:
            name=imports[at]
            if name=='GetCurrentProcess':ret(value=0xffffffff)
            elif name=='VirtualQuery':
                address,out,length=struct.unpack('<III',uc.mem_read(sp+4,12));base=address&~4095
                put(out,'<7I',base,base,4,4096,0x1000,4,0x20000);ret(12,28)
            elif name=='ReadProcessMemory':
                process,address,out,length,copied=struct.unpack('<5I',uc.mem_read(sp+4,20))
                uc.mem_write(out,bytes(uc.mem_read(address,length)))
                if copied:put(copied,'<I',length)
                ret(20,1)
            elif name in ('memcpy','memmove'):
                out,source,length=struct.unpack('<III',uc.mem_read(sp+4,12));uc.mem_write(out,bytes(uc.mem_read(source,length)));ret(value=out)
            else:raise AssertionError('Unknown executed import '+name)
        elif at==0x5ad322:
            x,y=struct.unpack('<ff',uc.mem_read(sp+4,8));owner=uc.reg_read(UC_X86_REG_ECX);put(owner+0x338,'<ff',x,y);ret(8)
        elif at==0x5c07fe:ret(4)
        elif at in (0x5c07d6,0x61fe7f):ret()
    u.hook_add(UC_HOOK_CODE,hook)
    saved={UC_X86_REG_EBX:0x13579bdf,UC_X86_REG_ESI:0x31415926,UC_X86_REG_EDI:0x27182818,UC_X86_REG_EBP:0x20002000}
    stack,stop=0x20018000,0x400000f0
    def call(entry,args):
        for reg,value in saved.items():u.reg_write(reg,value)
        u.reg_write(UC_X86_REG_ECX,ctl);u.reg_write(UC_X86_REG_ESP,stack);u.reg_write(UC_X86_REG_FPCW,0x37f)
        put(stack,'<%dI'%(len(args)+1),stop,*args)
        try:u.emu_start(entry,stop,count=200000)
        except Exception as e:raise AssertionError((fixed,role,grade,path,str(e),list(trace))) from e
        assert u.reg_read(UC_X86_REG_EIP)==stop
        assert u.reg_read(UC_X86_REG_ESP)==stack+4+4*len(args)
        assert all(u.reg_read(reg)==value for reg,value in saved.items())
        assert u.reg_read(UC_X86_REG_FPCW)==0x37f and not u.reg_read(UC_X86_REG_FPSW)&0x3800
    if path=='commit':call(0x5d1348,[event])
    elif path=='align_moving':call(0x5d0b81,[event,16,0])
    else:call(0x5d0c7e,[event,16,1])
    expected=(npc if fixed and role=='npc' else player)[grade]
    assert get(actor+0x3b0,'<f')==expected,(role,grade,path,get(actor+0x3b0,'<f'),expected)
    required=0x5d139f if path=='commit' else 0x5d0c44 if path=='align_moving' else 0x5d0d41
    assert seen[hex(required)],(path,seen)
    if path!='commit':assert get(ctl+0x6c,'<f')==expected
    result=dict(fixed=fixed,role=role,grade=grade,path=path,decoded=expected,sites=dict(seen))
    if path=='commit':
        start=get(actor+0x338,'<f')
        for dt in (16,16,15,16,15,16,16,15,16,15):call(0x5d13c2,[dt])
        end=get(actor+0x338,'<f');delta=(end-start)*(1 if direction==0 else -1)
        assert abs(delta-expected*40*156/1000)<0.002,(delta,expected)
        result.update(elapsed_ms=156,dx=end-start,pixels_per_second=delta*1000/156)
    return result

rows=[]
for fixed in (False,True):
    for role in ('npc','player','competitive_boss','unknown'):
        for grade in range(11):
            for path in ('commit','align_moving','align_stopped'):
                rows.append(run(fixed,role,grade,path))
# Leftward locomotion covers the opposite sign at the two reported grades.
for fixed in (False,True):
    for grade in (2,3):rows.append(run(fixed,'npc',grade,'commit',direction=2))
report=dict(passed=True,client_sha256=PIN,baseline_sha256=sha(a.baseline),candidate_sha256=sha(a.candidate),
            player_table=player,npc_host_table=npc,cases=rows,
            limitations=['Instruction/ABI regression with owned sinks, not native gameplay or real collision.',
                         'The separate competitive Boss class keeps its player-table contract.'])
with a.output.open('x',encoding='utf-8') as f:json.dump(report,f,ensure_ascii=False,indent=2)
print(json.dumps(dict(passed=True,cases=len(rows),output=str(a.output))))
