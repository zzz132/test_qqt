"""Check the real deliverySend gates with mapped copies of installed modules.

No vendor DLL code is loaded or executed. Only the final native sender and
interface query are explicit test stand-ins in this isolated x86 process.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import subprocess

ROOT = Path(__file__).resolve().parents[1]
EXTRA = r'''
static unsigned char *sectionImage=nullptr,*netImage=nullptr;
static HMODULE WINAPI fixtureModule(LPCWSTR name) {
 if(!std::wcscmp(name,L"QQTSection.dll"))return reinterpret_cast<HMODULE>(sectionImage);
 if(!std::wcscmp(name,L"NetCenter.dll"))return reinterpret_cast<HMODULE>(netImage);
 return nullptr;
}
static unsigned char* loadImage(const wchar_t* path) {
 HANDLE f=CreateFileW(path,GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,0,nullptr);assert(f!=INVALID_HANDLE_VALUE);
 DWORD n=GetFileSize(f,nullptr),got=0;assert(n!=INVALID_FILE_SIZE);
 auto* p=static_cast<unsigned char*>(VirtualAlloc(nullptr,n,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));assert(p);
 assert(ReadFile(f,p,n,&got,nullptr)&&got==n);CloseHandle(f);return p;
}
static void jump(unsigned char* at,void* fn) {
 at[0]=0xe9;const uint32_t offset=uint32_t(reinterpret_cast<uintptr_t>(fn)-reinterpret_cast<uintptr_t>(at)-5);
 std::memcpy(at+1,&offset,4);FlushInstructionCache(GetCurrentProcess(),at,5);
}
static void* senderTable=nullptr;
static unsigned sends=0,queries=0;
static int __stdcall query(void*,const void*,void** result){++queries;*result=&senderTable;return 0;}
static int __stdcall send(void*,const void* body,uint16_t section) {
 ++sends;assert(section==1);assert(field<const uint32_t>(const_cast<void*>(body),0)==1000001);
 assert(field<const uint16_t>(const_cast<void*>(body),8)==qqt_delivery::Size+4);
 assert(field<const uint32_t>(const_cast<void*>(body),10)==qqt_delivery::Schema);
 qqt_delivery::Frame frame;assert(qqt_delivery::decode(static_cast<const unsigned char*>(body)+14,qqt_delivery::Size,frame));
 assert(frame.kind==qqt_delivery::Resume && frame.game==9);return 0;
}
int wmain(int argc,wchar_t** argv) {
 assert(argc==3);sectionImage=loadImage(argv[1]);netImage=loadImage(argv[2]);
 const auto nt=field<uint32_t>(sectionImage,0x3c),opt=nt+24;
 const auto sections=opt+field<uint16_t>(sectionImage,nt+20),role=sections+8*40;
 assert(field<uint16_t>(sectionImage,nt+6)==9 && field<uint32_t>(sectionImage,opt+56)==0x81000);
 assert(!std::memcmp(sectionImage+role,".qqtrole",8) && !std::memcmp(sectionImage+0x80000,"QQT-STAFF-BADGES-1",18));
 const auto netNt=field<uint32_t>(netImage,0x3c),netOpt=netNt+24;
 const uint32_t originalBase=field<uint32_t>(netImage,netOpt+28);
 assert(field<uint32_t>(netImage,0x2f764+57*4)==originalBase+0x10ff);
 // Perform the loader's relocation for this one inspected vtable slot.
 field<void*>(netImage,0x2f764+57*4)=netImage+0x10ff;
 jump(netImage+0xebd3,reinterpret_cast<void*>(&send));senderTable=netImage+0x2f764;
 std::array<unsigned char,0x5000> game{};
 std::array<unsigned char,0x12000> transport{};std::array<unsigned char,0x400> owner{};
 void* factoryMethods[6]{};factoryMethods[5]=reinterpret_cast<void*>(&query);void** factory=factoryMethods;
 field<void*>(transport.data(),0)=sectionImage+0x5419c;field<void*>(transport.data(),0x11fdc)=owner.data();
 field<void*>(owner.data(),0x2c)=&factory;field<uint32_t>(owner.data(),0x1a8)=1000001;field<uint16_t>(owner.data(),0x192)=1;
 field<void*>(layer.data(),0x7d0)=transport.data();field<void*>(layer.data(),0x7d4)=game.data();
 qqt_workbook_dispatch::installed=true;qqt_workbook_dispatch::round.managed=true;qqt_workbook_dispatch::round.game=game.data();
 qqt_delivery::Frame frame;frame.kind=qqt_delivery::Resume;frame.game=9;assert(frame.valid());
 // Existing unextended layout is a positive control before the new case.
 field<uint32_t>(sectionImage,opt+56)=0x80000;field<uint16_t>(sectionImage,nt+6)=8;
 assert(qqt_workbook_dispatch::deliverySend(frame));assert(sends==1 && queries==1);
 field<uint32_t>(sectionImage,opt+56)=0x81000;field<uint16_t>(sectionImage,nt+6)=9;
 if(!qqt_workbook_dispatch::deliverySend(frame)) {
  std::cerr<<"FAIL actual packaged .qqtrole image rejected before sender; legacy positive control passed\n";return 1;
 }
 assert(sends==2 && queries==2);
 unsigned rejected=0;
 const auto reject=[&](){const unsigned n=sends;assert(!qqt_workbook_dispatch::deliverySend(frame));assert(sends==n);++rejected;};
 const auto mutate32=[&](unsigned at,uint32_t value){const auto old=field<uint32_t>(sectionImage,at);field<uint32_t>(sectionImage,at)=value;reject();field<uint32_t>(sectionImage,at)=old;};
 mutate32(opt+56,0x82000);mutate32(nt+8,0);mutate32(role+8,0x600);mutate32(role+12,0x7f000);
 mutate32(role+16,0x2000);mutate32(role+36,0xe0000020);
 sectionImage[0x80000]^=1;reject();sectionImage[0x80000]^=1;
 sectionImage[role]^=1;reject();sectionImage[role]^=1;
 field<uint16_t>(sectionImage,nt+6)=10;reject();field<uint16_t>(sectionImage,nt+6)=9;
 field<uint16_t>(sectionImage,nt+4)=0x8664;reject();field<uint16_t>(sectionImage,nt+4)=IMAGE_FILE_MACHINE_I386;
 sectionImage[0xdd10]^=1;reject();sectionImage[0xdd10]^=1;
 sectionImage[0x54340]^=1;reject();sectionImage[0x54340]^=1;
 netImage[netNt+8]^=1;reject();netImage[netNt+8]^=1;
 netImage[0x19493]^=1;reject();netImage[0x19493]^=1;
 field<uint32_t>(owner.data(),0x1a8)=0;reject();field<uint32_t>(owner.data(),0x1a8)=1000001;
 field<uint16_t>(owner.data(),0x192)=0;reject();field<uint16_t>(owner.data(),0x192)=1;
 qqt_workbook_dispatch::delivery.replay=true;reject();qqt_workbook_dispatch::delivery.replay=false;
 field<void*>(layer.data(),0x7d4)=nullptr;reject();field<void*>(layer.data(),0x7d4)=game.data();
 assert(qqt_workbook_dispatch::deliverySend(frame));assert(sends==3);
 std::cout<<"PASS actual packaged image and legacy sender; "<<rejected<<" negative guards; actual production deliverySend and QDL1 request bytes\n";
 VirtualFree(sectionImage,0,MEM_RELEASE);VirtualFree(netImage,0,MEM_RELEASE);return 0;
}
'''


def image(data):
    nt = struct.unpack_from('<I', data, 0x3c)[0]
    opt = nt + 24
    size = struct.unpack_from('<I', data, opt + 56)[0]
    mapped = bytearray(size)
    headers = struct.unpack_from('<I', data, opt + 60)[0]
    mapped[:headers] = data[:headers]
    table = opt + struct.unpack_from('<H', data, nt + 20)[0]
    for i in range(struct.unpack_from('<H', data, nt + 6)[0]):
        _, va, length, raw = struct.unpack_from('<IIII', data, table + i * 40 + 8)
        mapped[va:va + length] = data[raw:raw + length]
    return mapped


def main():
    p = argparse.ArgumentParser()
    p.add_argument('--compiler', required=True)
    p.add_argument('--client-root', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    p.add_argument('--label', default='packaged')
    a = p.parse_args()
    a.output.mkdir(parents=True, exist_ok=True)
    if any(a.output.glob(a.label + '*')):
        p.error('label already has artifacts; choose a new label to preserve evidence')
    spec = importlib.util.spec_from_file_location('fixture', ROOT / 'scripts/test-evening-native-gameplay-20261012.py')
    fixture = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(fixture)
    prefix = fixture.DELIVERY_HARNESS.split('#include "native/qqt-features/adventure_notices.h"')[0]
    prefix = prefix.replace('#include "native/qqt-features/workbook_dispatch_boundaries.h"',
                            'static HMODULE WINAPI fixtureModule(LPCWSTR);\n#define GetModuleHandleW fixtureModule\n#include "native/qqt-features/workbook_dispatch_boundaries.h"\n#undef GetModuleHandleW')
    cpp, exe = a.output / (a.label + '.cpp'), a.output / (a.label + '.exe')
    cpp.write_text(prefix + EXTRA, encoding='utf-8')
    inputs, paths = {}, []
    for name in ('QQTSection.dll', 'NetCenter.dll'):
        data = (a.client_root / name).read_bytes()
        inputs[name] = hashlib.sha256(data).hexdigest()
        path = a.output / (a.label + '-' + name + '.mapped')
        path.write_bytes(image(data))
        paths.append(str(path.resolve()))
    commands = [[a.compiler, '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-Wno-unused-function', '-static', '-municode', '-iquote', str(ROOT), str(cpp), '-o', str(exe)],
                [str(exe.resolve()), *paths]]
    records = []
    for i, command in enumerate(commands):
        run = subprocess.run(command, capture_output=True)
        log = a.output / (a.label + '-' + str(i) + '.log')
        log.write_bytes(run.stdout + run.stderr)
        records.append({'command': command, 'exit_code': run.returncode, 'log': str(log), 'sha256': hashlib.sha256(log.read_bytes()).hexdigest()})
        print((run.stdout + run.stderr).decode(errors='replace'))
        if run.returncode:
            break
    (a.output / (a.label + '-result.json')).write_text(json.dumps({'inputs': inputs, 'commands': records}, indent=2), encoding='utf-8')
    raise SystemExit(records[-1]['exit_code'])


if __name__ == '__main__':
    main()
