#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_SECURITY_EFFECT_TEST 1
#include <windows.h>
#include "tab_sample_test_native.h"
#include <cstdlib>
#include <map>
#include <vector>
#include <cassert>
struct Fixture {
    std::map<uintptr_t,std::vector<unsigned char>> blocks;
    template<class T> bool operator()(uintptr_t p,T& out)const {
        auto it=blocks.find(p);if(it==blocks.end()||it->second.size()!=sizeof(out))return false;
        std::memcpy(&out,it->second.data(),sizeof(out));return true;
    }
    template<class T> void Put(uintptr_t p,const T& value) {
        const auto* b=reinterpret_cast<const unsigned char*>(&value);blocks[p]={b,b+sizeof(value)};
    }
};
struct RemoteReader {
    HANDLE process;
    template<class T> bool operator()(uintptr_t p,T& out)const {
        SIZE_T n=0;return ReadProcessMemory(process,reinterpret_cast<void*>(p),&out,sizeof(out),&n)&&n==sizeof(out);
    }
};
int main(int argc,char** argv) {
    if(argc==2) {
        const auto pid=static_cast<DWORD>(std::strtoul(argv[1],nullptr,10));
        HANDLE p=OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION|PROCESS_VM_READ,FALSE,pid);assert(p);
        const bool supported=QqtTabSampleTestNative::VersionWith(RemoteReader{p},0x400000);CloseHandle(p);
        std::printf("live readonly client %lu fingerprint %s\n",static_cast<unsigned long>(pid),supported?"PASS":"FAIL");return supported?0:1;
    }
    Fixture f;IMAGE_DOS_HEADER dos{};dos.e_magic=IMAGE_DOS_SIGNATURE;dos.e_lfanew=0x100;f.Put(0x400000,dos);
    IMAGE_NT_HEADERS32 nt{};nt.Signature=IMAGE_NT_SIGNATURE;nt.FileHeader.TimeDateStamp=1423136074;nt.OptionalHeader.SizeOfImage=14041088;f.Put(0x400100,nt);
    f.blocks[0x610c3d]={0,0xe8,0xb4,0x3f,0xf9,0xff,0x84,0xc0};f.blocks[0x610d7b]={0xe8,0x0a,0x2b,0xfc,0xff,0x8b,7,0x6a};
    f.blocks[0x5b7e1d]={0x75,0x0a,0xc7,7,2,0,0,0};f.blocks[0x5b7e49]={0x8b,0x48,4,0x85,0xc9};f.blocks[0x5b7e50]={0x8b,0x40,8,0x2b,0xc1,0xa9,0xfc,0xff};
    assert(QqtTabSampleTestNative::VersionWith(f,0x400000));
    for(auto addr:{0x610c3d,0x610d7b,0x5b7e1d,0x5b7e49,0x5b7e50}) {auto altered=f;altered.blocks[addr][0]^=1;assert(!QqtTabSampleTestNative::VersionWith(altered,0x400000));}
    auto bad=f;nt.FileHeader.TimeDateStamp++;bad.Put(0x400100,nt);assert(!QqtTabSampleTestNative::VersionWith(bad,0x400000));
    assert(!QqtTabSampleTestNative::VersionWith(f,0x500000));
    for(uint32_t relocation:{0x0001bd00u,0x66ab4900u,0x98765432u}) {f.Put(0x5b7e45,relocation);assert(QqtTabSampleTestNative::VersionWith(f,0x400000));}
    std::puts("PASS version, five surrounding guards, unknown image and legitimate predictor relocation");
}
