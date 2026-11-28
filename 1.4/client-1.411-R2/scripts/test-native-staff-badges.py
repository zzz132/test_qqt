"""Execute actual x86 title, horn and color routines at two DLL load bases.

Only CRT format/convert boundaries are doubled. No live game is started.
"""
import argparse
import hashlib
import json
import re
import struct
from pathlib import Path
import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import *

DATA,STACK=0x3000000,0x2000000
def put(u,p,v):u.mem_write(p,struct.pack('<I',v))
def get(u,p):return struct.unpack('<I',u.mem_read(p,4))[0]
def text(u,p):
    result=bytearray()
    while u.mem_read(p+len(result),1)!=b'\0':
        result.extend(u.mem_read(p+len(result),1));assert len(result)<1024
    return bytes(result)
def ret(u,value=0,pop=0):
    s=u.reg_read(UC_X86_REG_ESP);u.reg_write(UC_X86_REG_EAX,value)
    u.reg_write(UC_X86_REG_EIP,get(u,s));u.reg_write(UC_X86_REG_ESP,s+4+pop)
def machine(raw,base):
    p=pefile.PE(data=raw);p.relocate_image(base)
    u=Uc(UC_ARCH_X86,UC_MODE_32);u.mem_map(base,(p.OPTIONAL_HEADER.SizeOfImage+4095)&~4095)
    u.mem_write(base,p.get_memory_mapped_image());u.mem_map(DATA,0x100000);u.mem_map(STACK,0x100000)
    put(u,base+0x73da0,DATA+0x70000);put(u,base+0x73da4,DATA+0x70010)
    u.mem_write(DATA+0x1000,b'Player55\0');put(u,DATA+0xff8,8)
    def hook(uc,address,size,_):
        s=uc.reg_read(UC_X86_REG_ESP)
        if address==DATA+0x70000:
            out,fmt=get(uc,s+4),text(uc,get(uc,s+8));count=[0]
            def sub(m):
                v=get(uc,s+12+count[0]*4);count[0]+=1
                return text(uc,v) if m.group()==b'%s' else str(v).encode()
            result=re.sub(rb'%[su]',sub,fmt);uc.mem_write(out,result+b'\0');ret(uc,len(result))
        elif address==DATA+0x70010:
            out,name,length=get(uc,s+4),get(uc,s+8),get(uc,s+12)
            assert length==8;uc.mem_write(out,bytes(uc.mem_read(name,length)));ret(uc,out)
        elif address==base+0x247d:
            name,length,out=get(uc,s+4),get(uc,s+8),get(uc,s+16)
            prefix=get(uc,s+12);assert length==8
            uc.mem_write(prefix,b'\0');uc.mem_write(out,text(uc,name)+b'\0');ret(uc,out,16)
    u.hook_add(UC_HOOK_CODE,hook);return u
def role(identity,mode):
    if mode==1:return 1 if identity&0x100 else 4 if identity&0x200 else 0
    for mask,index in ((0x40000,1),(0x100000,5),(0x20000,2),(0x10000,4),(0x80000,3),(6,2)):
        if identity&mask:return index
    return 0

def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--fixed',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
    raw=a.fixed.read_bytes();cases=[];identities=(0,2,4,0x100,0x200,0x10000,0x20000,0x40000,0x80000,0xc0000,0x90000,0x10002,0x100000,0x120000,0x50000)
    for base in (0x10000000,0x12000000):
        for mode in (0,1):
            for viewer in identities:
                for sender in identities:
                    u=machine(raw,base);sp=STACK+0xf0000;stop=DATA+0x7f000;out=DATA+0x2000
                    u.reg_write(UC_X86_REG_ESP,sp);u.reg_write(UC_X86_REG_EBX,0x55aabbcc)
                    u.reg_write(UC_X86_REG_ESI,0x11223344);u.reg_write(UC_X86_REG_EDI,0x44332211)
                    u.mem_write(sp,struct.pack('<7I',stop,viewer,sender,843130712,DATA+0x1000,out,mode))
                    u.emu_start(base+0x1f94b,stop,count=20000)
                    assert u.reg_read(UC_X86_REG_ESP)==sp+4
                    assert u.reg_read(UC_X86_REG_EBX)==0x55aabbcc and u.reg_read(UC_X86_REG_ESI)==0x11223344 and u.reg_read(UC_X86_REG_EDI)==0x44332211
                    index=role(sender,mode);expected=b'Player55'
                    if index:expected=('/<level=%d>'%(1700000100+index)).encode()+expected
                    elif viewer&(0x300 if mode==1 else 0x70006):expected=b'[843130712]'+expected
                    result=text(u,out);assert result==expected,(base,mode,viewer,sender,result,expected)
                    cases.append(dict(kind='title',base=base,mode=mode,viewer=viewer,sender=sender,result=result.decode()))
        for sender in identities:
            u=machine(raw,base);sp=STACK+0xf0000;frame=STACK+0x90000;stop=base+0x8b06
            u.reg_write(UC_X86_REG_ESP,sp);u.reg_write(UC_X86_REG_EBP,frame);u.reg_write(UC_X86_REG_ECX,DATA+0x3000);u.reg_write(UC_X86_REG_EDI,frame-0x128)
            u.reg_write(UC_X86_REG_EBX,0x55aabbcc);put(u,DATA+0x31c8,sender);put(u,frame-0x10,DATA+0x1000)
            u.emu_start(base+0x8ab4,stop,count=20000)
            assert u.reg_read(UC_X86_REG_ESP)==sp and u.reg_read(UC_X86_REG_EBX)==0x55aabbcc,(hex(base),hex(sender),hex(u.reg_read(UC_X86_REG_ESP)-sp))
            name=text(u,frame-0x114);prefix=text(u,frame-0x128);index=role(sender,0)
            expected=('/<level=%d>'%(1700000100+index)).encode() if index else b''
            assert name==b'Player55' and prefix==expected,(sender,name,prefix,expected)
            assert len(prefix)<20,'native horn prefix buffer overflow'
            result=prefix+name
            cases.append(dict(kind='bugle',base=base,sender=sender,result=result.decode()))
        for identity,color in ((0,0xbdeaff),(0x40000,0xff5ce6),(0x20000,0x5dffe6),(0x10000,0x32ff6b),(0x80000,0xff9500),
                (0x100000,0xb45cff),(0x120000,0xb45cff),(0x50000,0xff5ce6),(0x140000,0xff5ce6),(0x110000,0xb45cff),(0x180000,0xb45cff),(0x300000,0xb45cff)):
            u=machine(raw,base);sp=STACK+0xf0000;stop=DATA+0x7f000;u.reg_write(UC_X86_REG_ESP,sp)
            u.mem_write(sp,struct.pack('<3I',stop,identity,0));u.emu_start(base+0x1f8bd,stop,count=20000)
            result=u.reg_read(UC_X86_REG_EAX);assert result==color,(hex(identity),hex(result),hex(color))
            assert u.reg_read(UC_X86_REG_ESP)==sp+4;cases.append(dict(kind='color',base=base,identity=identity,color=result))
    a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_text(json.dumps(dict(sha256=hashlib.sha256(raw).hexdigest(),cases=cases),indent=2),encoding='utf-8')
    print('PASS:',len(cases),'native title/bugle/color cases, including relocated DLL')
if __name__=='__main__':main()
