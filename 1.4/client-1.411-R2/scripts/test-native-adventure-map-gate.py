"""Execute the real Client.exe map admission code with and without the compiled gate."""
import argparse, hashlib, json, struct
from pathlib import Path
import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_ECX, UC_X86_REG_EIP

def verify(client, gate):
    pe=pefile.PE(str(client/'Client.exe'));image=pe.get_memory_mapped_image()
    assert pe.OPTIONAL_HEADER.ImageBase==0x400000
    assert image[0x1b62d0:0x1b62d8]==bytes.fromhex('81f9a4060000735a')
    stub=gate.read_bytes();u=Uc(UC_ARCH_X86,UC_MODE_32)
    u.mem_map(0x400000,(pe.OPTIONAL_HEADER.SizeOfImage+4095)&~4095);u.mem_write(0x400000,image)
    u.mem_map(0x3000000,4096);u.mem_write(0x3000000,stub)
    def stop(uc,address,size,data):
        if address in (0x5b62d8,0x5b6332):uc.emu_stop()
    u.hook_add(UC_HOOK_CODE,stop)
    rows=[]
    for patched in (False,True):
        if patched:
            u.mem_write(0x5b62d0,b'\xe9'+struct.pack('<i',0x3000000-0x5b62d5)+b'\x90'*3)
            u.ctl_remove_cache(0x5b62c8,0x5b6333)
        for map_id in (0,1599,1600,1623,1649,1650,1699,1700,1799,1800,1801,1802,1803,1804,1805,1899,1900,1901,0xffffffff):
            u.reg_write(UC_X86_REG_ECX,map_id);u.emu_start(0x5b62c8,0,count=30)
            result=u.reg_read(UC_X86_REG_EIP)==0x5b62d8
            expected=1600<=map_id<1700 or (patched and (1800<=map_id<=1804 or map_id==1900))
            assert result==expected,(map_id,patched,hex(u.reg_read(UC_X86_REG_EIP)))
            assert u.reg_read(UC_X86_REG_ECX)==map_id
            rows.append({'map':map_id,'patched':patched,'constructor_reached':result})
    section=pefile.PE(str(client/'QQTSection.dll'));sec=section.get_memory_mapped_image()
    assert sec[0x1f3d6:0x1f3dc]==b'\xb8'+struct.pack('<I',section.OPTIONAL_HEADER.ImageBase+0x50248)+b'\xe8'
    assert 0x1f3e0+struct.unpack_from('<i',sec,0x1f3dc)[0]==0x499b0
    return {'client_sha256':hashlib.sha256((client/'Client.exe').read_bytes()).hexdigest(),'tests':rows,'section_state_hook_signature':'verified'}

if __name__=='__main__':
    a=argparse.ArgumentParser();a.add_argument('client',type=Path);a.add_argument('gate',type=Path)
    opts=a.parse_args();print(json.dumps(verify(opts.client,opts.gate),indent=2))
