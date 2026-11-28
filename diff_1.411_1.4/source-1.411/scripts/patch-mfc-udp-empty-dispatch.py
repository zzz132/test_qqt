"""Offline, exact-input ordinary MFC UDP empty-dispatch candidate.

Only writes a fresh child directory. Does not install, run a game, load Hooks,
or access QQTPPP. The thunk adds SO_TYPE metadata, never recv/peek/re-register.
It resumes the original MFC virtual OnReceive point for a UDP empty/no-error
notification. Other socket types keep the original skip. The library is the exact locally tested variant; a new combined package still needs its own gameplay check.
"""
from pathlib import Path
import hashlib
import json
import struct
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT/'build-assets/pytools'))
import pefile

PIN = '47c31a4cb3ac2c78ff78874cd50e553996ce6d495fae6686e984e40abe1c3581'

def derive(original):
    assert len(original)==1028096 and hashlib.sha256(original).hexdigest()==PIN
    pe=pefile.PE(data=original)
    assert pe.FILE_HEADER.Machine==0x14c and pe.OPTIONAL_HEADER.SizeOfImage==0xfe000
    assert pe.FILE_HEADER.TimeDateStamp==0x4110957e
    imports={i.name.decode('ascii'):i.address-pe.OPTIONAL_HEADER.ImageBase
             for module in pe.DIRECTORY_ENTRY_IMPORT if module.dll.lower()==b'kernel32.dll'
             for i in module.imports if i.name}
    for name in ('GetLastError','SetLastError','GetModuleHandleA','GetProcAddress'):
        assert name in imports,name
    text=pe.sections[0]
    assert text.Name.rstrip(b'\0')==b'.text'
    start=0xa5100
    assert text.VirtualAddress+text.Misc_VirtualSize<=start
    assert start+512<=text.VirtualAddress+text.SizeOfRawData
    def offset(rva):return pe.get_offset_from_rva(rva)
    # The thunk is inside unused raw .text padding; no new section or relocation.
    assert set(original[offset(start):offset(start)+512])=={0}
    assert original[offset(0x1bd24):offset(0x1bd24)+2]==b'\x74\x08'
    assert original[offset(0x1bd35):offset(0x1bd35)+5]==b'\xcc'*5
    assert original[offset(0x195d2):offset(0x195d2)+2]==b'\xff\x25'
    assert original[offset(0x1623d):offset(0x1623d)+2]==b'\xff\x25'
    return finish(original,pe,imports,start)

def finish(original,pe,imports,start):
    code=bytearray();labels={};fixups=[]
    def emit(h):code.extend(bytes.fromhex(h))
    def u32(n):code.extend(struct.pack('<I',n))
    def mark(n):labels[n]=len(code)
    def rel(op,target):
        emit(op);at=len(code);u32(0);fixups.append((at,target))
    def iat(name):emit('ff93');u32(imports[name])
    def address(name):emit('8d83');at=len(code);u32(0);fixups.append((at,('rva',name)))
    emit('9c60 83ec14')
    # CALL next / POP EBX obtains a position independent image base.
    emit('e800000000');return_rva=start+len(code);emit('5b81eb');u32(return_rva)
    iat('GetLastError');emit('890424')
    rel('e8',0x195d2);emit('89442404')
    emit('c744240800000000 c744240c04000000 c744241000000000')
    address('wsock');emit('50');iat('GetModuleHandleA');emit('85c0');rel('0f84','restore')
    emit('89c2');address('getopt');emit('5052');iat('GetProcAddress');emit('85c0');rel('0f84','restore')
    # stdcall getsockopt(socket, SOL_SOCKET, SO_TYPE, &type, &length).
    emit('8d54240c52 8d54240c52 6808100000 68ffff0000 ff7604 ffd0')
    emit('85c0');rel('0f85','restore')
    emit('837c240c04');rel('0f85','restore')
    emit('837c240802');rel('0f85','restore')
    emit('c744241001000000')
    mark('restore')
    emit('ff3424');iat('SetLastError')
    emit('ff742404');rel('e8',0x1623d)
    emit('837c241001');rel('0f85','skip')
    emit('83c414 619d');rel('e9',0x1bd26)
    mark('skip');emit('83c414 619d');rel('e9',0x1bd2e)
    mark('wsock');code.extend(b'WSOCK32.dll\0')
    mark('getopt');code.extend(b'getsockopt\0')
    for at,target in fixups:
        if isinstance(target,tuple):struct.pack_into('<I',code,at,start+labels[target[1]])
        else:
            target_rva=start+labels[target] if isinstance(target,str) else target
            struct.pack_into('<i',code,at,target_rva-(start+at+4))
    assert len(code)<512
    raw=bytearray(original)
    def offset(rva):return pe.get_offset_from_rva(rva)
    ranges=[]
    def change(at,new,reason):
        old=bytes(raw[at:at+len(new)])
        raw[at:at+len(new)]=new
        ranges.append(dict(offset=at,bytes=len(new),reason=reason,before=old.hex(),after=new.hex()))
    change(offset(0x1bd24),b'\x74\x0f','empty/no-error branch to adjacent unused padding')
    change(offset(0x1bd35),b'\xe9'+struct.pack('<i',start-(0x1bd35+5)),'padding-only relative jump to UDP policy')
    change(offset(start),bytes(code),'position-independent UDP-only metadata and original callback continuation')
    virtual_size=start+len(code)-pe.sections[0].VirtualAddress
    change(pe.sections[0].get_file_offset()+8,struct.pack('<I',virtual_size),'extend .text virtual size within existing raw padding')
    changed={i for i,(a,b) in enumerate(zip(original,raw)) if a!=b}
    allowed={i for r in ranges for i in range(r['offset'],r['offset']+r['bytes'])}
    assert changed<=allowed and len(original)==len(raw)
    for block in pe.DIRECTORY_ENTRY_BASERELOC:
        for entry in block.entries:
            if entry.type:assert entry.rva not in allowed,'existing relocation overlaps a change'
    # Revert exactly the listed ranges to demonstrate all other input bytes hold.
    restored=bytearray(raw)
    for r in ranges:restored[r['offset']:r['offset']+r['bytes']]=bytes.fromhex(r['before'])
    assert bytes(restored)==original
    receipt=dict(original_sha256=PIN,candidate_sha256=hashlib.sha256(raw).hexdigest(),
                 bytes=len(raw),ranges=ranges,changed_bytes=len(changed),thunk_rva=start,thunk_bytes=len(code),imports=imports)
    return bytes(raw),receipt


def main():
    import argparse
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--input',required=True,type=Path)
    p.add_argument('--output-directory',required=True,type=Path)
    a=p.parse_args()
    original=a.input.read_bytes()
    candidate,receipt=derive(original)
    assert receipt['candidate_sha256']=='82bbc5cf4fd1caa18022a16d455be6251a0f88d1ef21533442c176e3673c76c8'
    a.output_directory.mkdir()
    target=a.output_directory/'MFC42.DLL'
    with target.open('xb') as output:output.write(candidate)
    assert target.read_bytes()==candidate and a.input.read_bytes()==original
    (a.output_directory/'derivative.json').write_text(json.dumps(receipt,indent=2)+'\n',encoding='utf-8')
    print(json.dumps(dict(status='DERIVED_NOT_INSTALLED',output=str(target),sha256=receipt['candidate_sha256'])))
    return 0


if __name__=='__main__':raise SystemExit(main())
