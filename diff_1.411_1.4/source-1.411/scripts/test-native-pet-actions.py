"""Execute retail CPet idle/walk transitions and sprite selection offline."""
import argparse
import json
import struct
from pathlib import Path
import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_ECX, UC_X86_REG_ESP, UC_X86_REG_EIP

def verify(client):
    pe = pefile.PE(str(client))
    assert pe.OPTIONAL_HEADER.ImageBase == 0x400000
    data = pe.get_memory_mapped_image()
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(0x400000, (len(data)+4095)&~4095)
    u.mem_write(0x400000, data)
    u.mem_map(0x3000000, 0x20000)
    pet, sprite, vtable, stack, stop = 0x3000000, 0x3001000, 0x3002000, 0x3010000, 0x301f000
    def put(at,value): u.mem_write(at,struct.pack('<I',value))
    def get(at): return struct.unpack('<I',u.mem_read(at,4))[0]
    put(pet+0x20,sprite);put(sprite,vtable);put(vtable+12,0x42a7e0)
    # The two real slots are 1 (idle) and 4 (walk). Preload to exclude VFS I/O.
    put(sprite+0x44,0x3003000);put(sprite+0x50,0x3004000)
    def boundary(uc,address,size,unused):
        if address==stop: uc.emu_stop()
        elif address in (0x405687,0x40e03e):
            sp=uc.reg_read(UC_X86_REG_ESP)
            uc.reg_write(UC_X86_REG_EIP,get(sp));uc.reg_write(UC_X86_REG_ESP,sp+4)
    u.hook_add(UC_HOOK_CODE,boundary)
    rows=[]
    for address,state,speed in ((0x451800,4,250.0),(0x451780,1,0.0),(0x451800,4,250.0)):
        put(stack,stop);u.reg_write(UC_X86_REG_ESP,stack);u.reg_write(UC_X86_REG_ECX,pet)
        u.emu_start(address,stop,count=1000)
        assert u.reg_read(UC_X86_REG_EIP)==stop
        assert get(pet+0x34)==state and get(sprite+0x1c)==state
        assert struct.unpack('<f',u.mem_read(pet+0x3c,4))[0]==speed
        rows.append(dict(state=state,speed=speed,animation_slot=hex(0x40+state*4)))
    return dict(transitions=rows,scope='retail x86 state/sprite instructions; no live game or rendering')

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client',type=Path)
    args=parser.parse_args()
    print(json.dumps(verify(args.client),indent=2))
