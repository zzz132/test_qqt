"""Run the shipped x86 gameUI icon rectangle/draw code without launching a game.

Resource lookups and the final GPU submission are boundary doubles. Native
rectangle setters, texture clipping/scaling and generated vertices execute.
"""
import argparse, hashlib, struct
from pathlib import Path
import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EDX, UC_X86_REG_ESP, UC_X86_REG_EIP


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dll',type=Path,required=True)
    args=parser.parse_args()
    raw=args.dll.read_bytes();pe=pefile.PE(data=raw)
    assert pe.OPTIONAL_HEADER.ImageBase==0x10000000
    # Fail closed if the reviewed native setter or draw branch is different.
    mapped=pe.get_memory_mapped_image()
    assert mapped[0x130e5:0x130ed]==bytes.fromhex('8b44240483491c02')
    assert mapped[0x132ad:0x132b1]==bytes.fromhex('f6461c02')
    u=Uc(UC_ARCH_X86,UC_MODE_32)
    u.mem_map(0x10000000,(len(mapped)+4095)&~4095);u.mem_write(0x10000000,mapped)
    u.mem_map(0x20000000,0x100000)
    image,resource,frames,renderer,vtable,stack,stop= [0x20000000+n for n in (0,0x1000,0x2000,0x3000,0x4000,0x90000,0xf0000)]
    def put(p,*values):u.mem_write(p,struct.pack('<'+'I'*len(values),*[v&0xffffffff for v in values]))
    def get(p):return struct.unpack('<I',u.mem_read(p,4))[0]
    def ret(value=0):
        sp=u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EAX,value);u.reg_write(UC_X86_REG_EIP,get(sp));u.reg_write(UC_X86_REG_ESP,sp+4)
    result=[]
    def boundary(uc,addr,size,data):
        if addr==0x10012bf2:ret(0)
        elif addr==0x100139e9:ret(1)
        elif addr==0x1001377f:
            p=u.reg_read(UC_X86_REG_EDX)
            result.append(struct.unpack('<15f',u.mem_read(p,60)))
            u.emu_stop()
    u.hook_add(UC_HOOK_CODE,boundary)
    put(image+8,resource);put(resource+0x84,1);put(resource+0x48,frames)
    put(0x10048568,renderer);put(renderer,vtable)
    def call(addr,values):
        put(stack,stop,*values);u.reg_write(UC_X86_REG_ECX,image);u.reg_write(UC_X86_REG_ESP,stack)
        u.emu_start(addr,stop,count=10000)
    def run(source,destination,paired=True):
        put(image+0x1c,0)
        x,y,w,h=source;put(frames,x,y,w,h,0,1)
        if paired:call(0x10013108,[struct.unpack('<I',struct.pack('<f',n))[0] for n in source])
        call(0x100130e5,[struct.unpack('<I',struct.pack('<f',n))[0] for n in destination])
        result[:]=[];call(0x10013238,[400,300,0,0,0xffffffff])
        assert len(result)==1
        return result[0]
    # Same 50px source: old path samples only 26.5px, paired path samples all 50.5px (native half-texel convention).
    old=run((0,0,50,50),(0,0,26,26),False)
    fixed=run((0,0,50,50),(0,0,26,26))
    assert max(old[3],old[8],old[13])==26.5
    assert max(fixed[3],fixed[8],fixed[13])==50.5
    for source,dest in [((6,16,46,23),(0,6,26,13)),((2,-3,20,40),(12,0,25,50)),((0,0,50,50),(7,7,50,50))]:
        vertices=run(source,dest)
        xs=vertices[0::5];ys=vertices[1::5]
        assert min(xs)==dest[0] and max(xs)==dest[0]+dest[2],(source,dest,vertices)
        assert max(ys)==-dest[1] and min(ys)==-dest[1]-dest[3]
        assert max(vertices[3::5])==source[2]+.5 and max(vertices[4::5])==source[3]+.5
    print('PASS: original x86 crop reproduced; paired rectangles submit full UVs, centred wide/tall/reel bounds')
    print('gameUI SHA256:',hashlib.sha256(raw).hexdigest())

if __name__=='__main__':main()
