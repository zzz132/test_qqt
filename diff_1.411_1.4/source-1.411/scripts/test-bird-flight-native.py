"""Run retained Client.exe bird instructions plus actual x86 msvcrt _ftol.

The candidate callback runs as compiled x86 code, without loading any image
into Windows or touching a game process. Only sprite position/animation are
sinks. This checks native arithmetic/ABI; it is not an in-game acceptance test.
"""
from pathlib import Path
import argparse
import hashlib
import json
import struct
import subprocess
import sys
import time

parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('--client',type=Path,required=True)
parser.add_argument('--crt',type=Path,required=True)
parser.add_argument('--candidate',type=Path)
parser.add_argument('--nm',type=Path)
parser.add_argument('--deps',type=Path)
parser.add_argument('--output',type=Path,required=True)
args=parser.parse_args()
if args.deps:sys.path.insert(0,str(args.deps))
import pefile
from unicorn import Uc,UC_ARCH_X86,UC_MODE_32,UC_HOOK_CODE
from unicorn.x86_const import (UC_X86_REG_EAX,UC_X86_REG_EBP,UC_X86_REG_EBX,
    UC_X86_REG_ECX,UC_X86_REG_EDI,UC_X86_REG_EIP,UC_X86_REG_ESI,
    UC_X86_REG_ESP,UC_X86_REG_FPCW,UC_X86_REG_FPSW)

PIN='dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
assert hashlib.sha256(args.client.read_bytes()).hexdigest()==PIN,'Unknown Client.exe'
pe=pefile.PE(str(args.client));crt=pefile.PE(str(args.crt))
assert pe.FILE_HEADER.Machine==crt.FILE_HEADER.Machine==0x14c
image=pe.get_memory_mapped_image();ci=crt.get_memory_mapped_image()
base=pe.OPTIONAL_HEADER.ImageBase;crt_base=0x50000000
ftol=[x.address for x in crt.DIRECTORY_ENTRY_EXPORT.symbols if x.name==b'_ftol'][0]
assert image[0x5e25d9-base:0x5e25d9-base+5]==bytes.fromhex('e8 f0 da 03 00')
assert struct.unpack_from('<I',image,0x7a1e08-base)[0]==0x3d23d70a
candidate=None;callback=None
if args.candidate:
    assert args.nm,'The symbol tool is required with a compiled candidate'
    candidate=pefile.PE(str(args.candidate))
    symbols=subprocess.check_output([str(args.nm),'--defined-only',str(args.candidate)],text=True)
    found=[int(line.split()[0],16) for line in symbols.splitlines()
           if len(line.split())>=3 and line.split()[1] in ('t','T')
           and 'birdProgress' in line.split()[2]
           and 'Layout' not in line.split()[2] and 'Stub' not in line.split()[2]]
    assert len(found)==1,found
    callback=found[0]
    assert candidate.OPTIONAL_HEADER.ImageBase<=callback<candidate.OPTIONAL_HEADER.ImageBase+candidate.OPTIONAL_HEADER.SizeOfImage


def run(fps,patched,seconds=6,drop_mode=None):
    u=Uc(UC_ARCH_X86,UC_MODE_32)
    for address,data,size in [(base,image,pe.OPTIONAL_HEADER.SizeOfImage),
                              (crt_base,ci,crt.OPTIONAL_HEADER.SizeOfImage)]:
        u.mem_map(address,(max(size,len(data))+4095)&~4095);u.mem_write(address,data)
    if patched:
        code=candidate.get_memory_mapped_image();address=candidate.OPTIONAL_HEADER.ImageBase
        u.mem_map(address,(max(len(code),candidate.OPTIONAL_HEADER.SizeOfImage)+4095)&~4095);u.mem_write(address,code)
    u.mem_map(0x20000000,0x20000);u.mem_map(0x30000000,0x20000);u.mem_map(0x40000000,0x1000)
    def put(at,fmt,*v):u.mem_write(at,struct.pack(fmt,*v))
    def get(at,fmt):return struct.unpack(fmt,u.mem_read(at,struct.calcsize(fmt)))[0]
    dispatcher=0x30000000;scene=0x30010000;sprite=0x30008000;vt=sprite+0x100;sp=0x20010000;stop=0x400000f0
    put(dispatcher,'<I',0x7a361c);put(dispatcher+4,'<B',1)
    put(dispatcher+6,'<h',800);put(dispatcher+8,'<h',100)
    put(dispatcher+12,'<f',0);put(dispatcher+16,'<h',0)
    put(dispatcher+20,'<I',scene);put(dispatcher+24,'<I',sprite)
    put(dispatcher+0x240,'<i',0);put(dispatcher+0x3c4,'<I',1000)
    put(sprite,'<I',vt);put(vt+0x14,'<I',0x40000010);put(0x862198,'<I',crt_base+ftol)
    u.reg_write(UC_X86_REG_FPCW,0x37f)
    if drop_mode is not None:
        # Actual caller leaves (id, rule) on the stack across the argumentless
        # singleton getter 5CB087; the factory 5CB79A consumes both (RET 8).
        game=0x30014000;rule=0x3001f000
        put(scene+0x37f8,'<I',game);put(game+0x4ea4,'<I',rule)
        put(rule+8,'<I',drop_mode);put(dispatcher+0x240,'<i',15)
        for col in range(15):put(dispatcher+0x244+col*6,'<IBB',100+col,2,col)
    if patched:
        stub=0x40000100
        emitted=(b'\xe8'+struct.pack('<I',(0x6200ce-stub-5)&0xffffffff)
                 +b'\x9c\x60\x54\xb8'+struct.pack('<I',callback)
                 +b'\xff\xd0\x61\x9d\xc3')
        assert len(emitted)==18
        u.mem_write(stub,emitted)
        u.mem_write(0x5e25d9,b'\xe8'+struct.pack('<I',(stub-0x5e25d9-5)&0xffffffff))
    positions=[];objects={};drops=[]
    def ret(clean):
        s=u.reg_read(UC_X86_REG_ESP);ip=get(s,'<I')
        u.reg_write(UC_X86_REG_ESP,s+4+clean);u.reg_write(UC_X86_REG_EIP,ip)
    def hook(uc,at,size,_):
        s=uc.reg_read(UC_X86_REG_ESP)
        if at==0x5c477e:
            positions.append((get(s+4,'<h'),get(s+8,'<h')));ret(8)
        elif at==0x40000010:ret(4)
        elif at==0x5cb087:
            uc.reg_write(UC_X86_REG_EAX,0x30009000);ret(0)
        elif at==0x5cb79a:
            obj=0x3000a000+len(objects)*0x40
            objects[obj]=(get(s+4,'<I'),get(s+8,'<I'))
            uc.reg_write(UC_X86_REG_EAX,obj);ret(8)
        elif at==0x5cce0a:ret(8)
        elif at==0x5d9a79:ret(4)
        elif at==0x5d9bbf:
            drops.append(dict(scene=objects[get(s+4,'<I')][0],
                mode=objects[get(s+4,'<I')][1],row=get(s+8,'<h'),
                col=get(s+12,'<h'),speed=get(s+16,'<i'),flags=get(s+20,'<i')))
            ret(20)
    u.hook_add(UC_HOOK_CODE,hook)
    saved={UC_X86_REG_EBX:0x13579bdf,UC_X86_REG_ESI:0x31415926,
           UC_X86_REG_EDI:0x27182818,UC_X86_REG_EBP:0x20002000}
    previous=0;histogram={};at_1s=None;completed=None
    for i in range(1,fps*seconds+1):
        clock=i*1000//fps;dt=clock-previous;previous=clock
        histogram[dt]=histogram.get(dt,0)+1
        put(scene+0x3838,'<I',1000+clock);put(sp,'<II',stop,dt)
        for reg,value in saved.items():u.reg_write(reg,value)
        u.reg_write(UC_X86_REG_ECX,dispatcher);u.reg_write(UC_X86_REG_ESP,sp)
        u.emu_start(0x5e259d,stop,count=8000)
        assert u.reg_read(UC_X86_REG_EIP)==stop and u.reg_read(UC_X86_REG_ESP)==sp+8
        assert all(u.reg_read(reg)==value for reg,value in saved.items()),'Callee register changed'
        assert u.reg_read(UC_X86_REG_FPCW)==0x37f
        assert not (u.reg_read(UC_X86_REG_FPSW)&0x3800),'x87 stack depth leaked'
        if clock==1000:at_1s=get(dispatcher+16,'<h')
        if not get(dispatcher+4,'<B'):
            completed=clock;break
    return dict(fps=fps,patched=patched,elapsed_histogram=histogram,
        progress_after_1s=at_1s,final_progress=get(dispatcher+16,'<h'),
        last_native_position=positions[-1] if positions else None,
        completed_ms=completed,active=bool(get(dispatcher+4,'<B')),
        stack_registers_and_x87_preserved=True,drop_mode=drop_mode,
        drop_requests=drops,remaining_targets=get(dispatcher+0x240,'<i'))

start=time.monotonic();results=[run(fps,False) for fps in (64,128,256)]
assert [r['progress_after_1s'] for r in results]==[168,128,0]
if candidate:
    fixed=[run(fps,True) for fps in (64,128,256)]
    assert all(r['progress_after_1s']==200 and 4300<=r['completed_ms']<=4320 and not r['active'] for r in fixed),fixed
    results+=fixed
    for mode in (1,4):
        for fps in (64,128,256):
            r=run(fps,True,drop_mode=mode)
            assert r['remaining_targets']==0 and len(r['drop_requests'])==15,r
            assert sorted((d['scene'],d['row'],d['col'],d['mode']) for d in r['drop_requests'])==[
                (100+col,2,col,mode) for col in range(15)],r
            assert all(d['speed']==400 and d['flags']==0 for d in r['drop_requests']),r
            results.append(r)
report=dict(scope='Retained native bird tick + actual CRT conversion + compiled candidate callback; synthetic scene/dispatcher; sprite, factory and item-launch sinks. Native drop-column selection runs unchanged; no live game, network or real item spawning.',
    client_sha256=PIN,crt_sha256=hashlib.sha256(args.crt.read_bytes()).hexdigest(),
    candidate_sha256=hashlib.sha256(args.candidate.read_bytes()).hexdigest() if candidate else None,
    candidate_callback=hex(callback) if callback else None,crt_ftol_rva=ftol,
    results=results,seconds=round(time.monotonic()-start,3))
args.output.parent.mkdir(parents=True,exist_ok=True)
args.output.write_text(json.dumps(report,indent=2),encoding='utf-8')
print(json.dumps(report,indent=2))
