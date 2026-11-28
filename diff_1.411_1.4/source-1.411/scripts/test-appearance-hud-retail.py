"""Offline contract test of the original x86 HUD draw routine.

Requires pefile and unicorn. Emulates only the reviewed draw function with
stubbed graphics calls; never launches or modifies the installed game.
"""
import argparse
from pathlib import Path
import pefile,struct
from unicorn import *
from unicorn.x86_const import *
parser=argparse.ArgumentParser()
parser.add_argument('--client-exe',type=Path,default=Path(__file__).resolve().parents[1]/'build-assets/client-no-tp/Client.exe')
args=parser.parse_args()
p=pefile.PE(str(args.client_exe));data=p.get_memory_mapped_image()
assert struct.unpack('<I',p.get_data(0x7a360c-0x400000,4))[0]==0x5e1e46
assert p.get_data(0x5e1d7d-0x400000,10)==bytes.fromhex('23c3c1e0080d0100001e')
assert p.get_data(0x5e1dc4-0x400000,10)==bytes.fromhex('23c3c1e0080d0100001f')
for mask in range(4):
 u=Uc(UC_ARCH_X86,UC_MODE_32);u.mem_map(0x400000,(len(data)+4095)&~4095);u.mem_write(0x400000,data);u.mem_map(0x2000000,0x200000)
 def word(a,v):u.mem_write(a,struct.pack('<I',v))
 hud=0x2000000;avatar=0x2001000;card=0x2002000;bound=0x2003000;gfx=0x2004000;vt=0x2005000;method=0x2006000;resource_method=0x2006010
 for obj in [avatar,card,bound]:word(obj,vt)
 word(vt+0xc,resource_method);word(gfx,vt);word(vt+0xf0,method);word(0x7fa3c0,gfx)
 u.mem_write(method,bytes.fromhex('c21400'));u.mem_write(resource_method,b'\xc3');u.mem_write(0x6200b6,bytes.fromhex('b804000000c3'))
 word(hud+8,avatar);word(hud+0x58,card if mask&1 else 0);word(hud+0x5c,bound if mask&2 else 0)
 u.mem_write(hud+0x14,b'NAME\0');u.mem_write(hud+0x28,b'RANK\0')
 before=bytes(u.mem_read(hud,0x60));calls=[]
 def hook(uc,a,size,_):
  if a in (method,resource_method):calls.append((a,uc.reg_read(UC_X86_REG_ECX)))
 u.hook_add(UC_HOOK_CODE,hook);u.reg_write(UC_X86_REG_ESP,0x21ff000);word(0x21ff000,0x5000000);u.reg_write(UC_X86_REG_ECX,hud)
 u.emu_start(0x5e1e46,0x5000000,count=5000)
 assert u.reg_read(UC_X86_REG_EIP)==0x5000000
 assert bytes(u.mem_read(hud,0x60))==before
 assert sum(a==method for a,o in calls)==4
 assert sum(o==avatar for a,o in calls)==1
 assert sum(o==card for a,o in calls)==bool(mask&1)
 assert sum(o==bound for a,o in calls)==bool(mask&2)
 print('PASS original HUD draw: card=%d bound=%d; avatar + nickname/title unchanged'%(bool(mask&1),bool(mask&2)))
