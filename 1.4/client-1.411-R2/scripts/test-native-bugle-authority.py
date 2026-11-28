"""Execute the retail x86 horn callback in Unicorn; never launch/load the game.
Usage: python test-native-bugle-authority.py --client-root <staged client>
Requires pefile/unicorn on PYTHONPATH. No client files are modified.
"""
import argparse
import re
import struct
from pathlib import Path
import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--client-root', type=Path, required=True)
parser.add_argument('--source-root', type=Path, default=Path(__file__).resolve().parents[1])
args = parser.parse_args()
pe = pefile.PE(str(args.client_root / 'QQTSection.dll'))
header = (args.source_root / 'native/qqt-features/server_inventory.h').read_text(encoding='utf-8')
def array(name):
    body = re.search(r'\b' + name + r'\[\]=\{([^}]+)\}', header).group(1)
    return bytes(int(value.strip(), 16) for value in body.split(','))
original, patched = array('original'), array('patched')
assert pe.OPTIONAL_HEADER.ImageBase == 0x10000000
assert pe.get_data(0x8c5d, len(original)) == original

def run(fixed):
    base, data, stack = 0x10000000, 0x3000000, 0x2000000
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(base, pe.get_memory_mapped_image())
    u.mem_map(data, 0x20000); u.mem_map(stack, 0x20000)
    if fixed: u.mem_write(base + 0x8c5d, patched)
    def put(p, value): u.mem_write(p, struct.pack('<I', value))
    def get(p): return struct.unpack('<I', u.mem_read(p, 4))[0]
    def ret(value=0, pop=0):
        sp = u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EAX, value); u.reg_write(UC_X86_REG_EIP, get(sp)); u.reg_write(UC_X86_REG_ESP, sp+4+pop)
    def hook(_uc, address, _size, _context):
        sp = u.reg_read(UC_X86_REG_ESP)
        if address == base+0x1ec4: ret()  # log only
        elif address == base+0x499bc:
            p,c,n=get(sp+4),get(sp+8),get(sp+12);u.mem_write(p,bytes([c&255])*n);ret(p)
        elif address == base+0x499ce:
            p,s,n=get(sp+4),get(sp+8),get(sp+12);u.mem_write(p,bytes(u.mem_read(s,n)));ret(p)
        elif address == base+0x1c9e: ret(1,4)  # unrelated equipment effect cache
        elif address == data+0x1e000: ret()  # UI refresh boundary
        elif address == data+0x1f000: u.emu_stop()
    u.hook_add(UC_HOOK_CODE, hook)
    put(base+0x73da0, data+0x1e000)
    ctx, section, reply = data+0x100, data+0x2000, data+0x18000
    put(ctx+0xc, section);put(ctx+0x24,20)
    u.mem_write(section+0x1fc,struct.pack('<H',2))
    def item(item_id, qty):return struct.pack('<HIBBBBII',item_id,qty,0,0,0,0,0,0xffffffff)
    u.mem_write(section+0x1fe,item(294,20)+item(20043,3))
    def call(rva,obj,arguments):
        sp=stack+0x10000;put(sp,data+0x1f000)
        for i,value in enumerate(arguments):put(sp+4+i*4,value)
        u.reg_write(UC_X86_REG_ECX,obj);u.reg_write(UC_X86_REG_ESP,sp)
        u.emu_start(base+rva,data+0x1f001,count=100000)
        assert u.reg_read(UC_X86_REG_EIP)==data+0x1f000,'callback failed to return'
        assert u.reg_read(UC_X86_REG_ESP)==sp+4+4*len(arguments),'stack imbalance'
    expected=20
    for result in [0,0,1,0]:
        u.mem_write(reply,struct.pack('<H',result));call(0x8ba4,ctx,[reply])
        if not fixed and result==0:expected-=1
        assert get(ctx+0x24)==expected and get(section+0x200)==expected
    u.mem_write(reply,item(20043,4));call(0x2a543,section,[1,reply])
    assert get(section+0x200)==expected and get(section+0x212)==4
    # Absolute inventory and the native UI setter reconcile to the server count.
    u.mem_write(reply,item(294,19));call(0x2a543,section,[1,reply]);call(0x8cb9,ctx,[19])
    assert get(ctx+0x24)==19 and get(section+0x200)==19
    print(('fixed' if fixed else 'retail')+': callbacks, failure, unrelated item, absolute refresh and stack verified')

run(False)
run(True)
