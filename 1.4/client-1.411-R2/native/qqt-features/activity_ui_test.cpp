// Offline x86 contract: execute only reviewed hit-test and button-state routines
// from mapped retail gameUI.dll bytes. No DLL initializer, client, or GPU runs.
#include <windows.h>
#include <array>
#include <cassert>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <vector>

struct Widget {
    alignas(8) std::array<unsigned char,0x280> bytes{};
    template<class T> void set(unsigned offset,T value) { std::memcpy(bytes.data()+offset,&value,sizeof(value)); }
    template<class T> T get(unsigned offset) const { T value;std::memcpy(&value,bytes.data()+offset,sizeof(value));return value; }
    void* ptr() { return bytes.data(); }
};

int wmain(int argc,wchar_t** argv) {
    static_assert(sizeof(void*)==4,"Use the x86 toolchain");
    assert(argc==2);
    std::ifstream stream(std::filesystem::path(argv[1]),std::ios::binary);
    assert(stream.good());
    std::vector<unsigned char> file{std::istreambuf_iterator<char>(stream),std::istreambuf_iterator<char>()};
    assert(file.size()>sizeof(IMAGE_DOS_HEADER));
    auto dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(file.data());
    assert(dos->e_magic==IMAGE_DOS_SIGNATURE&&dos->e_lfanew>0);
    assert(static_cast<size_t>(dos->e_lfanew)+sizeof(IMAGE_NT_HEADERS32)<file.size());
    auto pe=reinterpret_cast<const IMAGE_NT_HEADERS32*>(file.data()+dos->e_lfanew);
    assert(pe->Signature==IMAGE_NT_SIGNATURE&&pe->FileHeader.Machine==IMAGE_FILE_MACHINE_I386);
    assert(pe->OptionalHeader.ImageBase==0x10000000&&pe->OptionalHeader.SizeOfImage>0x3f000);
    auto image=static_cast<unsigned char*>(VirtualAlloc(reinterpret_cast<void*>(0x10000000),pe->OptionalHeader.SizeOfImage,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    assert(image);
    auto sections=IMAGE_FIRST_SECTION(pe);
    assert(reinterpret_cast<const unsigned char*>(sections+pe->FileHeader.NumberOfSections)<=file.data()+file.size());
    for(unsigned i=0;i<pe->FileHeader.NumberOfSections;++i) {
        const auto& s=sections[i];
        assert(static_cast<size_t>(s.PointerToRawData)+s.SizeOfRawData<=file.size());
        assert(static_cast<size_t>(s.VirtualAddress)+s.SizeOfRawData<=pe->OptionalHeader.SizeOfImage);
        std::memcpy(image+s.VirtualAddress,file.data()+s.PointerToRawData,s.SizeOfRawData);
    }
    const unsigned char hitSignature[]={0x55,0x8b,0xec,0x53,0x8b,0x5d,0x0c,0x56};
    const unsigned char stateSignature[]={0x55,0x8b,0xec,0x51,0x51,0x8b,0x81,0xe4,0,0,0,0xa8,0x08};
    assert(std::memcmp(image+0x2912c,hitSignature,sizeof(hitSignature))==0);
    assert(std::memcmp(image+0x2a16b,stateSignature,sizeof(stateSignature))==0);
    DWORD old=0;
    assert(VirtualProtect(image,pe->OptionalHeader.SizeOfImage,PAGE_EXECUTE_READ,&old));
    FlushInstructionCache(GetCurrentProcess(),image,pe->OptionalHeader.SizeOfImage);
    auto hit=reinterpret_cast<void*(__thiscall*)(void*,int,int)>(image+0x2912c);
    auto frame=reinterpret_cast<void(__thiscall*)(void*,float)>(image+0x2a16b);
    auto setup=[](Widget& w,uintptr_t vtable,Widget* owner,int x,int y,int width,int height,int style=0) {
        w.set(0,reinterpret_cast<void*>(vtable));w.set(0x18,owner?owner->ptr():nullptr);
        w.set(0xe4,0x180); // visible, enabled, already sorted
        w.set(0x184,style);w.set(0x200,x);w.set(0x204,y);w.set(0x208,width);w.set(0x20c,height);
    };
    Widget row,icon,name,cost,go;
    setup(row,0x1003c2a8,nullptr,7,27,257,30);
    setup(icon,0x1003eb08,&row,11,29,26,26,32768);
    setup(name,0x1003c960,&row,42,36,146,14);
    setup(cost,0x1003c960,&row,203,36,58,14);
    void* children[]={icon.ptr(),name.ptr(),cost.ptr()};row.set(0x20,children);row.set(0x24,children+3);
    assert(hit(row.ptr(),120,43)==name.ptr());
    assert(hit(row.ptr(),230,43)==cost.ptr()); // Original selection dead zones.
    name.set(0x184,32768);cost.set(0x184,32768);
    for(int y=28;y<57;++y)for(int x=8;x<264;++x)
        assert(hit(row.ptr(),x,y)==row.ptr());
    setup(go,0x1003c2a8,nullptr,201,157,74,28);
    for(int y=158;y<185;++y)for(int x=202;x<275;++x)
        assert(hit(go.ptr(),x,y)==go.ptr());
    go.set(0xe4,0x188);assert(hit(go.ptr(),238,171)==nullptr);
    // De-interleaved starts[4],ends[4]: enabled states use frame 0, disabled 1.
    int scheme[]={0,0,0,1,0,0,0,1};Widget button;
    button.set(0x1e4,scheme);
    for(int flags=0;flags<16;++flags) {
        button.set(0xe4,flags);button.set(0x1f4,-1);frame(button.ptr(),0.0f);
        assert(button.get<int>(0xe8)==((flags&8)?1:0));
    }
    VirtualFree(image,0,MEM_RELEASE);
    std::puts("PASS: original dead zones reproduced; every interior row/button pixel hits its action; disabled gate and all 16 art states pass");
}
