"""Execute the original QQTSection rental-day getter in isolated x86 memory.

No live client, DLL initializer, account file or network is touched. Only the
native lock guard is a boundary stub; inventory lookup and day arithmetic run
their original instructions. Requires pefile and unicorn.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

BASE, DATA, STACK, EXTERNAL = 0x10000000, 0x03000000, 0x02000000, 0x04000000
SECTION, OUTPUT, GUARD, STOP = DATA+0xc000, DATA+0x18000, DATA+0x20000, EXTERNAL+0xff0
ENTRY, LOCK = BASE+0x2a09a, BASE+0x49dec

def verify(root):
    raw = (root/'QQTSection.dll').read_bytes()
    pe = pefile.PE(data=raw)
    assert pe.OPTIONAL_HEADER.ImageBase == BASE
    image = pe.get_memory_mapped_image()
    assert image[0x2a129:0x2a137] == bytes.fromhex('8bc6b9805101002bc399f7f92bf8')
    assert struct.unpack_from('<I',image,0x54928+0x254)[0] == BASE+0x1c8a
    client_pe = pefile.PE(str(root/'Client.exe'))
    client_image = client_pe.get_memory_mapped_image()
    assert client_image[0x16b426:0x16b42c] == bytes.fromhex('ff9254020000')
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(BASE, (pe.OPTIONAL_HEADER.SizeOfImage+4095)&~4095)
    u.mem_write(BASE, image)
    for address,size in ((DATA,0x30000),(STACK,0x10000),(EXTERNAL,0x1000)):
        u.mem_map(address,size)
    def put(address,value): u.mem_write(address,struct.pack('<I',value & 0xffffffff))
    def word(address): return struct.unpack('<I',u.mem_read(address,4))[0]
    def hook(uc,address,size,user):
        if address == LOCK:
            guard = uc.reg_read(UC_X86_REG_ECX)
            put(guard,0); put(guard+4,GUARD)
            sp = uc.reg_read(UC_X86_REG_ESP)
            uc.reg_write(UC_X86_REG_EIP,word(sp))
            uc.reg_write(UC_X86_REG_ESP,sp+8)
        elif address == STOP: uc.emu_stop()
    u.hook_add(UC_HOOK_CODE,hook)
    bought, day = 1_800_000_000, 86400
    cases = [
        ('old-seconds-bug',bought,180*day,bought,180*day),
        ('purchase-180-days',bought,180,bought,180),
        ('purchase-after-one-day',bought,180,bought+day,179),
        ('boss-30-days',bought,30,bought,30),
        ('boss-last-second',bought,30,bought+30*day-1,1),
        ('boss-expiry',bought,30,bought+30*day,0),
        ('short-term-last-second',bought-(day-60),1,bought+59,1),
        ('short-term-expiry',bought-(day-60),1,bought+60,0),
        ('permanent',0,0xffffffff,bought,-1),
    ]
    results=[]
    for name,start,period,now,want in cases:
        u.mem_write(SECTION-0xbd34,struct.pack('<H',1))
        u.mem_write(SECTION-0xbd32,struct.pack('<HIBBBBII',81,1,0,0,0,0,start,period))
        put(SECTION-0xbdac,now)
        put(OUTPUT,0xcccccccc);put(OUTPUT+4,0xcccccccc)
        sp=STACK+0x8000
        u.mem_write(sp,struct.pack('<5I',STOP,SECTION,81,OUTPUT,OUTPUT+4))
        u.reg_write(UC_X86_REG_ESP,sp)
        u.emu_start(ENTRY,STOP,count=300)
        assert u.reg_read(UC_X86_REG_EIP)==STOP
        assert u.reg_read(UC_X86_REG_ESP)==sp+20
        actual=struct.unpack('<i',u.mem_read(OUTPUT,4))[0]
        assert actual==want and word(OUTPUT+4)==1,(name,actual,want)
        results.append({'case':name,'native_remaining_days':actual})
    return {'status':'passed','section_sha256':hashlib.sha256(raw).hexdigest(),
        'getter':'QQTSection+0x2a09a, interface slot 0x254','cases':results}

if __name__ == '__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client_root',type=Path)
    parser.add_argument('--output',type=Path)
    args=parser.parse_args()
    report=verify(args.client_root)
    if args.output: args.output.write_text(json.dumps(report,indent=2)+'\n',encoding='utf-8')
    print('PASS: native day arithmetic reproduces the 15552000-day bug and validates 180/30-day terms and exact expiry.')
