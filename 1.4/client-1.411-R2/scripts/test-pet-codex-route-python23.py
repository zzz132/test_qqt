"""Server fixtures -> original TDR + native callback -> retail Python23 UI.

This is an isolated component route test, not a live Client/network test.
Engine widget calls are recording doubles. Original QQTSection code formats
the Python statement; original uiSelRoom.pyc supplies the fallback callback.
"""
import argparse
import ast
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import struct
import subprocess
import sys


def module(path, name):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def native_statement(dll, uin, name, message):
    import pefile
    from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
    from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP
    pe = pefile.PE(str(dll))
    base = pe.OPTIONAL_HEADER.ImageBase
    mapped = pe.get_memory_mapped_image()
    assert base == 0x10000000 and mapped[0x8d7e:0x8d87] == bytes.fromhex('558bec81ec10040000')
    assert len(name) < 20 and len(message) < 256
    uc = Uc(UC_ARCH_X86, UC_MODE_32)
    uc.mem_map(base, (len(mapped) + 4095) & ~4095)
    uc.mem_write(base, mapped)
    uc.mem_map(0x100000, 0x10000)
    uc.mem_map(0x300000, 0x20000)
    finish, query, evaluate, sprintf = 0x100000, 0x100100, 0x100200, 0x100300
    context, iface, vtable = 0x102000, 0x103000, 0x104000
    captured = []
    def read32(address): return struct.unpack('<I', bytes(uc.mem_read(address, 4)))[0]
    def write32(address, value): uc.mem_write(address, struct.pack('<I', value))
    def cstr(address):
        result = bytearray()
        for i in range(2048):
            c = uc.mem_read(address+i, 1)[0]
            if c == 0: return bytes(result)
            result.append(c)
        raise AssertionError('unterminated native string')
    def args(count):
        return struct.unpack('<'+'I'*count, bytes(uc.mem_read(uc.reg_read(UC_X86_REG_ESP)+4, count*4)))
    def complete(value=0, cleanup=0):
        esp=uc.reg_read(UC_X86_REG_ESP)
        uc.reg_write(UC_X86_REG_EAX, value)
        uc.reg_write(UC_X86_REG_EIP, read32(esp))
        uc.reg_write(UC_X86_REG_ESP, esp+4+cleanup)
    def hook(machine, address, size, data):
        if address == finish: uc.emu_stop()
        elif address == query:
            write32(args(3)[2], iface); complete(0, 12)
        elif address == evaluate:
            captured.append(cstr(args(2)[1])); complete(0, 8)
        elif address == sprintf:
            dest, fmt, number=args(3)
            assert cstr(fmt)==b'%u'
            value=str(number).encode('ascii'); uc.mem_write(dest,value+b'\0'); complete(len(value))
        elif address == base+0x499c2: complete(len(cstr(args(1)[0])))  # strlen
        elif address == base+0x499bc:
            dest, value, count=args(3); uc.mem_write(dest,bytes([value & 255])*count); complete(dest)
        elif address == base+0x499ce:
            dest, source, count=args(3)
            value=cstr(source)[:count].ljust(count,b'\0'); uc.mem_write(dest,value); complete(dest)
        elif address == base+0x1852:
            # UI focus flag only; not part of callback construction or routing.
            complete(0,8)
    write32(context+0x10,iface);write32(iface,vtable)
    write32(vtable+0x14,query);write32(vtable+0x10,evaluate)
    write32(base+0x73da0,sprintf)
    write32(base+0x674cc,0)  # original debug printf disabled
    esp=0x318000
    frame=struct.pack('<II',finish,uin)+name.ljust(20,b'\0')+message.ljust(256,b'\0')+struct.pack('<I',0)
    uc.mem_write(esp,frame);uc.reg_write(UC_X86_REG_ESP,esp);uc.reg_write(UC_X86_REG_ECX,context)
    uc.hook_add(UC_HOOK_CODE,hook)
    uc.emu_start(base+0x8d7e,0,count=50000)
    assert uc.reg_read(UC_X86_REG_EIP)==finish and len(captured)==1
    return captured[0]


CHECKS = r'''
import marshal
f=open(pyc_path,'rb');f.read(8);root_code=marshal.load(f);f.close()
original=[c for c in root_code.co_consts if type(c)==type(root_code) and c.co_name=='NotifyBroadcast']
assert len(original)==1
NotifyBroadcast=type(lambda:None)(original[0],globals())
qqtOriginalBroadcast=NotifyBroadcast
broadcastColor=(255,255,255,255)
msgcnt=1
bmsg=[0];msgbuf=[''];namebuf=[''];uinbuf=[0]
value_channel_winrect,value_channel_captionrect=1,2
Win_GetRect=lambda *a:(0,0,465,20)
Win_SetRect=lambda *a:None
Win_SetDrawColor=lambda *a:None
Win_SetValue=lambda *a:None
GetLocalUin=lambda:1000001
qqtReceiveFriendTrack=lambda *a:0
qqtReceiveSpectator=lambda *a:0
qqtReceiveAdventureTier=lambda *a:0
qqtReceiveAdventureProgress=lambda *a:0
qqtReceiveWelcomeNotice=lambda *a:0
exec wrapper_source
NotifyBroadcast=qqtPetCodexBroadcast
screen=['selRoom']
Win_GetCurScreen=lambda:screen[0]
selectors=[12345,1]
sent=[]
def SetWisperPlayer(uin,name):selectors[0]=uin
def SectionChat(flag,message):
    if message=='/kinchat off':selectors[1]=0
    else:sent.append(('section',tuple(selectors),message))
def RoomChat(flag,message):sent.append(('room',tuple(selectors),message))
for scene in ('selRoom','room'):
    screen[0]=scene
    for page, statement in statements:
        selectors[:]=[23456,1]
        qqtRequestPetCodexPage(page)
        assert sent[-1][1]==(0,0)
        assert sent[-1][0]==('room','section')[scene=='selRoom']
        assert qqtPetCodexPending
        calls[:]=[]
        exec statement
        assert not qqtPetCodexPending
        assert len([a for kind,a in calls if kind=='text' and a[0].endswith('.status')])==min(12,65-page*12)
    # A different sender, even named System, cannot update the codex.
    qqtRequestPetCodexPage(0)
    exec forged_statement
    assert qqtPetCodexPending
    assert uinbuf[0]==1000002  # actual original callback handled it as chat
    exec ordinary_statement
    assert qqtPetCodexPending and msgbuf[0]=='ordinary chat'
    exec wrong_name_statement
    assert qqtPetCodexPending and namebuf[0]=='Player'
    # Room callbacks carry no source identity. They may never mutate codex.
    qqtApplyRoomStateLine=lambda *a:0
    qqtApplyRoomStatus=lambda *a:None
    room_messages=[]
    qqtOriginalRoomMessage=lambda *a:room_messages.append(a)
    exec room_source
    qqtRoomMessage(0,0,raw_codex)
    assert qqtPetCodexPending and room_messages[-1][2]==raw_codex
    exec statements[0][1]
    assert not qqtPetCodexPending
print 'PASS: native QQTSection statement -> guarded NotifyBroadcast -> codex widgets; both screens/six pages; whisper/kin cleared; foreign and room-text spoof rejected; original PYC chat preserved'
'''


def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client',type=Path,required=True)
    p.add_argument('--fixtures',type=Path,required=True)
    p.add_argument('--output',type=Path,required=True)
    p.add_argument('--deps',type=Path,required=True)
    args=p.parse_args();sys.path.insert(0,str(args.deps))
    args.output.mkdir(parents=True,exist_ok=True)
    root=Path(__file__).resolve().parents[1]
    tdr=module(root/'scripts/test-native-nextmap-tdr.py','tdr')
    py23=module(root/'scripts/test-pet-codex-python23.py','py23')
    fixtures=json.loads(args.fixtures.read_text(encoding='utf-8'))
    assert [f['page'] for f in fixtures] == list(range(6))
    statements=[];encodings=[]
    for fixture in fixtures:
        wire=bytes.fromhex(fixture['payload_hex'])
        uin,size=struct.unpack('>IH',wire[:6]);body=wire[6:6+size];name=wire[6+size:].split(b'\0')[0]
        assert len(wire)==6+size+32 and name==fixture['name'].encode('gbk')
        assert uin==fixture['uin'] and body==fixture['message'].encode('gbk')
        native=struct.pack('<IH',uin,size)+body.ljust(500,b'\0')+name.ljust(32,b'\0')
        encoded=tdr.encode_fixture(args.client/'QQTEncoder.dll',args.client/'QQTMsgData.bin',0x420,native)
        assert encoded['wire_hex']==fixture['payload_hex']
        encodings.append(encoded)
        statements.append((fixture['page'],native_statement(args.client/'QQTSection.dll',uin,name,body)))
    # Reuse the existing UI compiler harness (real Python23, engine doubles).
    base=args.output/'codex-base.py'
    subprocess.run([sys.executable,str(root/'scripts/test-pet-codex-python23.py'),'--python-dll',str(args.client/'Python23.dll'),'--output',str(base)],check=True)
    script=base.read_text(encoding='ascii')
    def selected(path,names):
        source=path.read_text(encoding='utf-8');tree=ast.parse(source)
        return '\n\n'.join(ast.get_source_segment(source,n) for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in names)
    wrapper=selected(root/'scripts/feature-ui/uiSelRoom.py',{'qqtPetCodexBroadcast'})
    room=selected(root/'scripts/feature-ui/uiRoom.py',{'qqtRoomMessage'})
    script+='\npyc_path=%s\n'%py23.literal(str(args.client/'res/uiRes/uiSelRoom.pyc'))
    script+='wrapper_source=%r\nroom_source=%r\n'%(py23.escaped(wrapper),py23.escaped(room))
    script+='statements=[%s]\n'%','.join('(%d,%s)'%(page,repr(statement)[1:]) for page,statement in statements)
    first=fixtures[0];body=first['message'].encode('gbk')
    script+='forged_statement=%s\n'%repr(native_statement(args.client/'QQTSection.dll',1000002,'系统'.encode('gbk'),body))[1:]
    script+='ordinary_statement=%s\n'%repr(native_statement(args.client/'QQTSection.dll',1000002,b'Player',b'ordinary chat'))[1:]
    script+='wrong_name_statement=%s\n'%repr(native_statement(args.client/'QQTSection.dll',1000001,b'Player',body))[1:]
    script+='raw_codex=%s\n'%repr(body)[1:]
    script+=CHECKS
    target=args.output/'route-python23.py';target.write_bytes(script.encode('ascii'))
    powershell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(root/'scripts/run-python23.ps1'),'-PythonDll',str(args.client/'Python23.dll'),'-ScriptFile',str(target.resolve())],check=True)
    result={'status':'pass','server_fixture_sha256':hashlib.sha256(args.fixtures.read_bytes()).hexdigest(),
            'QQTSection_sha256':hashlib.sha256((args.client/'QQTSection.dll').read_bytes()).hexdigest(),
            'uiSelRoom_pyc_sha256':hashlib.sha256((args.client/'res/uiRes/uiSelRoom.pyc').read_bytes()).hexdigest(),
            'native_callback_rva':'0x8d7e','encodings':encodings,
            'scope':'original native formatter + TDR encoding parity + original Python23 callback fallback, UI recording doubles; not live network/client'}
    (args.output/'route-receipt.json').write_text(json.dumps(result,indent=2)+'\n',encoding='utf-8')


if __name__=='__main__':main()
